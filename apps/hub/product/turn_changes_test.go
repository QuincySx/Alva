// INPUT: Real Runtime/workspace leases, private SQLite/native stores and a local file-writing engine fixture
// OUTPUT: End-to-end Turn review/undo, unsafe overlap/retention/wait-gap refusal, failed-baseline zero-execution and live recording switch regressions
// POS: [L7 acceptance] No external model, credentials or user workspace is used
package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/session"
)

type turnChangesEngine struct {
	calls  atomic.Int32
	action func(context.Context, engine.Request) error
}

func (e *turnChangesEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{ToolControl: true, Resume: true, Cancel: true, Streaming: true, DurableWaits: true}
}
func (e *turnChangesEngine) Cancel(context.Context, string) error { return nil }
func (e *turnChangesEngine) RespondPermission(context.Context, string, string, engine.PermissionDecision) error {
	return engine.ErrUnsupported
}
func (e *turnChangesEngine) Execute(ctx context.Context, r engine.Request, sink func(engine.Event) error) error {
	e.calls.Add(1)
	native := r.ResumeSession
	if native == "" {
		native = "fixture-" + r.OwnerID
	}
	if err := sink(engine.Event{Kind: engine.SessionStarted, SessionID: native}); err != nil {
		return err
	}
	if err := e.action(ctx, r); err != nil {
		return err
	}
	out := engine.Event{Kind: engine.Completed, SessionID: native, Outcome: engine.Succeeded}
	if r.Prompt == "wait" && r.WaitRevision == 0 {
		out.Outcome = engine.Waiting
		out.Wait = &engine.WaitCheckpoint{Revision: 1, Requests: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}
	}
	return sink(out)
}

