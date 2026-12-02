// INPUT: Actual Team/Turn handoff transaction and headless MyGo explicit read controls
// OUTPUT: Exact durable snapshot display with no Worker-body transfer, execution or foreign-session grant
// POS: [L7 Hub product] UI evidence reading is independent of running/restoring an engine
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func TestNativeHandoffEvidenceReadsExactSavedTeamIndexOnly(t *testing.T) {
	service, requests := fixture(t)
	ctx := context.Background()
	lead, err := service.Create(ctx, "handoff", "")
	if err != nil {
		t.Fatal(err)
	}
	team, err := service.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := service.AddWorker(ctx, lead.ID, team.Team.ID, "Worker", service.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, worker.ID, "PRIVATE WORKER SCOPE not a handoff body", nil); err != nil {
		t.Fatal(err)
	}
	claim, err := service.Store.BeginTurn(ctx, lead.ID, "ordinary local fixture admission")
	if err != nil {
		t.Fatal(err)
	}
	if claim.Handoff == nil {
		t.Fatal("actual Team snapshot was not persisted")
	}
	p := NewNativePage(service)
	p.selected = lead.ID
	p.detail, err = service.Store.Detail(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := service.Transcripts.Tail(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.transcript.Reset(chunk)
	p.projectTranscript()
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1500, 1600)
	if err = workspaceTestMenu(tester, "交接记录"); err != nil {
		t.Fatal(err)
	}
	if p.handoffs == nil || p.handoffs.id != "" || p.pane != "" {
		t.Fatal("opening handoff page implicitly read detail")
	}
	if err = tester.Click("Read handoff " + claim.Handoff.ID); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return p.handoffs != nil && (p.handoffs.value != nil || p.handoffs.problem != "") })
	if err = tester.Click("原始记录"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if p.handoffs.problem != "" || !tester.HasText(p.handoffs.raw) || !strings.Contains(p.handoffs.raw, team.Team.ID) || strings.Contains(p.handoffs.raw, "PRIVATE WORKER SCOPE") {
		t.Fatal("wrong exact snapshot", p.handoffs.problem, p.handoffs.raw)
	}
	if err = tester.Click("返回记录列表"); err != nil {
		t.Fatal(err)
	}
	if _, found := tester.Find("Read handoff " + claim.Handoff.ID); !found {
		t.Fatal("detail did not return to the record list")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.handoffs != nil || p.pane != "" || p.selected != lead.ID {
		t.Fatal("Escape did not return to the original conversation")
	}
	other, err := service.Create(ctx, "foreign", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Store.ReadHandoff(ctx, other.ID, claim.Handoff.ID); err == nil {
		t.Fatal("foreign handoff exposed")
	}
	if service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("handoff evidence started/restored engine")
	}
}

type delayedHandoffStore struct {
	product.ServiceStore
	started chan context.Context
	release chan struct{}
}

func (s *delayedHandoffStore) ReadHandoff(ctx context.Context, session, id string) (*hub.Handoff, error) {
	s.started <- ctx
	<-s.release
	return &hub.Handoff{ID: id, SessionID: session}, nil
}

func TestHandoffDialogClosePreservesReadingPositionAndDiscardsPendingDetail(t *testing.T) {
	var reply strings.Builder
	for i := range 75 {
		fmt.Fprintf(&reply, "段落 %d。\n\n", i)
	}
	p, tester := tablePage(t, reply.String(), false, 1000, 680)
	delayed := &delayedHandoffStore{ServiceStore: p.Service.Store, started: make(chan context.Context, 1), release: make(chan struct{})}
	p.Service.Store = delayed
	// Scroll away from the end before opening the record.
	tester.Scroll(650, 280, 0, -220)
	tester.Frame()
	if p.chat.AtEnd() {
		t.Fatal("expected to be reading above the end")
	}
	p.model.Draft = "还没发出的草稿"
	tester.Frame()
	var marker string
	for i := range 75 {
		label := fmt.Sprintf("段落 %d。", i)
		if r, found := tester.Find(label); found && r.H > 8 && r.Y > 130 {
			marker = label
			break
		}
	}
	more, ok := tester.Find(marker)
	if !ok || marker == "" {
		t.Fatal("missing conversation scroll marker")
	}
	p.openHandoffs("blocked-read")
	tester.Frame()
	var read context.Context
	select {
	case read = <-delayed.started:
	case <-time.After(3 * time.Second):
		close(delayed.release)
		t.Fatal("read did not start")
	}
	// A late successful response must never populate a newly opened dialog.
	if err := tester.Click("关闭"); err != nil {
		close(delayed.release)
		t.Fatal(err)
	}
	if read.Err() != context.Canceled {
		close(delayed.release)
		t.Fatal("dismiss did not cancel the pending read")
	}
	p.openHandoffs("")
	close(delayed.release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		p.updatesMu.Lock()
		queued := len(p.updates) > 0
		p.updatesMu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing delayed UI callback")
		}
		time.Sleep(time.Millisecond)
	}
	tester.Frame()
	if p.handoffs == nil || p.handoffs.value != nil || p.handoffs.problem != "" {
		t.Fatal("late handoff read replaced the record list")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	after, ok := tester.Find(marker)
	if !ok || more != after || p.chat.AtEnd() || p.model.Draft != "还没发出的草稿" || p.handoffs != nil {
		t.Fatal("dismiss lost the draft or reading position")
	}
}
