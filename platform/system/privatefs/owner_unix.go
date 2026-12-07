//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package privatefs

import (
	"errors"
	"os"
	"syscall"
)

func checkOwner(info os.FileInfo, regular bool) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		return errors.New("private filesystem path is not owned by the current user")
	}
	if regular && stat.Nlink != 1 {
		return errors.New("hardlinked private filesystem file rejected")
	}
	return nil
}

func openExistingPrivate(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