func turnChangesFixture(t *testing.T, e *turnChangesEngine) (*HubService, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(t.Context(), filepath.Join(dir, "product"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err := session.Open(t.Context(), filepath.Join(dir, "native"))
	if err != nil {
		t.Fatal(err)
	}
	snapshots, err := worktree.NewTurnSnapshots(filepath.Join(dir, "turn-changes"), nil)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := NewTurnChangesService(store, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	runtime := hub.NewWithWaits(store, hub.WithTurnChangeRecorder(changes))
	if err = runtime.Register("changes", e); err != nil {
		t.Fatal(err)
	}
	s, err := NewHubService(store, runtime, repo, hub.Target{EngineID: "changes", ModelID: "local", ProviderID: "fixture", AccountSource: "test", BillingRoute: "no-billing"}, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	s.Changes = changes
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := runtime.Close(ctx); err != nil {
			t.Error(err)
		}
		if err := changes.Close(ctx); err != nil {
			t.Error(err)
		}
		_ = repo.Close()
		_ = store.Close()
	})
	return s, root
}
func startChangedTurn(t *testing.T, s *HubService, id, prompt string) TurnStart {
	t.Helper()
	start, err := s.Turns.Start(t.Context(), id, prompt)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-start.Done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("Turn did not finish")
	}
	return start
}
func createChangeSession(t *testing.T, s *HubService, root string) hub.Session {
	t.Helper()
	v, err := s.Create(t.Context(), "changes", root)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func reviewChanges(t *testing.T, s *HubService, id, turn string) hub.TurnChanges {
	t.Helper()
	v, err := s.Changes.Review(t.Context(), id, turn)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTurnChangesRuntimeReviewUndoRetainsDirtyInputAndHistory(t *testing.T) {
	e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
		return os.WriteFile(filepath.Join(r.Workspace, "file"), []byte("agent result"), 0600)
	}}
	s, root := turnChangesFixture(t, e)
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("user dirty baseline"), 0640); err != nil {
		t.Fatal(err)
	}
	c := createChangeSession(t, s, root)
	start := startChangedTurn(t, s, c.ID, "change")
	v := reviewChanges(t, s, c.ID, start.TurnID)
	if v.State != "ready" || len(v.Files) != 1 {
		t.Fatal(v)
	}
	page, err := s.Changes.File(t.Context(), c.ID, start.TurnID, v.Revision, "file", "before", 0)
	if err != nil || page.Text != "user dirty baseline" {
		t.Fatal(page, err)
	}
	history, err := s.Store.History(t.Context(), c.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Turns.UndoChanges(t.Context(), c.ID, start.TurnID, v.Revision-1); err == nil {
		t.Fatal("stale review admitted")
	}
	if err = os.WriteFile(filepath.Join(root, "file"), []byte("user later change"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.Turns.UndoChanges(t.Context(), c.ID, start.TurnID, v.Revision); err == nil {
		t.Fatal("later change overwritten")
	}
	if data, _ := os.ReadFile(filepath.Join(root, "file")); string(data) != "user later change" {
		t.Fatal(string(data))
	}
	if next := reviewChanges(t, s, c.ID, start.TurnID); next.Revision != v.Revision || next.State != "ready" {
		t.Fatal("preflight refusal mutated undo state", next)
	}
	if err = os.WriteFile(filepath.Join(root, "file"), []byte("agent result"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.Turns.UndoChanges(t.Context(), c.ID, start.TurnID, v.Revision); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "file")); string(data) != "user dirty baseline" {
		t.Fatal(string(data))
	}
	if next := reviewChanges(t, s, c.ID, start.TurnID); next.State != "undone" {
		t.Fatal(next)
	}
	if err = s.Turns.UndoChanges(t.Context(), c.ID, start.TurnID, v.Revision); err == nil {
		t.Fatal("undo replayed")
	}
	after, err := s.Store.History(t.Context(), c.ID, 0, 128)
	if err != nil || len(after) != len(history) || e.calls.Load() != 1 {
		t.Fatal("undo changed conversation or executed model", err, e.calls.Load())
	}
	if err = s.Store.DeleteSession(t.Context(), c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Changes.Review(t.Context(), c.ID, start.TurnID); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("deleted session evidence exposed", err)
	}
	if _, err = s.Changes.File(t.Context(), c.ID, start.TurnID, v.Revision, "file", "before", 0); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("deleted session bytes exposed", err)
	}
}

// A capture failure that is not a workspace bound (here the private evidence
// directory was replaced) still refuses the Turn before the engine runs.
func TestTurnChangesFailedBaselineNeverExecutes(t *testing.T) {
	e := &turnChangesEngine{action: func(context.Context, engine.Request) error { return nil }}
	s, root := turnChangesFixture(t, e)
	evidence := filepath.Join(s.DataDirectory, "turn-changes", "blobs")
	if err := os.RemoveAll(evidence); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(evidence, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := createChangeSession(t, s, root)
	start, err := s.Turns.Start(t.Context(), c.ID, "must not execute")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-start.Done:
		if err == nil {
			t.Fatal("bad baseline reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("baseline failure stuck")
	}
	if e.calls.Load() != 0 {
		t.Fatal("engine ran without baseline")
	}
	if v := reviewChanges(t, s, c.ID, start.TurnID); v.Revision != 0 {
		t.Fatal(v)
	}
}

func TestTurnChangesRetainedPhysicalLeaseTaintsNextExecution(t *testing.T) {
	retained := make(chan func(), 1)
	e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
		if r.Prompt == "retain" {
			drop, err := r.RetainWorkspace()
			if err != nil {
				return err
			}
			retained <- drop
		}
		return os.WriteFile(filepath.Join(r.Workspace, "file"), []byte(r.Prompt), 0600)
	}}
	s, root := turnChangesFixture(t, e)
	a, b := createChangeSession(t, s, root), createChangeSession(t, s, root)
	first := startChangedTurn(t, s, a.ID, "retain")
	drop := <-retained
	defer drop()
	if v := reviewChanges(t, s, a.ID, first.TurnID); v.State != "unknown" {
		t.Fatal(v)
	}
	second := startChangedTurn(t, s, b.ID, "overlaps retained writer")
	v := reviewChanges(t, s, b.ID, second.TurnID)
	if v.State != "unknown" {
		t.Fatal("old physical writer was treated as settled", v)
	}
	if err := s.Turns.UndoChanges(t.Context(), b.ID, second.TurnID, v.Revision); err == nil {
		t.Fatal("overlap undo admitted")
	}
	drop()
	third := startChangedTurn(t, s, b.ID, "after actual reap")
	if v := reviewChanges(t, s, b.ID, third.TurnID); v.State != "ready" {
		t.Fatal("released resource permanently tainted unrelated Turn", v)
	}
}

func TestTurnChangesOverlappingLiveSessionsCannotUndo(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	e := &turnChangesEngine{action: func(ctx context.Context, r engine.Request) error {
		if r.Prompt == "first" {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return os.WriteFile(filepath.Join(r.Workspace, "file"), []byte(r.Prompt), 0600)
	}}
	s, root := turnChangesFixture(t, e)
	a, b := createChangeSession(t, s, root), createChangeSession(t, s, root)
	first, err := s.Turns.Start(t.Context(), a.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first not started")
	}
	second := startChangedTurn(t, s, b.ID, "second")
	close(release)
	select {
	case err = <-first.Done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("overlap deadlock")
	}
	for _, pair := range []struct{ id, turn string }{{a.ID, first.TurnID}, {b.ID, second.TurnID}} {
		if v := reviewChanges(t, s, pair.id, pair.turn); v.State != "unknown" {
			t.Fatal(v)
		}
	}
}

func TestTurnChangesWaitingGapCannotEraseInterveningEdits(t *testing.T) {
	for _, mode := range []string{"user", "other-turn"} {
		t.Run(mode, func(t *testing.T) {
			e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
				text := r.Prompt
				if r.WaitRevision != 0 {
					text = "resumed"
				}
				return os.WriteFile(filepath.Join(r.Workspace, "file"), []byte(text), 0600)
			}}
			s, root := turnChangesFixture(t, e)
			a := createChangeSession(t, s, root)
			if err := s.Store.SetDurableWaits(t.Context(), a.ID, true); err != nil {
				t.Fatal(err)
			}
			first := startChangedTurn(t, s, a.ID, "wait")
			original := reviewChanges(t, s, a.ID, first.TurnID)
			if original.State != "waiting" {
				t.Fatal(original)
			}
			if mode == "user" {
				if err := os.WriteFile(filepath.Join(root, "file"), []byte("operator during pause"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				b := createChangeSession(t, s, root)
				_ = startChangedTurn(t, s, b.ID, "other during pause")
			}
			detail, err := s.Store.Detail(t.Context(), a.ID)
			if err != nil {
				t.Fatal(err)
			}
			branch, err := ActiveBranch(detail)
			if err != nil {
				t.Fatal(err)
			}
			_, _, done, err := s.Runtime.ResumeWaitOwned(t.Context(), a.ID, branch.ID, first.TurnID, 1)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err = <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("resume stuck")
			}
			v := reviewChanges(t, s, a.ID, first.TurnID)
			if v.State != "unknown" || v.Before != original.Before {
				t.Fatal("pause-gap edit became undoable", v)
			}
		})
	}
}

func resumeChangedTurn(t *testing.T, s *HubService, id, turn string) {
	t.Helper()
	detail, err := s.Store.Detail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	_, _, done, err := s.Runtime.ResumeWaitOwned(t.Context(), id, branch.ID, turn, 1)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resume stuck")
	}
}

// The settings switch changes recording live: only Turns admitted while it is
// on get a record, a Turn switched on mid-wait gets none (no partial claim) and
// a Turn already being recorded finishes its record after it is switched off.
func TestTurnChangesRecordingSwitchOnlyRecordsWholeTurns(t *testing.T) {
	e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
		text := r.Prompt
		if r.WaitRevision != 0 {
			text = "resumed"
		}
		return os.WriteFile(filepath.Join(r.Workspace, "file"), []byte(text), 0600)
	}}
	s, root := turnChangesFixture(t, e)
	a := createChangeSession(t, s, root)
	if err := s.Store.SetDurableWaits(t.Context(), a.ID, true); err != nil {
		t.Fatal(err)
	}
	s.Changes.SetRecording(false)
	if s.Changes.Recording() {
		t.Fatal("switch ignored")
	}
	off := startChangedTurn(t, s, a.ID, "while off")
	if v := reviewChanges(t, s, a.ID, off.TurnID); v.Revision != 0 {
		t.Fatal("recorded while off", v)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "file")); string(data) != "while off" {
		t.Fatal("Turn did not run while recording was off", string(data))
	}
	waitedOff := startChangedTurn(t, s, a.ID, "wait")
	s.Changes.SetRecording(true)
	resumeChangedTurn(t, s, a.ID, waitedOff.TurnID)
	if v := reviewChanges(t, s, a.ID, waitedOff.TurnID); v.Revision != 0 {
		t.Fatal("a Turn switched on while waiting claimed a partial record", v)
	}
	on := startChangedTurn(t, s, a.ID, "while on")
	if v := reviewChanges(t, s, a.ID, on.TurnID); v.State != "ready" || len(v.Files) != 1 {
		t.Fatal("not recorded after switching on", v)
	}
	waitedOn := startChangedTurn(t, s, a.ID, "wait")
	if v := reviewChanges(t, s, a.ID, waitedOn.TurnID); v.State != "waiting" {
		t.Fatal(v)
	}
	s.Changes.SetRecording(false)
	resumeChangedTurn(t, s, a.ID, waitedOn.TurnID)
	if v := reviewChanges(t, s, a.ID, waitedOn.TurnID); v.State != "ready" || len(v.Files) != 1 {
		t.Fatal("switching off stranded a started record", v)
	}
}

