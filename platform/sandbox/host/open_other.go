//go:build !unix && !windows

package host

import (
	"errors"
	"os"
)

func nativeOpenFlags(int, bool) (int, error) {
	return 0, errors.New("secure WASI writable adapter unsupported on this host")
}
func nativeOpen(*os.Root, string, int, os.FileMode, bool) (*os.File, error) {
	return nil, errors.New("secure WASI file adapter unsupported on this host")
}

func singleLink(f *os.File, info os.FileInfo) bool { return false }
