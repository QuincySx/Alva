// INPUT: Real SQLite change receipts, private file snapshots and actual Kit Dialog/Button controls
// OUTPUT: Message entry, bounded before/after review, explicit confirmation and stale-file refusal regressions
// POS: [L7 UI acceptance] Headless control behavior only; no real model, account or user data
//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func turnChangesUIFixture(t *testing.T) (*NativePage, *ui.Tester, hub.Claim, string) {
	t.Helper()
	s := durableWorkspaceService(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files, err := worktree.NewTurnSnapshots(filepath.Join(t.TempDir(), "evidence"), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Changes, err = product.NewTurnChangesService(s.Store.(hub.TurnChangesStore), files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Changes.Close(context.Background()) })
	if err = os.WriteFile(filepath.Join(root, "file.txt"), []byte("user baseline"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := s.Create(t.Context(), "change review", root)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.Store.BeginTurn(t.Context(), c.ID, "please change this file")
	if err != nil {
		t.Fatal(err)
	}
	recording, err := s.Changes.BeginTurnChanges(t.Context(), claim)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "file.txt"), []byte("agent result"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{{Kind: engine.SessionStarted, SessionID: "native-ui-fixture"}, {Kind: engine.Message, SessionID: "native-ui-fixture", ID: "reply", Text: "文件已修改。"}, {Kind: engine.Completed, SessionID: "native-ui-fixture", Outcome: engine.Succeeded}} {
		if err = s.Store.Record(t.Context(), claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = recording.FinishTurnChanges(t.Context(), true, false); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := workspaceShellTester(p, 1240, 850)
	p.selectSession(c.ID)
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == c.ID && !p.busy && len(p.transcriptRows) > 0 })
	return p, tester, claim, root
}

func TestWorkspaceTurnChangesReviewAndConfirmedUndo(t *testing.T) {
	p, tester, claim, root := turnChangesUIFixture(t)
	if err := tester.Click("Review Turn changes " + claim.Turn.ID); err != nil {
		t.Fatal("message review action missing", err)
	}
	waitWorkspace(t, p, tester, func() bool { return p.turnChanges.open && !p.turnChanges.busy && p.turnChanges.value.Revision > 0 })
	if _, ok := tester.Find("Turn changes dialog"); !ok {
		t.Fatal("shared dialog missing")
	}
	if err := tester.Click("Review changed file file.txt"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.turnChanges.busy && p.turnChanges.page.Text == "agent result" })
	if err := tester.Click("Turn file before"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.turnChanges.busy && p.turnChanges.page.Text == "user baseline" })
	kittest.Screenshot(t, tester, "turn-changes-before")
	if _, ok := tester.Find("Confirm undo Turn changes"); ok {
		t.Fatal("destructive confirm shown before review")
	}
	if err := tester.Click("Review undo Turn changes"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if data, _ := os.ReadFile(filepath.Join(root, "file.txt")); string(data) != "agent result" {
		t.Fatal("review mutated files")
	}
	if err := tester.Click("Confirm undo Turn changes"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.busy && !p.turnChanges.busy && p.turnChanges.value.State == "undone" })
	if data, _ := os.ReadFile(filepath.Join(root, "file.txt")); string(data) != "user baseline" {
		t.Fatal("UI did not restore exact baseline")
	}
}

func TestWorkspaceTurnChangesStaleFileShowsRefusalAndRetainsReview(t *testing.T) {
	p, tester, claim, root := turnChangesUIFixture(t)
	p.openTurnChanges(claim.Turn.ID)
	waitWorkspace(t, p, tester, func() bool { return !p.turnChanges.busy && p.turnChanges.value.Revision > 0 })
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("operator later edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Review undo Turn changes"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Confirm undo Turn changes"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.busy && !p.turnChanges.busy && p.turnChanges.problem != "" })
	if !p.turnChanges.open || p.turnChanges.value.State != "ready" {
		t.Fatal("refusal lost original review")
	}
	if data, _ := os.ReadFile(filepath.Join(root, "file.txt")); string(data) != "operator later edit" {
		t.Fatal("stale UI overwrote user change")
	}
}
