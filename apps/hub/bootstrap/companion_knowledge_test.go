package bootstrap

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestBootstrapGroupCompanionRejectsPersistentMemoryAndInjectsConfirmedKnowledge(t *testing.T) {
	t.Parallel()
	bodies := make(chan json.RawMessage, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(w, "bad request", 400)
			return
		}
		bodies <- body
		waitReply(w, "", "", "group ok")
	}))
	defer server.Close()

	app, err := Open(t.Context(), Config{
		OpenStores:    LocalStores,
		OpenMemory:    LocalMemory,
		OpenBindings:  LocalBindings,
		DataDirectory: filepath.Join(t.TempDir(), "private"),
		ProviderKind:  provider.OpenAIChatKind,
		Provider:      provider.Config{Endpoint: server.URL + "/chat", Model: "gpt-5.6"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, app)

	ws := t.TempDir()
	p, err := app.Service.SaveCompanionProfile(t.Context(), hub.CompanionProfile{
		OwnerID:   hub.LocalCompanionOwner,
		Name:      "ArchBot",
		Role:      "Architect",
		Target:    app.Targets[0],
		Workspace: ws,
		Enabled:   true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	g, err := app.Service.SaveCompanionGroup(t.Context(), hub.CompanionGroup{
		OwnerID:    p.OwnerID,
		Name:       "Design Review",
		Members:    []string{p.ID},
		Workspace:  ws,
		ReplyMode:  "all",
		ReplyLimit: 1,
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Add confirmed knowledge note and run a clean group round -> verified in model payload.
	if _, err := app.Service.Companions.AddKnowledgeNote(t.Context(), g.OwnerID, g.ID, "发布门禁", "上线前必须执行竞态检测。", g.Revision); err != nil {
		t.Fatal(err)
	}
	r1, err := app.Service.RunCompanionGroup(t.Context(), g.OwnerID, g.ID, g.Revision, "请确认发布门禁要求", nil, true)
	if err != nil || r1.Status != "completed" || len(r1.KnowledgeCitations) != 1 || len(r1.KnowledgeDeliveries) != 1 {
		t.Fatalf("confirmed knowledge group round failed: status=%q cit=%d deliv=%d err=%v", r1.Status, len(r1.KnowledgeCitations), len(r1.KnowledgeDeliveries), err)
	}
	raw := string(<-bodies)
	if !strings.Contains(raw, "上线前必须执行竞态检测") {
		t.Fatalf("expected confirmed knowledge excerpt in model request:\n%s", raw)
	}

	// Enable PersistentMemory on the group member's session directly in store -> bootstrap fail-closed guard MUST block execution!
	memberSession := r1.Members[0].SessionID
	curSettings, err := app.Store.Settings(t.Context(), memberSession)
	if err != nil {
		t.Fatal(err)
	}
	curSettings.CapabilityOverride = true
	curSettings.PersistentMemory = true
	if err := app.Store.SaveSettings(t.Context(), curSettings); err != nil {
		t.Fatal(err)
	}
	// Trigger a direct Turn on the group member session (bypassing companionPromptLocked's normal settings normalization)
	// to verify bootstrap.buildAlvaRunnerFactory's defense-in-depth fail-closed guard rejects PersistentMemory=true.
	turnID, execID, done, err := app.Runtime.StartOnBranchOwned(t.Context(), memberSession, "", "must fail closed with persistent memory")
	if err == nil {
		if runErr := <-done; runErr == nil {
			t.Fatalf("expected direct Turn on group session with PersistentMemory=true to fail closed (turn=%s exec=%s)", turnID, execID)
		}
	}
	select {
	case leaked := <-bodies:
		t.Fatalf("model request was sent despite PersistentMemory=true on group session: %s", string(leaked))
	default:
	}
}
