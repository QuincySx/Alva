package hub

import (
	"context"
	"time"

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
	TaskID, TurnID, WaitAttemptID           string
	Supervise                               bool
	SupervisorTaskID                        string
	TaskSeq                                 uint64
	TaskStatus                              engine.Outcome
	Scope, Summary                          string
	Queued                                  int
	QueueHead, QueueTail                    uint64
}

// WorkerTeamStore resolves a permanent worker binding without loading the
// lead's roster, queues or task summaries. Non-workers return an empty ID.
type WorkerTeamStore interface {
	WorkerTeamID(ctx context.Context, sessionID string) (string, error)
}

type TeamChannelStore interface {
	TeamChannel(ctx context.Context, sessionID string) (TeamChannel, error)
}

// TeamInboxWaiter is an optional bounded, non-consuming receive. The scope
// and cursor are identical to TeamMessages. An empty page means timeout,
// unless the team ended. Cancellation must unregister the observer.
type TeamInboxWaiter interface {
	WaitTeamMessages(ctx context.Context, lead, team, toWorker string, afterSeq uint64, limit int, wait time.Duration) (items []TeamMessage, ended bool, err error)
}

// TeamThreadPage is the lead's view of one participant's conversations.
// It contains both directions plus broadcasts, never unrelated direct mail.
type TeamThreadPage struct {
	Team                  TeamRun
	Member                TeamMember
	Names                 map[string]string
	Messages              []TeamMessage
	MoreBefore, MoreAfter bool
}

// Omit both cursors for the tail. Otherwise pass exactly one exclusive bound.
type TeamThreadStore interface {
	TeamThread(ctx context.Context, lead, team, worker string, after, before uint64) (TeamThreadPage, error)
}
