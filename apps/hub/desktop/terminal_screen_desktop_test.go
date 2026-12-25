//go:build desktop

package hubdesktop

import (
	"context"
	"image/color"
	"os"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

// Runs match a decoded screen. The strings back native selection, but the
// colored bands and cursor use columns, independent of UTF-8 and glyph widths.
func TestTerminalWorkspaceStyledGrid(t *testing.T) {
	s, _ := fixture(t)
	p := NewNativePage(s)
	p.openTerminalWorkspace()
	r := p.remote
	r.client = &terminalFixture{}
	r.terminals = []workbench.Terminal{{ID: "w1:p2", Title: "Alva · checkout", Status: "working"}}
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(p.leaveTerminalWorkspace)
	screen := &workbench.Screen{
		Lines: []string{" Alva   checkout", "", "  结算 👩‍💻  READY ", "  + 52 lines", "  - 13 lines", "", "  go test ./...", "  PASS    2.71s", "", "$ "},
		Runs: [][]workbench.Run{
			{{Text: " Alva   ", Width: 8, FG: 0xffffff, BG: 0x4837bb, Bold: true}, {Text: "checkout", X: 8, Width: 8, FG: 0xc1d2ef, BG: 0x18263c, Italic: true}},
			nil,
			{{Text: "结", X: 2, Width: 2, FG: -1, BG: -1}, {Text: "算", X: 4, Width: 2, FG: -1, BG: -1}, {Text: "👩‍💻", X: 7, Width: 2, FG: -1, BG: -1}, {Text: " READY ", X: 10, Width: 7, FG: 0xffffff, BG: 0x087467, Underline: true}},
			{{Text: "+ 52 lines", X: 2, Width: 10, FG: 0x008c5b, BG: -1, Bold: true}},
			{{Text: "- 13 lines", X: 2, Width: 10, FG: 0xab162e, BG: 0xffdada, Strike: true}},
			nil,
			{{Text: "go test ./...", X: 2, Width: 13, FG: -1, BG: -1}},
			{{Text: "PASS", X: 2, Width: 4, FG: 0x008c5b, BG: -1, Bold: true}, {Text: "2.71s", X: 10, Width: 5, FG: 0xcc9e21, BG: -1}},
			nil,
			{{Text: "$ ", Width: 2, FG: -1, BG: -1}},
		}, CursorX: 2, CursorY: 9, CursorVisible: true,
	}
	v := &terminalView{target: r.terminals[0], ctx: ctx, stop: stop, screen: screen}
	r.view = v
	tester := workspaceShellTester(p, 960, 680)
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Frame()
		name := "grid-light.png"
		if dark {
			name = "grid-dark.png"
		}
		if dir := os.Getenv("ALVA_HERDR_AUDIT_DIR"); dir != "" {
			saveADEAuditShot(t, dir, tester, name)
		}
		band, ok := tester.Find(screen.Lines[0])
		if !ok || band.W <= 0 {
			t.Fatal("missing native text", band)
		}
		cell := band.W / 16
		pixel := func(row, col int, dy float32) color.RGBA {
			t.Helper()
			box, ok := tester.Find(screen.Lines[row])
			if !ok {
				t.Fatal("missing screen line", row)
			}
			return tester.Image().RGBAAt(int(box.X+cell*(float32(col)+.5)), int(box.Y+dy))
		}
		check := func(row, col int, y float32, rgb int) {
			t.Helper()
			got := pixel(row, col, y)
			if int(got.R)<<16|int(got.G)<<8|int(got.B) != rgb {
				t.Fatalf("row %d column %d offset %v: %#v want %06x, band=%v", row, col, y, got, rgb, band)
			}
		}
		check(0, 0, 1, 0x4837bb)
		check(0, 8, 1, 0x18263c)
		check(2, 10, 1, 0x087467)
		check(2, 10, band.H-3, 0xffffff)
		check(4, 3, band.H/2, 0xab162e)
		if pixel(9, 2, band.H-1) == pixel(9, 3, band.H-1) {
			t.Fatal("cursor missing")
		}
	}
	// A run full of colored blanks may extend past the selected text.
	screen.Lines = append(screen.Lines, make([]string, 72)...)
	screen.Runs[1] = []workbench.Run{{Text: strings.Repeat(" ", 200), Width: 200, BG: 0x18263c, FG: -1}}
	tester.Frame()
	box, _ := tester.Find("终端画面")
	tester.Scroll(box.X+30, box.Y+30, 90, 90)
	tester.Frame()
	if v.scroll.X <= 0 || v.scroll.Y <= 0 {
		t.Fatal("styled cells must extend the scrollable grid", v.scroll)
	}
}
