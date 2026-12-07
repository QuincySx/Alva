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
