package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/session"
)

type fakeArtifactFeedbackEvent struct {
	Seq         uint64
	ArtifactID  string
	Choices     map[string]string
	SummaryNote string
	Envelope    string
}

type fakeArtifactFeedbackDriver struct {
	mu      sync.Mutex
	events  map[string][]fakeArtifactFeedbackEvent
	states  map[string]ArtifactWaiterState
	onSave  func(artifactID string, seq uint64)
}

func newFakeArtifactFeedbackDriver() *fakeArtifactFeedbackDriver {
	return &fakeArtifactFeedbackDriver{
		events: make(map[string][]fakeArtifactFeedbackEvent),
		states: make(map[string]ArtifactWaiterState),
	}
}

func (d *fakeArtifactFeedbackDriver) ValidateArtifactID(artifactID string) error {
	if strings.TrimSpace(artifactID) == "" || strings.Contains(artifactID, "/") {
		return errors.New("invalid artifact id")
	}
	return nil
}

func (d *fakeArtifactFeedbackDriver) SaveFeedbackEnvelope(_ string, req ArtifactFeedbackSubmitRequest) (uint64, string, error) {
	d.mu.Lock()
	list := d.events[req.ArtifactID]
	seq := uint64(len(list) + 1)
	payload, _ := json.Marshal(map[string]any{
		"schema":       "artideck.feedback.v2",
		"artifact_id":  req.ArtifactID,
		"seq":          seq,
		"choices":      req.Choices,
		"summary_note": req.SummaryNote,
	})
	ev := fakeArtifactFeedbackEvent{
		Seq:         seq,
		ArtifactID:  req.ArtifactID,
		Choices:     req.Choices,
		SummaryNote: req.SummaryNote,
		Envelope:    string(payload),
	}
	d.events[req.ArtifactID] = append(list, ev)
	hook := d.onSave
	d.mu.Unlock()
	if hook != nil {
		hook(req.ArtifactID, seq)
	}
	return seq, ev.Envelope, nil
}

func (d *fakeArtifactFeedbackDriver) LoadFeedbackEnvelope(_, artifactID string, seq uint64) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, ev := range d.events[artifactID] {
		if ev.Seq == seq {
			return ev.Envelope, nil
		}
	}
	return "", fmt.Errorf("feedback event seq %d not found for artifact %q", seq, artifactID)
}

func (d *fakeArtifactFeedbackDriver) ReadWaiterState(_, artifactID string) (ArtifactWaiterState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.states[artifactID], nil
}

func (d *fakeArtifactFeedbackDriver) setState(artifactID string, st ArtifactWaiterState) {
	d.mu.Lock()
	d.states[artifactID] = st
	d.mu.Unlock()
}

func (d *fakeArtifactFeedbackDriver) listEvents(artifactID string) []fakeArtifactFeedbackEvent {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]fakeArtifactFeedbackEvent(nil), d.events[artifactID]...)
}

func artifactSubmissionFixtureWithEngine(t *testing.T, eng engine.Runtime) (*HubService, hub.Session, string, *fakeArtifactFeedbackDriver) {
	t.Helper()
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "hub")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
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
	rt := hub.NewWithWaits(store)
	t.Cleanup(func() {
		closing, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Close(closing)
	})
	if err := rt.Register("stub", eng); err != nil {
		t.Fatal(err)
	}
	driver := newFakeArtifactFeedbackDriver()
	target := hub.Target{EngineID: "stub", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	service, err := NewHubServiceWithDependencies(HubServiceDependencies{
		Store:            store,
		Runtime:          rt,
		Repository:       repo,
		DefaultTarget:    target,
		DataDirectory:    directory,
		Demo:             true,
		ArtifactFeedback: driver,
	})
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(ctx, "artifact-test", workspace)
	if err != nil {
		t.Fatal(err)
	}
	return service, created, workspace, driver
}

func artifactSubmissionFixture(t *testing.T, stub *stubEngine) (*HubService, hub.Session, string, *fakeArtifactFeedbackDriver) {
	t.Helper()
	return artifactSubmissionFixtureWithEngine(t, stub)
}

func TestSubmitArtifactFeedbackUnsupportedWithoutDriver(t *testing.T) {
	stub := &stubEngine{caps: engine.Capabilities{Interjection: true}, started: make(chan string, 2), outcome: engine.Succeeded}
	svc, sess, _, _ := artifactSubmissionFixture(t, stub)
	svc.ArtifactFeedback = nil
	_, err := svc.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:  sess.ID,
		ArtifactID: "arch-choice",
	})
	if !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("expected engine.ErrUnsupported when driver is nil, got %v", err)
	}
}

