//go:build !darwin && !linux && !windows

package browser

import "errors"

func checkPrivate(string) error {
	return errors.New("private browser profile ownership validation not implemented on this platform")
}
