package hub

import (
	"context"
	"github.com/QuincySx/Alva/integration/engine"
)

// TurnOriginContinue marks a Turn started by the product's Continue action.
const TurnOriginContinue = "continue"

// TurnOriginBotReview marks an opt-in, live Worker checkpoint. It carries
// the relevant review identity, so another copy of the roster is redundant.
const TurnOriginBotReview = "bot_review"

type ComposerTurnInput struct {
	// Product-initiated turns carry an explicit origin and no user text.
	Origin   string
	Prompt   string
	UserText string
	Files    []engine.InputFile
	Skills   []engine.InputSkill
	// Line, when set, starts a new version line cut before that Turn in the
	// admission transaction (edit and regenerate).
	Line *LineFork
	// QueueID names a queued input this admission dispatches: it is deleted in
	// the same transaction, so a Turn and its queue entry never both exist.
	QueueID string
}

type ComposerExecutionStore interface {
	BeginComposerTurn(context.Context, string, string, ComposerTurnInput) (Claim, error)
}

func (r *Runtime) StartComposerOnBranch(owner context.Context, id, branch string, input ComposerTurnInput) (string, <-chan error, error) {
	turn, _, done, err := r.StartComposerOnBranchOwned(owner, id, branch, input)
	return turn, done, err
}

// StartComposerOnBranchOwned also returns the execution identity Stop must name.
func (r *Runtime) StartComposerOnBranchOwned(owner context.Context, id, branch string, input ComposerTurnInput) (string, string, <-chan error, error) {
	if err := engine.ValidateInputFiles(input.Files); err != nil {
		return "", "", nil, err
	}
	if err := engine.ValidateInputSkills(input.Skills); err != nil {
		return "", "", nil, err
	}
	store, ok := r.store.(ComposerExecutionStore)
	if !ok {
		return "", "", nil, engine.ErrUnsupported
	}
	input.Files = engine.CloneInputFiles(input.Files)
	input.Skills = engine.CloneInputSkills(input.Skills)
	return r.startOwned(owner, id, func(ctx context.Context) (Claim, error) { return store.BeginComposerTurn(ctx, id, branch, input) })
}
