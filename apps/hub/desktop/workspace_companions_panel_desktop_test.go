//go:build desktop

package hubdesktop

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/egoist/mygo/ui"
)

type desktopFakePRProvider struct {
	open   []hub.PullRequestItem
	merges atomic.Int32
}

func (f *desktopFakePRProvider) ListOpenPRs(_ context.Context, repos []string) ([]hub.PullRequestItem, error) {
	allowed := map[string]bool{}
	for _, r := range repos {
		allowed[r] = true
	}
	var out []hub.PullRequestItem
	for _, item := range f.open {
		if allowed[item.Repo] {
			out = append(out, item)
		}
	}
	return out, nil
}

func (f *desktopFakePRProvider) ViewPR(_ context.Context, repo string, number int) (hub.PullRequestItem, error) {
	for _, item := range f.open {
		if item.Repo == repo && item.Number == number {
			return item, nil
		}
	}
	return hub.PullRequestItem{}, hub.ErrNotFound
}

func (f *desktopFakePRProvider) MergePR(context.Context, hub.PullRequestMergeRequest) error {
	f.merges.Add(1)
	return nil
}

func (f *desktopFakePRProvider) OverrideReview(context.Context, hub.PullRequestOverrideRequest) error {
	return nil
}

func TestGroupChatRightPanelAttentionAndGitHubWorkflow(t *testing.T) {
	ctx := t.Context()
	prProvider := &desktopFakePRProvider{
		open: []hub.PullRequestItem{
			{
				Repo:         "quincysx/alva",
				Number:       77,
				URL:          "https://github.com/QuincySx/Alva/pull/77",
				Title:        "Right-side group panel",
				Author:       "alice",
				State:        "OPEN",
				BaseRef:      "main",
				HeadRef:      "feat/group-panel",
				HeadSHA:      "abcdef123456",
				Mergeable:    "MERGEABLE",
				ReviewStatus: hub.PRReviewApproved,
				ReviewSource: hub.PRReviewSourceGitHub,
				CI:           hub.PullRequestCI{State: "passed", Total: 2, Passed: 2},
				UpdatedAt:    time.Now().UTC().UnixMilli(),
			},
		},
	}
	app, err := bootstrap.Open(ctx, bootstrap.Config{
		OpenStores:          bootstrap.LocalStores,
		DataDirectory:       filepath.Join(t.TempDir(), "group-panel-ui"),
		Demo:                true,
		PullRequestProvider: prProvider,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = app.Close(cctx)
	})

	p := NewNativePage(app.Service)
	tester := ui.NewTester(workspaceStaticView(p), 1320, 860)
	p.openWorkspaceCompanions()
	waitWorkspace(t, p, tester, func() bool { return p.companions.loaded && !p.companions.busy })

	// Create a member and a group through the real UI.
	createCompanionUI(t, p, tester, "Reviewer")
	companionClick(t, tester, "New companion group")
	companionType(t, tester, "Companion group name", "Alva Core")
	companionClick(t, tester, "Group member Reviewer")
	companionClick(t, tester, "Save companion group")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy && p.companions.editor == "" })
	tester.Frame()

	// Right-side panel is visible by default beside the center group chat on wide windows.
	if !p.workspaceGroupPanelVisible(1320) {
		t.Fatal("expected right-side group panel visible by default on wide window")
	}
	if p.workspaceGroupPanelVisible(880) {
		t.Fatal("expected right-side group panel auto-folded on narrow window")
	}

	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Frame()
		tab, ok := tester.Find("待办")
		if !ok {
			t.Fatal("missing attention tab")
		}
		icon := ui.Rect{X: tab.X + 7, Y: tab.Y + tab.H/2 - 8, W: 16, H: 16}
		bg := kittest.PixelAt(tester, 1320, tab.X+tab.W/2, tab.Y+4)
		ink := kittest.Ink(tester, 1320, icon, bg)
		if kittest.Within(ink, bg, 48) {
			t.Errorf("selected tab loses its icon, dark=%v fg=%v bg=%v", dark, ink, bg)
		}
	}
	tester.SetDark(false)
	tester.Frame()
	// Switch to GitHub tab, bind repository explicitly, approve host access, and save.
	companionClick(t, tester, "GitHub")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.panel.loading })
	companionType(t, tester, "Group GitHub repositories", "draft/repo")
	p.loadWorkspaceGroupPanel(false)
	waitWorkspace(t, p, tester, func() bool { return !p.companions.panel.loading })
	if ps := &p.companions.panel; !ps.editingConfig || ps.reposInput != "draft/repo" {
		t.Fatalf("background load lost the draft: %q", ps.reposInput)
	}
	companionClick(t, tester, "Cancel GitHub repository config")
	if ps := &p.companions.panel; ps.editingConfig || ps.reposInput != "" {
		t.Fatalf("cancel left the draft: %q", ps.reposInput)
	}
	companionType(t, tester, "Group GitHub repositories", "QuincySx/Alva")
	p.companions.panel.hostApproved = true
	tester.Frame()
	companionClick(t, tester, "Save GitHub repository config")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.panel.acting && p.companions.panel.prs.Config.Revision == 1 })

	// Simulate a cache-only read still in flight when the user presses
	// Refresh. A slow cache must not swallow an explicit remote refresh.
	panel := &p.companions.panel
	panel.loadGen++
	panel.loading = true
	tester.Frame()
	before := panel.loadGen
	companionClick(t, tester, "Refresh group panel")
	if panel.loadGen == before {
		t.Fatal("explicit refresh ignored during local snapshot")
	}
	waitWorkspace(t, p, tester, func() bool { return !p.companions.panel.loading && len(p.companions.panel.prs.Items) == 1 })
	tester.Frame()

	// Attention tab automatically picks up the bound PR via AttentionSource.
	if p.companions.panel.attention.OwnerTurnCount != 1 {
		t.Fatalf("expected OwnerTurnCount=1 for bound PR, got %+v", p.companions.panel.attention)
	}

	// Stage PR into center group composer without auto-sending.
	companionClick(t, tester, "Stage PR to group chat quincysx/alva#77")
	if !strings.Contains(p.companions.prompt, "quincysx/alva#77") {
		t.Fatalf("staged group prompt missing PR ref: %q", p.companions.prompt)
	}

	// Click Merge -> inline confirmation -> Confirm merge (head_sha pinned).
	companionClick(t, tester, "Merge quincysx/alva#77")
	companionClick(t, tester, "Confirm merge quincysx/alva#77")
	waitWorkspace(t, p, tester, func() bool {
		return !p.companions.panel.acting && !p.companions.panel.loading && len(p.companions.panel.prs.Items) == 0
	})
	if prProvider.merges.Load() != 1 {
		t.Fatalf("expected 1 merge call, got %d", prProvider.merges.Load())
	}
	if p.companions.panel.attention.OwnerTurnCount != 0 {
		t.Fatalf("merged PR remained in attention count: %+v", p.companions.panel.attention)
	}

	// Collapse and reopen right panel via header toggle.
	companionClick(t, tester, "Close group panel")
	if p.workspaceGroupPanelVisible(1320) {
		t.Fatal("expected right panel hidden after Close")
	}
	companionClick(t, tester, "Toggle group panel")
	if !p.workspaceGroupPanelVisible(1320) {
		t.Fatal("expected right panel visible after Toggle")
	}
}

func TestGroupPanelSwitchClearsPreviousProjectSettingsBeforeLoading(t *testing.T) {
	var ps workspaceCompanionPanelState
	ps.bindGroup("A")
	ps.reposInput = "old/repo"
	ps.hostApproved = true
	ps.mergeMethod = hub.PRMergeRebase
	ps.loading, ps.refreshing, ps.reloadAfterRefresh = true, true, true
	ps.editingConfig = true
	ps.bindGroup("B")
	if ps.reposInput != "" || ps.hostApproved || ps.mergeMethod != hub.PRMergeSquash || ps.loading || ps.refreshing || ps.reloadAfterRefresh || ps.editingConfig {
		t.Error("another project inherited old configuration before the first read")
	}
}
