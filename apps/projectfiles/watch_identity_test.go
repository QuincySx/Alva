//go:build darwin || linux

package projectfiles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWatchRejectsPartialAndReplacedPath(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	b, e := Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	for _, dirs := range [][]string{make([]string, WatchLimit+1), {".", "missing"}} {
		if e := b.Watch(t.Context(), dirs, func([]string) {}); !errors.Is(e, ErrChanged) {
			t.Fatal(e)
		}
	}
	if e = os.Mkdir(dir+"/folder", 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(dir+"/file", nil, 0600); e != nil {
		t.Fatal(e)
	}
	f, err := b.watchFile(t.Context(), "file", os.O_RDONLY, true)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = os.Rename(dir+"/file", dir+"/old"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(dir+"/file", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if b.registeredPath(f, "file") {
		t.Fatal("accepted stale descriptor")
	}
	for _, n := range []string{"folder", "file"} {
		if e = os.Symlink(n, dir+"/link"+n); e != nil {
			t.Fatal(e)
		}
		if f, e := b.watchFile(t.Context(), "link"+n, os.O_RDONLY, n == "file"); e == nil {
			f.Close()
			t.Fatal("followed", n)
		}
	}
}
