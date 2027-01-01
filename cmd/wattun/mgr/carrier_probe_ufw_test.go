package mgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PATH contains only this fake. Every allow checks for a durable marker
// before recording its side effect, including on a failed invocation.
func mockProbeUFW(t *testing.T) string {
	t.Helper()
	reverseTestEnv(t)
	t.Setenv("CONF", P.Conf)
	dir := os.Getenv("PATH")
	t.Setenv("FW", dir)
	const script = `#!/bin/sh
case "$*" in
status) echo 'Status: active';;
'show added')
  [ -z "$FAIL_SHOW" ] || exit 6
  echo 'ufw allow 31001/udp'
  for f in "$FW"/*.rule; do
    if [ -s "$f" ]; then read -r line < "$f"; echo "$line"; fi
  done;;
allow*)
  echo "allow $2" >> "$FW/log"
  [ "$3" = comment ] && [ -f "$CONF/Gaming.$4.probeufw" ] || exit 8
  echo "ufw allow $2 comment '$4'" > "$FW/${2%/*}.rule"
  [ "$2" != "$FAIL_ADD" ] || exit 7;;
'delete allow '*)
  echo "$*" >> "$FW/log"
  [ "$3" != "$FAIL_DELETE" ] || exit 9
  [ "$3" != "$NOOP_DELETE" ] || exit 0
  : > "$FW/${3%/*}.rule";;
*) exit 4;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "ufw"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "log")
}

func checkProbeUFW(t *testing.T, log, want string, markers int) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(P.Conf, "*.probeufw"))
	if err != nil || len(files) != markers || mustRead(log) != want {
		t.Fatalf("markers %v, error %v, commands %q", files, err, mustRead(log))
	}
}

func TestProbeUFWCrashRecovery(t *testing.T) {
	log := mockProbeUFW(t)
	op, err := acquireTest("Gaming", "manual-test")
	if err != nil {
		t.Fatal(err)
	}
	_, err = openReverseProbePorts([]string{"31001/udp", "31002/tcp"})
	if err != nil {
		op.close()
		t.Fatal(err)
	}
	const opened = "allow 31002/tcp\n"
	sweepAllExitTests()
	checkProbeUFW(t, log, opened, 1)
	op.close() // simulate process exit without calling the cleanup closure
	if err := os.Remove(filepath.Join(P.Conf, "Gaming.yml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAIL_SHOW", "1")
	sweepAllExitTests()
	checkProbeUFW(t, log, opened, 1)
	t.Setenv("FAIL_SHOW", "")
	sweepAllExitTests()
	sweepAllExitTests()
	checkProbeUFW(t, log, opened+"delete allow 31002/tcp\n", 0)
}

func TestProbeUFWRetryFailedDelete(t *testing.T) {
	log := mockProbeUFW(t)
	t.Setenv("FAIL_ADD", "31003/udp")
	cleanup, err := openReverseProbePorts([]string{"31002/tcp", "31003/udp", "31004/tcp"})
	if err == nil || !strings.Contains(err.Error(), "31003/udp") {
		t.Fatalf("expected partial failure, got %v", err)
	}
	t.Setenv("FAIL_DELETE", "31002/tcp")
	cleanup()
	cleanup()
	const first = "allow 31002/tcp\nallow 31003/udp\ndelete allow 31002/tcp\ndelete allow 31003/udp\n"
	checkProbeUFW(t, log, first, 1)
	t.Setenv("FAIL_DELETE", "")
	sweepExitTests("Other")
	checkProbeUFW(t, log, first, 1)
	sweepExitTests("Gaming")
	checkProbeUFW(t, log, first+"delete allow 31002/tcp\n", 0)
}

func TestProbeUFWReplacedRule(t *testing.T) {
	log := mockProbeUFW(t)
	cleanup, err := openReverseProbePorts([]string{"31002/tcp"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "31002.rule"), []byte("ufw allow 31002/tcp comment 'admin'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cleanup()
	checkProbeUFW(t, log, "allow 31002/tcp\n", 0)
}

func TestProbeUFWCannotRecordOwnership(t *testing.T) {
	log := mockProbeUFW(t)
	P.Conf = filepath.Join(P.Conf, "missing")
	cleanup, err := openReverseProbePorts([]string{"31002/tcp"})
	cleanup()
	if err == nil || fileExists(log) {
		t.Fatalf("expected refusal before opening port, got %v, %q", err, mustRead(log))
	}
}

func TestProbeUFWConfirmDelete(t *testing.T) {
	log := mockProbeUFW(t)
	cleanup, err := openReverseProbePorts([]string{"31002/tcp"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOOP_DELETE", "31002/tcp")
	cleanup()
	const first = "allow 31002/tcp\ndelete allow 31002/tcp\n"
	checkProbeUFW(t, log, first, 1)
	t.Setenv("NOOP_DELETE", "")
	sweepExitTests("Gaming")
	checkProbeUFW(t, log, first+"delete allow 31002/tcp\n", 0)
}
