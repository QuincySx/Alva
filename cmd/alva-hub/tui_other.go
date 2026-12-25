//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package main

import (
	"context"
	"errors"
	"io"
)

func runTUI(context.Context, io.Reader, io.Writer) error {
	return errors.New("herdr 工作台 TUI 目前支持 macOS、Linux 和 BSD")
}
