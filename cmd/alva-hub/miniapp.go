package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/cmd/internal/cliutil"
)

type miniappPackageSummary struct {
	ID         string `json:"id"`
	Version    string `json:"version"`
	Entry      string `json:"entry"`
	FilesCount int    `json:"files_count"`
	OutDir     string `json:"out_dir"`
}

type miniappDryRunOutput struct {
	Passed       bool                         `json:"passed"`
	Checks       []product.CreatorDryRunCheck `json:"checks"`
	ManifestID   string                       `json:"manifest_id"`
	Version      string                       `json:"version"`
	BundleSHA256 string                       `json:"bundle_sha256"`
	StagingToken string                       `json:"staging_token,omitempty"`
}

func runMiniapp(ctx context.Context, args []string, output, diagnostic io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: alva-hub miniapp <package|dry-run|list> [flags]")
	}
	switch args[0] {
	case "package":
		return runMiniappPackage(ctx, args[1:], output, diagnostic)
	case "dry-run":
		return runMiniappDryRun(ctx, args[1:], output, diagnostic)
	case "list":
		return runMiniappList(ctx, args[1:], output, diagnostic)
	case "-h", "--help", "help":
		_, err := fmt.Fprintln(diagnostic, "usage: alva-hub miniapp <package|dry-run|list> [flags]")
		return err
	default:
		return fmt.Errorf("unknown miniapp subcommand %q (expected package, dry-run, or list)", args[0])
	}
}

