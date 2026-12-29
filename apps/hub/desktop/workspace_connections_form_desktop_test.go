//go:build desktop

package hubdesktop

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestConnectionManagerFetchOpensCatalogAndPreservesExistingModels(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer "+keyAlpha {
			t.Error("catalog did not use the saved credential at the configured endpoint")
		}
		fmt.Fprint(w, `{"data":[{"id":"beta-model"},{"id":"new-model"}]}`)
	}))
	defer server.Close()
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "Imported", server.URL, keyAlpha)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	writes := store.writes.Load()
	connectionClick(t, tester, "Fetch models from catalog")
	settleConnectionProbe(t, p, tester)
	connectionClick(t, tester, "Added catalog model beta-model")
	connectionClick(t, tester, "Add catalog model new-model")
	saveConnectionsScreenshotPair(t, tester, "connection-catalog")
	connectionClick(t, tester, "Remove catalog model new-model")
	if !slices.Equal(p.connections.draft.Models, entry.Models) || calls.Load() != 1 || store.writes.Load() != writes {
		t.Fatal("catalog toggle lost saved model metadata, refetched or wrote before Save")
	}
	connectionClick(t, tester, "Add catalog model new-model")
	connectionClick(t, tester, "Manage draft models")
	connectionClick(t, tester, "Enable model new-model")
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Choose connection models")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	saved := s.Connections.Snapshot()[0]
	if calls.Load() != 1 || saved.Revision != entry.Revision+1 || len(saved.Models) != 4 || !slices.Equal(saved.Models[:3], entry.Models) || saved.Models[3].Enabled || saved.Models[3].ID != "new-model" {
		t.Fatalf("reopening the catalog refetched or changed the draft (%d requests)", calls.Load())
	}
}

func TestConnectionFormEmptyCatalogManualFallbackAndCancel(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				if status == http.StatusOK {
					fmt.Fprint(w, `{"data":[]}`)
					return
				}
				fmt.Fprint(w, "private-response-body")
			}))
			defer server.Close()
			s, store := connectionsFixture(t)
			p := NewNativePage(s)
			tester := openConnectionTestPage(t, p, 960, 680)
			startLocalCatalogForm(t, p, tester, server.URL)
			connectionClick(t, tester, "Check connection model list")
			settleConnectionProbe(t, p, tester)
			message := map[int]string{200: "空的模型列表", 404: "未提供可读取的模型列表", 401: "HTTP 401", 403: "HTTP 403"}[status]
			if !hasTextContaining(tester, message) || hasTextContaining(tester, "private-response-body") {
				t.Fatal("missing safe provider status", status)
			}
			if status == http.StatusOK {
				saveConnectionsScreenshotPair(t, tester, "connection-empty")
			}
			connectionClick(t, tester, "Manage draft models")
			connectionType(t, tester, "Edit 模型 ID", "manual")
			tester.Key(0, ui.KeyEnter)
			connectionClick(t, tester, "Remove model manual")
			connectionClick(t, tester, "Back from connection form")
			if len(p.connections.draft.Models) != 0 || !hasTextContaining(tester, message) {
				t.Fatal("empty draft lost its receipt or did not return to the original form")
			}
			tester.Key(0, ui.KeyEscape)
			if p.connections.mode != "" || store.writes.Load() != 0 || s.Runtime.HasActive() {
				t.Fatal("escaping a checked draft changed storage or launched a run")
			}
		})
	}
}

func TestConnectionFormAdvancedRoutingStaysEditable(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	startOpenAIConnection(t, tester)
	connectionClick(t, tester, "Connection details")
	connectionClick(t, tester, "OpenRouter provider options toggle")
	connectionClick(t, tester, "OpenRouter Zero Data Retention")
	connectionType(t, tester, "OpenRouter provider only", "one, two")
	connectionClick(t, tester, "Finish connection options")
	connectionClick(t, tester, "OpenRouter provider options toggle")
	if opts := p.connections.buildProviderOptions().OpenRouter; opts == nil || !opts.ZeroDataRetention || !slices.Equal(opts.Only, []string{"one", "two"}) {
		t.Fatal("advanced options disappeared or lost their draft after the first change")
	}
	saveConnectionsScreenshotPair(t, tester, "connection-routing")
	connectionClick(t, tester, "Finish connection options")
	connectionClick(t, tester, "Connection details")
	connectionClick(t, tester, "Enable connection draft")
	connectionClick(t, tester, "Finish connection options")
	if p.connections.draft.Enabled || !tester.HasText("保存后停用") || store.writes.Load() != 0 {
		t.Fatal("changing the draft should show its future state without writing")
	}
	connectionClick(t, tester, "Cancel connection draft")
}

