//go:build darwin || linux

package projectfiles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestDirectoryNativeWatch(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	got := make(chan []string, 1)
	go func() {
		done <- b.Watch(ctx, []string{"."}, func(d []string) {
			select {
			case got <- d:
			default:
			}
		})
	}()
	for i := 0; ; i++ {
		select {
		case err := <-done:
			t.Fatal(err)
		case dirs := <-got:
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if len(dirs) != 1 || dirs[0] != "." {
				t.Fatal(dirs)
			}
			return
		case <-time.After(30 * time.Millisecond):
			if err := os.WriteFile(filepath.Join(root, time.Now().Format("150405.000000")), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
func TestDirectoryPatchIndex(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := t.Context()
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(root, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	old, err := b.Index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a/a.txt", "a/.env", "a/b.txt"} {
		if err := os.WriteFile(filepath.Join(root, n), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	list, err := b.List(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	got := PatchIndex(&old, map[string]DirectoryListing{"a": list})
	want, err := b.Index(ctx)
	if err != nil || !reflect.DeepEqual(got, &want) || len(old.Entries) != 2 {
		t.Fatal(got, want, err)
	}
}

func TestNativeFileEvents(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(root, "visible")
	if err = os.WriteFile(name, []byte("0"), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	notify := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- b.WatchFile(ctx, "visible", func() {
			select {
			case notify <- struct{}{}:
			default:
			}
		})
	}()
	for i := 0; ; i++ {
		select {
		case err := <-done:
			t.Fatal(err)
		case <-notify:
			if err = os.Rename(name, name+".old"); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, ErrChanged) {
				t.Fatal("replaced inode did not release subscription", err)
			}
			return
		case <-time.After(30 * time.Millisecond):
			if err = os.WriteFile(name, []byte{byte(i)}, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
