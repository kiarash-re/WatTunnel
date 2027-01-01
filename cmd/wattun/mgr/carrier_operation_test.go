//go:build linux || darwin

package mgr

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func carrierFixture(t *testing.T) {
	t.Helper()
	prev := P
	t.Cleanup(func() { P = prev })
	P.Run = t.TempDir()
	P.Conf = t.TempDir()
	writeSwitchYml(t, "t", "mode: client\ncarrier: gre\npeer: 198.51.100.9\npairing: true\n")
}

func TestCarrierManualPreemption(t *testing.T) {
	for _, kind := range []string{"auto-heal", "auto-optimize", "auto-heal-matrix"} {
		t.Run(kind, func(t *testing.T) {
			switchTestEnv(t, func(string, string, map[string]any) (ScepterResult, error) {
				return ScepterResult{Code: scepterCodeOK, Params: map[string]any{"listen": float64(8443)}}, nil
			})
			carrierFixture(t)
			bg, err := acquireBackground("t", kind)
			if err != nil {
				t.Fatal(err)
			}
			bg.progress("Screening 2 of 8")
			info := CarrierOperation("t")
			if info["progress"] != "Screening 2 of 8" || info["kind"] != kind || info["cancellable"] != true {
				t.Fatal(info)
			}
			result := make(chan error, 1)
			go func() { result <- SwitchCarrier("t", "tls", nil) }()
			end := time.Now().Add(3 * time.Second)
			for !bg.cancelled() && time.Now().Before(end) {
				time.Sleep(time.Millisecond)
			}
			if !bg.cancelled() || bg.commit() == nil {
				t.Error("background did not yield")
			}
			select {
			case err := <-result:
				t.Fatalf("returned before cleanup: %v", err)
			default:
			}
			if got := Cfg("t", "carrier"); got != "gre" {
				t.Errorf("wrote before release: %s", got)
			}
			bg.close()
			if err := <-result; err != nil {
				t.Fatal(err)
			}
			if Cfg("t", "carrier") != "tls" {
				t.Fatal("manual selection missing")
			}
			if _, err := acquireBackground("t", kind); err == nil {
				t.Fatal("cooldown ignored")
			}
			if err := SetCarrierCooldown("t", 0); err != nil {
				t.Fatal(err)
			}
			next, err := acquireBackground("t", kind)
			if err != nil {
				t.Fatal(err)
			}
			defer next.close()
			if CancelCarrierOperation("t", bg.id) == nil || next.cancelled() {
				t.Fatal("stale cancellation accepted")
			}
			if err := CancelCarrierOperation("t", next.id); err != nil || !next.cancelled() {
				t.Fatal("cancel failed", err)
			}
		})
	}
}

func TestCarrierHungAndCommitted(t *testing.T) {
	carrierFixture(t)
	bg, err := acquireBackground("t", "auto-heal")
	if err != nil {
		t.Fatal(err)
	}
	defer bg.close()
	if err := bg.commit(); err != nil {
		t.Fatal(err)
	}
	if CancelCarrierOperation("t", bg.id) == nil {
		t.Fatal("cancelled committed owner")
	}
	if _, err := waitCarrier("t", "manual-switch", 40*time.Millisecond); err == nil {
		t.Fatal("stole lock")
	}
	if bg.cancelled() || CarrierOperation("t")["id"] != bg.id {
		t.Fatal("owner changed")
	}
	if _, err := acquireTest("t", "manual-test"); err == nil {
		t.Fatal("allowed concurrent writer")
	}
}

func TestCarrierCrashRecovery(t *testing.T) {
	if dir := os.Getenv("WAT_TEST_CRASH_RUN"); dir != "" {
		P.Run = dir
		P.Conf = dir
		op, err := acquireBackground("t", "auto-heal")
		if err != nil {
			t.Fatal(err)
		}
		if err := CancelCarrierOperation("t", op.id); err != nil {
			t.Fatal(err)
		}
		os.Exit(17)
	}
	carrierFixture(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestCarrierCrashRecovery$")
	cmd.Env = append(os.Environ(), "WAT_TEST_CRASH_RUN="+P.Run)
	if out, err := cmd.CombinedOutput(); err == nil || cmd.ProcessState.ExitCode() != 17 {
		t.Fatalf("%v: %s", err, out)
	}
	old := readOwner("t")
	if old.ID == "" || CarrierOperation("t")["locked"] != false {
		t.Fatal("stale metadata reported active")
	}
	op, err := acquireManual("t", "manual-switch")
	if err != nil {
		t.Fatal(err)
	}
	defer op.close()
	if op.cancelled() || CancelCarrierOperation("t", old.ID) == nil {
		t.Fatal("crashed owner's cancellation leaked")
	}
}
func TestCarrierConcurrentManual(t *testing.T) {
	carrierFixture(t)
	var wg sync.WaitGroup
	owners := make(chan *carrierOp, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if op, err := acquireManual("t", "manual-switch"); err == nil {
				owners <- op
			}
		}()
	}
	wg.Wait()
	close(owners)
	if len(owners) != 1 {
		t.Errorf("%d owners", len(owners))
	}
	for op := range owners {
		op.close()
	}
}
func TestCarrierCooldownAndTimeout(t *testing.T) {
	carrierFixture(t)
	op, err := acquireManual("t", "manual-switch")
	if err != nil {
		t.Fatal(err)
	}
	op.deadline = time.Now().Add(-time.Second)
	if op.commit() == nil {
		t.Fatal("expired operation committed")
	}
	op.close()
	for _, s := range []int{-1, 86401} {
		if SetCarrierCooldown("t", s) == nil {
			t.Fatal("invalid cooldown")
		}
	}
	if err := SetCarrierCooldown("t", 60); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(carrierPath("t", "manual"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	if err := os.Chtimes(carrierPath("t", "manual"), past, past); err != nil {
		t.Fatal(err)
	}
	if sec, left := carrierCooldown("t"); sec != 60 || left != 0 {
		t.Fatal(sec, left)
	}
	if err := os.Mkdir(filepath.Join(P.Run, "bad.test.lock"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := acquireManual("bad", "manual-switch"); err == nil {
		t.Fatal("lock I/O error failed open")
	}
}

func TestCarrierReservationAndRename(t *testing.T) {
	carrierFixture(t)
	reservation, err := reserveCarrierCLI("t")
	if err != nil {
		t.Fatal(err)
	}
	defer reservation.Close()
	if _, err := acquireBackground("t", "auto-heal"); err == nil {
		t.Fatal("background slipped in during manager lock wait")
	}
	op, err := acquireManual("t", "auto-use")
	if err != nil {
		t.Fatal(err)
	}
	defer op.close()
	if err := RenameTunnel("t", "new"); err == nil {
		t.Fatal("rename moved a live lock")
	}

	if status := CarrierOperation("t"); status["id"] != op.id {
		t.Fatal(status)
	}
	if _, err := acquireManual("t", "manual-switch"); err == nil || op.cancelled() {
		t.Fatal("manual operation preempted another manual operation")
	}
}

func TestCarrierCancelCommitRace(t *testing.T) {
	carrierFixture(t)
	for i := 0; i < 32; i++ {
		op, err := acquireBackground("t", "auto-optimize")
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { result <- CancelCarrierOperation("t", op.id) }()
		committed := op.commit() == nil
		cancelled := <-result == nil
		if committed == cancelled || op.cancelled() != cancelled {
			t.Fatalf("commit=%v cancel=%v", committed, cancelled)
		}
		op.close()
	}
}
