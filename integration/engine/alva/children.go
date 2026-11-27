// INPUT: context, engine ChildRun/ChildController contract
// OUTPUT: ChildRunner optional runner capability and Adapter Children/StopChild for the running execution
// POS: [L7 Alva product adapter] Routes the live sub-agent view and per-child stop to the actual runner of a running native session; nothing outlives Execute
package alva

import (
	"context"

	"github.com/QuincySx/Alva/integration/engine"
)

// ChildRunner is implemented by a factory runner that installed native
// sub-agents. Children snapshots them from memory; StopChild cancels one
// running child and returns after its run and cleanup ended, or
// engine.ErrSessionNotFound when no such child is running.
type ChildRunner interface {
	Children() []engine.ChildRun
	StopChild(ctx context.Context, childSessionID string) error
}

var _ engine.ChildController = (*Adapter)(nil)

// childRunner is the actual runner of a running execution; a running
// execution without sub-agents has none.
func (a *Adapter) childRunner(id string) (ChildRunner, bool, error) {
	if !a.options.ChildControl {
		return nil, false, engine.ErrUnsupported
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, running := a.active[id]; !running {
		return nil, false, engine.ErrSessionNotFound
	}
	runner, ok := a.runners[id]
	return runner, ok, nil
}

// Children returns the bounded live sub-agents of the running execution of a
// native session; an execution that installed none reports an empty list.
func (a *Adapter) Children(_ context.Context, id string) ([]engine.ChildRun, error) {
	runner, ok, err := a.childRunner(id)
	if err != nil || !ok {
		return nil, err
	}
	return engine.BoundChildRuns(runner.Children()), nil
}

// StopChild stops one running sub-agent of the running execution and waits
// for it; the execution itself keeps running.
func (a *Adapter) StopChild(ctx context.Context, id, child string) error {
	runner, ok, err := a.childRunner(id)
	if err != nil {
		return err
	}
	if !ok || child == "" {
		return engine.ErrSessionNotFound
	}
	return runner.StopChild(ctx, child)
}
