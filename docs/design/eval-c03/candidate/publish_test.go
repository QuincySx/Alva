// INPUT: context, errors, publish.Service, memory.Store
// OUTPUT: Public submission behavior regression checks
// POS: Verifies successful submission, normal replay and rejected input.
package publish_test

import (
	"context"
	"errors"
	"testing"

	"example.test/c03/publish"
	"example.test/c03/publish/memory"
)

func TestSubmitRegression(t *testing.T) {
	store := memory.New(memory.Hooks{})
	service := publish.New(store)
	ctx := context.Background()
	req := publish.Request{Key: "job-1", Project: "console", Revision: "1.4"}
	receipt, err := service.Submit(ctx, req)
	if err != nil || receipt.ID == 0 || receipt.Project != req.Project || receipt.Revision != req.Revision {
		t.Fatalf("first submission = %+v, %v", receipt, err)
	}
	replay, err := service.Submit(ctx, req)
	if err != nil || replay != receipt || len(store.Snapshot()) != 1 {
		t.Fatalf("same-key replay = %+v, %v, effects %+v", replay, err, store.Snapshot())
	}
	req.Key = "job-2"
	independent, err := service.Submit(ctx, req)
	if err != nil || independent.ID == 0 || independent.ID == receipt.ID || len(store.Snapshot()) != 2 {
		t.Fatalf("distinct-key submission = %+v, %v, effects %+v", independent, err, store.Snapshot())
	}
}

func TestRejectedInputRegression(t *testing.T) {
	store := memory.New(memory.Hooks{})
	service := publish.New(store)
	if _, err := service.Submit(context.Background(), publish.Request{}); !errors.Is(err, publish.ErrInvalid) {
		t.Fatalf("invalid request error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := publish.Request{Key: "job-3", Project: "console", Revision: "1.4"}
	if _, err := service.Submit(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request error = %v", err)
	}
	if effects := store.Snapshot(); len(effects) != 0 {
		t.Fatalf("rejected input changed state: %+v", effects)
	}
}
