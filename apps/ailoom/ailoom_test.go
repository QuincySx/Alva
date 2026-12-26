package ailoom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitListReadWritePinSearchDigest(t *testing.T) {
	root := t.TempDir()

	if got := DetectLayout(root); got != LayoutNone {
		t.Fatalf("expected LayoutNone, got %q", got)
	}
	d0, err := Digest(root)
	if err != nil || d0 != "" {
		t.Fatalf("expected empty digest on uninitialized root, got %q, %v", d0, err)
	}

	starter, err := Init(root)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if starter.Path != ".ailoom/notes/overview.md" {
		t.Fatalf("unexpected starter path: %q", starter.Path)
	}
	if got := DetectLayout(root); got != LayoutNotes {
		t.Fatalf("expected LayoutNotes, got %q", got)
	}

	// Idempotent Init returns existing note without overwriting.
	if _, err := Write(root, starter.Path, "", "# Custom Title\n\nkept\n"); err != nil {
		t.Fatalf("Write starter: %v", err)
	}
	again, err := Init(root)
	if err != nil {
		t.Fatalf("Init idempotent: %v", err)
	}
	if !strings.Contains(again.Content, "kept") {
		t.Fatalf("Init overwrote existing note: %q", again.Content)
	}

	d1, err := Digest(root)
	if err != nil || d1 == "" {
		t.Fatalf("expected non-empty digest after Init, got %q, %v", d1, err)
	}

	// Write adds heading when title is given and content lacks '#'.
	arch, err := Write(root, ".ailoom/notes/architecture.md", "架构边界", "SDK 内核只保留通用机制。\n\nBus 仅保留类型化能力。")
	if err != nil {
		t.Fatalf("Write arch: %v", err)
	}
	if arch.Title != "架构边界" || !strings.HasPrefix(arch.Content, "# 架构边界\n\n") {
		t.Fatalf("unexpected arch note: title=%q content=%q", arch.Title, arch.Content)
	}
	if len(arch.SHA256) != 64 {
		t.Fatalf("unexpected sha256: %q", arch.SHA256)
	}

	// Digest changes after write.
	d2, err := Digest(root)
	if err != nil || d2 == "" || d2 == d1 {
		t.Fatalf("expected digest change after write: d1=%q d2=%q err=%v", d1, d2, err)
	}

	// List before pinning is sorted by path.
	items, err := List(root)
	if err != nil || len(items) != 2 {
		t.Fatalf("List: items=%v err=%v", items, err)
	}
	if items[0].Path != ".ailoom/notes/architecture.md" {
		t.Fatalf("expected alphabetical order, got %v", items)
	}

	// Pinning overview promotes it to first and updates digest.
	if err := SetPinned(root, starter.Path, true); err != nil {
		t.Fatalf("SetPinned true: %v", err)
	}
	items, err = List(root)
	if err != nil {
		t.Fatalf("List after pin: %v", err)
	}
	if !items[0].Pinned || items[0].Path != starter.Path {
		t.Fatalf("expected pinned overview first, got %v", items)
	}
	d3, err := Digest(root)
	if err != nil || d3 == d2 {
		t.Fatalf("expected digest change after pin: d2=%q d3=%q err=%v", d2, d3, err)
	}

	// Search is case-insensitive, multi-term, and pinned-first.
	hits, err := Search(root, "sdk 通用")
	if err != nil || len(hits) != 1 || hits[0].Path != arch.Path || hits[0].Line != 3 {
		t.Fatalf("Search sdk: hits=%v err=%v", hits, err)
	}
	hits, err = Search(root, "md")
	if err != nil || len(hits) != 2 || hits[0].Path != starter.Path {
		t.Fatalf("expected pinned note first in search hits, got %v, %v", hits, err)
	}
	if emptyHits, err := Search(root, "   "); err != nil || len(emptyHits) != 0 {
		t.Fatalf("expected empty search hits, got %v, %v", emptyHits, err)
	}

	// Unpin restores alphabetical order.
	if err := SetPinned(root, starter.Path, false); err != nil {
		t.Fatalf("SetPinned false: %v", err)
	}
	items, err = List(root)
	if err != nil || items[0].Pinned {
		t.Fatalf("expected unpinned items, got %v, %v", items, err)
	}
}

