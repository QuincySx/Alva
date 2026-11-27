// INPUT: Selected Hub session, ordered Agent events and native typed child facts.
// OUTPUT: A session-scoped activity reader that incrementally observes persistent facts and refreshes live owners.
// POS: [L7 Hub product] Retains verified activity facts for one open resource observation.
package product

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuincySx/Alva/integration/engine"
)

// ObserveSessionActivity creates a reader for one selected session. Each read
// refreshes live owners and advances the durable cursors. Dispose of the reader
// when leaving the observation. It starts no work or goroutines.
func (s *HubService) ObserveSessionActivity(id string) func(context.Context) (SessionActivity, error) {
	var cache sessionActivityCache
	gate := make(chan struct{}, 1)
	return func(ctx context.Context) (SessionActivity, error) {
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			return SessionActivity{}, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return SessionActivity{}, err
		}
		return s.readSessionActivity(ctx, id, &cache)
	}
}

type sessionActivityCache struct {
	history sessionAgentHistoryState
	native  map[string]*sessionActivityNative
}

type sessionAgentHistoryState struct {
	after           uint64
	rows            []sessionAgentRow
	byKey           map[string]int
	byAttempt       map[string][]int
	waiting         map[string][]int
	byChild         map[sessionChildKey]int
	unboundBranches map[string]string
	engines         map[string]bool
}

type sessionActivityNative struct {
	parents map[string]*sessionChildFacts
}

type sessionChildFacts struct {
	after    uint64
	facts    []engine.ChildFact
	pending  []int
	byIntent map[sessionChildIntent]int
	byChild  map[string]int
}

type sessionChildIntent struct {
	sequence uint64
	callID   string
}

type sessionActivityChildRead struct {
	cache     *sessionActivityNative
	owner     string
	inspector engine.ChildFactInspector
	read      map[string]error
}

func (r *sessionActivityChildRead) facts(ctx context.Context, parent string) (*sessionChildFacts, error) {
	if r.cache.parents == nil {
		r.cache.parents = make(map[string]*sessionChildFacts)
	}
	state := r.cache.parents[parent]
	if state == nil {
		state = &sessionChildFacts{byIntent: make(map[sessionChildIntent]int), byChild: make(map[string]int)}
		r.cache.parents[parent] = state
	}
	if err, done := r.read[parent]; done {
		return state, err
	}
	err := r.readFacts(ctx, parent, state)
	if r.read == nil {
		r.read = make(map[string]error)
	}
	r.read[parent] = err
	return state, err
}

func (r *sessionActivityChildRead) readFacts(ctx context.Context, parent string, state *sessionChildFacts) error {
	scope := engine.InspectionScope{OwnerID: r.owner, NativeID: parent}
	var refreshErr error
	// Relationship identity is stable. A child without the parent's committed
	// tool outcome can still change state even when no new link has appeared.
	pending := state.pending[:0]
	for _, index := range state.pending {
		previous := state.facts[index]
		page, err := r.inspector.ChildFacts(ctx, scope, previous.Child.Link.Sequence-1, 1)
		if err == nil {
			if len(page) != 1 || page[0].Child != previous.Child || page[0].Intent != previous.Intent || page[0].CallID != previous.CallID {
				err = fmt.Errorf("changed native child link for %q", parent)
			} else {
				state.facts[index] = page[0]
			}
		}
		if err != nil && refreshErr == nil {
			refreshErr = err
		}
		if !state.facts[index].Settled {
			pending = append(pending, index)
		}
	}
	state.pending = pending

	// Even a settled child can later gain another committed descendant. Keep
	// checking for new links, starting at the last verified link sequence.
	const pageSize = 64
	for {
		page, err := r.inspector.ChildFacts(ctx, scope, state.after, pageSize)
		if err != nil {
			return errors.Join(refreshErr, err)
		}
		after := state.after
		for _, fact := range page {
			link := fact.Child
			if link.ParentID != parent || link.Link.SessionID != parent || link.Link.Sequence <= after || link.ChildID == "" || link.ChildID == parent {
				return errors.Join(refreshErr, errors.New("invalid session child link scope or cursor"))
			}
			after = link.Link.Sequence
		}
		for _, fact := range page {
			intent := sessionChildIntent{sequence: fact.Intent, callID: fact.CallID}
			if _, exists := state.byIntent[intent]; !exists {
				state.byIntent[intent] = len(state.facts)
			}
			state.byChild[fact.Child.ChildID] = len(state.facts)
			if !fact.Settled {
				state.pending = append(state.pending, len(state.facts))
			}
			state.facts = append(state.facts, fact)
		}
		state.after = after
		if len(page) < pageSize {
			return refreshErr
		}
	}
}
