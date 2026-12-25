//go:build desktop && darwin && e2e

package hubdesktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestNativeCodeThemeWindow(t *testing.T) {
	dir := os.Getenv("ALVA_NATIVE_TABS_DIR")
	if dir == "" {
		t.Skip("explicit native capture")
	}
	for _, tc := range []struct{ app, code string }{{"light", "ocean"}, {"dark", "violet"}} {
		t.Run(tc.app, func(t *testing.T) {
			s := preferenceFixture(t)
			term := "paper"
			_, err := s.Preferences.Update(t.Context(), hub.PreferenceUpdate{ExpectedRevision: s.Preferences.Snapshot().Revision, Theme: &tc.app, CodeTheme: &tc.code, TerminalTheme: &term})
			if err != nil {
				t.Fatal(err)
			}
			task, err := s.Create(t.Context(), "工作区路径", "")
			if err != nil {
				t.Fatal(err)
			}
			p := NewNativePage(s)
			p.ctx = t.Context()
			p.selected = task.ID
			if p.detail, err = s.Store.Detail(t.Context(), task.ID); err != nil {
				t.Fatal(err)
			}
			rows := chartHistory(task.ID, "用 `filepath.Join` 拼接工作区路径，分隔符会随平台调整。\n\n```go\nfunc workspacePath(root, name string) string {\n    return filepath.Join(root, \"worktrees\", name)\n}\n```", false)
			rows[0].Input = "Go 里怎么拼接工作区路径？"
			replaceTranscript(t, p, rows...)
			p.applyDetail()
			opts := workspaceWindowOptions("darwin")
			opts.Hidden = true
			opts.Width, opts.Height = 1080, 720
			opts.Opacity = .02
			opts.Content = ui.View(workspaceStaticView(p))
			w := mygo.NewWindow(opts)
			defer w.Destroy()
			mygo.RunOnMain(func() { p.window = w; w.SetIgnoreMouseEvents(true); w.ShowInactive(); w.Invalidate() })
			data, err := w.CapturePage()
			if err != nil || len(data) < 1000 {
				t.Fatal("native capture", err)
			}
			if err = os.WriteFile(filepath.Join(dir, "native-code-"+tc.app+".png"), data, 0600); err != nil {
				t.Fatal(err)
			}
			var valid bool
			mygo.RunOnMain(func() {
				valid = p.syntax != nil && p.syntaxKey.dark == (tc.app == "dark") && p.syntaxKey.id == tc.code && p.syntax.Tokens[editor.TokenKeyword].Color == ui.Hex(map[string]string{"light": "#1456ae", "dark": "#cda2ff"}[tc.app])
			})
			if !valid {
				t.Fatal("native window did not apply the saved code palette")
			}
		})
	}
}
