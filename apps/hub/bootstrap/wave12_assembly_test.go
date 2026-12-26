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

func TestGroupCompanionSessionOmitsHubTeamTool(t *testing.T) {
	t.Parallel()
	bodies := make(chan json.RawMessage, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&body); err != nil {
			http.Error(w, "bad request", 400)
			return
		}
		bodies <- body
		waitReply(w, "", "", "ok")
	}))
	defer server.Close()

	app, err := Open(t.Context(), Config{
		OpenStores:    testStores,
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

	p, err := app.Service.SaveCompanionProfile(t.Context(), hub.CompanionProfile{
		OwnerID: hub.LocalCompanionOwner,
		Name:    "member",
		Role:    "group analyst",
		Target:  app.Targets[0],
		Enabled: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	g, err := app.Service.SaveCompanionGroup(t.Context(), hub.CompanionGroup{
		OwnerID:    p.OwnerID,
		Name:       "isolated-group",
		Members:    []string{p.ID},
		Workspace:  t.TempDir(),
		ReplyMode:  "all",
		ReplyLimit: 1,
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	round, err := app.Service.RunCompanionGroup(t.Context(), p.OwnerID, g.ID, g.Revision, "analyze this", nil, true)
	if err != nil || round.Status != "completed" {
		t.Fatalf("RunCompanionGroup failed: status=%q err=%v", round.Status, err)
	}
	groupReq := string(<-bodies)
	if strings.Contains(groupReq, `"hub_team"`) {
		t.Fatal("group companion member session unexpectedly mounted hub_team tool")
	}

	// Non-group 1:1 companion session retains hub_team capability.
	if _, err = app.Service.SubmitCompanion(t.Context(), p.OwnerID, p.ID, "coordinate work", true); err != nil {
		t.Fatalf("SubmitCompanion failed: %v", err)
	}
	privateReq := string(<-bodies)
	if !strings.Contains(privateReq, `"hub_team"`) {
		t.Fatal("1:1 companion session unexpectedly lost hub_team tool")
	}
}
