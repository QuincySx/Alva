package smallpen

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectRealAlvaSmallPenReadOnly(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	pkgRel := filepath.ToSlash(filepath.Join("docs", "design", "alva", "alva.smallpen"))
	if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(pkgRel), "index.html")); err != nil {
		t.Skip("real alva.smallpen fixture not present:", err)
	}

	pkgs, err := Discover(filepath.Join(repoRoot, "docs", "design", "alva"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) == 0 || pkgs[0].RelPath != "alva.smallpen" {
		t.Fatalf("expected alva.smallpen discovery, got %+v", pkgs)
	}

	detail, err := Inspect(repoRoot, pkgRel)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Summary.ID != "pkg_6f1c0a8e2b5d4c379a1e5d0b7c3f2a41" {
		t.Fatalf("unexpected package id: %q", detail.Summary.ID)
	}
	if detail.Summary.Title != "Alva" || detail.Summary.Appearance != "light" || detail.Summary.Viewport != "desktop" {
		t.Fatalf("unexpected summary metadata: %+v", detail.Summary)
	}
	if len(detail.Tokens.Light) < 30 || len(detail.Tokens.Dark) < 30 {
		t.Fatalf("expected rich light/dark tokens, got light=%d dark=%d", len(detail.Tokens.Light), len(detail.Tokens.Dark))
	}
	foundColor := false
	for _, tok := range detail.Tokens.Light {
		if tok.Name == "--color-canvas" && tok.IsColor && strings.HasPrefix(tok.Value, "#") {
			foundColor = true
			if _, _, _, _, ok := ParseHexColor(tok.Value); !ok {
				t.Fatalf("failed to parse hex color %q", tok.Value)
			}
		}
	}
	if !foundColor {
		t.Fatal("missing --color-canvas token in real alva.smallpen")
	}
	if len(detail.Components) < 30 {
		t.Fatalf("expected >=30 components in alva.smallpen, got %d", len(detail.Components))
	}
	var buttonComp *ComponentInfo
	for i := range detail.Components {
		if detail.Components[i].Name == "Button" {
			buttonComp = &detail.Components[i]
			break
		}
	}
	if buttonComp == nil || len(buttonComp.Props) < 2 || len(buttonComp.Variants) < 5 {
		t.Fatalf("Button component parsed incompletely: %+v", buttonComp)
	}
	if len(detail.Pages) < 40 {
		t.Fatalf("expected >=40 pages in alva.smallpen, got %d", len(detail.Pages))
	}
	foundLinkedPage := false
	for _, pg := range detail.Pages {
		if pg.Canvas != "" && len(pg.Uses) > 0 && len(pg.Links) > 0 {
			foundLinkedPage = true
			break
		}
	}
	if !foundLinkedPage {
		t.Fatal("expected parsed pages with data-canvas, sp-use, and data-click links")
	}
}

