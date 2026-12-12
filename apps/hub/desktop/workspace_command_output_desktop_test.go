//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceCommandOutputReviewPagesAndAttach(t *testing.T) {
	f := newToolBlocksFixture(t)
	put := func(stream, text string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"text": text})
		_, err := f.p.Service.Repository.PutArtifact(t.Context(), f.session.ID, f.native, storage.ArtifactInput{Kind: "shell-" + stream, Name: "b001", MediaType: "application/json", Processing: "test frame", Data: body, Text: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	start := f.intent(t, "run", "check", "execute_shell", `{"command":"go test ./..."}`)
	put("input", "private stdin")
	for i := 0; i < 24; i++ {
		put("stdout", fmt.Sprintf("ok   project/pkg%02d   0.02s\n", i))
	}
	put("stderr", "src/main.go:3:2: undefined: run\n")
	const result = `{"job_id":"b001","status":{"task":{"id":"b001","kind":"local_bash","tool_use_id":"check","status":"failed"},"exit_code":7,"Reaped":true,"OutputComplete":true}}`
	end := f.outcome(t, "run", "check", result, true)
	history := []hub.HistoryEntry{{Sequence: 1, SessionID: f.session.ID, TurnID: "t1", Input: "运行项目测试并定位错误"}}
	f.sequence = 1
	display := show(engine.ToolDisplay{Kind: engine.ToolCommand, Command: "go test ./...", OutputInTrace: true, ExitCode: n(7), Status: "failed"})
	history = append(history, f.entries("t1", "check", "execute_shell", display, nil, result, true, start, end)...)
	f.p.Service.Transcripts = &product.TranscriptService{Store: fixedHistory(history)}
	replaceTranscript(t, f.p, history...)
	f.p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(f.p), 1440, 960)
	openFixtureToolProcesses(t, tester, f.p)
	connectionClick(t, tester, "Tool activity attempt-t1/check")
	connectionClick(t, tester, "Open command output attempt-t1/check")
	checkPage := func(first bool, contains string) string {
		t.Helper()
		waitToolBlocks(t, tester, f.p, func() bool {
			r := &f.p.resources
			if r.problem != "" {
				t.Fatal(r.problem)
			}
			return !r.loading && r.page.Command != nil && (r.page.Command.After == 0) == first && r.code != nil
		})
		code := f.p.resources.code
		got := code.Buffer.String()
		if !code.ReadOnly || !strings.Contains(got, contains) || strings.Contains(got, "private") || !tester.HasText("退出码 7") {
			t.Fatalf("unexpected command page %q, %v", got, tester.Texts())
		}
		return got
	}
	first := checkPage(true, "stdout │ ok   project/pkg00")
	put("stderr", "after snapshot")
	connectionClick(t, tester, "下一页输出")
	second := checkPage(false, "stderr │ src/main.go:3:2: undefined: run")
	if strings.Contains(second, "after snapshot") || strings.Contains(second, "stdout") {
		t.Fatal(second)
	}
	connectionClick(t, tester, "将这页输出加入对话")
	if got := capturedExcerpt(t, f.p, tester, 1); got != "Captured command output (退出码 7)\n[Partial output]\n"+second {
		t.Fatal(got)
	}
	saveChatScreenshot(t, tester, "ade-command-output.png")
	connectionClick(t, tester, "上一页输出")
	if got := checkPage(true, "project/pkg00"); got != first {
		t.Fatal(got)
	}
	connectionClick(t, tester, "重新读取命令输出")
	checkPage(true, "project/pkg00")
	connectionClick(t, tester, "下一页输出")
	checkPage(false, "after snapshot")
	connectionClick(t, tester, "定位 src/main.go:3")
	waitToolBlocks(t, tester, f.p, func() bool {
		file := f.p.workspaceActiveFilePreview()
		return file != nil && workspacePreviewPath(file) == "src/main.go" && f.p.resources.code != nil && !f.p.resources.loading
	})
	if got := f.p.resources.code.SelectedText(); got != "func main() {}" {
		t.Fatalf("wrong source line %q", got)
	}
	connectionClick(t, tester, "将选中代码加入对话")
	if got := capturedExcerpt(t, f.p, tester, 2); got != "Workspace snapshot \"src/main.go\" (L3)\nfunc main() {}" {
		t.Fatalf("output jump captured wrong code %q", got)
	}
	saveChatScreenshot(t, tester, "ade-command-source.png")
}

func TestWorkspaceCommandOutputLocationsOnlyRecognizeRelativeFiles(t *testing.T) {
	for _, text := range []string{"src/main.go:3: undefined name", " ./src/main.go:3:4", "\t--> src/main.go:3:4: failure", "src/main.go:3"} {
		got, ok := diagnosticLocation(text)
		if !ok || got != (sourceLocation{"src/main.go", 3}) {
			t.Errorf("missed location %q", text)
		}
	}
	for _, text := range []string{"/tmp/x.go:3", "x/../y.go:1", "../x.go:2", ".git/config:5", "C:\\src\\main.go:4", "https://example.org:30", "x.go:2xx", "x.go:0", "x.go:9999999999999999", "./:3", "foo\x00:4", "out"} {
		if got, ok := diagnosticLocation(text); ok {
			t.Errorf("unexpected location for %q: %+v", text, got)
		}
	}
}
