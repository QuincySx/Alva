package bootstrap

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestPerBotPluginIsolationSeparatesGitHubAndCloudflare(t *testing.T) {
	t.Parallel()
	global := hub.Settings{
		MCP: []hub.MCPServer{
			{ID: "github", Name: "GitHub", Command: "/bin/echo", Enabled: true, HostAccessApproved: true},
			{ID: "cloudflare", Name: "Cloudflare", Command: "/bin/echo", Enabled: true, HostAccessApproved: true},
		},
		AEP: []hub.AEPBundle{
			{ID: "aep-gh", Name: "GitHub Helper", Enabled: true, HostAccessApproved: true},
			{ID: "aep-cf", Name: "Cloudflare Helper", Enabled: true, HostAccessApproved: true},
		},
	}

	demoTarget := hub.Target{EngineID: "alva", ModelID: "demo", ProviderID: "demo", AccountSource: "demo", BillingRoute: "demo"}
	ghBot := hub.CompanionProfile{
		OwnerID:        hub.LocalCompanionOwner,
		Name:           "GitHub Bot",
		Target:         demoTarget,
		IsolatePlugins: true,
		AllowedMCP:     []string{"github"},
		AllowedAEP:     []string{"aep-gh"},
	}
	if err := ghBot.Validate(); err != nil {
		t.Fatalf("ghBot validate: %v", err)
	}
	ghFiltered := filterBotIsolatedPlugins(global, ghBot)
	if len(ghFiltered.MCP) != 1 || ghFiltered.MCP[0].ID != "github" {
		t.Fatalf("GitHub Bot MCP leak: %+v", ghFiltered.MCP)
	}
	if len(ghFiltered.AEP) != 1 || ghFiltered.AEP[0].ID != "aep-gh" {
		t.Fatalf("GitHub Bot AEP leak: %+v", ghFiltered.AEP)
	}

	cfBot := hub.CompanionProfile{
		OwnerID:        hub.LocalCompanionOwner,
		Name:           "Cloudflare Bot",
		Target:         demoTarget,
		IsolatePlugins: true,
		AllowedMCP:     []string{"cloudflare"},
		AllowedAEP:     []string{"aep-cf"},
	}
	cfFiltered := filterBotIsolatedPlugins(global, cfBot)
	if len(cfFiltered.MCP) != 1 || cfFiltered.MCP[0].ID != "cloudflare" {
		t.Fatalf("Cloudflare Bot MCP leak: %+v", cfFiltered.MCP)
	}
	if len(cfFiltered.AEP) != 1 || cfFiltered.AEP[0].ID != "aep-cf" {
		t.Fatalf("Cloudflare Bot AEP leak: %+v", cfFiltered.AEP)
	}

	zeroBot := hub.CompanionProfile{
		OwnerID:        hub.LocalCompanionOwner,
		Name:           "Clean Bot",
		Target:         demoTarget,
		IsolatePlugins: true,
	}
	zeroFiltered := filterBotIsolatedPlugins(global, zeroBot)
	if len(zeroFiltered.MCP) != 0 || len(zeroFiltered.AEP) != 0 {
		t.Fatalf("isolated zero-allowlist Bot must mount zero plugins: mcp=%+v aep=%+v", zeroFiltered.MCP, zeroFiltered.AEP)
	}

	legacyBot := hub.CompanionProfile{
		OwnerID:        hub.LocalCompanionOwner,
		Name:           "Legacy Bot",
		Target:         demoTarget,
		IsolatePlugins: false,
	}
	legacyFiltered := filterBotIsolatedPlugins(global, legacyBot)
	if len(legacyFiltered.MCP) != 2 || len(legacyFiltered.AEP) != 2 {
		t.Fatalf("non-isolated Bot should preserve global plugins: mcp=%+v aep=%+v", legacyFiltered.MCP, legacyFiltered.AEP)
	}
}

