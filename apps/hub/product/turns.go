package product

import (
	"context"
	"errors"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// TurnService is the execution half of the product interface. Every start
// goes through HubService admission; every Stop names the execution the
// caller observed, so a late click never cancels a replacement owner.
type TurnService struct {
	service *HubService
}

// TurnStart is the receipt of an admitted Turn. Done delivers the execution
// owner's single result; ExecutionID is the identity Stop must name.
type TurnStart struct {
	TurnID      string
	ExecutionID string
	Done        <-chan error
}

// Send admits a plain prompt with explicit draft selections. The execution
// outlives the caller's context: a UI timeout never cancels an admitted Turn.
func (t *TurnService) Send(ctx context.Context, id, prompt string, references []DraftReferenceSelection) (TurnStart, error) {
	return t.service.admitDraftWithFiles(ctx, context.Background(), id, prompt, nil, references, nil, prompt)
}

// SendOnBranchLine admits a prompt only if the session's active branch and
// version line still match expectedBranchID/expectedLineID inside the session
// admission lock (closing the branch-switch race for remote viewers).
func (t *TurnService) SendOnBranchLine(ctx context.Context, id, expectedBranchID, expectedLineID, prompt string) (TurnStart, error) {
	return t.service.admitWithExpectedBinding(ctx, context.Background(), id, prompt, nil, nil, nil, prompt, "", nil, "", expectedBranchID, expectedLineID)
}

// ContinuePrompt is the fixed instruction a continue Turn sends. The message
// stream shows a "继续生成" status block, never this text as a user message.
const ContinuePrompt = "请从上次被中断的位置继续完成刚才的回复，不要重复已经给出的内容。"

// ErrNothingToContinue refuses Continue unless the newest Turn was stopped.
var ErrNothingToContinue = hub.ErrNothingToContinue

// Continue starts a new Turn with Origin=continue on the same branch after the
// newest Turn was stopped. It relies on the engine's Resume only; admission
// (busy, plan target, route) is the ordinary one, so a late click is refused.
func (t *TurnService) Continue(ctx context.Context, id string) (TurnStart, error) {
	if _, active := t.service.Runtime.ActiveExecution(id); active {
		return TurnStart{}, hub.ErrSessionBusy
	}
	latest, err := t.service.Store.LatestTurn(ctx, id)
	if errors.Is(err, hub.ErrNotFound) {
		return TurnStart{}, ErrNothingToContinue
	}
	if err != nil {
		return TurnStart{}, err
	}
	if latest.Status != engine.Cancelled {
		return TurnStart{}, ErrNothingToContinue
	}
	return t.service.admitTurn(ctx, context.Background(), id, ContinuePrompt, nil, nil, nil, "", hub.TurnOriginContinue)
}

// Start admits a plain prompt whose execution is owned by owner: cancelling
// owner cancels the run. Only a process-scoped caller such as the CLI uses it.
func (t *TurnService) Start(owner context.Context, id, prompt string) (TurnStart, error) {
	if owner == nil {
		return TurnStart{}, errors.New("execution owner context required")
	}
	return t.service.admitDraftWithFiles(owner, owner, id, prompt, nil, nil, nil, prompt)
}

// Active snapshots physical execution ownership. While admission is not yet
// committed, active is true and the identity is empty.
func (t *TurnService) Active(id string) (executionID string, active bool) {
	return t.service.Runtime.ActiveExecution(id)
}

// AnyActive reports whether any session still has a physical owner, including
// final cleanup. A detached host retains the owner through that cleanup.
func (t *TurnService) AnyActive() bool {
	return t.service.Runtime.HasActive()
}

// Stop cancels only the execution with the observed identity.
func (t *TurnService) Stop(ctx context.Context, id, executionID string) error {
	if t.service.Delegation != nil {
		t.service.Delegation.NoteLeadStopped(id)
	}
	return t.service.Runtime.CancelExecution(ctx, id, executionID)
}

// StopAndWait cancels only the execution with the observed identity and
// returns once that owner exited and its cleanup ended. A replaced or ended
// owner is hub.ErrSessionNotRunning; a deadline leaves the cancellation
// requested and the owner in place, never reported as stopped.
func (t *TurnService) StopAndWait(ctx context.Context, id, executionID string) error {
	if t.service.Delegation != nil {
		t.service.Delegation.NoteLeadStopped(id)
	}
	return t.service.Runtime.CancelExecutionAndWait(ctx, id, executionID)
}

// StopWithChildren explicitly cancels a Lead execution (when active) AND every
// active child Worker owned by leadID, joining all stops cleanly. Default
// Stop/StopAndWait remain unchanged for single-session cancellation.
func (t *TurnService) StopWithChildren(ctx context.Context, leadID, executionID string) error {
	if t == nil || t.service == nil || leadID == "" {
		return errors.New("lead session identity required")
	}
	if executionID != "" {
		if activeID, active := t.Active(leadID); active && activeID != executionID {
			return hub.ErrSessionNotRunning
		}
	}
	if t.service.Delegation != nil {
		t.service.Delegation.NoteLeadStopped(leadID)
	}
	var (
		team      hub.TeamDetail
		hasTeam   bool
		errs      []error
		errMu     sync.Mutex
		wg        sync.WaitGroup
		recordErr = func(err error) {
			if err == nil {
				return
			}
			errMu.Lock()
			errs = append(errs, err)
			errMu.Unlock()
		}
	)
	if t.service.Teams != nil && t.service.Teams.Store != nil {
		fetched, err := t.service.Teams.Store.TeamForLead(ctx, leadID)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			recordErr(err)
		} else if err == nil {
			team = fetched
			hasTeam = true
		}
	}
	// Cancel Lead and all child Workers concurrently so a slow Lead cancel
	// cannot delay Worker cancellation under the caller's deadline.
	wg.Add(1)
	go func() {
		defer wg.Done()
		var err error
		if executionID != "" {
			err = t.service.Runtime.CancelExecutionAndWait(ctx, leadID, executionID)
		} else {
			err = t.service.Runtime.CancelAndWait(ctx, leadID)
		}
		if err != nil && !errors.Is(err, hub.ErrSessionNotRunning) {
			recordErr(err)
		}
	}()
	if hasTeam && len(team.Workers) > 0 {
		for _, w := range team.Workers {
			workerID := w.ID
			wg.Add(1)
			go func() {
				defer wg.Done()
				recordErr(t.service.Teams.Stop(ctx, leadID, team.Team.ID, workerID))
			}()
		}
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Running lists every session's physical execution owner from memory,
// including uncommitted admissions (empty ExecutionID); it reads no storage.
func (t *TurnService) Running() []hub.ExecutionView {
	return t.service.Runtime.ActiveExecutions()
}

// Engine returns the immutable public description of a registered engine:
// its execution and inspection capabilities and configuration surface. It
// never exposes the engine's Runtime.
func (t *TurnService) Engine(id string) (engine.Description, bool) {
	descriptor, ok := t.service.Runtime.Descriptor(id)
	if !ok {
		return engine.Description{}, false
	}
	return descriptor.Description(id), true
}

// Engines lists every registered engine's public description.
func (t *TurnService) Engines() []engine.Description {
	return t.service.Runtime.EngineDescriptions()
}
