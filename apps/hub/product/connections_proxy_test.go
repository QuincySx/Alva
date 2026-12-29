package product

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestConnectionsServicePersistsAndRoutesCatalogThroughExplicitProxy(t *testing.T) {
	var proxyHits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"proxied-model"}]}`))
	}))
	defer proxy.Close()

	svc := catalogServiceFixture(t)
	draft := hub.ConnectionUpdate{
		Name:       "Proxied Gateway",
		Protocol:   "openai_chat",
		Endpoint:   "http://upstream.invalid/v1/chat/completions",
		CatalogURL: "http://upstream.invalid/v1/models",
		ProxyURL:   proxy.URL,
		Auth:       "api_key",
		APIKey:     "sk-proxy-test-123456",
		Enabled:    true,
		Models:     []hub.ConnectionModel{{ID: "proxied-model", Enabled: true}},
	}

	catalog, err := svc.FetchModels(t.Context(), draft)
	if err != nil {
		t.Fatalf("FetchModels through proxy: %v", err)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].ID != "proxied-model" {
		t.Fatalf("unexpected catalog models: %+v", catalog.Models)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected 1 proxy hit during FetchModels, got %d", proxyHits.Load())
	}

	saved, err := svc.Save(t.Context(), draft)
	if err != nil {
		t.Fatalf("Save proxied connection: %v", err)
	}
	if saved.ProxyURL != proxy.URL {
		t.Fatalf("saved ProxyURL = %q, want %q", saved.ProxyURL, proxy.URL)
	}

	resolved, err := svc.ResolveTargetKeys(t.Context(), hub.Target{
		EngineID:      "alva",
		ProviderID:    "openai_chat",
		ModelID:       "proxied-model",
		AccountSource: "connection:" + saved.ID,
		BillingRoute:  saved.Endpoint,
	})
	if err != nil {
		t.Fatalf("ResolveTargetKeys: %v", err)
	}
	if resolved.Config.ProxyURL != proxy.URL {
		t.Fatalf("resolved Config.ProxyURL = %q, want %q", resolved.Config.ProxyURL, proxy.URL)
	}
}
