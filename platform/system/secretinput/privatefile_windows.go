//go:build windows

package secretinput

import (
	"github.com/QuincySx/Alva/platform/system/privatefs"
	"os"
)

func OpenPrivateFile(path string) (*os.File, error) { return privatefs.OpenRead(path) }
