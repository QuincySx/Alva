// INPUT: Explicit desktop&&smoke QA build
// OUTPUT: Fresh isolated temporary data directory, demo-only enforcement and own-window diagnostics
// POS: [L7 Hub product] Native QA entry; does not change production defaults, read user data or auto-start tasks
//go:build desktop && smoke

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/debug"
	hubdesktop "github.com/QuincySx/Alva/apps/hub/desktop"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/system/privatefs"
	"github.com/egoist/mygo"
)

const productionDesktop = false

// The smoke QA build is the only shipped-source path that may use the offline fixture.
func init() { allowDemoFixture = true }

// Smoke fixtures never consume an installed product launch profile.
func prepareDesktopFromExecutable(ctx context.Context, _ string, args []string, input io.Reader, diagnostic io.Writer) (*desktopStartup, error) {
	return prepareDesktop(ctx, args, input, diagnostic)
}

// Optional linker-owned QA parent; never consulted by production builds.
var smokeRoot string

func prepareDataDirectory(path string) (string, error) {
	if path != "" {
		directory, err := privatefs.EnsureDir(path)
		if err != nil {
			return "", fmt.Errorf("native_qa: invalid test data directory: %w", err)
		}
		file, err := os.Open(directory)
		if err != nil {
			return "", fmt.Errorf("native_qa: cannot inspect test data directory: %w", err)
		}
		defer file.Close()
		entries, err := file.Readdirnames(1)
		if len(entries) != 0 {
			return "", errors.New("native_qa: --data-dir must be empty; choose a fresh test directory")
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("native_qa: cannot inspect test data directory: %w", err)
		}
		return directory, nil
	}
	directory, err := os.MkdirTemp(smokeRoot, "alva-go-window-qa-")
	if err != nil {
		return "", fmt.Errorf("native_qa: cannot create isolated data directory: %w", err)
	}
	fmt.Fprintln(os.Stderr, "native_qa: isolated data directory", directory)
	return directory, nil
}

// Smoke QA builds report startup failures on stderr only.
func showStartupFailure(string, string) {}

func validateMode(live bool) error {
	if live {
		return errors.New("smoke QA build permits local demo only, no live provider")
	}
	return nil
}
func runDesktop(service *product.HubService, diagnostics *debug.Server) error {
	mygo.App.SetName("ALVAHubSmoke")
	file, err := os.OpenFile(filepath.Join(service.DataDirectory, "native-window-qa.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	return hubdesktop.RunDiagnosed(service, diagnostics, io.MultiWriter(os.Stderr, file))
}
