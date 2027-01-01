package mgr

import (
	"os/exec"
	"syscall"
)

// A probe is disposable and must never outlive a crashed manager. SIGTERM
// lets the engine tear down its temporary network state as in execProc.Kill.
func bindProbeLifetime(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
