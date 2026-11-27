// INPUT: caller contexts and each owning service's own closed-state error
// OUTPUT: unexported concurrentOwner (many tracked calls) and serialOwner (one tracked call) with cancel-and-join Close
// POS: [L7 Hub product] The single lifecycle mechanism behind product services that own storage or Git I/O; services keep their own business state and error wording.
package product

import (
	"context"
	"errors"
	"sync"
)

// concurrentOwner admits any number of calls, cancels all of them on close and
// joins their real return. A timed-out close keeps the owner so a later close
// can retry the join.
type concurrentOwner struct {
	closedErr error
	mu        sync.Mutex
	closed    bool
	next      uint64
	active    map[uint64]context.CancelFunc
	joined    chan struct{}
}

func newConcurrentOwner(closedErr error) concurrentOwner {
	return concurrentOwner{closedErr: closedErr, active: make(map[uint64]context.CancelFunc), joined: make(chan struct{})}
}

// begin admits one call. The returned function must run exactly once when the
// call has really returned.
func (o *concurrentOwner) begin(ctx context.Context) (context.Context, func(), error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return nil, nil, o.closedErr
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	o.next++
	id := o.next
	o.active[id] = cancel
	return ctx, func() {
		cancel()
		o.mu.Lock()
		defer o.mu.Unlock()
		delete(o.active, id)
		o.finishLocked()
	}, nil
}

func (o *concurrentOwner) finishLocked() {
	if o.closed && len(o.active) == 0 {
		select {
		case <-o.joined:
		default:
			close(o.joined)
		}
	}
}

// close stops admission, cancels every admitted call and waits for all of them.
func (o *concurrentOwner) close(ctx context.Context) error {
	o.mu.Lock()
	o.closed = true
	for _, cancel := range o.active {
		cancel()
	}
	o.finishLocked()
	joined := o.joined
	o.mu.Unlock()
	select {
	case <-joined:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// serialOwner admits one call at a time (callers queue on access) and tracks the
// admitted call so close can cancel and join it. Queued callers fail with
// closedErr as soon as close starts.
type serialOwner struct {
	closedErr error
	access    chan struct{}
	stopped   chan struct{}
	mu        sync.Mutex
	closed    bool
	cancel    context.CancelFunc
	done      chan struct{}
}

func newSerialOwner(closedErr error) serialOwner {
	access := make(chan struct{}, 1)
	access <- struct{}{}
	return serialOwner{closedErr: closedErr, access: access, stopped: make(chan struct{})}
}

// acquire waits for the access token and returns a context cancelled by close.
// The caller must call release once the admitted I/O has really returned.
func (o *serialOwner) acquire(ctx context.Context) (context.Context, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-o.stopped:
		return nil, o.closedErr
	case <-o.access:
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		o.access <- struct{}{}
		return nil, o.closedErr
	}
	if err := ctx.Err(); err != nil {
		o.access <- struct{}{}
		return nil, err
	}
	owned, cancel := context.WithCancel(ctx)
	o.cancel, o.done = cancel, make(chan struct{})
	return owned, nil
}

func (o *serialOwner) release() {
	o.mu.Lock()
	o.cancel()
	o.cancel = nil
	close(o.done)
	o.done = nil
	o.mu.Unlock()
	o.access <- struct{}{}
}

// close stops admission, cancels the admitted call and waits for its real
// return. A deadline leaves the call owned for a later close retry.
func (o *serialOwner) close(ctx context.Context) error {
	o.mu.Lock()
	if !o.closed {
		o.closed = true
		close(o.stopped)
	}
	cancel, done := o.cancel, o.done
	o.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var (
	errDeveloperWorkspacesClosed = errors.New("developer workspace owner is closed")
	errConversationTabsClosed    = errors.New("conversation tab owner is closed")
	errGitReviewClosed           = errors.New("git review owner is closed")
	errTurnChangesClosed         = errors.New("turn changes owner is closed")
	errWorkspaceViewsClosed      = errors.New("workspace view owner is closed")
)