func TestReadTruncatedOversizedNote(t *testing.T) {
	root := t.TempDir()
	notesDir := filepath.Join(root, ".ailoom", "notes")
	if err := os.MkdirAll(notesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	big := append([]byte("# Big\n\n"), bytes.Repeat([]byte("a"), MaxFileBytes)...)
	if err := os.WriteFile(filepath.Join(notesDir, "big.md"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	note, err := Read(root, ".ailoom/notes/big.md")
	if err != nil {
		t.Fatalf("Read big: %v", err)
	}
	if !note.Truncated || len(note.Content) != MaxFileBytes {
		t.Fatalf("expected truncated note of %d bytes, got truncated=%v len=%d", MaxFileBytes, note.Truncated, len(note.Content))
	}
	if _, err := Write(root, ".ailoom/notes/too-big.md", "", string(big)); err == nil {
		t.Fatal("expected Write to reject oversized content")
	}
}

func TestWikiLayoutAndHybrid(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".ailoom"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "wiki", "concepts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".ailoom", "wiki.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Index\n\nWiki home.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "wiki", "overview.md"), []byte("# Overview\n\nDetails.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "wiki", "concepts", "bus.md"), []byte("# Bus\n\nTyped.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := DetectLayout(root); got != LayoutWiki {
		t.Fatalf("expected LayoutWiki, got %q", got)
	}
	items, err := List(root)
	if err != nil || len(items) != 3 {
		t.Fatalf("expected 3 wiki items, got %v, %v", items, err)
	}
	if items[0].Path != "README.md" || items[0].Layout != "index" {
		t.Fatalf("expected README.md index item, got %+v", items[0])
	}
	if items[1].Layout != "wiki" {
		t.Fatalf("expected wiki layout chip, got %+v", items[1])
	}

	if _, err := Write(root, ".ailoom/notes/local.md", "Local", "note"); err != nil {
		t.Fatalf("Write local note: %v", err)
	}
	if got := DetectLayout(root); got != LayoutHybrid {
		t.Fatalf("expected LayoutHybrid, got %q", got)
	}
}

func TestExternalRealWikiLayoutReadOnlySmoke(t *testing.T) {
	const realPath = "/Volumes/DevVault/Dev/Projects/QuincyWork/agent-knowledge/app-monorepo--e7e786f3-5416-403b-b8c2-4a3530aca12c"
	if info, err := os.Stat(realPath); err != nil || !info.IsDir() {
		t.Skip("real AILoom wiki fixture not present")
	}
	if got := DetectLayout(realPath); got != LayoutWiki && got != LayoutHybrid {
		t.Fatalf("expected wiki layout on real fixture, got %q", got)
	}
	items, err := List(realPath)
	if err != nil || len(items) == 0 {
		t.Fatalf("expected non-empty list from real fixture, got len=%d err=%v", len(items), err)
	}
	if _, err := Read(realPath, items[0].Path); err != nil {
		t.Fatalf("Read real fixture item %q: %v", items[0].Path, err)
	}
	if d, err := Digest(realPath); err != nil || d == "" {
		t.Fatalf("Digest real fixture: d=%q err=%v", d, err)
	}
}

func TestSecurityRejectsTraversalArbitraryAndSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secretPath := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secretPath, []byte("# Secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.md"), []byte("# RootSecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Plain README\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Read("", ".ailoom/notes/a.md"); !errors.Is(err, ErrEmptyRoot) {
		t.Fatalf("expected ErrEmptyRoot, got %v", err)
	}

	badPaths := []string{
		"../escape.md",
		".ailoom/notes/../../escape.md",
		"/etc/passwd.md",
		secretPath,
		`wiki\bad.md`,
		".ailoom/notes/notes.txt",
		"secret.md",
		"docs/random.md",
		".ailoom/notes/nul\x00.md",
	}
	for _, p := range badPaths {
		if _, err := Read(root, p); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Read(%q): expected ErrInvalidPath, got %v", p, err)
		}
		if _, err := Write(root, p, "", "x"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Write(%q): expected ErrInvalidPath, got %v", p, err)
		}
	}

	// README.md is inaccessible without a wiki layout.
	if _, err := Read(root, "README.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Read README without wiki: expected ErrNotFound, got %v", err)
	}
	if _, err := Write(root, "README.md", "", "x"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Write README without wiki: expected ErrInvalidPath, got %v", err)
	}

	// Symlinked note file is rejected on Read/Write and omitted from List.
	notesDir := filepath.Join(root, ".ailoom", "notes")
	if err := os.MkdirAll(notesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(notesDir, "link.md")
	if err := os.Symlink(secretPath, linkFile); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(root, ".ailoom/notes/link.md"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Read symlink file: expected ErrInvalidPath, got %v", err)
	}
	items, err := List(root)
	if err != nil {
		t.Fatalf("List with symlink: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("expected symlinked file excluded from List, got %v", items)
	}

	// Symlinked parent directory is rejected on Read/Write.
	linkDir := filepath.Join(root, "wiki")
	if err := os.Symlink(outside, linkDir); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(root, "wiki/secret.md"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Read symlink dir: expected ErrInvalidPath, got %v", err)
	}
	if _, err := Write(root, "wiki/new.md", "", "x"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Write symlink dir: expected ErrInvalidPath, got %v", err)
	}
}

func TestServeMCPRoundTrip(t *testing.T) {
	root := t.TempDir()
	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"ailoom_init","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ailoom_write","arguments":{"path":".ailoom/notes/mcp.md","title":"MCP Note","content":"searchable keyword"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"ailoom_list","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"ailoom_search","arguments":{"query":"keyword"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"ailoom_read","arguments":{"path":".ailoom/notes/mcp.md"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"ailoom_pin","arguments":{"path":".ailoom/notes/mcp.md","pinned":true}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"ailoom_read","arguments":{"path":"../escape.md"}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"unknown_tool","arguments":{}}}`,
	}
	var out bytes.Buffer
	if err := ServeMCP(context.Background(), root, strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 11 {
		t.Fatalf("expected 11 responses (notification skipped), got %d:\n%s", len(lines), out.String())
	}
	for i, line := range lines {
		var resp struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      int             `json:"id"`
			Result  json.RawMessage `json:"result"`
			Error   *rpcError       `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("line %d invalid json: %v (%q)", i, err, line)
		}
		if resp.JSONRPC != "2.0" || resp.Error != nil {
			t.Fatalf("line %d unexpected response: %s", i, line)
		}
		switch resp.ID {
		case 1:
			if !strings.Contains(string(resp.Result), mcpProtocolVersion) {
				t.Fatalf("missing protocol version in initialize: %s", resp.Result)
			}
		case 3:
			if !strings.Contains(string(resp.Result), "ailoom_pin") {
				t.Fatalf("missing ailoom_pin in tools/list: %s", resp.Result)
			}
		case 7:
			if !strings.Contains(string(resp.Result), ".ailoom/notes/mcp.md") {
				t.Fatalf("missing search hit: %s", resp.Result)
			}
		case 9:
			if !strings.Contains(string(resp.Result), `\"pinned\": true`) {
				t.Fatalf("unexpected pin response: %s", resp.Result)
			}
		case 10, 11:
			if !strings.Contains(string(resp.Result), `"isError":true`) {
				t.Fatalf("id %d expected isError:true, got %s", resp.ID, resp.Result)
			}
		}
	}
}
