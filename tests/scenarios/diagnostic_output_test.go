package scenarios

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestHubProjectDiagnosticKeepsExactOutputAcrossRunsAndRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	const args = `{"action":"run","profile_id":"unit"}`
	model := newFakeModel(t, provider.OpenAIChatKind, call("one", "project_diagnostics", args), call("two", "project_diagnostics", args), text("checked"))
	h := openHub(t, liveConfig(t, model))
	session := h.create("checks", dir)
	if err := h.service().SetPermissionPolicy(ctx, session.ID, hub.PermissionFull, true); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("测试", 905)
	if err := os.WriteFile(filepath.Join(dir, "source"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	// Both invocations have the same profile. Only the first fails.
	settings := hub.CommandSettings{Diagnostics: []hub.DiagnosticSpec{
		{ID: "unit", NativeCommand: hub.NativeCommand{Command: "/bin/sh", Args: []string{"-c", `if test -e ran; then echo second; echo twice >> ran; exit 0; fi
echo once >> ran
/bin/cat source
echo "pkg/code.go:5: bad name $API_TOKEN" >&2
exit 7`}, Env: map[string]string{"API_TOKEN": "private-check-value"}, TimeoutMS: 15000}},
	}}
	if err := h.service().SaveCommandsDraft(ctx, session.ID, jsonText(settings)); err != nil {
		t.Fatal(err)
	}
	if err := h.service().Store.SetCommandEnabled(ctx, session.ID, "diagnostic", "unit", true, true); err != nil {
		t.Fatal(err)
	}
	h.send(session.ID, "run both checks")
	h.expect(session.ID, engine.Succeeded)
	open := func(callID string, exit int) hub.WorkspaceTab {
		t.Helper()
		b := toolBlock(t, h.blocks(session.ID), callID)
		if b.Tool == nil || b.Tool.Kind != engine.ToolCommand || b.Tool.Command != "unit" || b.Tool.ExitCode == nil || *b.Tool.ExitCode != exit ||
			!b.Tool.OutputInTrace || b.Ref == nil || b.Truncated {
			t.Fatalf("invalid diagnostic receipt: %+v %v", b.Tool, b.Status)
		}
		return hub.WorkspaceTab{ID: callID, Kind: "command-output", Title: "check", BranchID: session.ActiveBranchID, URI: b.ID, Cursor: b.History}
	}
	first, second := open("one", 7), open("two", 0)
	read := func(tab hub.WorkspaceTab, exit int) *product.WorkspaceCommand {
		t.Helper()
		page, err := h.service().WorkspaceResource(ctx, session.ID, tab)
		if err != nil || page.Command == nil || page.Command.ExitCode == nil || *page.Command.ExitCode != exit || page.Command.JobID != "" || page.Command.Owned {
			t.Fatalf("failed to review saved check: %+v %v", page.Command, err)
		}
		return page.Command
	}
	page := read(first, 7)
	if !page.More || !strings.HasPrefix(page.Text(), "stderr │ pkg/code.go:5: bad name") || strings.Contains(page.Text(), "private-check-value") || strings.Contains(page.Text(), "second") {
		t.Fatal("failed stream not isolated or credential leaked")
	}
	if got := read(second, 0); got.More || got.Text() != "stdout │ second" {
		t.Fatalf("wrong check: %q", got.Text())
	}
	first.Offset, first.HighWater = int64(page.Next), page.HighWater
	h.reopen()
	long := read(first, 7)
	if !long.More || len(long.Lines) != 1 || long.Lines[0].Continued || !long.Lines[0].Limited || !strings.HasPrefix(long.Text(), "stdout │ 测试") {
		t.Fatal("stdout page lost")
	}
	first.Offset = int64(long.Next)
	end := read(first, 7)
	if end.More || len(end.Lines) != 1 || !end.Lines[0].Continued || long.Lines[0].Text+end.Lines[0].Text != body {
		t.Fatal("split UTF-8 command output corrupted or duplicated")
	}
	first.HighWater++
	if _, err := h.service().WorkspaceResource(ctx, session.ID, first); err == nil {
		t.Fatal("accepted another snapshot")
	}
	if got, err := os.ReadFile(filepath.Join(dir, "ran")); err != nil || string(got) != "once\ntwice\n" || model.calls() != 3 {
		t.Fatal("review replayed an effect", string(got), err, model.calls())
	}
}
