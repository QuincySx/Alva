package bootstrap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type countingSearchStore struct {
	ProductStorage
	backfills atomic.Int32
	called    chan struct{}
}

func (s *countingSearchStore) BackfillMessageIndex(ctx context.Context, limit int) (hub.MessageIndexProgress, error) {
	if s.backfills.Add(1) == 1 && s.called != nil {
		close(s.called)
	}
	return s.ProductStorage.BackfillMessageIndex(ctx, limit)
}

func TestSkipBackgroundSearchIndexSuppressesBackfill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	skipped := &countingSearchStore{called: make(chan struct{})}
	a, err := Open(ctx, Config{
		OpenStores: func(ctx context.Context, dir string) (Stores, error) {
			stores, err := testStores(ctx, dir)
			if err != nil {
				return stores, err
			}
			skipped.ProductStorage = stores.Product
			stores.Product = skipped
			return stores, nil
		},
		OpenMemory:                LocalMemory,
		OpenBindings:              LocalBindings,
		DataDirectory:             filepath.Join(t.TempDir(), "skip"),
		Demo:                      true,
		SkipBackgroundSearchIndex: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-skipped.called:
		t.Fatal("SkipBackgroundSearchIndex started background backfill")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := a.Service.Search.FindMessages(ctx, "hello", hub.MessageSearchCursor{}, 8); err != nil {
		t.Fatalf("direct search read failed with background index skipped: %v", err)
	}
	closeApp(t, a)
	if got := skipped.backfills.Load(); got != 0 {
		t.Fatalf("expected 0 backfill calls when skipped, got %d", got)
	}

	enabled := &countingSearchStore{called: make(chan struct{})}
	b, err := Open(ctx, Config{
		OpenStores: func(ctx context.Context, dir string) (Stores, error) {
			stores, err := testStores(ctx, dir)
			if err != nil {
				return stores, err
			}
			enabled.ProductStorage = stores.Product
			stores.Product = enabled
			return stores, nil
		},
		OpenMemory:    LocalMemory,
		OpenBindings:  LocalBindings,
		DataDirectory: filepath.Join(t.TempDir(), "run"),
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-enabled.called:
	case <-time.After(5 * time.Second):
		t.Fatal("default Open did not start background backfill")
	}
	closeApp(t, b)
}

func TestOfflineDemoRefusesSavedConnectionRoute(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	if _, err := Open(ctx, Config{
		OpenStores:    testStores,
		DataDirectory: filepath.Join(t.TempDir(), "invalid"),
		OfflineDemo:   true,
	}); err == nil {
		t.Fatal("OfflineDemo without Demo was accepted")
	}

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "must not be called", http.StatusInternalServerError)
	}))
	defer server.Close()

	a, err := Open(ctx, Config{
		OpenStores:    LocalStores,
		OpenMemory:    LocalMemory,
		OpenBindings:  LocalBindings,
		DataDirectory: filepath.Join(t.TempDir(), "offline"),
		Demo:          true,
		OfflineDemo:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)

	saved, err := a.Service.Connections.Save(ctx, hub.ConnectionUpdate{
		Name:     "blocked",
		Protocol: "openai_chat",
		Endpoint: server.URL + "/v1/chat/completions",
		Auth:     "none",
		Enabled:  true,
		Models:   []hub.ConnectionModel{{ID: "m1", Enabled: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	target := saved.Target(saved.Models[0])
	session, err := a.Service.Create(ctx, "offline-check", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Store.Switch(ctx, session.ID, target, "saved connection"); err != nil {
		t.Fatal(err)
	}
	_, done, err := a.Runtime.Start(ctx, session.ID, "must not hit network")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err == nil || !strings.Contains(err.Error(), "refuses live saved-connection") {
			t.Fatalf("expected offline demo refusal, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("refused run did not finish")
	}
	detail, err := a.Store.Detail(ctx, session.ID)
	if err != nil || detail.Session.Status != engine.Failed || requests.Load() != 0 {
		t.Fatalf("expected failed status and 0 requests, got status=%v requests=%d err=%v", detail.Session.Status, requests.Load(), err)
	}
}
