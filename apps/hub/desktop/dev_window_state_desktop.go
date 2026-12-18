//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
)

type devWindowState struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Pane   string `json:"pane,omitempty"`
}

func devWindowStatePath() string {
	path := os.Getenv("ALVA_DEV_WINDOW_STATE")
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	return path
}

func loadDevWindowState(path string) (devWindowState, bool) {
	if path == "" {
		return devWindowState{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return devWindowState{}, false
	}
	var state devWindowState
	if json.Unmarshal(raw, &state) != nil || state.Width < 320 || state.Height < 240 {
		return devWindowState{}, false
	}
	return state, true
}

func applyDevWindowOptions(options *mygo.WindowOptions) (string, devWindowState, bool) {
	path := devWindowStatePath()
	if path == "" {
		return "", devWindowState{}, false
	}
	state, ok := loadDevWindowState(path)
	if ok {
		options.X = state.X
		options.Y = state.Y
		options.Width = state.Width
		options.Height = state.Height
	}
	return path, state, ok
}

func attachDevWindowState(path string, p *NativePage) {
	if path == "" || p == nil || p.window == nil {
		return
	}
	var mu sync.Mutex
	var last devWindowState
	save := func() {
		if p.window == nil || p.window.IsDestroyed() {
			return
		}
		b := p.window.Bounds()
		if b.Width < 320 || b.Height < 240 {
			return
		}
		cur := devWindowState{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height, Pane: p.pane}
		mu.Lock()
		if cur == last {
			mu.Unlock()
			return
		}
		last = cur
		mu.Unlock()
		data, err := json.Marshal(cur)
		if err != nil {
			return
		}
		tmp := path + ".tmp"
		if os.WriteFile(tmp, data, 0o600) == nil {
			_ = os.Rename(tmp, path)
		}
	}
	p.window.OnShow(save)
	p.window.OnMove(save)
	p.window.OnResize(save)
	p.window.OnClosed(save)
	save()
}
