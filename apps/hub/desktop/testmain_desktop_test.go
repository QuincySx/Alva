// INPUT: testing.M, HTML and media test switches, and the MyGo application loop
// OUTPUT: TestMain starts the platform run loop for opt-in native integration tests.
// POS: [L7 Hub UI tests] Supports HTML integration windows and headless native media decoder tests.
//go:build desktop && darwin && e2e

package hubdesktop

import (
	"fmt"
	"os"
	"testing"

	"github.com/egoist/mygo"
)

func TestMain(m *testing.M) {
	if os.Getenv("ALVA_HTML_SPIKE") != "1" && os.Getenv("ALVA_FILE_VIDEO_TEST") != "1" {
		os.Exit(m.Run())
	}
	// No Dock icon and no activation: the spike's own window shows without
	// taking the keyboard or the front from the user's apps.
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})
	code := 1
	mygo.App.WhenReady(func() {
		go func() {
			code = m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}
