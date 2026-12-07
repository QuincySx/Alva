//go:build !windows

package media

import (
	"errors"
	"os"
)

func checkDecoderDirectory(_ string, info os.FileInfo) error {
	if info.Mode().Perm()&0077 != 0 {
		return errors.New("decoder directory must be private to its owner")
	}
	return nil
}
