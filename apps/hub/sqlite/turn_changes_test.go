// INPUT: Actual Turn JSON/CAS transactions and cold reopen after recording or undo claims
// OUTPUT: Independent evidence revisions, immutable baseline and crash-unknown/no-replay regressions
// POS: [L7 storage acceptance] No filesystem mutation or execution is authorized by stored evidence
package sqlite

import (
	"path/filepath"
	"strings"
	"testing"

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
