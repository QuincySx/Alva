//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceHeaderHeight   float32 = theme.SizeHeader
	workspaceHeaderInset    float32 = theme.Space1
	workspaceHeaderGap      float32 = theme.Space1
	workspaceTitleBarHeight         = 44
)

func workspaceWindowOptions(platform string) mygo.WindowOptions {
	var lights *mygo.Point
	if platform == "darwin" {
		// Use TitleBarHidden (without an empty NSToolbar) so macOS fullscreen
		// reveals only the slim native title strip instead of a tall dark
		// toolbar slab, while keeping 16pt window corners concentric with
		// the 14px traffic lights at (16, 15) inside the 44px top band.
		lights = &mygo.Point{X: 16, Y: 15}
	}
	return mygo.WindowOptions{Title: "Alva", Width: 1240, Height: 850, MinWidth: 960, MinHeight: 680,
		TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: workspaceTitleBarHeight, TrafficLightPosition: lights}
}

func workspaceTopInset(c *ui.Context) float32 {
	if height := c.TitleBar().Height; height > 0 {
		return max(0, (max(height, workspaceHeaderHeight)-workspaceHeaderHeight)/2)
	}
	return workspaceHeaderInset
}

// B3 places each toolbar and its content surface in the same gapped column.
// The 8px column gap is therefore the complete space below the header; the
// native band is already represented by workspaceTopInset, not added twice.
func workspaceColumnToolbar(c *ui.Context, key, label string, left, right float32, content func()) {
	ui.Column(c).Label(label+" region").FillWidth().Shrink(0).
		Padding(0, 0, workspaceNativeRightBandGuard(c), 0).Children(func() {
		ui.Row(c.Key(key)).Label(label).FillWidth().Height(workspaceHeaderHeight).Shrink(0).
			Padding(0, right, 0, left).Gap(4).AlignItems(ui.Center).DragWindow().Children(content)
	})
}

// A right-side native control band can be taller than the 36px toolbar plus
// the shell inset and gap. Reserve only that remainder in every column so the
// first content surface never starts under the system controls twice.
func workspaceNativeRightBandGuard(c *ui.Context) float32 {
	return max(0, c.TitleBar().Height-(workspaceTopInset(c)+workspaceHeaderHeight+workspaceHeaderGap))
}

func workspaceLeftSafeInset(c *ui.Context, windowX float32) float32 {
	return max(float32(8), c.TitleBar().Left+8-windowX)
}

func workspaceRightSafeInset(c *ui.Context) float32 {
	return max(float32(8), c.TitleBar().Right+8-workspaceWindowInset)
}

