//go:build !windows

package main

import (
	"context"
	"io"
)

func nativeFileLine(io.ReadCloser) func(context.Context) (string, error) { return nil }