func TestSubmitArtifactFeedbackRoutesToWaiterWithoutDuplicateTurn(t *testing.T) {
	stub := &stubEngine{
		caps:    engine.Capabilities{Interjection: true},
		started: make(chan string, 4),
		outcome: engine.Succeeded,
	}
	svc, sess, _, driver := artifactSubmissionFixture(t, stub)

	// Register an active non-expired waiter lease that asynchronously acks once feedback saves.
	driver.setState("arch-choice", ArtifactWaiterState{
		HasWaiter:    true,
		WaiterMinSeq: 1,
		WaiterExpiry: time.Now().UTC().Add(5 * time.Second),
	})
	driver.onSave = func(artifactID string, seq uint64) {
		go func() {
			time.Sleep(20 * time.Millisecond)
			driver.setState(artifactID, ArtifactWaiterState{
				DeliveredSeq: seq,
				AckedSeq:     seq,
			})
		}()
	}

	res, err := svc.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:   sess.ID,
		ArtifactID:  "arch-choice",
		Choices:     map[string]string{"g1": "opt-b"},
		SummaryNote: "Go with clean layout",
	})
	if err != nil {
		t.Fatalf("SubmitArtifactFeedback: %v", err)
	}
	if res.Routed != "waiter" || !res.Acked || res.Seq != 1 {
		t.Fatalf("expected waiter route with ack, got %+v", res)
	}

	// Confirm ZERO duplicate Alva Turns were started.
	stub.mu.Lock()
	execCount := stub.executed
	stub.mu.Unlock()
	if execCount != 0 {
		t.Fatalf("expected 0 Turns when active waiter handled feedback, got %d", execCount)
	}
}

func TestSubmitArtifactFeedbackIdleTurnAndEnvelopeSafety(t *testing.T) {
	stub := &stubEngine{
		caps:    engine.Capabilities{Interjection: true},
		started: make(chan string, 4),
		outcome: engine.Succeeded,
	}
	svc, sess, _, _ := artifactSubmissionFixture(t, stub)

	res, err := svc.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:   sess.ID,
		ArtifactID:  "arch-choice",
		Choices:     map[string]string{"g1": "opt-a"},
		SummaryNote: "Prefer compact card",
	})
	if err != nil {
		t.Fatalf("SubmitArtifactFeedback idle: %v", err)
	}
	if res.Routed != "turn" || res.TurnID == "" || res.Seq != 1 {
		t.Fatalf("expected idle turn route, got %+v", res)
	}

	select {
	case got := <-stub.started:
		if !strings.Contains(got, `"schema":"artideck.feedback.v2"`) && !strings.Contains(got, `"schema": "artideck.feedback.v2"`) {
			t.Fatalf("expected artideck.feedback.v2 envelope in prompt, got:\n%s", got)
		}
		if !strings.Contains(got, "opt-a") || !strings.Contains(got, "Prefer compact card") {
			t.Fatalf("expected choice ID and user note in envelope, got:\n%s", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("idle turn did not start")
	}
	settled(t, svc, sess.ID)
}

func TestSubmitArtifactFeedbackRunningInterjectAndQueueFallback(t *testing.T) {
	// Case A: Engine supports Interjection.
	stubInterject := &stubEngine{
		caps:    engine.Capabilities{Interjection: true},
		started: make(chan string, 4),
		gate:    make(chan struct{}),
		outcome: engine.Succeeded,
		deliver: true,
	}
	svcA, sessA, _, _ := artifactSubmissionFixture(t, stubInterject)
	if _, err := svcA.Submit(t.Context(), sessA.ID, "first turn", nil); err != nil {
		t.Fatal(err)
	}
	waitPrompt(t, stubInterject, "first turn")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, can := svcA.Runtime.CanInterject(sessA.ID); can {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	resA, err := svcA.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:  sessA.ID,
		ArtifactID: "arch-choice",
		Choices:    map[string]string{"g1": "opt-b"},
	})
	if err != nil {
		t.Fatalf("SubmitArtifactFeedback interject: %v", err)
	}
	if resA.Routed != "interject" || resA.ExecutionID == "" {
		t.Fatalf("expected interject route, got %+v", resA)
	}
	stubInterject.gate <- struct{}{}
	settled(t, svcA, sessA.ID)

	// Case B: Engine does NOT support Interjection -> falls back to durable Queue.
	stubQueue := &stubEngine{
		caps:    engine.Capabilities{Interjection: false},
		started: make(chan string, 4),
		gate:    make(chan struct{}),
		outcome: engine.Succeeded,
	}
	svcB, sessB, _, _ := artifactSubmissionFixture(t, stubQueue)
	if _, err := svcB.Submit(t.Context(), sessB.ID, "first turn", nil); err != nil {
		t.Fatal(err)
	}
	waitPrompt(t, stubQueue, "first turn")

	resB, err := svcB.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:  sessB.ID,
		ArtifactID: "arch-choice",
		Choices:    map[string]string{"g1": "opt-b"},
	})
	if err != nil {
		t.Fatalf("SubmitArtifactFeedback queue fallback: %v", err)
	}
	if resB.Routed != "queued" || resB.InputID == "" {
		t.Fatalf("expected queued fallback route, got %+v", resB)
	}
	close(stubQueue.gate)
	settled(t, svcB, sessB.ID)
}

