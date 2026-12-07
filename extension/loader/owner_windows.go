//go:build windows

package loader

import (
	"errors"
	"os"

	"github.com/QuincySx/Alva/platform/system/privatefs"
)

func checkSnapshotOwner(path string, info os.FileInfo) error {
	if err := privatefs.CheckDir(path); err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) {
		return errors.New("private Plugin parent changed after pinning")
	}
	return nil
}
