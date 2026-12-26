//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package hubtui

import (
	"context"
	"errors"
	"io"
)

// Run launches the standalone interactive herdr workbench TUI.
func Run(context.Context, io.Reader, io.Writer) error {
	return errors.New("herdr 工作台 TUI 目前支持 macOS、Linux 和 BSD")
}
