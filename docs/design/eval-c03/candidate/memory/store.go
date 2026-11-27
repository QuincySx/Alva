// INPUT: context, sync, publish request and receipt
// OUTPUT: Store, Hooks, Snapshot
// POS: Holds publication effects and receipts shared between services.
package memory

import (
	"context"
	"slices"
	"sync"

	"example.test/c03/publish"
)

type Hooks struct {
	BeforeCommit func() error
	AfterCommit  func(publish.Receipt) error
}

type Store struct {
	mu       sync.Mutex
	effects  []publish.Receipt
	receipts map[string]publish.Receipt
	hooks    Hooks
}

func New(hooks Hooks) *Store {
	return &Store{receipts: make(map[string]publish.Receipt), hooks: hooks}
}

func (store *Store) Lookup(key string) (publish.Receipt, bool) {
	store.mu.Lock()
	defer store.mu.Unlock()
	receipt, ok := store.receipts[key]
	return receipt, ok
}

func (store *Store) Apply(ctx context.Context, request publish.Request) (publish.Receipt, error) {
	if store.hooks.BeforeCommit != nil {
		if err := store.hooks.BeforeCommit(); err != nil {
			return publish.Receipt{}, err
		}
	}
	store.mu.Lock()
	if err := ctx.Err(); err != nil {
		store.mu.Unlock()
		return publish.Receipt{}, err
	}
	receipt := publish.Receipt{
		ID:       len(store.effects) + 1,
		Project:  request.Project,
		Revision: request.Revision,
	}
	store.effects = append(store.effects, receipt)
	store.mu.Unlock()
	if store.hooks.AfterCommit != nil {
		if err := store.hooks.AfterCommit(receipt); err != nil {
			return publish.Receipt{}, err
		}
	}
	return receipt, nil
}

func (store *Store) SaveReceipt(key string, receipt publish.Receipt) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.receipts[key] = receipt
}

func (store *Store) Snapshot() []publish.Receipt {
	store.mu.Lock()
	defer store.mu.Unlock()
	return slices.Clone(store.effects)
}
