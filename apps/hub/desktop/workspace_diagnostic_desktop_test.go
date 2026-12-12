//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/diagnostics"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceCommandOutputOpensOnlyTheRecordedDiagnostic(t *testing.T) {
	f := newToolBlocksFixture(t)
	p := f.p
	ctx := t.Context()
	const profile = "go-unit"
	artifact := func(stream, text string) wire.Reference {
		t.Helper()
		info, err := p.Service.Repository.PutArtifact(ctx, f.session.ID, f.native, storage.ArtifactInput{
			Kind: "diagnostic-" + stream, Name: profile, MediaType: "text/plain; charset=utf-8", Processing: "fixture", Data: []byte(text), Text: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return info.Reference()
	}
	report := diagnostics.Report{SessionID: f.native, RunID: "run", CallID: "test", ProfileID: profile, Started: true, Reaped: true, CapturedComplete: true,
		ExitCode: 1, Status: "nonzero_exit", Stdout: artifact("stdout", "--- FAIL: TestProject\n"+strings.Repeat("\n", 63)+"last line\n"), Stderr: artifact("stderr", "src/main.go:3:2: undefined: run\n")}
	body, _ := json.Marshal(report)
	start := f.intent(t, "run", "test", "project_diagnostics", `{"action":"run","profile_id":"go-unit"}`)
	end := f.outcome(t, "run", "test", string(body), true)
	history := []hub.HistoryEntry{{Sequence: 1, SessionID: f.session.ID, TurnID: "t1", Input: "运行项目检查并定位失败"}}
	f.sequence = 1
	display := show(engine.ToolDisplay{Kind: engine.ToolCommand, Command: profile, OutputInTrace: true, ExitCode: n(1), Status: report.Status})
	history = append(history, f.entries("t1", "test", "project_diagnostics", display, nil, string(body), true, start, end)...)
	p.Service.Transcripts = &product.TranscriptService{Store: fixedHistory(history)}
	replaceTranscript(t, p, history...)
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1440, 920)
	openFixtureToolProcesses(t, tester, p)
	connectionClick(t, tester, "Tool activity attempt-t1/test")
	connectionClick(t, tester, "Open command output attempt-t1/test")
	waitToolBlocks(t, tester, p, func() bool { return p.resources.code != nil && !p.resources.loading })
	if _, ok := tester.Find("定位 src/main.go:3"); !ok || !tester.HasText("退出码 1") || strings.Contains(strings.Join(tester.Texts(), " "), "nonzero_exit") {
		t.Fatal("failed diagnostic not actionable", tester.Texts())
	}
	saveChatScreenshot(t, tester, "ade-project-check.png")
	connectionClick(t, tester, "下一页输出")
	waitToolBlocks(t, tester, p, func() bool {
		return p.resources.code != nil && !p.resources.loading && strings.Contains(p.resources.code.Buffer.String(), "FAIL: TestProject")
	})
	location := *p.workspaceActiveResource()
	if page := p.resources.page.Command; len(page.Lines) != 64 || !page.More || strings.Contains(page.Text(), "last line") {
		t.Fatal("unbounded page of short lines")
	}
	connectionClick(t, tester, "下一页输出")
	waitToolBlocks(t, tester, p, func() bool {
		return p.resources.code != nil && !p.resources.loading && p.resources.code.Buffer.String() == "stdout │ last line"
	})
	for _, mutate := range []func(*diagnostics.Report){
		func(r *diagnostics.Report) { r.ProfileID = "other" },
		func(r *diagnostics.Report) { r.SessionID = "foreign" },
		func(r *diagnostics.Report) { r.CallID = "different-call" },
		func(r *diagnostics.Report) { r.CapturedComplete = false },
		func(r *diagnostics.Report) { r.Stdout, r.Stderr = r.Stderr, r.Stdout },
		func(r *diagnostics.Report) { r.Stdout.SHA256 = strings.Repeat("0", 64) },
	} {
		bad := report
		mutate(&bad)
		data, _ := json.Marshal(bad)
		entries := append([]hub.HistoryEntry(nil), history...)
		entries[len(entries)-1].Event.Text = string(data)
		p.Service.Transcripts = &product.TranscriptService{Store: fixedHistory(entries)}
		if _, err := p.Service.WorkspaceResource(ctx, f.session.ID, location); err == nil {
			t.Fatal("accepted mismatched diagnostic receipt")
		}
	}
}

func TestWorkspaceCommandOutputHistoryIsBounded(t *testing.T) {
	tab := hub.WorkspaceTab{ID: "out", Kind: "command-output", BranchID: "branch", URI: "job", HighWater: 1 << 30}
	for i := 0; i < 1800; i++ {
		tab.After = commandOutputHistory(tab.After, tab.Offset)
		tab.Offset += 4096
	}
	if commandOutputPage(&tab) != "…" || !strings.HasSuffix(tab.After, "7368704,") {
		t.Fatal("paging dropped the latest cursor or showed an incorrect page count")
	}
	if err := (hub.WorkspaceView{SessionID: "selected", Active: tab.ID, Tabs: []hub.WorkspaceTab{tab}}).Validate(); err != nil {
		t.Fatal(err)
	}
}
