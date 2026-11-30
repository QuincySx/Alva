// INPUT: testing, reflect, MyGo headless Tester and durable Hub service fixtures
// OUTPUT: Native Hub startup, batched FIFO dispatch, terminal ownership, sidebar freshness without changing page/cursor and no-outcome-before-first-Turn regressions
// POS: [L7 Hub product] No window launch, external model or subprocess execution
//go:build desktop

package hubdesktop

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/egoist/mygo/ui"
)

func fixture(t *testing.T) (*product.HubService, chan engine.Request) {
	t.Helper()
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(ctx, filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(ctx, filepath.Join(directory, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runtime := hub.New(store)
	t.Cleanup(func() { _ = runtime.Close(context.Background()) })
	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	service, err := product.NewHubService(store, runtime, repo, target, directory, true)
	if err != nil {
		t.Fatal(err)
	}
	service.Transcripts = &product.TranscriptService{Store: store}
	service.Traces = product.NewTraceService(store, service)
	// No adapter is needed: these tests must never execute a model.
	return service, make(chan engine.Request, 1)
}

func workspaceTestOpenConversationMenu(tester *ui.Tester) error {
	return tester.Click("Current conversation actions")
}

func workspaceTestMenu(tester *ui.Tester, label string) error {
	if err := workspaceTestOpenConversationMenu(tester); err != nil {
		return err
	}
	return tester.ChooseMenuItem(label)
}

func workspaceTestWorkbenchMenu(tester *ui.Tester, label string) error {
	if err := tester.Click("Workbench actions"); err != nil {
		return err
	}
	return tester.ChooseMenuItem(label)
}

func workspaceTestSettingsCategory(tester *ui.Tester, label string) error {
	if err := tester.Click("Open settings"); err != nil {
		return err
	}
	return tester.Click(label)
}

// Geometry and business-flow tests observe settled layout without changing the
// simulated system preferences. Motion tests build p.Build directly and advance
// the native renderer's clock instead.
func workspaceStaticView(p *NativePage) func(*ui.Context) {
	return func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}
}

func TestNativeHubHomeDoesNotCreateOrExecute(t *testing.T) {
	service, requests := fixture(t)
	page := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
	if !tester.HasText("今天，想完成什么？") || !tester.HasText("演示模式") || service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("startup executed or hid actual mode")
	}
	sessions, err := service.Store.ListSessions(context.Background(), 128)
	if err != nil || len(sessions) != 0 {
		t.Fatal("UI build created a session")
	}
}
func TestNativeHubUsesSharedComposerAndTruthfulStop(t *testing.T) {
	service, _ := fixture(t)
	session, err := service.Create(context.Background(), "native", "")
	if err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	page.selected = session.ID
	page.detail, err = service.Store.Detail(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	page.applyDetail()
	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
	if err = tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("draft only")
	tester.Key(0, ui.KeyEnter)
	if service.Runtime.HasActive() || page.model.Draft != "draft only\n" {
		t.Fatal("typing started execution")
	}
	page.detail.Session.Status = hub.Running
	page.model.Status = view.Stopping
	page.applyDetail()
	if page.model.Status != view.Stopping || page.model.ActiveRunID == "" {
		t.Fatal("poll falsely acknowledged cancellation")
	}
}

func TestSidebarUsesFreshSelectedStatusWithoutRepaging(t *testing.T) {
	service, requests := fixture(t)
	for _, test := range []struct {
		name          string
		status        engine.Outcome
		detailID      string
		listUpdated   int64
		detailUpdated int64
		want          engine.Outcome
	}{
		{"completed", engine.Succeeded, "selected", 10, 20, engine.Succeeded},
		{"failed", engine.Failed, "selected", 10, 20, engine.Failed},
		{"cancelled", engine.Cancelled, "selected", 10, 20, engine.Cancelled},
		{"interrupted", engine.Interrupted, "selected", 10, 20, engine.Interrupted},
		{"newer-list-stays-running", engine.Succeeded, "selected", 30, 20, hub.Running},
		{"foreign-detail-cannot-change-row", engine.Succeeded, "other", 10, 20, hub.Running},
	} {
		t.Run(test.name, func(t *testing.T) {
			page := NewNativePage(service)
			page.selected = "selected"
			page.sessions = []hub.Session{{ID: "selected", Title: "Selected conversation", Status: hub.Running, UpdatedAt: test.listUpdated}, {ID: "other", Title: "Other conversation", Status: engine.Failed, UpdatedAt: 9}}
			page.detail.Session = hub.Session{ID: test.detailID, Status: test.status, UpdatedAt: test.detailUpdated}
			page.sessionCursor = hub.SessionCursor{Updated: 42, ID: "retained-cursor"}
			page.sessionPage = hub.SessionPage{Sessions: page.sessions, Next: hub.SessionCursor{Updated: 9, ID: "other"}, HasMore: true}
			page.sessionBack = []hub.SessionCursor{{Updated: 60, ID: "previous-page"}}
			rows := append([]hub.Session(nil), page.sessions...)
			cursor, next := page.sessionCursor, page.sessionPage.Next
			back := append([]hub.SessionCursor(nil), page.sessionBack...)
			page.applyDetail()
			tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
			if !tester.HasText("Selected conversation · "+string(test.want)) || !tester.HasText("Other conversation · failed") {
				t.Fatal("sidebar contradicted the freshest selected session detail or changed another row")
			}
			if !reflect.DeepEqual(page.sessions, rows) || page.sessionCursor != cursor || page.sessionPage.Next != next || !reflect.DeepEqual(page.sessionBack, back) {
				t.Fatal("status rendering mutated page ordering/cursors or required a fresh query")
			}
			if service.Runtime.HasActive() || len(requests) != 0 {
				t.Fatal("status observation executed an engine")
			}
		})
	}
}

// G2-12: a task created without a Turn shows no outcome until it runs one.
func TestNewTaskWithoutTurnShowsNoStatus(t *testing.T) {
	service, requests := fixture(t)
	session, err := service.Create(t.Context(), "Fresh task", "")
	if err != nil {
		t.Fatal(err)
	}
	if session.Status != hub.NotStarted {
		t.Fatal("a session without a Turn claimed an outcome", session.Status)
	}
	page := NewNativePage(service)
	page.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
	page.refreshSessions()
	page.selectSession(session.ID)
	waitNativePage(t, tester, page, func() bool {
		return page.detail.Session.ID == session.ID && !page.chat.Busy && !page.sessionLoading && len(page.sessions) == 1
	})
	if label := page.sessionLabel(page.sessions[0]); label != "Fresh task" {
		t.Fatal("sidebar label shows an outcome for a fresh task", label)
	}
	if status := page.workspaceComposerStatus(); status != "" || tester.HasText("已完成") || page.model.Status != view.Idle {
		t.Fatal("composer shows an outcome for a fresh task", status, page.model.Status)
	}
	saveChatScreenshot(t, tester, "fx4-fresh-task-no-status.png")
	// After a finished Turn the outcome shows as before.
	claim, err := service.Store.BeginTurn(t.Context(), session.ID, "hello")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{{Kind: engine.SessionStarted, SessionID: "native-fresh"}, {Kind: engine.Message, SessionID: "native-fresh", ID: "a", Text: "hi"}, {Kind: engine.Completed, SessionID: "native-fresh", Outcome: engine.Succeeded}} {
		if err = service.Store.Record(t.Context(), claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = service.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
	page.loadTail()
	waitNativePage(t, tester, page, func() bool { return page.detail.Session.Status == engine.Succeeded && !page.chat.Busy })
	if label := page.sessionLabel(page.detail.Session); label != "Fresh task · completed" || page.workspaceComposerStatus() != "已完成" {
		t.Fatal("finished Turn lost its outcome", label, page.workspaceComposerStatus())
	}
	if len(requests) != 0 {
		t.Fatal("status observation executed an engine")
	}
}

func hasHeadlessUpdates(p *NativePage) bool {
	p.updatesMu.Lock()
	defer p.updatesMu.Unlock()
	return len(p.updates) > 0
}

// Take a single receipt so tests can delay it across a navigation or cancel.
func waitHeadlessUpdate(t *testing.T, p *NativePage, deadline <-chan time.Time, problem string) func() {
	t.Helper()
	for {
		p.updatesMu.Lock()
		if len(p.updates) > 0 {
			next := p.updates[0]
			p.updates[0] = nil
			p.updates = p.updates[1:]
			p.updatesMu.Unlock()
			return next
		}
		p.updatesMu.Unlock()
		select {
		case <-deadline:
			t.Fatal(problem)
		case <-time.After(time.Millisecond):
		}
	}
}

func TestHeadlessDispatchDrainsBatchInOrder(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	var applied []int
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 32; i++ {
			p.dispatch(func() {
				applied = append(applied, i)
				if i == 0 {
					p.dispatch(func() { applied = append(applied, 32) })
				}
			})
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("headless dispatch blocked before the next frame")
	}
	tester.Frame()
	if len(applied) != 32 {
		t.Fatalf("first frame applied %d updates", len(applied))
	}
	tester.Frame()
	if len(applied) != 33 {
		t.Fatalf("next frame left %d applied updates", len(applied))
	}
	for i, value := range applied {
		if i != value {
			t.Fatalf("update %d ran at position %d", value, i)
		}
	}
}
