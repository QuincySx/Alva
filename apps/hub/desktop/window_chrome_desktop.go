//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceHeaderHeight   float32 = theme.SizeHeader
	workspaceTitleBarHeight         = 42
	// Keep the floating pill tabs and outer window frame locked to exact 6px symmetry.
	workspaceHeaderInset float32 = (workspaceTitleBarHeight - workspaceHeaderHeight) / 2
	workspaceHeaderGap   float32 = workspaceTitleBarHeight - workspaceHeaderHeight - workspaceHeaderInset
)

func workspaceWindowOptions(platform string) mygo.WindowOptions {
	var lights *mygo.Point
	if platform == "darwin" {
		// MyGo derives the macOS title bar from the 14pt buttons plus twice Y.
		lights = &mygo.Point{X: 16, Y: 14}
	}
	return mygo.WindowOptions{Title: "Alva", Width: 1240, Height: 850, MinWidth: 960, MinHeight: 680,
		TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: workspaceTitleBarHeight, TrafficLightPosition: lights}
}

func workspaceTopInset(c *ui.Context) float32 {
	return max(workspaceHeaderInset, (c.TitleBar().Height-workspaceHeaderHeight)/2)
}

// Preserve native control clearance when the system reports a taller bar.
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
	return max(workspaceWindowInset, c.TitleBar().Left+workspaceWindowInset-windowX)
}

func workspaceRightSafeInset(c *ui.Context) float32 {
	return max(workspaceWindowInset, c.TitleBar().Right)
}
