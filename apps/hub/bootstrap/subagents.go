// INPUT: context, errors, extension/subagent live children and engine ChildRun
// OUTPUT: ownedRunner Children (with each child reply draft)/StopChild satisfying alva.ChildRunner for the attempt's own sub-agent plugin
// POS: [L7 Hub product] Exposes the attempt's actual direct sub-agents to the execution owner; never starts, restores or detaches a child
package bootstrap

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/extension/subagent"
	"github.com/QuincySx/Alva/integration/engine"
)

// Children snapshots the attempt's direct sub-agents; none without the plugin.
func (r *ownedRunner) Children() []engine.ChildRun {
	if r.subagents == nil {
		return nil
	}
	children := r.subagents.Children()
	runs := make([]engine.ChildRun, 0, len(children))
	for _, child := range children {
		runs = append(runs, engine.ChildRun{SessionID: child.SessionID, CallID: child.CallID, LinkSequence: child.LinkSequence, Task: child.Task,
			State: engine.ChildState(child.State), Activity: child.Tool, InputTokens: child.InputTokens, OutputTokens: child.OutputTokens,
			StartedAt: child.StartedAt, EndedAt: child.EndedAt, Stopped: child.Stopped, Reply: child.Reply, ReplyAfter: child.ReplyAfter})
	}
	return runs
}

// StopChild stops one running direct sub-agent and waits for its cleanup.
func (r *ownedRunner) StopChild(ctx context.Context, childSessionID string) error {
	if r.subagents == nil {
		return engine.ErrSessionNotFound
	}
	err := r.subagents.StopChild(ctx, childSessionID)
	if errors.Is(err, subagent.ErrChildNotRunning) {
		return engine.ErrSessionNotFound
	}
	return err
}
