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

func TestHubFailedCommandReviewAndAttachSurvivesReopenWithoutReplay(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	model := newFakeModel(t, provider.OpenAIChatKind, call("check", "execute_shell", jsonText(map[string]string{"command": "echo ran >> executions; echo running; echo 'main_test.go:7: wrong sum' >&2; exit 7"})), text("failed"))
	h := openHub(t, liveConfig(t, model))
	session := h.create("verification", dir)
	if err := h.service().SetPermissionPolicy(t.Context(), session.ID, hub.PermissionFull, true); err != nil {
		t.Fatal(err)
	}
	enableShell(t, h, session.ID)
	h.send(session.ID, "run tests")
	h.expect(session.ID, engine.Succeeded)
	block := toolBlock(t, h.blocks(session.ID), "check")
	if block.Status != product.BlockStatusFailed || !block.Tool.OutputInTrace || block.Ref == nil {
		t.Fatalf("missing command receipt %+v", block)
	}
	tab := hub.WorkspaceTab{ID: "check", Kind: "command-output", BranchID: session.ActiveBranchID, Title: "output", URI: block.ID, Cursor: block.History}
	read := func(tab hub.WorkspaceTab) *product.WorkspaceCommand {
		t.Helper()
		page, err := h.service().WorkspaceResource(t.Context(), session.ID, tab)
		if err != nil || page.Command == nil {
			t.Fatalf("no output: %v, block=%+v", err, block)
		}
		c := page.Command
		if c.Status.ExitCode == nil || *c.Status.ExitCode != 7 || !strings.Contains(c.Text(), "stdout │ running") || !strings.Contains(c.Text(), "stderr │ main_test.go:7: wrong sum") {
			t.Fatalf("missing command output %+v", c)
		}
		return c
	}
	c := read(tab)
	moved := tab
	moved.Cursor++
	if _, err := h.service().WorkspaceResource(t.Context(), session.ID, moved); err == nil {
		t.Fatal("accepted a command receipt at the wrong history position")
	}
	process := tab
	process.URI, process.Cursor = c.Status.Task.ID, 0
	read(process)
	h.reopen()
	if _, err := h.service().WorkspaceResource(t.Context(), session.ID, process); err == nil {
		t.Fatal("adopted a live job after restart")
	}
	c = read(tab)
	file, err := h.service().CaptureWorkspaceExcerpt(t.Context(), session, c.Excerpt())
	if err != nil {
		t.Fatal(err)
	}
	if model.calls() != 2 {
		t.Fatal("inspecting the command started another request")
	}
	model.mu.Lock()
	model.script = []reply{call("read-output", "context_read", jsonText(map[string]any{"uri": "composer://" + file.ID, "offset": 0})), text("inspected")}
	model.mu.Unlock()
	if _, err = h.service().SubmitComposerFileDraft(t.Context(), session.ID, "explain failure", nil, nil, []product.ComposerFileSelection{product.SelectedComposerFile(file)}); err != nil {
		t.Fatal(err)
	}
	h.expect(session.ID, engine.Succeeded)
	if got := model.request(4).toolResults()["read-output"]; !strings.Contains(got, "wrong sum") || !strings.Contains(got, "退出码 7") || strings.Contains(got, "echo ran") {
		t.Fatalf("wrong context %s", got)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "executions")); err != nil || string(data) != "ran\n" {
		t.Fatalf("command replayed %q %v", data, err)
	}
}
