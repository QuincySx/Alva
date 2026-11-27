// INPUT: context, errors, engine ChildRun/ChildController and the Runtime's actual active owners
// OUTPUT: Runtime.ChildRuns live sub-agent observation, Runtime.StopChild bound to an observed execution identity, ChildRunsView and ErrChildControlUnsupported
// POS: [L7 Hub core] Routes the live sub-agent view and per-child stop to the physical execution owner; observation never starts, keeps or stops execution
package hub

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/integration/engine"
)

// ErrChildControlUnsupported reports an engine that does not declare a live
// view of its sub-agents.
var ErrChildControlUnsupported = errors.New("this engine does not report its sub-agents")

// ChildRunsView is one in-memory observation of the sub-agents of a running
// execution. ExecutionID is the owner identity StopChild requires;
// Controllable reports that the engine declared ChildControl. Runs is empty
// while the owner has no native session yet or started no sub-agent.
type ChildRunsView struct {
	ExecutionID, AttemptID, EngineID, NativeSessionID string
	Controllable                                      bool
	Runs                                              []engine.ChildRun
}

// ChildRuns snapshots the session's running execution's sub-agents from the
// actual owner. It reads no storage and an engine without ChildControl
// returns an uncontrollable empty view. ErrSessionNotRunning: no owner.
func (r *Runtime) ChildRuns(ctx context.Context, sessionID string) (ChildRunsView, error) {
	r.mu.Lock()
	run := r.active[sessionID]
	if run == nil {
		r.mu.Unlock()
		return ChildRunsView{}, ErrSessionNotRunning
	}
	view := ChildRunsView{ExecutionID: run.executionID, AttemptID: run.attemptID, EngineID: run.engineID, NativeSessionID: run.nativeID}
	target := run.engine
	r.mu.Unlock()
	controller, ok := childController(target)
	if !ok || view.ExecutionID == "" || view.NativeSessionID == "" {
		return view, nil
	}
	view.Controllable = true
	runs, err := controller.Children(ctx, view.NativeSessionID)
	if errors.Is(err, engine.ErrSessionNotFound) {
		return view, nil // the owner exited between the two reads
	}
	if err != nil {
		return view, err
	}
	view.Runs = engine.BoundChildRuns(runs)
	return view, nil
}

// StopChild stops one sub-agent of the execution named by executionID and
// waits until the child's run and cleanup ended. The parent execution keeps
// running and receives the child's cancelled result as an ordinary tool
// result; nothing else is cancelled. The owner's control lock is not held
// while waiting, so a parent Stop is never blocked behind a child join. A
// replaced owner, another engine/native session or an ended child is
// rejected rather than redirected.
func (r *Runtime) StopChild(ctx context.Context, sessionID, executionID, childSessionID string) error {
	if executionID == "" || childSessionID == "" {
		return errors.New("Hub execution and child identities required")
	}
	r.mu.Lock()
	run := r.active[sessionID]
	if run == nil || run.executionID != executionID {
		r.mu.Unlock()
		return ErrSessionNotRunning
	}
	target, nativeID := run.engine, run.nativeID
	r.mu.Unlock()
	controller, ok := childController(target)
	if !ok {
		return ErrChildControlUnsupported
	}
	if nativeID == "" {
		return engine.ErrSessionNotFound
	}
	return controller.StopChild(ctx, nativeID, childSessionID)
}

// childController is the engine's declared live sub-agent controller.
func childController(target engine.Runtime) (engine.ChildController, bool) {
	if target == nil || !target.Capabilities().ChildControl {
		return nil, false
	}
	controller, ok := target.(engine.ChildController)
	return controller, ok
}
