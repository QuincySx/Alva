//go:build windows

package main

import (
	"context"
	"io"
	"os"

	"github.com/QuincySx/Alva/platform/system/lineinput"
)

func nativeFileLine(source io.ReadCloser) func(context.Context) (string, error) {
	file, ok := source.(*os.File)
	if !ok {
		return nil
	}
	return func(ctx context.Context) (string, error) { return lineinput.ReadLine(ctx, file, 64<<10) }
}
