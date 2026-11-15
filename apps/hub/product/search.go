// INPUT: context, sync, time and the hub MessageSearchStore port
// OUTPUT: SearchService: bounded message search pages, archived marks for any result and the cancellable background owner of the message-index backfill
// POS: [L7 Hub product] Global search entry for desktop/HTTP/CLI; never reads a whole session, never executes, never rewrites history
package product

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

const (
	// searchBackfillBatch is how many history sequences one backfill
	// transaction examines; searchBackfillPause leaves the single write
	// connection to ordinary commits between batches.
	searchBackfillBatch = 2048
	searchBackfillPause = 15 * time.Millisecond
)

// SearchService is the product's global search. Session titles and folders
// stay with ConversationService.Page; this service adds committed message text
// and archived marks, and owns the one background backfill that indexes
// history written before the index existed. It never selects or opens a
// session itself.
type SearchService struct {
	store hub.MessageSearchStore

	mu       sync.Mutex
	progress hub.MessageIndexProgress
	problem  string
	started  bool
	closed   bool
	cancel   context.CancelFunc
	done     chan struct{}
}

func NewSearchService(store hub.MessageSearchStore) (*SearchService, error) {
	if storage.Missing(store) {
		return nil, errors.New("message search store required")
	}
	return &SearchService{store: store}, nil
}

// FindMessages reads one bounded page of committed user/assistant messages
// that contain every word of query, newest first. A page may hold fewer than
// limit hits with HasMore set: it stopped at its scan budget.
func (s *SearchService) FindMessages(ctx context.Context, query string, cursor hub.MessageSearchCursor, limit int) (hub.MessageSearchPage, error) {
	if s == nil {
		return hub.MessageSearchPage{}, errors.New("message search is unavailable")
	}
	if _, err := hub.ParseMessageQuery(query); err != nil {
		return hub.MessageSearchPage{}, err
	}
	return s.store.SearchMessages(ctx, query, cursor, limit)
}

// Archived reports which of at most 256 sessions sit in a closed conversation
// tab, so title results can carry the same mark as message results.
func (s *SearchService) Archived(ctx context.Context, ids []string) (map[string]bool, error) {
	if s == nil {
		return nil, errors.New("message search is unavailable")
	}
	return s.store.ArchivedSessions(ctx, ids)
}

// StartIndexing begins the background backfill once and returns at once:
// opening the application never waits for it. Each batch is one bounded
// transaction with a durable cursor, so closing mid-way loses nothing.
func (s *SearchService) StartIndexing() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("message search is closed")
	}
	if s.started {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.started, s.cancel, s.done = true, cancel, make(chan struct{})
	go s.backfill(ctx, s.done)
	return nil
}

func (s *SearchService) backfill(ctx context.Context, done chan struct{}) {
	defer close(done)
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-pause.C:
		}
		progress, err := s.store.BackfillMessageIndex(ctx, searchBackfillBatch)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		if err != nil {
			// Stop instead of spinning; the durable cursor resumes on the next
			// open, and searches keep working over what is indexed.
			s.problem = err.Error()
			s.mu.Unlock()
			return
		}
		s.progress, s.problem = progress, ""
		s.mu.Unlock()
		if progress.Done {
			return
		}
		pause.Reset(searchBackfillPause)
	}
}

// Progress is the last committed backfill position and the error that stopped
// it, if any. Before the first batch commits it is the zero value.
func (s *SearchService) Progress() (hub.MessageIndexProgress, string) {
	if s == nil {
		return hub.MessageIndexProgress{Done: true}, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.progress, s.problem
}

// Close stops admitting a backfill, cancels the running one and waits for its
// transaction to finish. A deadline keeps the owner for a later retry.
func (s *SearchService) Close(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.closed = true
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errors.Join(ctx.Err(), errors.New("message index backfill still finishing; store retained"))
	}
}
