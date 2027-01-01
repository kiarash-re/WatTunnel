package panel

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func waitJobView(t *testing.T, j *jobs, id string, ready func(JobView) bool) JobView {
	t.Helper()
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		v, ok := j.get(id)
		if !ok {
			t.Fatalf("missing job %s", id)
		}
		if ready(v) {
			return v
		}
	}
	v, _ := j.get(id)
	t.Fatalf("job did not reach expected state: %+v", v)
	return v
}

func checkJobCancelled(t *testing.T, j *jobs, id string) {
	t.Helper()
	v := waitJobView(t, j, id, func(v JobView) bool { return v.State != "running" })
	if v.State != "failed" || v.RC != 130 || v.Cancellable || !slices.Contains(v.Log, "Job cancelled") {
		t.Fatalf("unexpected cancelled job: %+v", v)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.running[id] || j.cancelling[id] || j.cancels[id] != nil || j.groups[id] != 0 || j.reaped[id] != nil {
		t.Fatal("cancellation left job state behind")
	}
}

func TestCancelProcessGroup(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"TERM", `trap 'echo terminated; exit 0' TERM; echo ready; while :; do sleep 1; done`},
		{"KILL", `trap '' TERM; echo ready; exec sleep 30`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newJobs(t.TempDir())
			j.useUnit = false
			id, err := j.run("test", "group", "owner", []string{"/bin/sh", "-c", tc.script})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				j.mu.Lock()
				defer j.mu.Unlock()
				if pid := j.groups[id]; pid > 0 {
					syscall.Kill(-pid, syscall.SIGKILL)
				}
			})
			v := waitJobView(t, j, id, func(v JobView) bool { return slices.Contains(v.Log, "ready") })
			if !v.Cancellable {
				t.Fatal("running command cannot be cancelled")
			}
			first := make(chan error, 1)
			go func() { first <- j.ctl(id, "cancel") }()
			if tc.name == "KILL" {
				waitJobView(t, j, id, func(v JobView) bool { return v.State == "running" && !v.Cancellable })
				if err := j.ctl(id, "cancel"); err == nil || !strings.Contains(err.Error(), "already") {
					t.Fatalf("concurrent cancel: %v", err)
				}
			}
			if err := <-first; err != nil {
				t.Fatal(err)
			}
			checkJobCancelled(t, j, id)
			v, _ = j.get(id)
			if tc.name == "TERM" && !slices.Contains(v.Log, "terminated") {
				t.Fatalf("TERM handler did not run: %v", v.Log)
			}
			if err := j.ctl(id, "cancel"); err == nil {
				t.Fatal("cancelled a finished job twice")
			}
		})
	}
}

