//go:build darwin || linux

package browser

import "github.com/QuincySx/Alva/platform/system/privatefs"

func checkPrivate(path string) error { return privatefs.CheckDir(path) }
