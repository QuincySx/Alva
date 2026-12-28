package smallpen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewKeepsCanvasAndTokens(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "ui.smallpen")
	if err := os.MkdirAll(filepath.Join(d, "pages"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"tokens.css":        ":root{--size-control-height:32px;--spacing-6:24px;--color-brand:#fafafa;--type-heading:600 20px/1.5 system-ui}",
		"pages/layout.html": `<html><body class="flex flex-col w-[640px] h-[500px] p-6"><div class="h-control-height grid grid-cols-[1fr_224px] bg-brand"><p class="type-heading">标题</p></div></body></html>`,
	} {
		if err := os.WriteFile(filepath.Join(d, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RenderPagePreviewHTML(root, "ui.smallpen", "tokens.css", false); err != ErrInvalidPath {
		t.Fatal("accepted a non-page preview", err)
	}
	doc, err := RenderPagePreviewHTML(root, "ui.smallpen", "pages/layout.html", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"width:640px", "height:500px", "var(--size-control-height", "var(--spacing-6", "var(--color-brand", "var(--type-heading", "grid-template-columns:1fr 224px", "@media", "transform:scale(", "overflow:clip"} {
		if !strings.Contains(doc, s) {
			t.Errorf("missing %s", s)
		}
	}
	if strings.Contains(doc, `class="sp-preview-frame" class=`) {
		t.Error("duplicate class discards canvas layout")
	}
}

func TestPreviewBoardWrapsOnlyWhenFitted(t *testing.T) {
	const root = "flex flex-col w-fit h-fit"
	const rule = ".w-fit.flex-row{width:100%;flex-wrap:wrap}"
	if !strings.Contains(previewLayoutCSS("", root, "", false), rule) || strings.Contains(previewLayoutCSS("", root, "", true), rule) {
		t.Fatal("board must wrap only in fit mode")
	}
}
