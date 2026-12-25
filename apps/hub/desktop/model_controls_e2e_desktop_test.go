//go:build desktop && darwin && e2e

package hubdesktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Change a preference with MyGo's isolated input. Reopen the same service in
// an inactive native window to check the persisted selection and popover.
func TestNativeModelControlsWindow(t *testing.T) {
	dir := os.Getenv("ALVA_NATIVE_TABS_DIR")
	if dir == "" {
		t.Skip("explicit native capture")
	}
	editor, tester, target := workspaceOptionsFixture(t, 1240, 850)
	connectionClick(t, tester, "Model effort: 高")
	waitWorkspace(t, editor, tester, func() bool { return !editor.composer.modelPicker.saving })
	p := NewNativePage(editor.Service)
	p.ctx = t.Context()
	p.composer.target = target
	w, capture := nativeModelWindow(t, p)
	capture()
	mygo.RunOnMain(func() { p.composer.targetOpen = true; w.Invalidate() })
	capture()
	mygo.RunOnMain(func() { p.composer.modelPicker.config = workspaceModelIdentity(target); w.Invalidate() })
	capture()
	data := capture()
	var visible bool
	mygo.RunOnMain(func() {
		s := p.composer.modelPicker.inlineOptions
		visible = s.open && s.effort == "high" && s.key == workspaceModelIdentity(target)
	})
	if !visible {
		t.Fatal("native picker lost saved effort")
	}
	if err := os.WriteFile(filepath.Join(dir, "native-model-options.png"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func nativeModelWindow(t *testing.T, p *NativePage) (*mygo.Window, func() []byte) {
	t.Helper()
	opts := workspaceWindowOptions("darwin")
	opts.Width, opts.Height = 1240, 850
	opts.Hidden, opts.Opacity = true, .02
	opts.Content = ui.View(workspaceStaticView(p))
	w := mygo.NewWindow(opts)
	t.Cleanup(w.Destroy)
	mygo.RunOnMain(func() { p.window = w; w.SetIgnoreMouseEvents(true); w.ShowInactive(); w.Invalidate() })
	capture := func() []byte {
		t.Helper()
		data, err := w.CapturePage()
		if err != nil || len(data) < 1000 || w.IsFocused() {
			t.Fatal("inactive capture failed", err)
		}
		return data
	}
	return w, capture
}

func TestNativeDefaultExecutorWindow(t *testing.T) {
	dir := os.Getenv("ALVA_NATIVE_TABS_DIR")
	if dir == "" {
		t.Skip("explicit native capture")
	}
	s := defaultModelFixture(t)
	pi := saveDefaultModelConnection(t, s, "团队网关", "shared-model")
	pi.EngineID = "pi"
	s.Targets = append(s.Targets, pi)
	p := NewNativePage(s)
	p.ctx = t.Context()
	v := openConnectionTestPage(t, p, 1240, 850)
	connectionClick(t, v, "Default model")
	connectionClick(t, v, "Use pi · shared-model")
	waitWorkspace(t, p, v, func() bool { return !p.connections.defaultModel.saving })
	if label, problem := p.workspaceDefaultModelLabel(); problem || label != "shared-model · 团队网关 · Pi" {
		t.Fatal(label)
	}
	w, capture := nativeModelWindow(t, p)
	capture()
	mygo.RunOnMain(func() { p.connections.defaultModel.open = true; w.Invalidate() })
	capture()
	data := capture()
	var exact bool
	mygo.RunOnMain(func() {
		state := &p.connections.defaultModel.picker
		if state.active >= 0 && state.active < len(state.visible) {
			row := state.rows[state.visible[state.active]]
			exact = row.explicitExecutor && row.routes[row.chosen].EngineID == "pi"
		}
	})
	if !exact {
		t.Fatal("native picker lost default executor")
	}
	if err := os.WriteFile(filepath.Join(dir, "native-default.png"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
