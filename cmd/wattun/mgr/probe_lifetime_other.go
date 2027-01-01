//go:build !linux

package mgr

import "os/exec"

// The production manager runs on Linux. Other hosts use normal probe cleanup.
func bindProbeLifetime(_ *exec.Cmd) {}
