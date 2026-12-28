//go:build desktop

// Package panels is the contract between the workspace and its right-hand panels.
package panels

import (
	"github.com/QuincySx/Alva/apps/hub"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

type Entry struct {
	Kind, Title string
	Icon        kiticon.Name
	Available   func() bool
}
type TabAppearance struct {
	Label, Icon string
	KitIcon     kiticon.Name
	Suffix      func(*ui.Context)
}
type View struct {
	Kind, Icon string
	Reader     bool
	Load, Tick func(*hub.WorkspaceTab)
	Build      func(*ui.Context, *hub.WorkspaceTab)
	Describe   func(*hub.WorkspaceTab) TabAppearance
	Match      func(hub.WorkspaceTab, hub.WorkspaceTab) bool
	Reopen     func(*hub.WorkspaceTab, hub.WorkspaceTab) bool
}
type Plugin struct {
	ID, Name      string
	Entries       []Entry
	Views         []View
	Observe, Stop func()
	Reset         func(bool)
	Forget        func(string)
}

// Preview keeps the window's shared WebView lifecycle in the desktop host.
type Preview struct {
	Stop       func()
	Active     func() bool
	ShowNative func()
	Toggle     func(*ui.Context, string, string)
	Body       func(*ui.Context, string, string, string)
}
