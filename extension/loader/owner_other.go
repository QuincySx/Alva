//go:build !unix && !windows

package loader

import (
	"errors"
	"os"
)

func checkSnapshotOwner(string, os.FileInfo) error {
	return errors.New("Plugin private snapshot ACL ownership is not implemented on this platform")
}
