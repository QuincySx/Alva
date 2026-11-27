// INPUT: testing, real local stores and an Open that fails after the storage-backed services were built
// OUTPUT: Regression tests that a failed Open joins the services it already started and never exposes a half-built HubService
// POS: [L7 Hub product] Pins the Application.deps cleanup path that replaced progressive HubService field assignment.
package bootstrap

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
)

type countedProductClose struct {
	ProductStorage
	closes *atomic.Int32
}

func (s countedProductClose) Close() error {
	s.closes.Add(1)
	return s.ProductStorage.Close()
}

func TestFailedOpenClosesBuiltServicesAndExposesNoService(t *testing.T) {
	var closes atomic.Int32
	app, err := Open(t.Context(), Config{
		DataDirectory: filepath.Join(t.TempDir(), "private"), Demo: true,
		OpenStores: func(ctx context.Context, path string) (Stores, error) {
			result, err := testStores(ctx, path)
			if err != nil {
				return result, err
			}
			result.Product = countedProductClose{ProductStorage: result.Product, closes: &closes}
			return result, nil
		},
		// No binding factory: installing the external engine fails after the
		// search backfill, connections and drafts owners already exist.
		External: []ExternalEngine{{Vendor: "codex", Command: "/explicit-never-executed", ApprovedHostAccess: true}},
	})
	if err == nil {
		t.Fatal("Open accepted an external engine without identity storage")
	}
	if app != nil {
		t.Cleanup(func() { closeApp(t, app) })
		t.Fatal("failed Open retained an application although all cleanup completed")
	}
	if closes.Load() != 1 {
		t.Fatalf("product store closed %d times, want once after its services joined", closes.Load())
	}
}

func TestOpenAssignsServiceOnlyWhenComplete(t *testing.T) {
	app, err := Open(t.Context(), Config{DataDirectory: filepath.Join(t.TempDir(), "private"), Demo: true, OpenStores: testStores, OpenMemory: LocalMemory, OpenBindings: LocalBindings})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeApp(t, app) })
	service := app.Service
	if service == nil || service.Search == nil || service.Connections == nil || service.ComposerDrafts == nil || service.Memory == nil || service.Traces == nil || service.ConversationTabs == nil {
		t.Fatalf("assembled service is missing an owner: %+v", service)
	}
	if len(service.Targets) != 1 || len(app.Targets) != 1 {
		t.Fatalf("demo route list = %+v / %+v", service.Targets, app.Targets)
	}
	if app.deps.Connections != service.Connections || app.deps.Search != service.Search {
		t.Fatal("service owners differ from the ones the application closes")
	}
}
