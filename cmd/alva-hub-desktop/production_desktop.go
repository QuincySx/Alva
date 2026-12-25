//go:build desktop && !smoke

package main

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"io"

	"github.com/QuincySx/Alva/apps/debug"
	hubdesktop "github.com/QuincySx/Alva/apps/hub/desktop"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo"
)

func prepareDesktopFromExecutable(ctx context.Context, executable string, args []string, input io.Reader, diagnostic io.Writer) (*desktopStartup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	launch, err := loadDesktopLaunchProfile(executable, args)
	if err != nil {
		return nil, err
	}
	return prepareDesktopProfile(ctx, launch, input, diagnostic)
}

const productionDesktop = true

func prepareDataDirectory(directory string) (string, error) { return directory, nil }
func validateMode(bool) error                               { return nil }
func runDesktop(service *product.HubService, diagnostics *debug.Server, config relay.Config) error {
	return hubdesktop.RunWorkspace(service, diagnostics, config)
}

// showStartupFailure runs the native application only long enough to show
// one alert explaining a refused start, then quits. It opens no window and
// touches no product data; the caller still exits with the error.
func showStartupFailure(message, detail string) {
	mygo.App.WhenReady(func() {
		go func() {
			mygo.App.Focus()
			_, _ = mygo.Dialog.Message(mygo.MessageOptions{Type: mygo.MessageError, Title: "Alva", Message: message, Detail: detail, Buttons: []string{"好"}})
			mygo.App.Quit()
		}()
	})
	_ = mygo.App.Run()
}
