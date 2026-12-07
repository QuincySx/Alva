//go:build !darwin && !linux && !windows

package process

import "errors"

func exited(int) (bool, error) {
	return false, errors.New("non-reaping process wait unsupported on this platform")
}
