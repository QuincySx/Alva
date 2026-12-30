package hub

import (
	"context"

	"github.com/QuincySx/Alva/integration/engine"
)

const TeamLead = "lead"

// TeamChannel binds a split conversation to its saved product session. Self is
// resolved by the store and is never an identity selected by a model. MessageSeq
// is the newest message visible to this viewer, independent of task sequences.
type TeamChannel struct {
	Team       TeamRun
	Self       string
	MessageSeq uint64
	Members    []TeamMember
}

// Workers get only the public roster. The lead can also see a bounded index of
// each queue, with the running or waiting task taking priority over its tail.
type TeamMember struct {
	ID, Name                                string
	Lifecycle                               WorkerLifecycle
	SessionID, Workspace, EngineID, ModelID string
	Status                                  engine.Outcome
	TaskID, TurnID                          string
	TaskSeq                                 uint64
	TaskStatus                              engine.Outcome
	Scope, Summary                          string
	Queued                                  int
	QueueHead, QueueTail                    uint64
}

type TeamChannelStore interface {
	TeamChannel(ctx context.Context, sessionID string) (TeamChannel, error)
}
