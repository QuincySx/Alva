// INPUT: Committed Hub session, branch, attempt and typed engine event identities
// OUTPUT: Optional SessionActivityStore read port and SessionAgentEvent projection
// POS: [L7 Hub core] Activity observations retain their actual attempt scope; Runtime does not consume this read port.
package hub

import "context"

// SessionAgentEvent is a history fact with its committed attempt route.
type SessionAgentEvent struct {
	HistoryEntry
	EngineID, BranchID string
}

// SessionActivityStore observes one session across its own versions. Events
// include only Agent call edges and their lifecycle settlements.
type SessionActivityStore interface {
	SessionAgentEvents(ctx context.Context, sessionID string, after uint64, limit int) ([]SessionAgentEvent, error)
	SessionActivityBranches(ctx context.Context, sessionID string) ([]Branch, error)
}