type waitingStubEngine struct {
	started chan string
}

func (w *waitingStubEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{DurableWaits: true}
}
func (w *waitingStubEngine) Cancel(context.Context, string) error {
	return nil
}
func (w *waitingStubEngine) RespondPermission(context.Context, string, string, engine.PermissionDecision) error {
	return engine.ErrUnsupported
}
func (w *waitingStubEngine) Execute(_ context.Context, req engine.Request, sink func(engine.Event) error) error {
	if err := sink(engine.Event{Kind: engine.SessionStarted, SessionID: "wait-native-1"}); err != nil {
		return err
	}
	w.started <- req.Prompt
	return sink(engine.Event{
		Kind:      engine.Completed,
		SessionID: "wait-native-1",
		Outcome:   engine.Waiting,
		Wait:      &engine.WaitCheckpoint{Revision: 1, Requests: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()},
	})
}

func TestSubmitArtifactFeedbackBlockedWaitDoesNotBypass(t *testing.T) {
	eng := &waitingStubEngine{started: make(chan string, 4)}
	svc, sess, _, driver := artifactSubmissionFixtureWithEngine(t, eng)

	if _, err := svc.Submit(t.Context(), sess.ID, "park for wait", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-eng.started:
	case <-time.After(3 * time.Second):
		t.Fatal("waiting stub never started")
	}
	if status := settled(t, svc, sess.ID); status != engine.Waiting {
		t.Fatalf("expected session in Waiting status, got %q", status)
	}

	res, err := svc.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:   sess.ID,
		ArtifactID:  "arch-choice",
		Choices:     map[string]string{"g1": "opt-b"},
		SummaryNote: "Saved while waiting",
	})
	if err != nil {
		t.Fatalf("SubmitArtifactFeedback while waiting: %v", err)
	}
	if res.Routed != "published_but_unsent" || res.Seq != 1 {
		t.Fatalf("expected published_but_unsent on waiting session, got %+v", res)
	}
	events := driver.listEvents("arch-choice")
	if len(events) != 1 || events[0].SummaryNote != "Saved while waiting" {
		t.Fatalf("expected feedback durably persisted, got %+v", events)
	}
}

func TestSubmitArtifactFeedbackFastAckedSeqPreventsDoubleDelivery(t *testing.T) {
	stub := &stubEngine{
		caps:    engine.Capabilities{Interjection: true},
		started: make(chan string, 4),
		outcome: engine.Succeeded,
	}
	svc, sess, workspace, driver := artifactSubmissionFixture(t, stub)

	seq1, _, err := driver.SaveFeedbackEnvelope(workspace, ArtifactFeedbackSubmitRequest{
		ArtifactID:  "arch-choice",
		Choices:     map[string]string{"g1": "opt-b"},
		SummaryNote: "Already acked",
	})
	if err != nil {
		t.Fatal(err)
	}
	driver.setState("arch-choice", ArtifactWaiterState{DeliveredSeq: seq1, AckedSeq: seq1})

	res, err := svc.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:  sess.ID,
		ArtifactID: "arch-choice",
		Seq:        seq1,
	})
	if err != nil {
		t.Fatalf("SubmitArtifactFeedback fast-acked: %v", err)
	}
	if res.Routed != "waiter" || !res.Acked || res.Seq != seq1 {
		t.Fatalf("expected waiter ack route without double-send, got %+v", res)
	}
	stub.mu.Lock()
	execCount := stub.executed
	stub.mu.Unlock()
	if execCount != 0 {
		t.Fatalf("expected 0 duplicate Turns for already-acked seq, got %d", execCount)
	}

	// Also verify auto_ack=false waiter wakeup (DeliveredSeq >= seq, AckedSeq < seq, lease cleared) prevents double-delivery.
	seq2, _, err := driver.SaveFeedbackEnvelope(workspace, ArtifactFeedbackSubmitRequest{
		ArtifactID:  "arch-choice",
		Choices:     map[string]string{"g1": "opt-a"},
		SummaryNote: "Delivered without auto-ack",
	})
	if err != nil {
		t.Fatal(err)
	}
	driver.setState("arch-choice", ArtifactWaiterState{DeliveredSeq: seq2, AckedSeq: seq1})

	res2, err := svc.SubmitArtifactFeedback(t.Context(), ArtifactFeedbackSubmitRequest{
		SessionID:  sess.ID,
		ArtifactID: "arch-choice",
		Seq:        seq2,
	})
	if err != nil {
		t.Fatalf("SubmitArtifactFeedback delivered-unacked: %v", err)
	}
	if res2.Routed != "waiter" || res2.Seq != seq2 {
		t.Fatalf("expected waiter route for DeliveredSeq >= seq, got %+v", res2)
	}
	stub.mu.Lock()
	execCount2 := stub.executed
	stub.mu.Unlock()
	if execCount2 != 0 {
		t.Fatalf("expected 0 duplicate Turns for auto_ack=false delivered seq, got %d", execCount2)
	}
}
