//go:build desktop

package hubdesktop

import "github.com/egoist/mygo/ui"

func b3Top(bar ui.TitleBar) float32 {
	if bar.Height > 0 {
		return max(workspaceHeaderInset, (bar.Height-workspaceHeaderHeight)/2)
	}
	return workspaceHeaderInset
}

func b3RightBandGuard(bar ui.TitleBar) float32 {
	return max(0, bar.Height-(b3Top(bar)+workspaceHeaderHeight+workspaceHeaderGap))
}

func b3PaperY(bar ui.TitleBar) float32 {
	return b3Top(bar) + workspaceHeaderHeight + b3RightBandGuard(bar) + workspaceHeaderGap
}

func b3RightSafe(bar ui.TitleBar) float32 {
	return max(workspaceWindowInset, bar.Right)
}

func b3RightToggleX(width float32, bar ui.TitleBar) float32 {
	return width - workspaceIconControlSize - (workspaceWindowInset + b3RightSafe(bar))
}

func b3LeftSafe(bar ui.TitleBar, windowX float32) float32 {
	return max(workspaceWindowInset, bar.Left+workspaceWindowInset-windowX)
}