func TestStarterReviewsNeverMutateDesignFilesAndUpdateDigest(t *testing.T) {
	root := t.TempDir()
	emptyDigest, err := Digest(root)
	if err != nil || emptyDigest != "" {
		t.Fatalf("expected empty digest for empty dir, got %q err=%v", emptyDigest, err)
	}

	summary, err := InitStarter(root, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if summary.RelPath != "demo.smallpen" || summary.PageCount != 1 || summary.ComponentCount != 2 || summary.TokenCount < 10 {
		t.Fatalf("unexpected starter summary: %+v", summary)
	}
	if _, err := InitStarter(root, "demo"); err == nil {
		t.Fatal("expected InitStarter to refuse overwriting existing package")
	}

	// Snapshot exact hashes of every design HTML/CSS file before reviews.
	pkgDir := filepath.Join(root, "demo.smallpen")
	designFiles := []string{
		"index.html",
		"tokens.css",
		"components/Button.html",
		"components/Card.html",
		filepath.Join("pages", "核心", "01 首页.html"),
	}
	beforeHashes := map[string]string{}
	for _, rel := range designFiles {
		beforeHashes[rel] = hashFile(t, filepath.Join(pkgDir, rel))
	}

	d1, err := Digest(root)
	if err != nil || d1 == "" {
		t.Fatalf("expected non-empty digest, got %q err=%v", d1, err)
	}

	note, err := AddReview(root, "demo.smallpen", "page", "pages/核心/01 首页.html", "主按钮间距再收紧 4px", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if note.ID == "" || note.Resolved || note.TargetKind != "page" {
		t.Fatalf("unexpected review note: %+v", note)
	}
	d2, err := Digest(root)
	if err != nil || d2 == "" || d2 == d1 {
		t.Fatalf("expected digest to change after adding review: d1=%q d2=%q err=%v", d1, d2, err)
	}

	// Resolve, reopen, then delete.
	resolved, err := ResolveReview(root, "demo.smallpen", note.ID, true)
	if err != nil || !resolved.Resolved || resolved.ResolvedAt == nil {
		t.Fatalf("resolve failed: %+v err=%v", resolved, err)
	}
	reopened, err := ResolveReview(root, "demo.smallpen", note.ID, false)
	if err != nil || reopened.Resolved || reopened.ResolvedAt != nil {
		t.Fatalf("reopen failed: %+v err=%v", reopened, err)
	}

	fb := FormatFeedback("demo", "01 首页", []ReviewNote{reopened}, "")
	if !strings.Contains(fb, "设计稿反馈（demo / 01 首页）") || !strings.Contains(fb, "主按钮间距再收紧 4px") {
		t.Fatalf("unexpected feedback summary: %q", fb)
	}

	if err := DeleteReview(root, "demo.smallpen", note.ID); err != nil {
		t.Fatal(err)
	}
	list, err := ListReviews(root, "demo.smallpen")
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty reviews after delete, got %+v err=%v", list, err)
	}

	// Verify ZERO mutations to any design HTML/CSS file!
	for _, rel := range designFiles {
		if after := hashFile(t, filepath.Join(pkgDir, rel)); after != beforeHashes[rel] {
			t.Fatalf("design file %s was mutated: before=%s after=%s", rel, beforeHashes[rel], after)
		}
	}
}

func TestPathTraversalRejected(t *testing.T) {
	root := t.TempDir()
	if _, err := InitStarter(root, "safe"); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(root, "../outside.smallpen"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for parent pkg escape, got %v", err)
	}
	if _, err := ReadItem(root, "safe.smallpen", "page", "../../etc/passwd"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for item escape, got %v", err)
	}
	if _, err := ReadItem(root, "safe.smallpen", "page", "/etc/passwd"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for absolute item path, got %v", err)
	}
}

func TestMCPRoundTrip(t *testing.T) {
	root := t.TempDir()
	if _, err := InitStarter(root, "app"); err != nil {
		t.Fatal(err)
	}
	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"smallpen_discover","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"smallpen_inspect","arguments":{"pkg":"app.smallpen"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"smallpen_tokens","arguments":{"pkg":"app.smallpen","appearance":"dark"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"smallpen_list_pages","arguments":{"pkg":"app.smallpen"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"smallpen_list_components","arguments":{"pkg":"app.smallpen"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"smallpen_read_item","arguments":{"pkg":"app.smallpen","kind":"component","rel_path":"components/Button.html"}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"smallpen_review_add","arguments":{"pkg":"app.smallpen","target_kind":"component","target":"Button","body":"Hover 对比度偏弱"}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"smallpen_review_list","arguments":{"pkg":"app.smallpen"}}}`,
	}
	var out bytes.Buffer
	if err := ServeMCP(context.Background(), root, strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 11 {
		t.Fatalf("expected 11 responses (notification produces none), got %d:\n%s", len(lines), out.String())
	}
	// Verify review_add returned an ID, then resolve it in a second round-trip.
	var addResp struct {
		Result mcpToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[9]), &addResp); err != nil {
		t.Fatal(err)
	}
	if addResp.Result.IsError || len(addResp.Result.Content) == 0 {
		t.Fatalf("review_add failed: %+v", addResp.Result)
	}
	var added ReviewNote
	if err := json.Unmarshal([]byte(addResp.Result.Content[0].Text), &added); err != nil {
		t.Fatal(err)
	}
	var out2 bytes.Buffer
	resolveReq := `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"smallpen_review_resolve","arguments":{"pkg":"app.smallpen","id":"` + added.ID + `","resolved":true}}}` + "\n"
	if err := ServeMCP(context.Background(), root, strings.NewReader(resolveReq), &out2); err != nil {
		t.Fatal(err)
	}
	var resolveResp struct {
		Result mcpToolResult `json:"result"`
	}
	if err := json.Unmarshal(out2.Bytes(), &resolveResp); err != nil {
		t.Fatal(err)
	}
	if resolveResp.Result.IsError || len(resolveResp.Result.Content) == 0 {
		t.Fatalf("review_resolve failed: %+v", resolveResp.Result)
	}
	var resolvedNote ReviewNote
	if err := json.Unmarshal([]byte(resolveResp.Result.Content[0].Text), &resolvedNote); err != nil {
		t.Fatal(err)
	}
	if !resolvedNote.Resolved || resolvedNote.ID != added.ID {
		t.Fatalf("expected resolved review %s in MCP response, got %+v", added.ID, resolvedNote)
	}
}

func hashFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
