//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceWelcomeAndSendFollowTheme(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(map[bool]string{false: "light", true: "dark"}[dark], func(t *testing.T) {
			service, _ := fixture(t)
			page := NewNativePage(service)
			tester := workspaceShellTester(page, 1240, 850)
			tester.SetDark(dark)
			palette := theme.For(dark)
			card := theme.UI(palette.ComposerSurface)
			frame := tester.Image()
			checkFill := func(label string, want ui.Color) {
				t.Helper()
				rect, ok := tester.Find(label)
				if !ok {
					t.Fatalf("missing %s", label)
				}
				// Sample inside the left edge, clear of the outline and centered glyph.
				got := frame.RGBAAt(int(rect.X+3), int(rect.Y+rect.H/2))
				// Half-opacity paint can round one channel differently on the GPU.
				if !kittest.Within(ui.RGB(got.R, got.G, got.B), want, 1) {
					t.Errorf("%s fill = %v, want %v", label, got, want)
				}
			}
			checkFill("Session navigation", theme.UI(palette.Sidebar))
			checkFill("Task composer", card)
			checkFill("Add attachments", card)
			// MyGo paints disabled controls at half opacity over the composer.
			checkFill("Send", theme.UI(palette.Hover).Alpha(.5).Over(card))

			if err := tester.Click("Message"); err != nil {
				t.Fatal(err)
			}
			tester.Type("草稿")
			if send, ok := tester.Access("Send"); !ok || send.Disabled {
				t.Fatal("draft did not enable Send", page.workspaceComposerSendProblem())
			}
			frame = tester.Image()
			checkFill("Send", theme.UI(palette.Accent))
		})
	}
}
