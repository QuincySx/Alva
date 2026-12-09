package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/developer/workbench"
)

func runDeveloperWorkbenchExportCLI(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("alva developer workbench-export", flag.ContinueOnError)
	flags.SetOutput(stderr)
	inPath := flags.String("in", "", "explicit BenchReport or T06 audit JSON input file")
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
	if flags.NArg() != 0 || *inPath == "" || *outPath == "" {
		return errors.New("explicit --in and --out are required")
	}
	absOut, err := filepath.Abs(*outPath)
	if err != nil {
		return err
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
