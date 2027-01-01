package mgr

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Serialize the read/modify sequences across tunnels. Inherit the lock so
// recovery cannot race an orphaned ufw command after the manager dies.
func probeUFWCommand(lock *os.File, args ...string) *exec.Cmd {
	cmd := exec.Command("ufw", args...)
	cmd.ExtraFiles = []*os.File{lock}
	return cmd
}

func probeUFWLock() (*os.File, error) {
	return carrierFlock(filepath.Join(P.Run, "probe-ufw.lock"))
}

// An empty marker's name is the durable ownership record. Write it before
// the first allow, independently of the remote tunnel's lifetime.
func openProbeUFW(name string, specs []string) (func(), error) {
	noop := func() {}
	if !renameNameRe.MatchString(name) {
		return noop, fmt.Errorf("invalid reverse probe tunnel name")
	}
	lock, err := probeUFWLock()
	if err != nil {
		return noop, err
	}
	defer lock.Close()
	out, err := probeUFWCommand(lock, "show", "added").Output()
	if err != nil {
		return noop, fmt.Errorf("check existing firewall rules: %w", err)
	}
	var add []string
	for _, spec := range specs {
		port, _, _ := strings.Cut(spec, "/")
		if !strings.Contains(string(out), port) {
			add = append(add, spec)
		}
	}
	if len(add) == 0 {
		return noop, nil
	}
	tag := "wattun-probe-" + rand.Text()
	path := filepath.Join(P.Conf, name+"."+tag+".probeufw")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return noop, err
	}
	f.Close()
	dir, err := os.Open(P.Conf)
	if err == nil {
		err = dir.Sync()
		dir.Close()
	}
	if err != nil {
		_ = os.Remove(path)
		return noop, fmt.Errorf("save temporary firewall ownership: %w", err)
	}
	closePorts := sync.OnceFunc(func() { cleanupProbeUFW(path, tag) })
	for _, spec := range add {
		if testCancelled() {
			return closePorts, errTestCancelled
		}
		if err := probeUFWCommand(lock, "allow", spec, "comment", tag).Run(); err != nil {
			return closePorts, fmt.Errorf("open firewall for %s: %w", spec, err)
		}
	}
	return closePorts, nil
}

var probeUFWRule = regexp.MustCompile(`^ufw allow ([0-9]{4,5}/(?:tcp|udp)) comment ['"]?(wattun-probe-[A-Z2-7]{26,})['"]?$`)

func cleanupProbeUFW(path, tag string) {
	if err := removeProbeUFW(path, tag); err != nil {
		Warn("Temporary firewall cleanup pending: " + err.Error())
	}
}

func removeProbeUFW(path, tag string) error {
	lock, err := probeUFWLock()
	if err != nil {
		return err
	}
	defer lock.Close()
	out, err := probeUFWCommand(lock, "show", "added").Output()
	if err != nil {
		return err
	}
	var failed error
	for line := range strings.SplitSeq(string(out), "\n") {
		if !strings.Contains(line, tag) {
			continue
		}
		m := probeUFWRule.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil || m[2] != tag {
			failed = fmt.Errorf("unrecognized temporary firewall rule for %s", tag)
			continue
		}
		if err := probeUFWCommand(lock, "delete", "allow", m[1]).Run(); err != nil {
			failed = fmt.Errorf("delete ufw rule for %s: %w", m[1], err)
		}
	}
	if failed != nil {
		return failed // a later sweep retries only rules still carrying this tag
	}
	// A successful command can still leave a rule behind. Keep the
	// marker until UFW confirms the tag has disappeared.
	if strings.Contains(string(out), tag) {
		out, err = probeUFWCommand(lock, "show", "added").Output()
		if err != nil {
			return err
		}
		if strings.Contains(string(out), tag) {
			return fmt.Errorf("ufw still lists %s", tag)
		}
	}
	return os.Remove(path)
}

// The next test holds NAME's lock. Auto-heal also handles deleted tunnels
// and local-only leftovers, without waiting for a remote connection.
func sweepProbeUFW(name string) {
	files, _ := filepath.Glob(filepath.Join(P.Conf, "*.probeufw"))
	for _, path := range files {
		n, tag, _ := strings.Cut(strings.TrimSuffix(filepath.Base(path), ".probeufw"), ".")
		if !renameNameRe.MatchString(n) || !strings.HasPrefix(tag, "wattun-probe-") {
			continue
		}
		if name == n {
			cleanupProbeUFW(path, tag)
		} else if name == "" {
			if op, err := acquireTest(n, "probe-cleanup"); err == nil {
				cleanupProbeUFW(path, tag)
				op.close()
			}
		}
	}
}
