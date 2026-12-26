// Command alva-plugin-exec is the lightweight standalone broker for approved
// Hub plugins. It opens only plugins/registry.sqlite (no bootstrap/harness/workbench).
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/QuincySx/Alva/cmd/internal/pluginexec"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := pluginexec.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "alva-plugin-exec:", err)
		os.Exit(1)
	}
}
