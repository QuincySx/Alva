// INPUT: Actual Turn JSON/CAS transactions and cold reopen after recording or undo claims
// OUTPUT: Independent evidence revisions, immutable baseline, crash-unknown/no-replay and final skipped-record/notice regressions
// POS: [L7 storage acceptance] No filesystem mutation or execution is authorized by stored evidence
package sqlite

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestTurnChangesCASAndColdUnknownPreserveTurnFacts(t *testing.T) {
	for _, phase := range []string{"recording", "undoing"} {
		t.Run(phase, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "product")
			s, err := Open(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			owner, err := s.CreateSession(t.Context(), "changes", t.TempDir(), target("a"))
			if err != nil {
				t.Fatal(err)
			}
			claim, err := s.BeginTurn(t.Context(), owner.ID, "real input")
			if err != nil {
				t.Fatal(err)
			}
			v, err := s.ReadTurnChanges(t.Context(), owner.ID, claim.Turn.ID)
			if err != nil || v.Revision != 0 {
				t.Fatal(v, err)
			}
			v.State, v.Scope, v.Before = "recording", "directory", "snapshot-"+strings.Repeat("a", 64)
			v, err = s.SaveTurnChanges(t.Context(), v)
			if err != nil {
				t.Fatal(err)
			}
			stale := v
			stale.Revision--
			if _, err = s.SaveTurnChanges(t.Context(), stale); err == nil {
				t.Fatal("stale CAS accepted")
			}
			changed := v
			changed.Before = "snapshot-" + strings.Repeat("b", 64)
			if _, err = s.SaveTurnChanges(t.Context(), changed); err == nil {
				t.Fatal("original baseline overwritten")
			}
			if phase == "undoing" {
				for _, event := range []engine.Event{{Kind: engine.SessionStarted, SessionID: "native-fixture"}, {Kind: engine.Completed, SessionID: "native-fixture", Outcome: engine.Succeeded}} {
					if err = s.Record(t.Context(), claim.Attempt.ID, event, false); err != nil {
						t.Fatal(err)
					}
				}
				if err = s.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
					t.Fatal(err)
				}
				v.State, v.After = "ready", "snapshot-"+strings.Repeat("c", 64)
				v, err = s.SaveTurnChanges(t.Context(), v)
				if err != nil {
					t.Fatal(err)
				}
				v.State = "undoing"
				v, err = s.SaveTurnChanges(t.Context(), v)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = Open(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := s.ReadTurnChanges(t.Context(), owner.ID, claim.Turn.ID)
			if err != nil || restored.State != "unknown" || restored.Before != v.Before || restored.Revision <= v.Revision {
				t.Fatal(restored, err)
			}
			restored.State = "ready"
			if _, err = s.SaveTurnChanges(t.Context(), restored); err == nil {
				t.Fatal("unknown receipt became reversible")
			}
			turn, err := s.BranchTurn(t.Context(), owner.ID, claim.Branch.ID)
			if err != nil || turn.Prompt != "real input" {
				t.Fatal(turn, err)
			}
			if phase == "undoing" && turn.Status != engine.Succeeded {
				t.Fatal("undo recovery rewrote model outcome", turn.Status)
			}
		})
	}
}

// G1-09: a skipped savepoint is the Turn's first and final record, keeps only
// its reason and appends exactly one notice to that Turn in the same write.
func TestTurnChangesSkippedIsFinalAndLeavesOneNotice(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	owner, err := s.CreateSession(t.Context(), "changes", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.BeginTurn(t.Context(), owner.ID, "real input")
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.ReadTurnChanges(t.Context(), owner.ID, claim.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	partial := v
	partial.State, partial.Problem, partial.Before = "skipped", "本轮未记录改动保存点：工作区文件超过 4096 个", "snapshot-"+strings.Repeat("a", 64)
	if _, err = s.SaveTurnChanges(t.Context(), partial); err == nil {
		t.Fatal("skipped record kept a snapshot")
	}
	v.State, v.Problem = "skipped", "本轮未记录改动保存点：工作区文件超过 4096 个"
	saved, err := s.SaveTurnChanges(t.Context(), v)
	if err != nil || saved.Revision != 1 {
		t.Fatal(saved, err)
	}
	for _, next := range []string{"recording", "unknown", "skipped"} {
		again := saved
		again.State = next
		if next != "skipped" {
			again.Problem, again.Scope, again.Before = "", "directory", "snapshot-"+strings.Repeat("b", 64)
		}
		if _, err = s.SaveTurnChanges(t.Context(), again); err == nil {
			t.Fatalf("skipped record changed to %s", next)
		}
	}
	history, err := s.History(t.Context(), owner.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	notices := 0
	for _, entry := range history {
		if entry.Timeline != nil && entry.Timeline.Kind == hub.TimelineTurnChangesSkipped {
			notices++
			if entry.TurnID != claim.Turn.ID || entry.AttemptID != claim.Attempt.ID || entry.Timeline.Text != v.Problem {
				t.Fatalf("notice not bound to its Turn: %+v", entry)
			}
		}
	}
	if notices != 1 {
		t.Fatalf("%d notices, want 1", notices)
	}
	if read, err := s.ReadTurnChanges(t.Context(), owner.ID, claim.Turn.ID); err != nil || read.State != "skipped" || read.Problem != v.Problem {
		t.Fatal(read, err)
	}
}
