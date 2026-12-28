package bootstrap

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// Exercise native tool registration, approval, actual SSE message conversion,
// and both group requests against a local, scripted provider.
func TestCompanionAgentCreatesAutoGroup(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	create := make(chan string, 1)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&raw); err != nil {
			http.Error(w, "bad request", 400)
			return
		}
		request := string(raw)
		n := calls.Add(1)
		if strings.Contains(request, `"hub_companion"`) != (n <= 2) {
			t.Errorf("unexpected group management tool exposure on request %d", n)
		}
		switch n {
		case 1:
			waitReply(w, "hub_companion", <-create, "")
		case 2:
			waitReply(w, "", "", "群已创建")
		case 3:
			if !strings.Contains(request, "ALVA_MODE=") {
				t.Error("first speaker did not receive the choice")
			}
			waitReply(w, "", "", "ALVA_MODE=critic\nCANDIDATE-42")
		case 4:
			if !strings.Contains(request, "CANDIDATE-42") || !strings.Contains(request, "Verdict: PASS") || strings.Contains(request, "ALVA_MODE=") {
				t.Error("second speaker did not receive a clean review request")
			}
			waitReply(w, "", "", "Verdict: PASS")
		default:
			t.Errorf("unexpected model call %d", n)
			waitReply(w, "", "", "stop")
		}
	}))
	defer server.Close()
	app, err := Open(ctx, waitConfig(t, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, app)
	var ids []string
	for _, name := range []string{"研发", "复核"} {
		p, err := app.Service.SaveCompanionProfile(ctx, hub.CompanionProfile{
			OwnerID: hub.LocalCompanionOwner, Name: name, Target: app.Targets[0], Enabled: true,
		}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	args, err := json.Marshal(map[string]any{"action": "create_group", "name": "发布检查", "member_ids": ids})
	if err != nil {
		t.Fatal(err)
	}
	create <- string(args)
	lead, err := createLive(app.Service, ctx, "coordinator", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.Service.Submit(ctx, lead.ID, "帮我建一个发布检查群", nil); err != nil {
		t.Fatal(err)
	}
	approval := nextApproval(t, app, lead.ID)
	if groups, err := app.Service.Companions.Groups(ctx, hub.LocalCompanionOwner); err != nil || len(groups) != 0 {
		t.Fatal("group created before approval", err)
	}
	if err := app.Service.RespondApproval(ctx, lead.ID, approval.ID, true); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, app, lead.ID, engine.Succeeded)
	groups, err := app.Service.Companions.Groups(ctx, hub.LocalCompanionOwner)
	if err != nil || len(groups) != 1 || calls.Load() != 2 || groups[0].ContextMode != hub.CompanionContextAuto {
		t.Fatal("expected one idle auto group", groups, calls.Load(), err)
	}
	g := groups[0]
	round, err := app.Service.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "先给方案，再评审", ids, true)
	if err != nil || round.Status != "completed" || round.SelectionSource != "model" || round.SelectedMode != hub.CompanionContextCritic || calls.Load() != 4 {
		t.Fatal("native selection failed", round.Status, round.SelectionSource, round.SelectedMode, calls.Load(), err)
	}
}
