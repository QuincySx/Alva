package hub_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/integration/engine"
)

type admissionSpy struct {
	mu       sync.Mutex
	reqs     []hub.AdmissionRequest
	active   int
	releases int
	block    chan struct{}
	err      error
}

func (s *admissionSpy) AcquireAdmission(ctx context.Context, req hub.AdmissionRequest) (func(), error) {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	block := s.block
	fixedErr := s.err
	s.mu.Unlock()

	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if fixedErr != nil {
		return nil, fixedErr
	}

	s.mu.Lock()
	s.active++
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.active--
			s.releases++
			s.mu.Unlock()
		})
	}, nil
}

type admissionEngine struct {
	engine.Runtime
	calls atomic.Int32
	fn    func(ctx context.Context, req engine.Request, emit func(engine.Event) error) error
}

func (e *admissionEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Streaming: true, Resume: true, Cancel: true, ToolControl: true}
}

func (e *admissionEngine) Cancel(context.Context, string) error { return nil }

func (e *admissionEngine) Execute(ctx context.Context, req engine.Request, emit func(engine.Event) error) error {
	e.calls.Add(1)
	if e.fn != nil {
		return e.fn(ctx, req, emit)
	}
	if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: "native-" + req.OwnerID}); err != nil {
		return err
	}
	if err := emit(engine.Event{Kind: engine.Message, ID: "m1", Text: "ok"}); err != nil {
		return err
	}
	return emit(engine.Event{Kind: engine.Completed, SessionID: "native-" + req.OwnerID, Outcome: engine.Succeeded})
}

func TestRuntimeAdmissionSchedulerLifecycleAndCapacityRejection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	spy := &admissionSpy{}
	rt := hub.New(store, hub.WithAdmissionScheduler(spy))
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Close(cctx)
	}()

	eng := &admissionEngine{}
	if err := rt.Register("alva", eng); err != nil {
		t.Fatal(err)
	}

	target := hub.Target{
		EngineID:      "alva",
		ModelID:       "gpt-5",
		ProviderID:    "openai_chat",
		AccountSource: "connection:conn-sched-1",
		BillingRoute:  "https://example.invalid/v1/chat/completions",
	}
	sess, err := store.CreateSession(ctx, "scheduler run", t.TempDir(), target)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Successful run acquires (ConnectionID, EngineID, Background) and releases on exit.
	if err := rt.Run(hub.WithBackgroundAdmission(ctx), sess.ID, "hello"); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	spy.mu.Lock()
	if spy.active != 0 || spy.releases != 1 || len(spy.reqs) != 1 {
		t.Fatalf("unexpected spy counts after success: active=%d releases=%d reqs=%+v", spy.active, spy.releases, spy.reqs)
	}
	if spy.reqs[0].ConnectionID != "conn-sched-1" || spy.reqs[0].EngineID != "alva" || !spy.reqs[0].Background || spy.reqs[0].NonBlocking {
		t.Fatalf("unexpected AdmissionRequest: %+v", spy.reqs[0])
	}
	spy.mu.Unlock()

	// 2. Engine failure still releases permit cleanly.
	eng.fn = func(_ context.Context, _ engine.Request, emit func(engine.Event) error) error {
		_ = emit(engine.Event{Kind: engine.Error, Text: "boom", Failure: engine.FailureExecution})
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Failed})
	}
	if err := rt.Run(ctx, sess.ID, "fail"); err == nil {
		t.Fatal("expected engine failure")
	}
	spy.mu.Lock()
	if spy.active != 0 || spy.releases != 2 {
		t.Fatalf("permit leaked on engine failure: active=%d releases=%d", spy.active, spy.releases)
	}
	spy.mu.Unlock()

	// 3. NonBlocking capacity rejection returns ErrRuntimeCapacity without invoking engine.Execute.
	beforeCalls := eng.calls.Load()
	spy.mu.Lock()
	spy.err = hub.ErrRuntimeCapacity
	spy.mu.Unlock()
	err = rt.Run(hub.WithNonBlockingAdmission(ctx), sess.ID, "saturated")
	if !errors.Is(err, hub.ErrRuntimeCapacity) {
		t.Fatalf("expected ErrRuntimeCapacity, got %v", err)
	}
	if eng.calls.Load() != beforeCalls {
		t.Fatal("engine.Execute was called despite admission capacity rejection")
	}
	spy.mu.Lock()
	lastReq := spy.reqs[len(spy.reqs)-1]
	if !lastReq.NonBlocking || spy.active != 0 {
		t.Fatalf("non-blocking request/active mismatch: req=%+v active=%d", lastReq, spy.active)
	}
	spy.err = nil
	spy.block = make(chan struct{})
	spy.mu.Unlock()

	// 4. Cancellation while queued in AcquireAdmission unblocks promptly without spawning engine.
	beforeCalls = eng.calls.Load()
	runCtx, cancel := context.WithCancel(ctx)
	_, done, err := rt.Start(runCtx, sess.ID, "cancelled waiter")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		spy.mu.Lock()
		n := len(spy.reqs)
		spy.mu.Unlock()
		if n >= 4 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err = <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled admission waiter did not exit promptly")
	}
	if eng.calls.Load() != beforeCalls || rt.SessionActive(sess.ID) {
		t.Fatalf("cancelled waiter invoked engine or left session active (calls=%d active=%v)", eng.calls.Load(), rt.SessionActive(sess.ID))
	}
}
