//go:build !windows && !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly

package privatefs

import (
	"errors"
	"os"
)

func checkOwner(os.FileInfo, bool) error {
	return errors.New("private filesystem ownership unsupported on this platform")
}

func openExistingPrivate(string) (*os.File, error) {
	return nil, errors.New("private filesystem ownership unsupported on this platform")
}
