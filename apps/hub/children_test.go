// INPUT: Actual SQLite product claims, a controlled EngineRuntime owner with and without ChildControl and its recorded calls
// OUTPUT: Runtime.ChildRuns/StopChild identity binding, capability gating and parent-untouched regressions
// POS: [L7 Hub core test] A sub-agent stop reaches only the observed owner's native session and never cancels the parent
package hub_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type childEngine struct {
	identityEngine
	control bool
	stops   chan [2]string
}

func (e childEngine) Capabilities() engine.Capabilities {
	c := e.identityEngine.Capabilities()
	c.ChildControl = e.control
	return c
}
func (e childEngine) Children(_ context.Context, native string) ([]engine.ChildRun, error) {
	return []engine.ChildRun{{SessionID: "child-a", CallID: "call-a", Task: "look", State: engine.ChildRunning, StartedAt: time.Now(), Activity: native}}, nil
}
func (e childEngine) StopChild(_ context.Context, native, child string) error {
	e.stops <- [2]string{native, child}
	return nil
}

func TestRuntimeChildRunsAndStopChildBindTheObservedOwner(t *testing.T) {
	for _, control := range []bool{true, false} {
		s, session := identityStore(t)
		r := hub.New(s)
		ownIdentityRuntime(t, r)
		base, calls := identityBlockingEngine(t)
		e := childEngine{identityEngine: base, control: control, stops: make(chan [2]string, 2)}
		if err := r.Register("fixture", e); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ChildRuns(t.Context(), session.ID); !errors.Is(err, hub.ErrSessionNotRunning) {
			t.Fatal("idle session reported children", err)
		}
		if err := r.StopChild(t.Context(), session.ID, "missing", "child-a"); !errors.Is(err, hub.ErrSessionNotRunning) {
			t.Fatal("idle session accepted a child stop", err)
		}
		_, executionID, done, err := r.StartOnBranchOwned(t.Context(), session.ID, session.ActiveBranchID, "delegate")
		if err != nil {
			t.Fatal(err)
		}
		call := identityReceive(t, calls)
		view, err := r.ChildRuns(t.Context(), session.ID)
		if err != nil || view.ExecutionID != executionID || view.NativeSessionID != "identity-native" {
			t.Fatal("child view identity", view, err)
		}
		if control {
			if !view.Controllable || len(view.Runs) != 1 || view.Runs[0].SessionID != "child-a" || view.Runs[0].Activity != "identity-native" {
				t.Fatalf("controllable view: %+v", view)
			}
			if err = r.StopChild(t.Context(), session.ID, "stale", "child-a"); !errors.Is(err, hub.ErrSessionNotRunning) {
				t.Fatal("stale execution identity stopped a child", err)
			}
			if err = r.StopChild(t.Context(), session.ID, executionID, ""); err == nil {
				t.Fatal("empty child identity accepted")
			}
			if len(e.stops) != 0 {
				t.Fatal("rejected stop reached the engine")
			}
			if err = r.StopChild(t.Context(), session.ID, executionID, "child-a"); err != nil {
				t.Fatal(err)
			}
			if got := identityReceive(t, e.stops); got != [2]string{"identity-native", "child-a"} {
				t.Fatal("stop routed to", got)
			}
		} else {
			if view.Controllable || len(view.Runs) != 0 {
				t.Fatalf("undeclared engine reported children: %+v", view)
			}
			if err = r.StopChild(t.Context(), session.ID, executionID, "child-a"); !errors.Is(err, hub.ErrChildControlUnsupported) {
				t.Fatal("undeclared engine accepted a child stop", err)
			}
		}
		if call.ctx.Err() != nil || len(e.cancels) != 0 {
			t.Fatal("a child operation cancelled the parent execution")
		}
		call.finish()
		if err = identityReceive(t, done); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRuntimeCloseJoinsExitObserverBeforeReturn(t *testing.T) {
	s, session := identityStore(t)
	r := hub.New(s)
	base, calls := identityBlockingEngine(t)
	if err := r.Register("fixture", base); err != nil {
		t.Fatal(err)
	}
	observerEntered := make(chan struct{})
	observerRelease := make(chan struct{})
	r.SetExitObserver(func(hub.ExecutionExit) {
		close(observerEntered)
		<-observerRelease
	})
	_, _, done, err := r.StartOnBranchOwned(t.Context(), session.ID, session.ActiveBranchID, "run")
	if err != nil {
		t.Fatal(err)
	}
	call := identityReceive(t, calls)
	call.finish()
	if err = identityReceive(t, done); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observerEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("exit observer did not start")
	}
	short, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	closeErr := r.Close(short)
	cancel()
	if !errors.Is(closeErr, context.DeadlineExceeded) {
		t.Fatalf("Runtime.Close returned before exit observer finished: %v", closeErr)
	}
	close(observerRelease)
	if err := r.Close(t.Context()); err != nil {
		t.Fatalf("Runtime.Close retry failed: %v", err)
	}
}
