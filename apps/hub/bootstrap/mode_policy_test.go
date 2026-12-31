package bootstrap

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestAssistantModePolicyStripsShellAndInjectsScopedMemoryIntoHTTPRequest(t *testing.T) {
	t.Parallel()
	received := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		received <- string(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"local\",\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"local\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer server.Close()

	dataDir := filepath.Join(t.TempDir(), "data")
	workDir := t.TempDir()
	a, err := Open(t.Context(), Config{
		OpenStores:    testStores,
		OpenMemory:    LocalMemory,
		OpenBindings:  LocalBindings,
		DataDirectory: dataDir,
		ProviderKind:  provider.OpenAIChatKind,
		Provider:      provider.Config{Endpoint: server.URL + "/chat", Model: "fixture"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeApp(t, a) })

	sess, err := a.Service.Create(t.Context(), "Assistant Mode Session", workDir)
	if err != nil {
		t.Fatal(err)
	}

	// Persist explicit Assistant birth-mode binding + MEMORY.md entry into dataDir/modes.
	modesDir := filepath.Join(dataDir, "modes")
	modeSvc, err := product.NewModeService(modesDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := modeSvc.BindSession(sess.ID, hub.ModeIDAssistant); err != nil {
		t.Fatal(err)
	}
	memIdx, err := product.OpenWorkspaceMemoryIndex(modesDir, workDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := memIdx.Upsert(sess.ID, product.MemoryEntry{
		ID:      "proj-release",
		Scope:   product.MemoryScopeProject,
		Title:   "发布规则",
		Summary: "永远不自动推送到远端仓库",
	}, time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	d, ok := a.Runtime.Descriptor("alva")
	if !ok {
		t.Fatal("missing alva engine descriptor")
	}
	target := a.Targets[0]
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = d.Runtime.Execute(ctx, engine.Request{
		OwnerID:         sess.ID,
		Workspace:       workDir,
		Model:           target.ModelID,
		Provider:        target.ProviderID,
		AccountSource:   target.AccountSource,
		BillingRoute:    target.BillingRoute,
		Prompt:          "hello",
		MaxTurns:        1,
		RetainWorkspace: func() (func(), error) { return func() {}, nil },
	}, func(engine.Event) error { return nil })
	if err != nil {
		t.Fatalf("execute assistant turn: %v", err)
	}

	capturedBody := <-received
	if !strings.Contains(capturedBody, "发布规则") || !strings.Contains(capturedBody, "永远不自动推送到远端仓库") {
		t.Fatalf("expected MEMORY.md snapshot in HTTP prompt payload, got:\n%s", capturedBody)
	}
	if !strings.Contains(capturedBody, "当前模式已挂载能力") {
		t.Fatalf("expected resolved mode capability summary in HTTP prompt payload, got:\n%s", capturedBody)
	}
	if !strings.Contains(capturedBody, `"name":"read"`) {
		t.Fatal("assistant cannot inspect attached workspace files")
	}
	// The read-only mode must not offer a direct write even when Shell is disabled.
	for _, forbidden := range []string{`"name":"write"`, `"name":"shell"`, `"name":"bash"`, `"name":"hub_team"`, `"name":"hub_companion"`} {
		if strings.Contains(capturedBody, forbidden) {
			t.Fatalf("assistant mode leaked tool %s into HTTP request:\n%s", forbidden, capturedBody)
		}
	}

	// A second workspace must not contain the first one's facts on the wire.
	otherDir := t.TempDir()
	other, err := a.Service.Create(ctx, "Other project", otherDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := modeSvc.BindSession(other.ID, hub.ModeIDAssistant); err != nil {
		t.Fatal(err)
	}
	if err := d.Runtime.Execute(ctx, engine.Request{
		OwnerID: other.ID, Workspace: other.Workspace, Model: target.ModelID, Provider: target.ProviderID,
		AccountSource: target.AccountSource, BillingRoute: target.BillingRoute, Prompt: "hello", MaxTurns: 1,
		RetainWorkspace: func() (func(), error) { return func() {}, nil },
	}, func(engine.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if body := <-received; strings.Contains(body, "发布规则") || strings.Contains(body, "永远不自动推送到远端仓库") {
		t.Fatal("project A memory reached the model in project B")
	}
	// Explicit coding keeps write access. A pure dialogue custom mode gets
	// neither read nor write, even if the host has both enabled.
	custom, err := modeSvc.CloneFromTemplate(hub.ModeIDAssistant, "dialogue", "对话")
	if err != nil {
		t.Fatal(err)
	}
	custom.AI.CapabilityPacks = nil
	custom.AI.MemoryScope = hub.ModeMemoryScopeNone
	if _, err := modeSvc.Save(custom); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{hub.ModeIDCoding, custom.ID} {
		session, err := a.Service.Create(ctx, id, workDir)
		if err != nil {
			t.Fatal(err)
		}
		if err := modeSvc.BindSession(session.ID, id); err != nil {
			t.Fatal(err)
		}
		if err := d.Runtime.Execute(ctx, engine.Request{
			OwnerID: session.ID, Workspace: session.Workspace, Model: target.ModelID, Provider: target.ProviderID,
			AccountSource: target.AccountSource, BillingRoute: target.BillingRoute, Prompt: "hello", MaxTurns: 1,
			RetainWorkspace: func() (func(), error) { return func() {}, nil },
		}, func(engine.Event) error { return nil }); err != nil {
			t.Fatal(err)
		}
		body := <-received
		for _, fragment := range []string{`"name":"read"`, `"name":"write"`, `"name":"find_files"`, "You are Alva, a coding assistant.", "发布规则"} {
			if strings.Contains(body, fragment) != (id == hub.ModeIDCoding) {
				t.Fatalf("wrong file, prompt, or memory access for mode %s: %s", id, fragment)
			}
		}
		if id == hub.ModeIDCoding {
			for _, forbidden := range []string{`"name":"hub_team"`, `"name":"hub_companion"`} {
				if strings.Contains(body, forbidden) {
					t.Fatalf("ordinary coding mode leaked team tool %s into HTTP request", forbidden)
				}
			}
		}
	}
}
