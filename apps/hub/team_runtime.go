package hub

import (
	"context"
	"errors"
)

var ErrWorkerDormant = errors.New("Worker is dormant or Team has ended")
var ErrWorkerQueueEmpty = errors.New("Worker queue is empty")
var ErrWorkerDependencyBlocked = errors.New("Worker head is waiting for a prerequisite task")
var ErrWorkerDependencyFailed = errors.New("Worker prerequisite is missing or did not complete successfully")
var ErrWorkerResourcesBlocked = errors.New("Worker head is waiting for older or running resource claims")

func (r *Runtime) StartWorkerTask(owner context.Context, lead, team, workerID string) (WorkerTask, <-chan error, error) {
	return r.StartWorkerTaskExpected(owner, lead, team, workerID, "")
}

// StartWorkerTaskExpected claims and starts the Worker's queued head only if
// it still matches expectedTaskID (when non-empty).
func (r *Runtime) StartWorkerTaskExpected(owner context.Context, lead, team, workerID, expectedTaskID string) (WorkerTask, <-chan error, error) {
	store, ok := r.store.(TeamStore)
	if !ok {
		return WorkerTask{}, nil, errors.New("product store has no durable teams")
	}
	detail, err := store.Team(owner, lead, team)
	if err != nil {
		return WorkerTask{}, nil, err
	}
	var sessionID string
	for _, w := range detail.Workers {
		if w.ID == workerID {
			sessionID = w.SessionID
			break
		}
	}
	if sessionID == "" {
		return WorkerTask{}, nil, errors.New("Worker is not owned by this Team")
	}
	type expectedClaimStore interface {
		ClaimWorkerTaskExpected(context.Context, string, string, string, string) (WorkerClaim, error)
	}
	var task WorkerTask
	_, done, err := r.start(owner, sessionID, func(ctx context.Context) (Claim, error) {
		var (
			claimed WorkerClaim
			err     error
		)
		if expectedTaskID != "" {
			if ec, ok := store.(expectedClaimStore); ok {
				claimed, err = ec.ClaimWorkerTaskExpected(ctx, lead, team, workerID, expectedTaskID)
			} else {
				claimed, err = store.ClaimWorkerTask(ctx, lead, team, workerID)
			}
		} else {
			claimed, err = store.ClaimWorkerTask(ctx, lead, team, workerID)
		}
		if err != nil {
			return Claim{}, err
		}
		task = claimed.Task
		if claimed.Dormant {
			return Claim{}, ErrWorkerDormant
		}
		switch claimed.BlockedOn {
		case WorkerDependencyFailed:
			return Claim{}, ErrWorkerDependencyFailed
		case WorkerBlockDependency:
			return Claim{}, ErrWorkerDependencyBlocked
		}
		if len(claimed.BlockedBy) > 0 || claimed.BlockedOn == WorkerBlockResources {
			return Claim{}, ErrWorkerResourcesBlocked
		}
		if claimed.Claim == nil {
			return Claim{}, ErrWorkerQueueEmpty
		}
		return *claimed.Claim, nil
	})
	return task, done, err
}
