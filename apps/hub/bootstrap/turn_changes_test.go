// INPUT: Stock shared bootstrap, real Alva harness/SQLite and a local OpenAI-protocol file-tool replay
// OUTPUT: Configured Turn snapshot capture, actual write/checked undo and cold reopen without model replay
// POS: [L7 integration acceptance] Local HTTP fixture only; no external account or user workspace
package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestTurnChangesActualAlvaWriteUndoAndReopen(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			waitReply(w, "write_file", `{"path":"note.txt","content":"agent wrote this"}`, "")
		} else {
			waitReply(w, "", "", "文件已修改。")
		}

	}))
	defer upstream.Close()
	config := Config{OpenStores: LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "local-fixture"}, TurnChanges: true}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "note.txt"), []byte("operator dirty original"), 0640); err != nil {
		t.Fatal(err)
	}
	c, err := a.Service.Create(t.Context(), "ordinary Turn changes", root)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Service.SetPermissionPolicy(t.Context(), c.ID, hub.PermissionAuto, false); err != nil {
		t.Fatal(err)
	}
	start, err := a.Service.Turns.Start(t.Context(), c.ID, "change the note")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-start.Done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("actual Alva write did not settle")
	}
	v, err := a.Service.Changes.Review(t.Context(), c.ID, start.TurnID)
	if err != nil || v.State != "ready" || len(v.Files) != 1 || v.Files[0].Path != "note.txt" {
		t.Fatal(v, err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "note.txt")); string(data) != "agent wrote this" {
		t.Fatal("actual SDK write missing", string(data))
	}
	if err = a.Service.Turns.UndoChanges(t.Context(), c.ID, start.TurnID, v.Revision); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "note.txt")); string(data) != "operator dirty original" {
		t.Fatal(string(data))
	}
	if err = a.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := a.Service.Changes.Review(t.Context(), c.ID, start.TurnID)
	if err != nil || restored.State != "undone" || restored.Before != v.Before || calls.Load() != 2 {
		t.Fatal("cold receipt/replay mismatch", restored, calls.Load(), err)
	}
	if _, err = a.Service.Changes.File(t.Context(), c.ID, start.TurnID, restored.Revision, "note.txt", "before", 0); err != nil {
		t.Fatal("cold original unavailable", err)
	}
}

func TestTurnChangesExplicitConfigAndEmptyWorkspaceDemo(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			a, err := Open(t.Context(), Config{Demo: true, OpenStores: LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), TurnChanges: enabled})
			if err != nil {
				t.Fatal(err)
			}
			defer closeApp(t, a)
			if (a.Service.Changes != nil) != enabled {
				t.Fatal("explicit capability ignored")
			}
			if !enabled {
				return
			}
			c, err := a.Service.Create(t.Context(), "empty private workspace", "")
			if err != nil {
				t.Fatal(err)
			}
			start, err := a.Service.Turns.Start(t.Context(), c.ID, "hello")
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err = <-start.Done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(8 * time.Second):
				t.Fatal("demo capture stuck")
			}
			v, err := a.Service.Changes.Review(t.Context(), c.ID, start.TurnID)
			if err != nil || v.State != "ready" || len(v.Files) != 0 || v.Before != v.After {
				t.Fatal(v, err)
			}
		})
	}
}
