//go:build !windows && !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly

package sqlite

import "os"

func lockFile(*os.File) error   { return ErrUnsupported }
func unlockFile(*os.File) error { return nil }