func TestConnectionFormBackupOnlyCountsPrimaryAndMasksAfterNavigation(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	startOpenAIConnection(t, tester)
	for range hub.MaxConnectionKeys {
		connectionClick(t, tester, "Add backup key")
	}
	if len(p.connections.keyRows) != hub.MaxConnectionKeys-1 {
		t.Fatal("primary slot was not reserved while empty")
	}
	connectionType(t, tester, "Backup key 1", keyAlpha)
	p.connections.keyRows[0].reveal = true
	tester.Frame()
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Add OpenAI connection")
	if p.connections.keyRows[0].reveal || strings.Contains(strings.Join(tester.Texts(), ""), keyAlpha) {
		t.Fatal("return to the same source left a backup key visible")
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entries := s.Connections.Snapshot()
	if len(entries) != 1 || entries[0].Auth != "api_key" || !slices.Equal(storedKeys(t, store, entries[0]), []string{keyAlpha}) {
		t.Fatal("a single nonempty backup was not saved as the first credential")
	}
	connectionClick(t, tester, "Edit connection")
	connectionClick(t, tester, "Delete key 1")
	connectionType(t, tester, "Edit API Key", keyBravo)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if !slices.Equal(storedKeys(t, store, s.Connections.Snapshot()[0]), []string{keyBravo}) {
		t.Fatal("could not replace the last deleted key")
	}
}

func TestConnectionFormRecoverKeepsBackupChangesUntilExplicitSave(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	startOpenAIConnection(t, tester)
	connectionType(t, tester, "Edit API Key", keyAlpha)
	connectionClick(t, tester, "Add backup key")
	connectionType(t, tester, "Backup key 1", keyBravo)
	store.loseReceipt.Store(true)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	store.loseReceipt.Store(false)
	connectionType(t, tester, "Backup key 1", keyCarol)
	connectionClick(t, tester, "Recover connection creation")
	settleConnections(t, p, tester)
	entries := s.Connections.Snapshot()
	if len(entries) != 1 || !slices.Equal(storedKeys(t, store, entries[0]), []string{keyAlpha, keyBravo}) || p.connections.mode != "form" {
		t.Fatal("recovery did not retain the original write and separate later draft")
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entries = s.Connections.Snapshot()
	if len(entries) != 1 || entries[0].Revision != 2 || !slices.Equal(storedKeys(t, store, entries[0]), []string{keyAlpha, keyCarol}) {
		t.Fatal("explicit update after creation recovery lost a newer backup")
	}
}

func TestConnectionCatalogPreselectBatchSelectionAndHomeDefaultBind(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"id":"openai/gpt-5","name":"GPT-5"},
			{"id":"openai/gpt-4.1","name":"GPT-4.1"},
			{"id":"anthropic/claude-sonnet-4","name":"Claude Sonnet 4"},
			{"id":"anthropic/claude-opus-4","name":"Claude Opus 4"},
			{"id":"google/gemini-2.5-pro","name":"Gemini 2.5 Pro"}
		]}`)
	}))
	defer server.Close()

	s, _ := connectionsFixture(t)
	p := NewNativePage(s)
	tester := workspaceShellTester(p, 1120, 760)

	// Start from Home first-connection flow.
	p.openFirstConnection()
	tester.Frame()
	p.connections.source = "Local"
	p.connections.mode = "form"
	p.connections.draft = hub.ConnectionUpdate{
		Name:       "Multi",
		Protocol:   "openai_chat",
		Auth:       "none",
		Endpoint:   server.URL + "/v1/chat/completions",
		CatalogURL: server.URL + "/v1/models",
		Enabled:    true,
	}
	tester.Frame()

	// Checking model list auto-preselects the first 3 discovered models without mutating catalogModels.
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	if len(p.connections.draft.Models) != 3 {
		t.Fatalf("expected 3 preselected models, got %d (%+v)", len(p.connections.draft.Models), p.connections.draft.Models)
	}
	for _, candidate := range p.connections.catalogModels {
		if candidate.Enabled {
			t.Fatalf("preselecting mutated fetched catalog entry %q", candidate.ID)
		}
	}

	// Clear all -> 0 selected, Select all -> all 5 selected.
	connectionClick(t, tester, "Clear selected catalog models")
	if len(p.connections.draft.Models) != 0 {
		t.Fatalf("Clear all left %d models", len(p.connections.draft.Models))
	}
	connectionClick(t, tester, "Select all catalog models")
	if len(p.connections.draft.Models) != 5 {
		t.Fatalf("Select all picked %d models, want 5", len(p.connections.draft.Models))
	}

	// Clear all, filter by search ("claude"), and select current group/filter only.
	connectionClick(t, tester, "Clear selected catalog models")
	connectionType(t, tester, "Search fetched models", "claude")
	connectionClick(t, tester, "Select current catalog group")
	if len(p.connections.draft.Models) != 2 {
		t.Fatalf("Select current filter picked %d models, want 2 (%+v)", len(p.connections.draft.Models), p.connections.draft.Models)
	}
	connectionClick(t, tester, "Deselect current catalog group")
	if len(p.connections.draft.Models) != 0 {
		t.Fatalf("Deselect current filter left %d models", len(p.connections.draft.Models))
	}

	// Re-select current group and save -> Home composer immediately selects the new connection's model.
	connectionClick(t, tester, "Select current catalog group")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if p.pane != "" {
		t.Fatalf("expected first connection save to return to Home composer, got pane=%q", p.pane)
	}
	gotTarget := p.workspaceComposerTarget()
	savedEntries := s.Connections.Snapshot()
	if len(savedEntries) == 0 {
		t.Fatal("expected saved connection")
	}
	if account, ok := hub.ConnectionAccount(gotTarget); !ok || account != savedEntries[0].ID || !strings.Contains(gotTarget.ModelID, "claude") {
		t.Fatalf("expected Home composer to default-select new connection model, got %+v (saved=%q)", gotTarget, savedEntries[0].ID)
	}
}
