package guishare

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

// Exit without closing the database, first inside dispatch and then after
// commit but before a receipt can reach the peer.
func TestRemoteCommandProcessRestart(t *testing.T) {
	ctx := t.Context()
	dir := os.Getenv("ALVA_TEST_JOURNAL_DIR")
	child := dir != ""
	if !child {
		dir = t.TempDir()
	}
	action := syncwire.Action{Type: "submit", Text: "once", Seq: 1}
	for _, mode := range []string{"interrupted", "success", "rejected"} {
		if child && os.Getenv("ALVA_TEST_JOURNAL_CASE") != mode {
			continue
		}
		scope := commandScope("session", "branch", mode)
		marker := filepath.Join(dir, mode)
		if !child {
			cmd := exec.Command(os.Args[0], "-test.run=^TestRemoteCommandProcessRestart$")
			cmd.Env = append(os.Environ(), "ALVA_TEST_JOURNAL_DIR="+dir, "ALVA_TEST_JOURNAL_CASE="+mode)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("%s: %v %s", mode, err, out)
			}
		}
		store, err := sqlite.Open(ctx, filepath.Join(dir, "store"))
		if err != nil {
			t.Fatal(err)
		}
		writer := func() *attachment {
			j := journal{store: store, scope: scope}
			c, _ := j.acquire([16]byte{1})
			if !c.restore(ctx) {
				t.Fatal("restore")
			}
			return c
		}
		c := writer()
		if child {
			_, ok := c.execute(ctx, action, func() bool {
				if err := os.WriteFile(marker, []byte("once"), 0600); err != nil {
					t.Fatal(err)
				}
				if mode == "interrupted" {
					os.Exit(42)
				}
				return mode == "success"
			})
			if !ok {
				t.Fatal("claim")
			}
			os.Exit(42)
		}
		if b, e := os.ReadFile(marker); e != nil || string(b) != "once" {
			t.Fatal("dispatch marker", e)
		}
		if c.last != 1 || c.unknown != (mode == "interrupted") || c.ok != (mode == "success") {
			t.Fatal(mode, c)
		}
		never := func() bool { t.Fatal("duplicate dispatch"); return false }
		receipt, known := c.execute(ctx, action, never)
		if known == c.unknown || receipt.OK != c.ok {
			t.Fatal(mode, receipt)
		}
		for _, invalid := range []syncwire.Action{{Type: "submit", Seq: 1, Text: "changed"}, {Type: "stop", Seq: 3, Handle: "old"}} {
			if _, ok := c.execute(ctx, invalid, never); ok {
				t.Fatal("accepted conflict or gap")
			}
		}
		stale := writer()
		next := action
		next.Seq++
		if _, ok := c.execute(ctx, next, func() bool { return true }); !ok {
			t.Fatal("next")
		}
		if _, ok := stale.execute(ctx, next, never); ok {
			t.Fatal("stale claim")
		}
		if _, ok := c.execute(ctx, action, never); ok {
			t.Fatal("old command")
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		t.Log(mode, "restart preserved high water and did not dispatch twice")
	}
}
