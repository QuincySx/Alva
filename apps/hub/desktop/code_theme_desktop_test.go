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

func TestTranscriptNoLanguageCodeBlockFloatsHoverActionsWithoutHeaderStrip(t *testing.T) {
	plain := "alpha\nbeta"
	_, vPlain := tablePage(t, "```\n"+plain+"\n```", false, 1120, 800)
	vPlain.Frame()
	plainBox, ok := vPlain.Find("Code")
	if !ok {
		t.Fatal("missing language-less code block", vPlain.Texts())
	}
	_, vLang := tablePage(t, "```go\n"+plain+"\n```", false, 1120, 800)
	vLang.Frame()
	langBox, ok := vLang.Find("Code, go")
	if !ok {
		t.Fatal("missing labeled code block", vLang.Texts())
	}
	if plainBox.H >= langBox.H-16 {
		t.Fatalf("language-less code block did not drop the 26px header strip: plain=%v lang=%v", plainBox, langBox)
	}
	// Hovering/clicking floating controls still toggles wrap and copies code.
	vPlain.Move(plainBox.X+20, plainBox.Y+16)
	vPlain.Frame()
	wrapBtn, hasWrap := vPlain.Find("Toggle code wrap")
	copyBtn, hasCopy := vPlain.Find("Copy code")
	if !hasWrap || !hasCopy || wrapBtn.H != 22 || copyBtn.H != 22 || wrapBtn.Y < plainBox.Y || wrapBtn.Y+wrapBtn.H > plainBox.Y+plainBox.H {
		t.Fatalf("floating code controls misplaced: box=%v wrap=%v copy=%v", plainBox, wrapBtn, copyBtn)
	}
	connectionClick(t, vPlain, "Copy code")
	if strings.TrimSuffix(vPlain.Clipboard(), "\n") != plain {
		t.Fatalf("clipboard = %q, want %q", vPlain.Clipboard(), plain)
	}
}
