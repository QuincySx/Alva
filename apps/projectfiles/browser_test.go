package projectfiles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBrowserListsAndIndexesAnExplicitProject(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", "src/登录说明.md", "src/target.txt", "node_modules/target.txt", "target/notes.txt"} {
		full := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("body"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("src", filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	browser, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := browser.Close(); err != nil {
			t.Error(err)
		}
	})
	listing, err := browser.List(t.Context(), ".")
	want := []DirectoryEntry{
		{Name: "node_modules", Path: "node_modules", Directory: true, Unavailable: "已跳过 · 依赖目录", Skipped: true},
		{Name: "src", Path: "src", Directory: true},
		{Name: "target", Path: "target", Directory: true, Unavailable: "已跳过 · 构建输出", Skipped: true},
		{Name: ".env", Path: ".env", Unavailable: "受保护"},
		{Name: "link", Path: "link", Unavailable: "符号链接"},
	}
	if err != nil || listing.Path != "." || listing.Truncated || !reflect.DeepEqual(listing.Entries, want) {
		t.Fatalf("root entries = %#v, error = %v", listing, err)
	}
	for _, dir := range []string{"../outside", "link", "link/target.txt", "node_modules", "src/target.txt"} {
		if _, err := browser.List(t.Context(), dir); err == nil {
			t.Errorf("list unexpectedly accepted %q", dir)
		}
	}
	index, err := browser.Index(t.Context())
	if err != nil || index.Limited || len(index.Entries) != 5 {
		t.Fatalf("index = %#v, error = %v", index, err)
	}
	matches := Match(index, "TARGET")
	if len(matches) != 2 || matches[0].Path != "src/target.txt" || !matches[0].NameMatch || !matches[1].Skipped {
		t.Fatalf("target matches = %#v", matches)
	}
	if chinese := Match(index, "登录"); len(chinese) != 1 || chinese[0].NameHit != [2]int{0, len("登录")} {
		t.Fatalf("Unicode match = %#v", chinese)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := browser.List(ctx, "."); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled listing = %v", err)
	}
	if _, err := browser.Index(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled index = %v", err)
	}
}

func TestDirectorySortTiesUseOriginalBytes(t *testing.T) {
	// Case-insensitive filesystems cannot create both spellings side by side.
	entries := []DirectoryEntry{{Name: "b.txt"}, {Name: "B.txt"}, {Name: "a", Directory: true}}
	sortDirectory(entries)
	if entries[0].Name != "a" || entries[1].Name != "B.txt" || entries[2].Name != "b.txt" {
		t.Fatal("case ties or folders-first order wrong", entries)
	}
}

func TestBrowserListsAndIndexesRejectReplacedRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(base, "project")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "old.txt"), []byte("old project"), 0600); err != nil {
		t.Fatal(err)
	}
	browser, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = browser.Close() })
	if err := os.Rename(directory, filepath.Join(base, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "new.txt"), []byte("new project"), 0600); err != nil {
		t.Fatal(err)
	}
	if listing, err := browser.List(t.Context(), "."); !errors.Is(err, ErrChanged) || len(listing.Entries) != 0 {
		t.Fatalf("listing after root replacement = %#v, error = %v", listing, err)
	}
	if index, err := browser.Index(t.Context()); !errors.Is(err, ErrChanged) || len(index.Entries) != 0 {
		t.Fatalf("index after root replacement = %#v, error = %v", index, err)
	}
}

func TestDirectoryProgressCheckedPrefixAndCancellation(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"z", "A", ".env", "b"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var first DirectoryListing
	full, err := b.ListProgress(t.Context(), ".", 2, func(part DirectoryListing) { first = part })
	if err != nil || len(first.Entries) != 2 || first.Entries[0].Unavailable == "" || first.Entries[1].Name != "A" || !reflect.DeepEqual(first.Entries, full.Entries[:2]) || first.Revision != full.Revision || first.Revision == "" {
		t.Fatal(first, full, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = b.ListProgress(ctx, ".", 1, func(DirectoryListing) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
