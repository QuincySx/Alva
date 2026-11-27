// INPUT: Session and worktree identities, committed history sequence and engine outcome.
// OUTPUT: Bounded sidebar activity projection, viewed-reply receipts and their optional store port.
// POS: [L7 Hub product] Reply identities and open tab membership; owns no history or execution.
package hub

import (
	"context"
	"errors"
	"math"

	"github.com/QuincySx/Alva/integration/engine"
)

type NavigationAttentionQuery struct {
	After    uint64
	Sessions []string
	Scopes   []WorktreeScope
}

func (q NavigationAttentionQuery) Validate() error {
	if q.After > math.MaxInt64 || len(q.Sessions) > 512 || len(q.Scopes) > 64 {
		return errors.New("sidebar attention exceeds its observation budget")
	}
	for _, id := range q.Sessions {
		if id == "" || !ValidLastSession(id) {
			return errors.New("sidebar attention requires a bounded session identity")
		}
	}
	for _, scope := range q.Scopes {
		if err := scope.Validate(); err != nil {
			return err
		}
	}
	return nil
}

type NavigationSessionActivity struct {
	ID        string
	Status    engine.Outcome
	UpdatedAt int64
	// AttemptID identifies the current running or parked attempt, when known.
	AttemptID string
	// Reply is the latest visible committed assistant reply after the baseline,
	// or zero if none exists or the latest reply has already been viewed.
	Reply uint64
}

type NavigationWorktreeActivity struct {
	Scope    WorktreeScope
	Tabs     int
	Sessions []string
}

type NavigationAttentionSnapshot struct {
	Sessions  []NavigationSessionActivity
	Worktrees []NavigationWorktreeActivity
}

type NavigationAttentionStore interface {
	NavigationAttentionBaseline(context.Context) (uint64, error)
	NavigationAttention(context.Context, NavigationAttentionQuery) (NavigationAttentionSnapshot, error)
	MarkNavigationRepliesRead(context.Context, []uint64) error
}
