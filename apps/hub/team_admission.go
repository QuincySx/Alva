package hub

import (
	"context"
	"errors"
	"sync"
)

type teamAdmissionKey struct{}

// An engine keeps its physical execution, workspace and turn even when a
// blocking coordinator tool lends its model slot to the other participant.
type teamAdmission struct {
	mu        sync.Mutex
	session   string
	owner     context.Context
	cancel    context.CancelFunc
	scheduler AdmissionController
	request   AdmissionRequest
	release   func()
}

func (a *teamAdmission) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.release != nil {
		a.release()
		a.release = nil
	}
}

// AwaitTeam is only for a serialized native coordinator's bounded receive.
// A nested run must never release its caller's permit. A cancelled tool may
// still return to a live agent, so reacquire under the execution owner.
func AwaitTeam[T any](ctx context.Context, session string, receive func() (T, error)) (result T, err error) {
	a, _ := ctx.Value(teamAdmissionKey{}).(*teamAdmission)
	if a == nil || a.session != session {
		return receive()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.release == nil || a.owner.Err() != nil {
		return result, ErrSessionNotRunning
	}
	a.release()
	a.release = nil
	defer func() {
		if e := a.owner.Err(); e != nil {
			err = errors.Join(err, e)
			return
		}
		release, e := a.scheduler.AcquireAdmission(a.owner, a.request)
		if e != nil || release == nil {
			if release != nil {
				release()
			}
			// Never resume inference without a permit, even if a tool error is
			// recoverable by the native agent.
			a.cancel()
			if e == nil {
				e = ErrRuntimeCapacity
			}
			err = errors.Join(err, e)
			return
		}
		a.release = release
	}()
	return receive()
}
