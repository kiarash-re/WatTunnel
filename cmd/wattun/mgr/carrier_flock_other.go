//go:build !linux && !darwin

package mgr

import (
	"errors"
	"os"
)

func carrierFlock(string) (*os.File, error) {
	return nil, errors.New("carrier operation locking is unavailable on this platform")
}
