//go:build windows

package media

import (
	"github.com/QuincySx/Alva/platform/system/privatefs"
	"os"
)

func checkDecoderDirectory(path string, _ os.FileInfo) error { return privatefs.CheckDir(path) }
