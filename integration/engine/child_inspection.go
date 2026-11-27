// INPUT: Engine inspection scope, committed parent child link and native spawn tool facts
// OUTPUT: Optional ChildFactInspector and ChildFact metadata
// POS: [L4.5 engine contract] Bounded observation of direct children and their committed origin, independent of execution and stop.
package engine

import (
	"context"
	"time"
)

// ChildFact is one committed child relationship. State is empty when the
// inspector has a link but has yet to observe its execution or outcome.
type ChildFact struct {
	Child     InspectionChild
	CallID    string
	Intent    uint64
	Task      string
	State     ChildState
	StartedAt time.Time
	EndedAt   time.Time
	// Settled means the parent's immutable tool outcome has been committed
	// and the observed state can be reused. Before then it is provisional.
	Settled bool
}

// ChildFactInspector pages a parent's committed direct child relationships
// in link sequence order. It does not infer a child from task text.
type ChildFactInspector interface {
	ChildFacts(ctx context.Context, scope InspectionScope, after uint64, limit int) ([]ChildFact, error)
}
