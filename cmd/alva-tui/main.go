// Command alva-tui launches the standalone interactive herdr-core terminal workbench.
// It has zero dependency on Hub, SQLite, bootstrap, harness, or the Alva SDK.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/QuincySx/Alva/cmd/internal/hubtui"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := hubtui.Run(ctx, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "alva-tui:", err)
		os.Exit(1)
	}
}
