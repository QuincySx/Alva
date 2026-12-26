// Command alva-dev runs the standalone developer evaluation & benchmark CLI
// directly over apps/developer, with zero dependency on apps/hub or SQLite.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/developer/workbench"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "alva-dev:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, input io.Reader, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "workbench-export" {
		return runWorkbenchExport(args[1:], stdout, stderr)
	}
	return developer.RunCLI(ctx, args, input, stdout, stderr)
}

func runWorkbenchExport(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("alva-dev workbench-export", flag.ContinueOnError)
	flags.SetOutput(stderr)
	inPath := flags.String("in", "", "explicit BenchReport or T06 audit JSON input file")
	leftPath := flags.String("left", "", "baseline A BenchReport JSON for A/B comparison export")
	rightPath := flags.String("right", "", "candidate B BenchReport JSON for A/B comparison export")
	leftName := flags.String("left-name", "", "optional display label for baseline A")
	rightName := flags.String("right-name", "", "optional display label for candidate B")
	outPath := flags.String("out", "", "explicit new .html output file path")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return errors.New("invalid workbench-export flags")
	}
	if len(args) == 0 {
		flags.PrintDefaults()
		return nil
	}
	if flags.NArg() != 0 || *outPath == "" {
		return errors.New("explicit --out and either --in or --left/--right are required")
	}
	hasSingle := *inPath != ""
	hasCompare := *leftPath != "" || *rightPath != ""
	if hasSingle && hasCompare {
		return errors.New("use either --in or --left/--right, not both")
	}
	if !hasSingle && (*leftPath == "" || *rightPath == "") {
		return errors.New("explicit --in or both --left and --right are required")
	}
	absOut, err := filepath.Abs(*outPath)
	if err != nil {
		return err
	}
	if hasCompare {
		left, err := developer.LoadBenchReport(*leftPath)
		if err != nil {
			return fmt.Errorf("load --left bench report: %w", err)
		}
		right, err := developer.LoadBenchReport(*rightPath)
		if err != nil {
			return fmt.Errorf("load --right bench report: %w", err)
		}
		lLabel := *leftName
		if lLabel == "" {
			lLabel = filepath.Base(*leftPath)
		}
		rLabel := *rightName
		if rLabel == "" {
			rLabel = filepath.Base(*rightPath)
		}
		if err := workbench.SaveBenchCompare(absOut, lLabel, &left, rLabel, &right); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "exported bench A/B workbench: %s (%s vs %s)\n", absOut, lLabel, rLabel)
		return nil
	}
	if benchReport, err := developer.LoadBenchReport(*inPath); err == nil {
		if err := workbench.SaveBench(absOut, &benchReport); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "exported bench workbench: %s (%d tasks)\n", absOut, len(benchReport.Tasks))
		return nil
	}
	auditReport, err := developer.LoadAuditReport(*inPath)
	if err != nil {
		return errors.New("input file is neither a valid agent-bench report nor a T06 audit report")
	}
	if err := workbench.Save(absOut, &auditReport); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "exported T06 workbench: %s\n", absOut)
	return nil
}