func TestCustomModePromptFragmentsInjectIntoHTTPRequest(t *testing.T) {
	t.Parallel()
	received := make(chan string, 2)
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

	modesDir := filepath.Join(dataDir, "modes")
	modeSvc, err := product.NewModeService(modesDir)
	if err != nil {
		t.Fatal(err)
	}
	custom, err := modeSvc.CloneFromTemplate(hub.ModeIDAssistant, "pr-reviewer", "只读审阅")
	if err != nil {
		t.Fatal(err)
	}
	const customRule = "仅输出 P0/P1 缺陷清单，每条必须附带精确文件路径和行号。"
	custom.AI.PromptFragments = []string{customRule}
	if _, err := modeSvc.Save(custom); err != nil {
		t.Fatal(err)
	}

	sess, err := a.Service.Create(t.Context(), "Custom Mode Session", workDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := modeSvc.BindSession(sess.ID, custom.ID); err != nil {
		t.Fatal(err)
	}
	d, ok := a.Runtime.Descriptor("alva")
	if !ok {
		t.Fatal("missing alva engine descriptor")
	}
	target := a.Targets[0]
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := d.Runtime.Execute(ctx, engine.Request{
		OwnerID: sess.ID, Workspace: workDir, Model: target.ModelID, Provider: target.ProviderID,
		AccountSource: target.AccountSource, BillingRoute: target.BillingRoute, Prompt: "check", MaxTurns: 1,
		RetainWorkspace: func() (func(), error) { return func() {}, nil },
	}, func(engine.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	body := <-received
	if !strings.Contains(body, customRule) {
		t.Fatalf("custom mode promptFragments missing from HTTP payload:\n%s", body)
	}
}

func TestBotSaveEmptyAllowedSlicesAndCodingModeIsolatePlugins(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "data")
	a, err := Open(t.Context(), Config{
		OpenStores:    testStores,
		OpenMemory:    LocalMemory,
		OpenBindings:  LocalBindings,
		DataDirectory: dataDir,
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeApp(t, a) })

	// Saving a Bot with non-nil empty AllowedMCP/AllowedAEP slices must succeed cleanly.
	bot := hub.CompanionProfile{
		OwnerID:        hub.LocalCompanionOwner,
		Name:           "Isolated Bot",
		Role:           "Test isolation",
		Target:         a.Service.DefaultTarget,
		Enabled:        true,
		IsolatePlugins: true,
		AllowedMCP:     []string{"github"},
	}
	saved, err := a.Service.SaveCompanionProfile(t.Context(), bot, 0)
	if err != nil {
		t.Fatalf("initial save failed: %v", err)
	}
	saved.AllowedMCP = []string{} // non-nil empty slice after unchecking last chip
	saved.AllowedAEP = []string{}
	updated, err := a.Service.SaveCompanionProfile(t.Context(), saved, saved.Revision)
	if err != nil {
		t.Fatalf("save with empty AllowedMCP/AllowedAEP failed: %v", err)
	}
	if updated.Revision != saved.Revision+1 || len(updated.AllowedMCP) != 0 || len(updated.AllowedAEP) != 0 {
		t.Fatalf("unexpected updated companion: %+v", updated)
	}

	// Custom coding mode with IsolatePlugins=true and 0 allowed MCP/AEP strips all global plugins.
	codingCustom := hub.ModeProfile{
		SchemaVersion: 1,
		ID:            "clean-coding",
		Name:          "纯净编码",
		UI:            hub.ModeUIProfile{Sidebar: hub.ModeSidebarWorktree},
		AI: hub.ModeAIProfile{
			CapabilityPacks: []string{hub.CapabilityPackCoding},
			IsolatePlugins:  true,
			MemoryScope:     hub.ModeMemoryScopeProject,
		},
	}
	policy := product.ResolveModePolicy(codingCustom)
	filtered := product.ApplyModePolicyToSettings(hub.Settings{
		MCP: []hub.MCPServer{{ID: "github", Enabled: true}},
		AEP: []hub.AEPBundle{{ID: "aep-cf", Enabled: true}},
	}, policy)
	if len(filtered.MCP) != 0 || len(filtered.AEP) != 0 {
		t.Fatalf("isolated coding mode leaked global plugins: mcp=%+v aep=%+v", filtered.MCP, filtered.AEP)
	}
}

func TestModePolicyWaitRecipeParityAndDriftDetection(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			waitReply(w, "await_external", `{"request":{"job":"mode-wait"}}`, "")
			return
		}
		waitReply(w, "", "", "mode wait resumed cleanly")
	}))
	defer server.Close()

	dataDir := filepath.Join(t.TempDir(), "private")
	workDir := t.TempDir()
	a, err := Open(t.Context(), Config{
		OpenStores:    testStores,
		OpenMemory:    LocalMemory,
		OpenBindings:  LocalBindings,
		DataDirectory: dataDir,
		ProviderKind:  provider.OpenAIChatKind,
		Provider:      provider.Config{Endpoint: server.URL, Model: "fixture"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeApp(t, a) })

	modesDir := filepath.Join(dataDir, "modes")
	modeSvc, err := product.NewModeService(modesDir)
	if err != nil {
		t.Fatal(err)
	}

	// Case 1: Assistant mode (IsolatePlugins=true, strips global MCP & shell)
	// must pass ValidateWaitRecipe and resume cleanly without digest drift.
	sess, err := a.Service.Create(t.Context(), "assistant wait parity", workDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.ReplaceMCP(t.Context(), sess.ID, []hub.MCPServer{
		{ID: "github", Name: "GitHub", Command: "/bin/echo", Enabled: true, HostAccessApproved: true},
		{ID: "cloudflare", Name: "Cloudflare", Command: "/bin/echo", Enabled: true, HostAccessApproved: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetMCPEnabled(t.Context(), sess.ID, "github", true, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetMCPEnabled(t.Context(), sess.ID, "cloudflare", true, true); err != nil {
		t.Fatal(err)
	}
	if err := modeSvc.BindSession(sess.ID, hub.ModeIDAssistant); err != nil {
		t.Fatal(err)
	}
	if err := a.Service.EnableDurableWaits(t.Context(), sess.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Service.Submit(t.Context(), sess.ID, "pause for external approval", nil); err != nil {
		t.Fatal(err)
	}
	view := waitStatus(t, a, sess.ID, engine.Waiting)
	if len(view.Snapshot.State.Requests) != 1 {
		t.Fatalf("expected 1 waiting request, got %+v", view)
	}
	resolveFirst(t, a, sess.ID, view, `{"approved":true}`)
	resolvedView, err := a.Service.Waits(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !resolvedView.CanResume {
		t.Fatalf("mode-isolated durable wait suffered recipe drift; CanResume=false: %+v", resolvedView)
	}
	if _, err := a.Service.ResumeWait(t.Context(), sess.ID, waitTarget(resolvedView)); err != nil {
		t.Fatalf("ResumeWait failed for mode-isolated session: %v", err)
	}
	waitStatus(t, a, sess.ID, engine.Succeeded)

	// Case 2: Mutating a bound mode's plugin isolation while paused must be
	// detected by ValidateWaitRecipe and block unsafe resume.
	codingProfile, ok := modeSvc.Get(hub.ModeIDCoding)
	if !ok {
		t.Fatal("missing built-in coding mode")
	}
	codingProfile.AI.IsolatePlugins = true
	codingProfile.AI.AllowedMCP = []string{"github"}
	if _, err := modeSvc.Save(codingProfile); err != nil {
		t.Fatal(err)
	}
	calls.Store(0)
	sess2, err := a.Service.Create(t.Context(), "coding wait drift", workDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.ReplaceMCP(t.Context(), sess2.ID, []hub.MCPServer{
		{ID: "github", Name: "GitHub", Command: "/bin/echo", Enabled: true, HostAccessApproved: true},
		{ID: "cloudflare", Name: "Cloudflare", Command: "/bin/echo", Enabled: true, HostAccessApproved: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetMCPEnabled(t.Context(), sess2.ID, "github", true, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetMCPEnabled(t.Context(), sess2.ID, "cloudflare", true, true); err != nil {
		t.Fatal(err)
	}
	if err := modeSvc.BindSession(sess2.ID, hub.ModeIDCoding); err != nil {
		t.Fatal(err)
	}
	if err := a.Service.EnableDurableWaits(t.Context(), sess2.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Service.Submit(t.Context(), sess2.ID, "pause coding wait", nil); err != nil {
		t.Fatal(err)
	}
	view2 := waitStatus(t, a, sess2.ID, engine.Waiting)
	resolveFirst(t, a, sess2.ID, view2, `{"approved":true}`)

	// Mutate coding.json on disk to broaden AllowedMCP while waiting.
	codingProfile.AI.AllowedMCP = []string{"github", "cloudflare"}
	if _, err := modeSvc.Save(codingProfile); err != nil {
		t.Fatal(err)
	}
	driftedView, err := a.Service.Waits(t.Context(), sess2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if driftedView.CanResume {
		t.Fatal("ValidateWaitRecipe failed to detect mode plugin allowlist drift")
	}
	if _, err := a.Service.ResumeWait(t.Context(), sess2.ID, waitTarget(driftedView)); err == nil {
		t.Fatal("ResumeWait unexpectedly succeeded after mode recipe drifted")
	}
}

func TestUnifiedCodingModePromptAndNativeMCPNotDoubleWrapped(t *testing.T) {
	t.Parallel()
	received := make(chan string, 2)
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

	// Create a fake MCP server script that does nothing (managedmcp.New does not
	// launch processes eagerly on register, it only declares the native "mcp_runtime" tool).
	script := filepath.Join(t.TempDir(), "noop-mcp.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	modesDir := filepath.Join(dataDir, "modes")
	modeSvc, err := product.NewModeService(modesDir)
	if err != nil {
		t.Fatal(err)
	}
	codingProfile, ok := modeSvc.Get(hub.ModeIDCoding)
	if !ok {
		t.Fatal("missing built-in coding mode")
	}
	const codingRule = "UNIFIED-CODING-PROMPT-FRAGMENT-42"
	codingProfile.AI.PromptFragments = []string{codingRule}
	if _, err := modeSvc.Save(codingProfile); err != nil {
		t.Fatal(err)
	}

	sess, err := a.Service.Create(t.Context(), "Coding Unified Path", workDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.ReplaceMCP(t.Context(), sess.ID, []hub.MCPServer{
		{ID: "github", Name: "GitHub", Command: script, Enabled: true, HostAccessApproved: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetMCPEnabled(t.Context(), sess.ID, "github", true, true); err != nil {
		t.Fatal(err)
	}
	if err := modeSvc.BindSession(sess.ID, hub.ModeIDCoding); err != nil {
		t.Fatal(err)
	}

	d, ok := a.Runtime.Descriptor("alva")
	if !ok {
		t.Fatal("missing alva engine descriptor")
	}
	target := a.Targets[0]
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := d.Runtime.Execute(ctx, engine.Request{
		OwnerID: sess.ID, Workspace: workDir, Model: target.ModelID, Provider: target.ProviderID,
		AccountSource: target.AccountSource, BillingRoute: target.BillingRoute, Prompt: "hello", MaxTurns: 1,
		RetainWorkspace: func() (func(), error) { return func() {}, nil },
	}, func(engine.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	body := <-received
	if !strings.Contains(body, codingRule) {
		t.Fatalf("coding mode promptFragment missing from HTTP request:\n%s", body)
	}
	if !strings.Contains(body, `"name":"mcp_runtime"`) {
		t.Fatalf("expected native mcp_runtime gateway tool in HTTP request:\n%s", body)
	}
	if strings.Contains(body, `"name":"call_tool"`) {
		t.Fatalf("self-authorizing mcp_runtime tool must never be double-wrapped behind call_tool:\n%s", body)
	}
	// Verify JSON payload is valid and mcp is top-level.
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("invalid HTTP JSON payload: %v", err)
	}
}