type foreignTurnChangeStore struct {
	hub.TurnChangesStore
	value hub.TurnChanges
}

func (f foreignTurnChangeStore) ReadTurnChanges(context.Context, string, string) (hub.TurnChanges, error) {
	return f.value, nil
}
func TestTurnChangesRejectsForeignProviderReceipts(t *testing.T) {
	e := &turnChangesEngine{action: func(_ context.Context, r engine.Request) error {
		return os.WriteFile(filepath.Join(r.Workspace, "file"), []byte("result"), 0600)
	}}
	s, root := turnChangesFixture(t, e)
	a := createChangeSession(t, s, root)
	first := startChangedTurn(t, s, a.ID, "first")
	otherRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := createChangeSession(t, s, otherRoot)
	second := startChangedTurn(t, s, b.ID, "second")
	original := reviewChanges(t, s, a.ID, first.TurnID)
	foreign := reviewChanges(t, s, b.ID, second.TurnID)
	real := s.Changes.store
	wrongWorkspace := original
	wrongWorkspace.Workspace = foreign.Workspace
	for _, value := range []hub.TurnChanges{foreign, wrongWorkspace} {
		s.Changes.store = foreignTurnChangeStore{real, value}
		if _, err = s.Changes.Review(t.Context(), a.ID, first.TurnID); err == nil {
			t.Fatal("foreign review receipt accepted")
		}
		if _, err = s.Changes.File(t.Context(), a.ID, first.TurnID, value.Revision, "file", "after", 0); err == nil {
			t.Fatal("foreign file receipt accepted")
		}
		if err = s.Turns.UndoChanges(t.Context(), a.ID, first.TurnID, value.Revision); err == nil {
			t.Fatal("foreign undo receipt accepted")
		}
	}
	s.Changes.store = real
	for _, path := range []string{root, otherRoot} {
		if data, _ := os.ReadFile(filepath.Join(path, "file")); string(data) != "result" {
			t.Fatal("foreign receipt mutated workspace")
		}
	}
}
