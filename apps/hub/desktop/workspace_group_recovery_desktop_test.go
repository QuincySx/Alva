//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/egoist/mygo/ui"
)

func TestGroupInterruptedMemberRecovery(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := calls.Add(1)
		if n == 2 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"reply-%d\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", n)
	}))
	defer upstream.Close()
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{OpenStores: bootstrap.LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	const owner = hub.LocalCompanionOwner
	var ids []string
	for _, label := range []string{"答复", "连接中断的仓库签收复核员", "未点名", "北仓", "南仓"} {
		member, err := app.Service.SaveCompanionProfile(t.Context(), hub.CompanionProfile{OwnerID: owner, Name: label, Target: app.Service.DefaultTarget, Enabled: true}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, member.ID)
	}
	g, err := app.Service.SaveCompanionGroup(t.Context(), hub.CompanionGroup{OwnerID: owner, Name: "仓库", Members: ids, ReplyMode: "all", ReplyLimit: 5, ContextMode: hub.CompanionContextIndependent, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	const prompt = "请各自提供签收记录"
	r, err := app.Service.RunCompanionGroup(t.Context(), owner, g.ID, g.Revision, prompt, []string{ids[0], ids[1], ids[3], ids[4]}, true)
	if err == nil || calls.Load() != 2 || r.Status != "unknown" || r.NextMember != 1 {
		t.Fatalf("wanted a partial round, got %s after %d calls, err=%v", r.Status, calls.Load(), err)
	}
	p := NewNativePage(app.Service)
	u := ui.NewTester(workspaceStaticView(p), 846, 650)
	v := &p.companions
	p.openWorkspaceCompanions()
	waitWorkspace(t, p, u, func() bool { return v.loaded && !v.busy })
	p.selectWorkspaceCompanionGroup(g)
	waitWorkspace(t, p, u, func() bool { return !v.busy && len(v.rounds) == 1 })
	u.Frame()
	p.pollWorkspaceCompanions()
	if v.busy {
		t.Fatal("an immediate observer poll disabled the recovery buttons after a completed read")
	}
	if _, found := u.Find("Stop companion group round"); found {
		t.Fatal("a failed member with no running operation still showed Stop")
	}
	if !u.HasText("1/4 人已回复") || u.HasText("credential: model endpoint returned HTTP 401") {
		t.Fatal("missing progress or untranslated model error")
	}
	if got := v.unsentGroupMembers(r); len(got) != 2 || got[0] != ids[3] || got[1] != ids[4] {
		t.Fatal("incorrect unsent list", got)
	}
	v.prompt = "另一个人的草稿"
	if len(v.unsentGroupMembers(r)) != 0 {
		t.Fatal("a different draft can be overwritten")
	}
	v.prompt = ""
	changed := r
	changed.Revision++
	if v.failedGroupMember(changed) {
		t.Fatal("stale review matched another revision")
	}
	changed = r
	changed.ContextMode = hub.CompanionContextVote
	v.group.ContextMode = changed.ContextMode
	if len(v.unsentGroupMembers(changed)) != 0 {
		t.Fatal("parallel votes cannot infer recipients from a single cursor")
	}
	v.group.ContextMode = r.ContextMode
	for _, action := range []string{"Review group round termination ", "Cancel group round termination ", "Review group round termination ", "Prepare unsent group recipients "} {
		companionClick(t, u, action+r.ID)
	}
	waitWorkspace(t, p, u, func() bool { return !v.busy && len(v.rounds) == 1 && v.rounds[0].Status == "cancelled" })
	if calls.Load() != 2 || v.prompt != prompt || v.approved || len(v.approvedProfiles) != 0 || !v.narrowed || len(v.mentions) != 2 || !v.mentions[ids[3]] || !v.mentions[ids[4]] {
		t.Fatal("draft included a delivered, uncertain or unselected member, retained consent or replayed requests", calls.Load(), v.prompt, v.mentions)
	}
	if a, ok := u.Access("Send companion group round"); !ok || !a.Disabled {
		t.Fatal("prepared reply did not require fresh consent")
	}
	companionClick(t, u, "Approve group accounts and billing routes")
	companionClick(t, u, "Send companion group round")
	waitWorkspace(t, p, u, func() bool { return !v.busy && !v.running && len(v.messages) == 5 })
	if calls.Load() != 4 || v.messages[1].CompanionID != ids[0] || v.messages[3].CompanionID != ids[3] || v.messages[4].CompanionID != ids[4] || v.messages[1].RoundID != r.ID || v.messages[3].RoundID == r.ID || strings.TrimSpace(v.messages[2].Text) != prompt || v.prompt != "" || !v.allGroupRecipients() {
		t.Fatal("published replies or one-round selection changed", calls.Load(), v.messages)
	}
}
