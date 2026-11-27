// INPUT: A headless MyGo tester and the optional ALVA_CHAT_SCREENSHOT_DIR review directory
// OUTPUT: saveChatScreenshot: PNG snapshots of chat-area states for design comparison
// POS: [L7 Hub UI tests] Opt-in review evidence only; ordinary runs and CI write nothing
//go:build desktop

package hubdesktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func saveChatScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_CHAT_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}
