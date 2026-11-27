// INPUT: Real Runtime/workspace leases, private SQLite/native stores, a local file-writing engine fixture and out-of-bounds temporary workspaces
// OUTPUT: G1-09 skip-and-notify regressions: each skip reason runs the Turn, records a final "skipped" reason with its message-stream notice, refuses review/undo; continuation and end-of-Turn bounds keep the Turn successful
// POS: [L7 acceptance] No external model, credentials or user workspace is used
package product

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func sparseWorkspaceFile(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

// requireSkippedTurn checks the record, the refused undo and the notice on
// both the committed history and the shared message-stream projection.
func requireSkippedTurn(t *testing.T, s *HubService, id, turn, reason string) {
	t.Helper()
	notice := TurnChangesSkippedNotice(reason)
	v := reviewChanges(t, s, id, turn)
	if v.State != "skipped" || v.Problem != notice || v.Before != "" || len(v.Files) != 0 {
		t.Fatalf("not a skipped record with its reason: %+v", v)
	}
	if err := s.Turns.UndoChanges(t.Context(), id, turn, v.Revision); err == nil {
		t.Fatal("undo offered for a Turn without a savepoint")
	}
	history, err := s.Store.History(t.Context(), id, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	notices := 0
	for _, entry := range history {
		if entry.Timeline != nil && entry.Timeline.Kind == hub.TimelineTurnChangesSkipped {
			notices++
			if entry.TurnID != turn || entry.Timeline.Text != notice {
				t.Fatalf("notice on the wrong Turn or with other text: %+v", entry)
			}
		}
	}
	if notices != 1 {
		t.Fatalf("%d skip notices, want 1", notices)
	}
	chunk, err := (&TranscriptService{Store: s.Store}).Tail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	window := NewTranscriptWindow(0)
	window.Reset(chunk)
	for _, block := range window.Blocks() {
		if block.Kind == BlockKindStatus && block.Name == BlockNameSavepointSkipped && block.TurnID == turn && block.Text == notice {
			return
		}
	}
	t.Fatal("message stream has no skip notice on the Turn")
}

// G1-09 (decision: skip and notify): with savepoints on, a workspace outside
// the bounds no longer refuses the send. The Turn runs, gets no savepoint and
// says why; review and undo stay unavailable for it.
func TestTurnChangesOutOfBoundsWorkspaceRunsWithoutASavepointAndSaysWhy(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		setup        func(t *testing.T, root, evidence string)
	}{
		{"symlink", "工作区包含符号链接：link", func(t *testing.T, root, _ string) {
			if err := os.Symlink("other", filepath.Join(root, "link")); err != nil {
				t.Fatal(err)
			}
		}},
		{"repository-without-git-access", "工作区是 Git 仓库，但未启用 Git 访问（设置 › 数据与存储）", func(t *testing.T, root, _ string) {
			if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"too-many-files", "工作区文件超过 4096 个", func(t *testing.T, root, _ string) {
			for i := range 4097 {
				path := filepath.Join(root, fmt.Sprintf("d%02d", i%40), fmt.Sprintf("f%04d", i))
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"file-over-20MiB", "文件超过 20 MiB：big.bin", func(t *testing.T, root, _ string) {
			sparseWorkspaceFile(t, filepath.Join(root, "big.bin"), 21<<20)
		}},
		{"total-over-128MiB", "工作区文件合计超过 128 MiB", func(t *testing.T, root, _ string) {
			for i := range 7 {
				sparseWorkspaceFile(t, filepath.Join(root, fmt.Sprintf("part-%d", i)), 19<<20)
			}
		}},
		{"storage-full", "保存点存储已满（最多 1024 个快照、1 GiB），旧保存点不会自动删除", func(t *testing.T, _, evidence string) {
			for i := range 1025 {
				if err := os.WriteFile(filepath.Join(evidence, "snapshots", fmt.Sprintf("retained-%04d", i)), []byte("retained"), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
				return os.WriteFile(filepath.Join(r.Workspace, "agent.txt"), []byte("the Turn really ran"), 0600)
			}}
			s, root := turnChangesFixture(t, e)
			c.setup(t, root, filepath.Join(s.DataDirectory, "turn-changes"))
			session := createChangeSession(t, s, root)
			start := startChangedTurn(t, s, session.ID, "run anyway")
			if e.calls.Load() != 1 {
				t.Fatal("the Turn did not run", e.calls.Load())
			}
			if data, _ := os.ReadFile(filepath.Join(root, "agent.txt")); string(data) != "the Turn really ran" {
				t.Fatal("engine effect missing", string(data))
			}
			detail, err := s.Store.Detail(t.Context(), session.ID)
			if err != nil || detail.Session.Status != engine.Succeeded {
				t.Fatal("skipped savepoint changed the Turn outcome", detail.Session.Status, err)
			}
			requireSkippedTurn(t, s, session.ID, start.TurnID, c.reason)
			// The next Turn in a now-ordinary workspace records again.
			if c.name == "symlink" {
				if err = os.Remove(filepath.Join(root, "link")); err != nil {
					t.Fatal(err)
				}
				next := startChangedTurn(t, s, session.ID, "recorded again")
				if v := reviewChanges(t, s, session.ID, next.TurnID); v.State != "ready" {
					t.Fatal("bounds back to normal but not recorded", v)
				}
			}
		})
	}
}

// A skipped Turn that waits continues without a savepoint; a recorded Turn
// whose workspace leaves the bounds while waiting, or by its own end, finishes
// successfully with an "unknown" record that cannot be undone.
func TestTurnChangesBoundsAfterAdmissionNeverFailTheTurn(t *testing.T) {
	t.Run("skipped-continuation", func(t *testing.T) {
		e := &turnChangesEngine{action: func(context.Context, engine.Request) error { return nil }}
		s, root := turnChangesFixture(t, e)
		if err := os.Symlink("other", filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		a := createChangeSession(t, s, root)
		if err := s.Store.SetDurableWaits(t.Context(), a.ID, true); err != nil {
			t.Fatal(err)
		}
		first := startChangedTurn(t, s, a.ID, "wait")
		before := reviewChanges(t, s, a.ID, first.TurnID)
		resumeChangedTurn(t, s, a.ID, first.TurnID)
		if e.calls.Load() != 2 {
			t.Fatal("continuation did not run", e.calls.Load())
		}
		if after := reviewChanges(t, s, a.ID, first.TurnID); after.Revision != before.Revision || after.State != "skipped" {
			t.Fatal("continuation rewrote a skipped record", after)
		}
		requireSkippedTurn(t, s, a.ID, first.TurnID, "工作区包含符号链接：link")
	})
	t.Run("leaves-bounds-while-waiting", func(t *testing.T) {
		e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
			return os.WriteFile(filepath.Join(r.Workspace, "file"), []byte(r.Prompt), 0600)
		}}
		s, root := turnChangesFixture(t, e)
		a := createChangeSession(t, s, root)
		if err := s.Store.SetDurableWaits(t.Context(), a.ID, true); err != nil {
			t.Fatal(err)
		}
		first := startChangedTurn(t, s, a.ID, "wait")
		if v := reviewChanges(t, s, a.ID, first.TurnID); v.State != "waiting" {
			t.Fatal(v)
		}
		if err := os.Symlink("file", filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		resumeChangedTurn(t, s, a.ID, first.TurnID) // fails the test if Done reports an error
		v := reviewChanges(t, s, a.ID, first.TurnID)
		if v.State != "unknown" || !strings.Contains(v.Problem, "工作区包含符号链接：link") || !strings.Contains(v.Problem, "不可撤销") {
			t.Fatal("bounds left while waiting not reported as unknown", v)
		}
		if err := s.Turns.UndoChanges(t.Context(), a.ID, first.TurnID, v.Revision); err == nil {
			t.Fatal("undo offered for an unknown record")
		}
	})
	t.Run("leaves-bounds-by-its-end", func(t *testing.T) {
		e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
			return os.Symlink("elsewhere", filepath.Join(r.Workspace, "made-by-agent"))
		}}
		s, root := turnChangesFixture(t, e)
		a := createChangeSession(t, s, root)
		start := startChangedTurn(t, s, a.ID, "make a link") // fails the test if Done reports an error
		v := reviewChanges(t, s, a.ID, start.TurnID)
		if v.State != "unknown" || v.Before == "" || !strings.Contains(v.Problem, "本轮结束时无法记录改动（工作区包含符号链接：made-by-agent）") {
			t.Fatal("end-of-Turn bound not kept as an inspect-only record", v)
		}
		if err := s.Turns.UndoChanges(t.Context(), a.ID, start.TurnID, v.Revision); err == nil {
			t.Fatal("undo offered for an unknown record")
		}
		detail, err := s.Store.Detail(t.Context(), a.ID)
		if err != nil || detail.Session.Status != engine.Succeeded {
			t.Fatal("end-of-Turn savepoint bound failed the Turn", detail.Session.Status, err)
		}
	})
}