func TestCancelContextJob(t *testing.T) {
	j := newJobs(t.TempDir())
	observed, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	id, err := j.doCtx("test", "callback", "owner", func(ctx context.Context, say func(string, ...any)) error {
		<-ctx.Done()
		close(observed)
		<-release
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := j.get(id); !ok || !v.Cancellable {
		t.Fatalf("callback not cancellable: %+v", v)
	}
	if err := j.ctl(id, "cancel"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observed:
	case <-time.After(time.Second):
		t.Fatal("callback never observed cancellation")
	}
	if v, _ := j.get(id); v.Cancellable || v.State != "running" {
		t.Fatalf("cleanup still in progress: %+v", v)
	}
	if err := j.ctl(id, "cancel"); err == nil {
		t.Fatal("accepted a second cancellation during cleanup")
	}
	release <- struct{}{}
	checkJobCancelled(t, j, id)
}

func stubJobCommand(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCancelUnitWaitsForInactive(t *testing.T) {
	j := newJobs(t.TempDir())
	m := j.newMeta("update", "unit", "owner")
	m.Unit = "panel-job-" + m.ID
	if err := j.writeMeta(m); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RC_FILE", j.path(m.ID, "rc"))
	stubJobCommand(t, "systemctl", `
case "$1 $2" in
  "kill --signal=SIGTERM") echo 143 >"$RC_FILE"; exit 0 ;;
  "kill --signal=SIGKILL") touch "$RC_FILE.killed"; exit 0 ;;
  is-active*)
    if [ -e "$RC_FILE.polled" ]; then touch "$RC_FILE.stopped"; echo inactive; exit 3; fi
    if [ -e "$RC_FILE.killed" ]; then touch "$RC_FILE.polled"; fi
    echo active; exit 0 ;;
esac
exit 1`)
	if err := j.ctl(m.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(j.path(m.ID, "rc.stopped")); err != nil {
		t.Fatal("reported cancellation before the unit stopped")
	}
	checkJobCancelled(t, j, m.ID)
}

func TestPruneKeepsActiveUnit(t *testing.T) {
	j := newJobs(t.TempDir())
	stubJobCommand(t, "systemctl", `[ "$1" = is-active ]`)
	m := jobMeta{ID: "20260101-000000-aaaaa", Started: 1, Kind: "update"}
	m.Unit = "panel-job-" + m.ID
	if err := j.writeMeta(m); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= jobsKeep; i++ {
		id := fmt.Sprintf("20260102-%06d-aaaaa", i)
		if err := j.writeMeta(jobMeta{ID: id}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(j.path(id, "rc"), []byte("0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	j.prune()
	if v, ok := j.get(m.ID); !ok || v.State != "running" || !j.busy("update") {
		t.Fatalf("lost active unit outside displayed history: %+v", v)
	}
}

func TestJobStartRedactsTokens(t *testing.T) {
	j := newJobs(t.TempDir())
	j.useUnit = true
	stubJobCommand(t, "systemd-run", `echo "bad arguments: $*" >&2; exit 1`)
	_, err := j.run("pair", "start", "owner", []string{"test", "wat1:secret.1", "watp1:1|id|secret=|full"}, "WAT_TEST=wate1:secret2")
	if err == nil || strings.Contains(err.Error(), "secret") || strings.Count(err.Error(), "[redacted]") != 3 || !strings.Contains(err.Error(), "bad arguments") {
		t.Fatalf("unexpected startup error: %v", err)
	}
}

func TestCancelRunIntoProcessGroup(t *testing.T) {
	j := newJobs(t.TempDir())
	id, err := j.doIDCtx("create", "local", "owner", func(ctx context.Context, id string, say func(string, ...any)) error {
		// If only the shell dies, sleep holds the scanner's pipe open.
		return runInto(ctx, []string{"/bin/sh", "-c", "sleep 15 & echo ready; wait"}, say)
	})
	if err != nil {
		t.Fatal(err)
	}
	waitJobView(t, j, id, func(v JobView) bool { return slices.Contains(v.Log, "ready") })
	if err := j.ctl(id, "cancel"); err != nil {
		t.Fatal(err)
	}
	checkJobCancelled(t, j, id)
}

func TestCarrierJobsRejectGenericCancel(t *testing.T) {
	j := newJobs(t.TempDir())
	marker := filepath.Join(j.dir, "signalled")
	t.Setenv("SIGNAL_MARKER", marker)
	stubJobCommand(t, "systemctl", `touch "$SIGNAL_MARKER"; exit 1`)
	for _, tc := range []struct{ kind, title string }{
		{"retest", "Carrier test"}, {"use", "Select carrier"}, {"carrier", "Switch"},
		{"matrix", "Matrix test"}, {"auto-optimize", "Optimize"},
		{"tool", "Re-test every auto tunnel now"}, {"tool", "Find the best anti-censorship for t1"},
	} {
		m := j.newMeta(tc.kind, tc.title, "owner")
		m.Unit = "panel-job-" + m.ID
		if err := j.writeMeta(m); err != nil {
			t.Fatal(err)
		}
		if v, ok := j.get(m.ID); !ok || v.State != "running" || v.Cancellable {
			t.Fatalf("unsafe cancellation advertised: %+v", v)
		}
		if err := j.ctl(m.ID, "cancel"); err == nil || !strings.Contains(err.Error(), "Carrier control") {
			t.Fatalf("generic cancel for %s: %v", tc.title, err)
		}
		if tc.kind == "retest" {
			if err := j.ctl(m.ID, "stop"); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(j.path(m.ID, "ctl")); err != nil || string(b) != "stop\n" {
				t.Fatalf("cooperative stop %q %v", b, err)
			}
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("invoked systemctl for carrier operation")
	}
	if (jobMeta{Kind: "tool", Title: "Reset the traffic counters of t1"}).carrierManaged() {
		t.Fatal("unrelated tool incorrectly blocked")
	}
}
