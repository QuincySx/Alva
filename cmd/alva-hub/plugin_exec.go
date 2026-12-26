package main

import (
	"context"
	"io"

	"github.com/QuincySx/Alva/cmd/internal/pluginexec"
)

func runPluginExec(ctx context.Context, args []string, input io.Reader, output, diagnostic io.Writer) error {
	return pluginexec.Run(ctx, args, input, output, diagnostic)
}
