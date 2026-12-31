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
