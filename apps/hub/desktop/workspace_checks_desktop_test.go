//go:build desktop

package hubdesktop

import (
	"errors"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	view "github.com/QuincySx/Alva/apps/ui/chat"
)

func TestWorkspaceChecksOnlyAddExplicitRequestsToDraft(t *testing.T) {
	p, session := resourcePageFixture(t)
	ctx := t.Context()
	if err := p.Service.SaveToolsDraft(ctx, session.ID, `{"shell":{"executable":"/bin/sh","env":{"TOKEN":"do-not-copy"}}}`); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.SetToolEnabled(ctx, session.ID, "shell", true, true); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.SaveCommandsDraft(ctx, session.ID, `{"diagnostics":[{"id":"test-unit","command":"/bin/false","args":["private-arg"]},{"id":"not-approved","command":"/bin/true"}]}`); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.Store.SetCommandEnabled(ctx, session.ID, "diagnostic", "test-unit", true, true); err != nil {
		t.Fatal(err)
	}
	p.model.Draft = "保留原来的任务"
	tester := resourceTester(p, 960, 650)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "processes", Title: "后台进程", BranchID: session.ActiveBranchID})
	settleResource(t, p, tester, func() bool { return !p.resources.activity.checks.observed.IsZero() })
	connectionClick(t, tester, "项目命令")
	tester.Type("go test ./...")
	connectionClick(t, tester, "将项目命令加入对话")
	if !strings.HasPrefix(p.model.Draft, "保留原来的任务\n") || !strings.HasSuffix(p.model.Draft, "\ngo test ./...") || p.resources.activity.command != "" {
		t.Fatalf("command not added exactly once: %q", p.model.Draft)
	}
	connectionClick(t, tester, "将项目检查加入对话")
	if got := strings.Join(tester.Menu(), ","); got != "test-unit" {
		t.Fatalf("unexpected or unapproved profile: %q", got)
	}
	if err := tester.ChooseMenuItem("test-unit"); err != nil {
		t.Fatal(err)
	}
	draft := p.model.Draft
	if !strings.Contains(draft, "project_diagnostics") || !strings.Contains(draft, "test-unit") || strings.Count(draft, "go test ./...") != 1 ||
		strings.Contains(draft, "private-arg") || strings.Contains(draft, "/bin/") || strings.Contains(draft, "do-not-copy") {
		t.Fatal(draft)
	}
	if _, err := p.Service.Store.LatestTurn(ctx, session.ID); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("adding a check must not start a turn: %v", err)
	}
	p.model.Draft = strings.Repeat("x", view.MaxDraftBytes)
	connectionClick(t, tester, "项目命令")
	tester.Type("go vet ./...")
	connectionClick(t, tester, "将项目命令加入对话")
	if len(p.model.Draft) != view.MaxDraftBytes || p.resources.activity.command != "go vet ./..." || p.problem == "" {
		t.Fatal("overflow silently changed the draft or consumed the command")
	}
	p.model.Draft = draft
	p.acceptWorkspacePlanSettings(session.ID, session.ActiveBranchID, true)
	tester.Frame()
	if _, ok := tester.Find("项目命令"); ok {
		t.Fatal("plan mode offered a command")
	}
	p.acceptWorkspacePlanSettings(session.ID, session.ActiveBranchID, false)
	p.detail.Session.ActiveBranchID = "another-version"
	tester.Frame()
	if _, ok := tester.Find("项目命令"); ok || p.model.Draft != draft {
		t.Fatal("stale command controls survived a branch change")
	}
}

func TestWorkspaceChecksIgnoreUnapprovedOrUnavailableTools(t *testing.T) {
	settings := hub.Settings{Tools: hub.ToolSettings{Shell: hub.ShellSettings{Enabled: true}},
		Commands: hub.CommandSettings{Diagnostics: []hub.DiagnosticSpec{{ID: "no-consent", NativeCommand: hub.NativeCommand{Enabled: true}}}}}
	check := func(err error) {
		t.Helper()
		options := availableWorkspaceChecks("branch", settings, err)
		if options.shell || len(options.profiles) != 0 {
			t.Fatal("unexpected capability", options)
		}
	}
	check(nil)
	settings.Tools.Shell.HostAccessApproved, settings.Commands.Diagnostics[0].HostAccessApproved = true, true
	check(errors.New("unavailable"))
	settings.PlanMode = true
	check(nil)
}
