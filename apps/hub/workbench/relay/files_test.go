package relay

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/projectfiles"
	"golang.org/x/net/websocket"
)

func fileGrant(t *testing.T) (*projectfiles.Browser, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"note.txt", ".env", "nested/.secret", ".git/config"} {
		name := filepath.Join(root, file)
		if err = os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(name, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Symlink("note.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	b, err := projectfiles.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, root
}

func TestRelayFilesScope(t *testing.T) {
	b, root := fileGrant(t)
	ctx := t.Context()
	for _, path := range []string{"../outside", "link", ".env", ".git/config", "nested/.secret", filepath.Join(root, "note.txt")} {
		if got := browse(ctx, b, action{Type: "preview", Path: path}); got.Problem == "" || got.Text != "" {
			t.Fatalf("unexpected access %s", path)
		}
	}
	if got := browse(ctx, nil, action{Type: "list", Path: "."}); got.Problem == "" {
		t.Fatal("missing grant")
	}
	l := browse(ctx, b, action{Type: "list", Path: "."})
	if len(l.Rows) != 2 || !l.Rows[0].Folder || l.Rows[1].Name != "note.txt" {
		t.Fatal(l)
	}
	if !browse(ctx, b, action{Type: "list", Path: ".", Revision: l.Revision}).Unchanged {
		t.Fatal("unchanged listing resent")
	}
}

func verifyRelayPreview(t *testing.T, v *publicStream, want string) {
	t.Helper()
	if err := v.encrypt(map[string]string{"type": "preview", "path": "note.txt"}); err != nil {
		t.Fatal(err)
	}
	data, err := v.decrypt(time.Now().Add(3 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	var got fileReply
	if err = json.Unmarshal(data, &got); err != nil || got.Type != "files" || got.Text != want {
		t.Fatal(got, err)
	}
}

// One viewer per invitation. Two independent grants can observe the same
// project while revoking either leaves the other connection intact.
func TestRelayFilesIndependentViewers(t *testing.T) {
	a, root := fileGrant(t)
	b, err := projectfiles.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	connect := func(browser *projectfiles.Browser) (*websocket.Conn, func()) {
		_, url, cancel, done := startScopedShare(t, false, time.Minute, browser)
		finish := sync.OnceFunc(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(4 * time.Second):
				t.Error("grant did not close")
			}
		})
		t.Cleanup(finish)
		return joinShare(t, url, false), finish
	}
	one, revoke := connect(a)
	two, _ := connect(b)
	none, _ := connect(nil)
	read := func(c *websocket.Conn, rev string) fileReply {
		t.Helper()
		if err := websocket.JSON.Send(c, map[string]string{"type": "preview", "path": "note.txt", "revision": rev}); err != nil {
			t.Fatal(err)
		}
		var reply fileReply
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := websocket.JSON.Receive(c, &reply); err != nil || reply.Type != "files" {
			t.Fatal(reply, err)
		}
		return reply
	}
	if got := read(none, ""); got.Problem == "" || got.Text != "" {
		t.Fatal("terminal grant included files")
	}
	first := read(one, "")
	if first.Text != "original" || !read(two, first.Revision).Unchanged {
		t.Fatal("inconsistent initial versions")
	}
	for i := range 16 {
		text := strings.Repeat("x", i+1)
		if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		next := read(one, first.Revision)
		if next.Text != text || read(two, first.Revision).Text != text {
			t.Fatal("viewers diverged", i)
		}
		first = next
	}
	revoke()
	if !read(two, first.Revision).Unchanged {
		t.Fatal("independent invitation lost")
	}
}
