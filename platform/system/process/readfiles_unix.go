//go:build unix

package process

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

func validateReadFile(file *os.File) error {
	flags, err := unix.FcntlInt(file.Fd(), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE != unix.O_RDONLY {
		return errors.New("granted regular file descriptor must be read-only")
	}
	return nil
}
