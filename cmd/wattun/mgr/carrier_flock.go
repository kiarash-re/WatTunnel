//go:build linux || darwin

package mgr

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

// Never unlink a lock file or treat an I/O failure as permission to proceed.
func carrierFlock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errCarrierBusy
		}
		return nil, err
	}
	return f, nil
}
