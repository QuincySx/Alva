// INPUT: Actual native sidebar widgets with animations, stationary pointer and shared temporary product state.
// OUTPUT: Repository loading geometry and Worktree disclosure hover stability regressions.
// POS: [L7 Hub UI tests] No OS window, account, user data or execution is used.
//go:build desktop

package hubdesktop

import (
	"crypto/sha256"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
	"image"
	"testing"
	"time"
)

func movingSidebarFixture(t *testing.T) (*NativePage, *ui.Tester, hub.WorktreeScope) {
	t.Helper()
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	repo, err := service.DeveloperWorkspaces.Repositories(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	trees, err := service.DeveloperWorkspaces.Worktrees(t.Context(), scope.RepositoryID)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.workspaces.repositories = repo
	p.acceptWorkspaceDeveloperTrees(scope.RepositoryID, trees)
	p.workspaces.scope = scope
	p.workspaces.tabs = hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{sidebarFixtureTab("first"), sidebarFixtureTab("second")}, ActiveTabID: "first"}
	p.workspaces.tabID = "first"
	tester := ui.NewTester(p.Build, 1240, 850)
	tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 86})
	tester.Advance(time.Second)
	return p, tester, scope
}
func sidebarPixels(t *testing.T, tester *ui.Tester, r ui.Rect) [32]byte {
	t.Helper()
	im := tester.Image()
	bounds := image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)).Intersect(im.Bounds())
	var pixels []byte
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		from := im.PixOffset(bounds.Min.X, y)
		pixels = append(pixels, im.Pix[from:from+bounds.Dx()*4]...)
	}
	return sha256.Sum256(pixels)
}
func TestWorkspaceRepositoryLoadingKeepsDisclosurePosition(t *testing.T) {
	p, tester, scope := movingSidebarFixture(t)
	label := "Toggle worktree sessions " + scope.RepositoryID + " " + scope.Path
	initial, ok := tester.Find(label)
	if !ok {
		t.Fatal("Worktree arrow missing")
	}
	tester.Move(initial.X+initial.W/2, initial.Y+initial.H/2)
	tester.Advance(time.Second)
	p.workspaces.navLoading = true
	tester.Frame()
	during, ok := tester.Find(label)
	if !ok || during != initial {
		t.Fatal("refresh loading moved existing disclosure under pointer", initial, during)
	}
	p.workspaces.navLoading = false
	tester.Frame()
	tester.Advance(time.Second)
	after, _ := tester.Find(label)
	if after != initial {
		t.Fatal("read completion moved disclosure", initial, after)
	}
}
func TestWorkspaceWorktreeDisclosureHoverEventuallySettles(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			p, tester, scope := movingSidebarFixture(t)
			tester.SetDark(dark)
			label := "Toggle worktree sessions " + scope.RepositoryID + " " + scope.Path
			arrow, ok := tester.Find(label)
			if !ok {
				t.Fatal("Worktree arrow missing")
			}
			tester.Move(arrow.X+arrow.W/2, arrow.Y+arrow.H/2)
			tester.ClickAt(arrow.X+arrow.W/2, arrow.Y+arrow.H/2)
			if !p.sidebarTabsOpen(scope) {
				t.Fatal("click did not expand")
			}
			tester.Advance(time.Second)
			first, _ := tester.Find(label)
			reference := sidebarPixels(t, tester, first)
			for range 40 {
				tester.Advance(50 * time.Millisecond)
				now, ok := tester.Find(label)
				if !ok || now != first || !p.sidebarTabsOpen(scope) {
					t.Fatal("stationary disclosure changed geometry/state", first, now)
				}
				if actual := sidebarPixels(t, tester, now); actual != reference {
					t.Fatal("settled disclosure continues repainting different pixels")
				}
			}
		})
	}
}
