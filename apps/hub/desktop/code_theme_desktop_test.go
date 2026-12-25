//go:build desktop

package hubdesktop

import (
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestCodeThemesPreserveDiffMeaning(t *testing.T) {
	for _, theme := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
		seen := map[ui.Color]bool{}
		for _, id := range hub.PreferenceChoices().CodeThemes {
			style := workspaceSyntaxTheme(theme, id)
			keyword := style.Tokens[editor.TokenKeyword].Color
			if seen[keyword] || style.Tokens[editor.TokenInserted].Color != theme.Success || style.Tokens[editor.TokenDeleted].Color != theme.Danger {
				t.Fatal(id, theme.Dark)
			}
			seen[keyword] = true
		}
	}
	d := newWorkspaceGitDiffState(hub.GitFileDiff{Path: "worker.go", Old: "package worker", New: "package runner"})
	if d.Old.Language() == nil || d.New.Language() == nil {
		t.Fatal("diff lost language")
	}
}

func TestTranscriptCodeThemeControls(t *testing.T) {
	code := "func greeting(name string) string {\n    return \"Hello, \" + name\n}\n// " + strings.Repeat("long line ", 14)
	p, v := tablePage(t, "代码示例\n\n```go\n"+code+"\n```", false, 1120, 800)
	v.Frame()
	before, ok := v.Find("Code, go")
	if !ok {
		t.Fatal(v.Texts())
	}
	style := p.syntax
	v.Move(before.X+20, before.Y+20)
	v.Frame()
	if style == nil || style != p.syntax {
		t.Fatal("unstable syntax cache")
	}
	saveGitReviewScreenshot(t, v, "chat-code.png")
	connectionClick(t, v, "Toggle code wrap")
	v.Frame()
	after, ok := v.Find("Code, go")
	if !ok || after.H == before.H {
		t.Fatal(before, after)
	}
	connectionClick(t, v, "Copy code")
	if strings.TrimSuffix(v.Clipboard(), "\n") != code {
		t.Fatal(v.Clipboard())
	}
}
