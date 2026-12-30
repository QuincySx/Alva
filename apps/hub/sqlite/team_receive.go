package sqlite

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

// A store owns its database exclusively. Signals carry no message data;
// after a committed append readers check their original durable cursor.
type teamMailSignals struct {
	mu        sync.Mutex
	listeners map[*teamMailListener]struct{}
	closed    bool
}

type teamMailListener struct {
	lead, team, to string
	after          uint64
	wake           chan struct{}
}

func (s *teamMailSignals) subscribe(l *teamMailListener) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if s.listeners == nil {
		s.listeners = make(map[*teamMailListener]struct{})
	}
	s.listeners[l] = struct{}{}
	return true
}

func (s *teamMailSignals) unsubscribe(l *teamMailListener) (closed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.listeners, l)
	return s.closed
}

func (s *teamMailSignals) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for l := range s.listeners {
		close(l.wake)
	}
	s.listeners = nil
}

// An empty recipient means broadcast on write, all mail on read. A zero
// sequence wakes every observer of the ending team.
func (s *teamMailSignals) notify(lead, team, to string, seq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for l := range s.listeners {
		if l.team != team || l.lead != lead || (seq != 0 && seq <= l.after) || (to != "" && l.to != "" && l.to != to) {
			continue
		}
		select {
		case l.wake <- struct{}{}:
		default:
		}
	}
}

func (s *Store) WaitTeamMessages(ctx context.Context, lead, team, toWorker string, afterSeq uint64, limit int, wait time.Duration) (messages []hub.TeamMessage, teamEnded bool, resultErr error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if wait <= 0 {
		return s.readTeamMessages(ctx, lead, team, toWorker, afterSeq, limit)
	}
	// Subscribe first so an append racing the initial read cannot be lost.
	listener := &teamMailListener{lead: lead, team: team, to: strings.TrimSpace(toWorker), after: afterSeq, wake: make(chan struct{}, 1)}
	if !s.mail.subscribe(listener) {
		return nil, false, storage.ErrClosed
	}
	// A cancellation racing the first database read can surface as an
	// interrupted query. Keep the owner's cancellation visible to callers.
	defer func() {
		closed := s.mail.unsubscribe(listener)
		cause := ctx.Err()
		if cause == nil && closed {
			cause = storage.ErrClosed
		}
		if cause != nil {
			messages, teamEnded = nil, false
			if !errors.Is(resultErr, cause) {
				resultErr = errors.Join(cause, resultErr)
			}
		}
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		items, ended, err := s.readTeamMessages(ctx, lead, team, toWorker, afterSeq, limit)
		if err != nil || ended || len(items) > 0 {
			return items, ended, err
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-timer.C:
			// Cover a simultaneous timeout and commit.
			return s.readTeamMessages(ctx, lead, team, toWorker, afterSeq, limit)
		case _, ok := <-listener.wake:
			if !ok {
				return nil, false, storage.ErrClosed
			}
		}
	}
}

var _ hub.TeamInboxWaiter = (*Store)(nil)