func runMiniappPackage(ctx context.Context, args []string, output, diagnostic io.Writer) error {
	flags := flag.NewFlagSet("alva-hub miniapp package", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	src := flags.String("src", "", "draft miniapp source directory containing alva-plugin.json")
	out := flags.String("out", "", "output directory for the sealed miniapp bundle")
	if err := flags.Parse(args); err != nil {
		return cliutil.FlagError(err)
	}
	srcDir := strings.TrimSpace(*src)
	outDir := strings.TrimSpace(*out)
	if flags.NArg() != 0 || srcDir == "" || outDir == "" {
		return errors.New("usage: alva-hub miniapp package --src <dir> --out <dir>")
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return err
	}
	absOut = filepath.Clean(absOut)

	manifest, err := product.PackageMiniappBundle(ctx, srcDir, absOut)
	if err != nil {
		return err
	}
	entry := ""
	if manifest.Miniapp != nil {
		entry = manifest.Miniapp.Entry
	}
	return writeJSON(ctx, output, miniappPackageSummary{
		ID:         manifest.ID,
		Version:    manifest.Version,
		Entry:      entry,
		FilesCount: len(manifest.Files),
		OutDir:     absOut,
	})
}

func runMiniappDryRun(ctx context.Context, args []string, output, diagnostic io.Writer) (retErr error) {
	flags := flag.NewFlagSet("alva-hub miniapp dry-run", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	bundle := flags.String("bundle", "", "packaged miniapp bundle directory")
	dataDir := flags.String("data-dir", "", "optional Hub data directory; omitted uses a temporary isolated directory")
	smoke := flags.String("smoke", "", "optional sandboxed smoke command run inside the scratch workspace")
	timeout := flags.Duration("timeout", product.DefaultCreatorDryRunTimeout, "dry-run timeout (up to 2m)")
	if err := flags.Parse(args); err != nil {
		return cliutil.FlagError(err)
	}
	bundleDir := strings.TrimSpace(*bundle)
	if flags.NArg() != 0 || bundleDir == "" {
		return errors.New("usage: alva-hub miniapp dry-run --bundle <dir> [--data-dir <dir>] [--smoke <cmd>] [--timeout 15s]")
	}
	if *timeout <= 0 || *timeout > product.MaxCreatorDryRunTimeout {
		return fmt.Errorf("invalid --timeout %s: must be > 0 and <= %s", *timeout, product.MaxCreatorDryRunTimeout)
	}

	explicitDataDir := strings.TrimSpace(*dataDir) != ""
	var absDataDir string
	if explicitDataDir {
		var err error
		absDataDir, err = filepath.Abs(strings.TrimSpace(*dataDir))
		if err != nil {
			return err
		}
		absDataDir = filepath.Clean(absDataDir)
	} else {
		tempDir, err := os.MkdirTemp("", "alva-miniapp-dryrun-*")
		if err != nil {
			return err
		}
		defer func() {
			_ = os.RemoveAll(tempDir)
		}()
		absDataDir = tempDir
	}

	reg, err := bootstrap.LocalPluginRegistry(ctx, absDataDir)
	if err != nil {
		return fmt.Errorf("open plugin registry: %w", err)
	}
	defer func() {
		retErr = errors.Join(retErr, reg.Close())
	}()

	plugins, err := product.NewPluginsService(reg, absDataDir)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		retErr = errors.Join(retErr, plugins.Close(closeCtx))
	}()

	report, dryErr := product.DryRunMiniappBundle(ctx, bundleDir, plugins, product.CreatorDryRunOptions{
		Timeout:      *timeout,
		SmokeCommand: strings.TrimSpace(*smoke),
	})

	checks := report.Checks
	if checks == nil {
		checks = []product.CreatorDryRunCheck{}
	}
	payload := miniappDryRunOutput{
		Passed:       report.Passed,
		Checks:       checks,
		ManifestID:   report.Inspect.Manifest.ID,
		Version:      report.Inspect.Manifest.Version,
		BundleSHA256: report.Inspect.BundleSHA256,
	}
	if explicitDataDir && report.Passed {
		payload.StagingToken = report.Inspect.StagingToken
	}
	if writeErr := writeJSON(ctx, output, payload); writeErr != nil {
		return errors.Join(dryErr, writeErr)
	}
	if dryErr != nil {
		return dryErr
	}
	if !report.Passed {
		var failed []string
		for _, c := range report.Checks {
			if !c.Passed {
				failed = append(failed, c.Name)
			}
		}
		if len(failed) > 0 {
			return fmt.Errorf("miniapp dry-run failed: %s", strings.Join(failed, ", "))
		}
		return errors.New("miniapp dry-run failed")
	}
	return nil
}

func runMiniappList(ctx context.Context, args []string, output, diagnostic io.Writer) (retErr error) {
	flags := flag.NewFlagSet("alva-hub miniapp list", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	dataDir := flags.String("data-dir", "", "explicit Hub data directory")
	if err := flags.Parse(args); err != nil {
		return cliutil.FlagError(err)
	}
	rawDir := strings.TrimSpace(*dataDir)
	if flags.NArg() != 0 || rawDir == "" {
		return errors.New("usage: alva-hub miniapp list --data-dir <dir>")
	}
	absDataDir, err := filepath.Abs(rawDir)
	if err != nil {
		return err
	}
	absDataDir = filepath.Clean(absDataDir)

	info, err := os.Stat(absDataDir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("data directory %q is not a directory", absDataDir)
	}

	regPath := filepath.Join(absDataDir, "plugins", "registry.sqlite")
	if _, err := os.Stat(regPath); errors.Is(err, os.ErrNotExist) {
		return writeJSON(ctx, output, []hub.InstalledPlugin{})
	} else if err != nil {
		return err
	}

	reg, err := bootstrap.LocalPluginRegistry(ctx, absDataDir)
	if err != nil {
		return fmt.Errorf("open plugin registry: %w", err)
	}
	defer func() {
		retErr = errors.Join(retErr, reg.Close())
	}()

	plugins, err := product.NewPluginsService(reg, absDataDir)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		retErr = errors.Join(retErr, plugins.Close(closeCtx))
	}()

	items, err := plugins.List(ctx)
	if err != nil {
		return err
	}
	miniapps := make([]hub.InstalledPlugin, 0, len(items))
	for _, item := range items {
		if item.Manifest.Miniapp != nil {
			miniapps = append(miniapps, item)
		}
	}
	return writeJSON(ctx, output, miniapps)
}
