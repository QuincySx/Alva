// INPUT: context, time and the Inspector contract's scope, query and Event vocabulary
// OUTPUT: Optional EventInspector, InspectionEvent and InspectionEvents pages with the metadata cursors and record span they were read from
// POS: [L4.5 engine contract] Lets a product show a committed native session it did not execute (a sub-agent's) as the same events the engine emits live; observation only, bounded per record
package engine

import (
	"context"
	"time"
)

// InspectionEvent is one committed native record presented in the engine's
// Event vocabulary. Input is a user message (a sub-agent's task); otherwise
// Event is the reply, tool call, tool result or failure the record holds,
// with the same bounds and ToolDisplay the engine's Runtime gives it live.
// A record yields at most one InspectionEvent.
type InspectionEvent struct {
	Sequence uint64    `json:"sequence"`
	Time     time.Time `json:"time"`
	Input    string    `json:"input,omitempty"`
	Event    Event     `json:"event"`
}

// InspectionEvents is the events of one metadata page, ascending, with that
// page's cursors exactly as InspectionPage reports them. Records without a
// presentation produce no event, so a page may hold no event while its
// cursors still move; First and Last are the first and last record
// sequences the page read (0 when it read none).
type InspectionEvents struct {
	Events     []InspectionEvent `json:"events"`
	Next       uint64            `json:"next"`
	HighWater  uint64            `json:"high_water"`
	HasMore    bool              `json:"has_more"`
	Before     uint64            `json:"before,omitempty"`
	HasEarlier bool              `json:"has_earlier,omitempty"`
	First      uint64            `json:"first,omitempty"`
	Last       uint64            `json:"last,omitempty"`
}

// EventInspector is implemented by an Inspector whose capabilities declare
// Events. Events pages exactly like Page (After forward, Before backward,
// Limit 1..20 records, no Literal) and reads each presented record's body
// within fixed bounds; a body over them yields a truncated event whose
// Reference names the record. It grants nothing beyond the scope the product
// already routed and never restores or runs an Agent.
type EventInspector interface {
	Events(ctx context.Context, scope InspectionScope, query InspectionQuery) (InspectionEvents, error)
}
