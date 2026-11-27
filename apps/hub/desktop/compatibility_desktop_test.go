// INPUT: Actual MyGo native controls, saved project workspaces, a delayed project store and a project compatibility config.
// OUTPUT: Optional compatibility stays cold and late project Skill reads preserve the later view's draft.
// POS: [L7 product UI] Headless control acceptance; no claim of real OS window or pixel verification.
//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

// rulesDelayedProject holds one project-session page read until released.
type rulesDelayedProject struct {
	product.ServiceStore
	block            atomic.Bool
	entered, release chan struct{}
}

func (s *rulesDelayedProject) PageWorkspaces(ctx context.Context, query hub.WorkspaceNavigationQuery, cursor hub.WorkspaceCursor, limit int) (hub.WorkspacePage, error) {
	return s.ServiceStore.(hub.WorkspaceNavigationStore).PageWorkspaces(ctx, query, cursor, limit)
}

func (s *rulesDelayedProject) PageWorkspaceSessions(ctx context.Context, workspace, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error) {
	if s.block.CompareAndSwap(true, false) {
		close(s.entered)
		select {
		case <-s.release:
		case <-ctx.Done():
		}
	}
	return s.ServiceStore.(hub.WorkspaceNavigationStore).PageWorkspaceSessions(ctx, workspace, query, cursor, limit)
}

func TestNativeSkillReadKeepsLaterDraftAfterNavigation(t *testing.T) {
	for _, scope := range []string{"different-project", "reopened-page"} {
		t.Run(scope, func(t *testing.T) {
			s, _ := fixture(t)
			other := savedProject(t, s, "other project")
			project := savedProject(t, s, "skill project")
			if err := s.SaveProjectSkillForm(t.Context(), project.Workspace, "", product.SkillForm{Name: "lifecycle", Description: "Explicit saved skill", Body: "Original saved body."}); err != nil {
				t.Fatal(err)
			}
			p := NewNativePage(s)
			tester := ui.NewTester(workspaceStaticView(p), 1240, 1200)
			openRulesPage(t, p, tester)
			store := &rulesDelayedProject{ServiceStore: s.Store, entered: make(chan struct{}), release: make(chan struct{})}
			s.Store = store
			store.block.Store(true)
			var release sync.Once
			defer release.Do(func() { close(store.release) })
			p.editRulesSkill("lifecycle")
			select {
			case <-store.entered:
			case <-time.After(time.Second):
				t.Fatal("skill read did not reach its saved project")
			}
			if scope == "different-project" {
				p.chooseRulesProject(other.Workspace, true)
			} else {
				p.openWorkspaceSettingsCategory("data")
				p.openWorkspaceSettingsCategory("rules")
			}
			waitRules(t, p, tester)
			p.newRulesSkill()
			p.rules.form.name = "later-unsaved-draft"
			release.Do(func() { close(store.release) })
			deadline := time.Now().Add(200 * time.Millisecond)
			for time.Now().Before(deadline) {
				tester.Frame()
				if !p.rules.form.open || p.rules.form.original != "" || p.rules.form.name != "later-unsaved-draft" || p.rules.form.body != "" || p.rules.problem != "" {
					t.Fatal("late skill read replaced the current draft", p.rules.form, p.rules.problem)
				}
				time.Sleep(time.Millisecond)
			}
			if s.Runtime.HasActive() {
				t.Fatal("skill read started execution")
			}
		})
	}
}

func TestNativeCompatibilityControlIsOptionalAndDoesNotExecute(t *testing.T) {
	service, requests := fixture(t)
	s, err := service.Create(t.Context(), "compatibility UI", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Workspace, "compat.json"), []byte(`{"version":1,"rules":["agents"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Workspace, "AGENTS.md"), []byte("UI-RULE"), 0600); err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	page.selected = s.ID
	page.detail, err = service.Store.Detail(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	page.applyDetail()
	tester := ui.NewTester(workspaceStaticView(page), 1400, 1400)
	if err := workspaceTestSettingsCategory(tester, "Rules and Skills"); err != nil {
		t.Fatal(err)
	}
	waitRules(t, page, tester)
	if page.rules.problem != "" || page.rules.task.problem != "" || page.rules.task.compatibility != "" {
		t.Fatal("uninitialized native Skills blocked compatibility", page.rules.problem, page.rules.task.problem)
	}
	if err := tester.Click("Compatibility configuration file"); err != nil {
		t.Fatal(err)
	}
	tester.Type("compat.json")
	if err := tester.Click("Apply compatibility next turn"); err != nil {
		t.Fatal(err)
	}
	waitRules(t, page, tester)
	if page.rules.task.problem != "" || page.rules.task.compatibility != "compat.json" {
		t.Fatal(page.rules.task.problem, page.rules.task.compatibility)
	}
	if err := tester.Click("Compatibility configuration file"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Key(0, ui.KeyBackspace)
	if err := tester.Click("Apply compatibility next turn"); err != nil {
		t.Fatal(err)
	}
	waitRules(t, page, tester)
	if page.rules.task.problem != "" || page.rules.task.compatibility != "" {
		t.Fatal(page.rules.task.problem, page.rules.task.compatibility)
	}
	if service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("UI configuration executed work")
	}
}
