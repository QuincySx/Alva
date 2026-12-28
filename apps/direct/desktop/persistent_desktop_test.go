//go:build desktop

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/QuincySx/Alva/apps/direct"
	chat "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

func persistentFixture(t *testing.T, config direct.Config) (*PersistentPage, *ui.Tester) {
	t.Helper()
	if config.DataDirectory == "" {
		config.DataDirectory = filepath.Join(t.TempDir(), "data")
	}
	if config.Storage == nil {
		var err error
		config.Storage, err = session.Open(t.Context(), config.DataDirectory)
		if err != nil {
			t.Fatal(err)
		}
	}
	service, err := direct.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := service.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	p := NewPersistentPage(service)
	ctx, cancel := context.WithCancel(t.Context())
	p.ctx = ctx
	t.Cleanup(func() {
		cancel()
		if p.detachRun != nil {
			p.detachRun()
		}
	})
	return p, ui.NewTester(p.Build, 1160, 1000)
}
func pumpPersistent(t *testing.T, p *PersistentPage, tester *ui.Tester, ready func() bool) {
	t.Helper()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	// Owner updates arrive on the dispatcher. Only the permission broker still
	// needs polling, and rendering while waiting would compete with both owners.
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case fn := <-p.updates:
			fn()
		case <-ticker.C:
			p.refreshPermissions()
		case <-deadline.C:
			if p.run.Controller != nil {
				snapshot, err := p.run.Controller.Snapshot(p.run.ID)
				t.Logf("Controller run %s: status=%s high water=%d error=%q snapshot error=%v", p.run.ID, snapshot.Status, snapshot.HighWater, snapshot.Error, err)
			}
			t.Fatalf("actual persistent UI did not settle: busy=%v status=%s observed=%d pending updates=%d approvals=%d problem=%q", p.busy, p.model.Status, p.model.LastSequence(), len(p.updates), len(p.approvals), p.problem)
		}
	}
	tester.Frame()
}

func TestPersistentNativeHomeCreateSendAndInspectorAreActualDirectPaths(t *testing.T) {
	p, tester := persistentFixture(t, direct.Config{Demo: true})
	if !tester.HasText("ALVA · Direct") || !tester.HasText("New session") || tester.HasText("Nothing executes on startup.") || p.Service.HasActive() {
		t.Fatal("cold direct home executed or hid its identity")
	}
	page, err := p.Service.List(t.Context(), "")
	if err != nil || len(page.Sessions) != 0 {
		t.Fatal("build created native facts", err)
	}
	if err := tester.Click("New session"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return p.selected != "" && !p.busy && !p.listBusy })
	id := p.selected
	if p.problem != "" || p.Service.HasActive() {
		t.Fatal("native create executed", p.problem)
	}
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("native persistent explicit Send")
	if p.Service.HasActive() {
		t.Fatal("typing ran Agent")
	}
	if err := tester.Click("Send"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool {
		return !p.busy && p.model.Status == chat.Completed && p.model.ActiveRunID == "" && len(p.model.Messages) > 0
	})
	if !tester.HasText("Tool result: native persistent explicit Send") || p.selected != id {
		t.Fatal("actual durable direct answer not rendered")
	}
	run, ok := p.Service.CurrentRun(id)
	if !ok {
		t.Fatal("actual Controller identity lost")
	}
	if err := tester.Click("Inspector"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return !p.inspectorBusy && len(p.inspector.Entries) > 0 })
	if p.Service.HasActive() {
		t.Fatal("cold Inspector resumed execution")
	}
	if err := tester.Click("Read original 2 KiB"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return !p.inspectorBusy && p.inspectURI != "" })
	if !strings.Contains(p.inspectText.Text, "alva.direct") {
		t.Fatal("Inspector did not read actual first metadata record")
	}
	beforeCursor, beforeHigh := p.inspectCursor, p.inspector.HighWater
	if err := tester.Click("Records: LLM"); err != nil {
		t.Fatal(err)
	}
	if p.inspectCursor != beforeCursor || p.inspector.HighWater != beforeHigh || p.Service.HasActive() {
		t.Fatal("category changed query/runtime authority")
	}
	if err := tester.Click("Records: All"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Export all records at this snapshot"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return !p.inspectorBusy && p.inspectExportPath != "" })
	exportPath := strings.SplitN(p.inspectExportPath, "\n", 2)[0]
	bundle, err := os.ReadFile(exportPath)
	if err != nil || !strings.Contains(string(bundle), `"type":"complete"`) {
		t.Fatal("actual native export did not produce complete JSONL", err)
	}
	current, ok := p.Service.CurrentRun(id)
	if !ok || current.ID != run.ID {
		t.Fatal("Inspector replaced execution owner")
	}
	if err := tester.Click("Chat"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fixture.txt")
	if err := os.WriteFile(path, []byte("original reference"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Service.Upload(t.Context(), id, path); err != nil {
		t.Fatal(err)
	}
	p.loadHistory(0)
	pumpPersistent(t, p, tester, func() bool { return !p.busy && len(p.attachments) == 1 })
	if err := tester.Click("Remove draft reference"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return !p.busy && len(p.attachments) == 0 })
	if p.Service.HasActive() {
		t.Fatal("attachment controls executed")
	}
}

func TestPersistentNativeApprovalRemainsVisibleInInspectorAndUsesExactRequest(t *testing.T) {
	workspace := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		finish := "stop"
		delta := map[string]any{"content": "native approved write"}
		if calls.Add(1) == 1 {
			args, _ := json.Marshal(map[string]any{"files": []map[string]string{{"path": "approved.txt", "content": "native actual approval"}}})
			finish = "tool_calls"
			delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "native-call", "type": "function", "function": map[string]string{"name": "write", "arguments": string(args)}}}}
		}
		raw, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", raw)
	}))
	defer server.Close()
	p, tester := persistentFixture(t, direct.Config{Workspace: workspace, ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: server.URL, Model: "fixture"}})
	if err := tester.Click("New session"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return p.selected != "" && !p.busy })
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("guarded actual UI write")
	if err := tester.Click("Send"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return len(p.approvals) == 1 && !p.busy })
	if _, err := os.Stat(filepath.Join(workspace, "approved.txt")); !os.IsNotExist(err) {
		t.Fatal("UI write happened before consent")
	}
	if err := tester.Click("Inspector"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return !p.inspectorBusy })
	if _, ok := tester.Find("Requested input — review before allowing"); !ok || !strings.Contains(p.approvals[0].InputSummary, "approved.txt") {
		t.Fatal("actual approval input hidden in Inspector")
	}
	if err := tester.Click("Allow once"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return !p.busy && p.model.Status == chat.Completed && len(p.approvals) == 0 })
	raw, err := os.ReadFile(filepath.Join(workspace, "approved.txt"))
	if err != nil || string(raw) != "native actual approval" || calls.Load() != 2 {
		t.Fatal("actual UI approval did not settle normal file tool", err)
	}
}

func TestDirectLongApprovalKeepsDecisionsVisible(t *testing.T) {
	p, tester := persistentFixture(t, direct.Config{Demo: true})
	if err := tester.Click("New session"); err != nil {
		t.Fatal(err)
	}
	pumpPersistent(t, p, tester, func() bool { return p.selected != "" && !p.busy })
	request := security.ApprovalRequest{ID: "batch", SessionID: p.selected, CallID: "read-files", ToolName: "read-files", InputSummary: "Inspect the selected project files", Effect: abi.Effect{Kind: abi.EffectRead}}
	for i := 1; i <= 32; i++ {
		request.Effect.Resources = append(request.Effect.Resources, abi.ResourceClaim{Access: abi.AccessRead, Resource: fmt.Sprintf("reports/file-%02d.txt", i)})
	}
	p.approvals = []security.ApprovalRequest{request}
	for _, height := range []int{680, 480} {
		tester.SetSize(960, height)
		for _, pane := range []string{"", "inspector"} {
			p.pane = pane
			tester.Frame()
			body, ok := tester.Find("Permission request details")
			if !ok || body.H <= 0 {
				t.Fatal("missing approval viewport", body)
			}
			allow, a := tester.Find("Allow once")
			deny, d := tester.Find("Deny once")
			if !a || !d || allow.Y < body.Y+body.H || allow.H < 24 || deny.H < 24 || max(allow.Y+allow.H, deny.Y+deny.H) > float32(height) {
				t.Fatal("decision outside window", pane, height, body, allow, deny)
			}
			seen := false
			for range 40 {
				last, found := tester.Find("read: reports/file-32.txt")
				if found && last.H > 0 && last.Y >= body.Y && last.Y+last.H <= body.Y+body.H {
					seen = true
					break
				}
				tester.Scroll(body.X+20, body.Y+20, 0, 40)
				tester.Frame()
			}
			if !seen {
				t.Fatal("last resource cannot be reviewed", pane, height)
			}
			if after, ok := tester.Find("Allow once"); !ok || after != allow {
				t.Fatal("scroll moved decision", allow, after)
			}
			visited := map[string]bool{}
			for range 100 {
				tester.Key(0, ui.KeyTab)
				for _, label := range []string{"Allow once", "Deny once"} {
					if tester.Focused(label) {
						visited[label] = true
					}
				}
				if len(visited) == 2 {
					break
				}
			}
			if len(visited) != 2 {
				t.Fatal("decisions not both keyboard reachable", pane, height, visited)
			}
			tester.Scroll(body.X+20, body.Y+20, 0, -3000)
			tester.Frame()
		}
	}
}

func TestDirectProjectPathAndSessionAreAvailableInNarrowWindows(t *testing.T) {
	p, tester := persistentFixture(t, direct.Config{Demo: true})
	p.selected = "test-session"
	p.meta.Title = "Review"
	p.meta.Workspace = "/Projects/" + strings.Repeat("shared/", 15) + "current"
	tester.SetSize(920, 680)
	tester.Frame()
	label := "Saved project: " + p.meta.Workspace
	info, ok := tester.Access(label)
	if !ok || !info.Focusable || !strings.Contains(info.Description, p.meta.Workspace) || !strings.Contains(info.Description, p.selected) {
		t.Fatal("keyboard and pointer users must be able to inspect the full workspace and session", info)
	}
	path, _ := tester.Find(label)
	tabs, _ := tester.Find("Chat")
	if path.W <= 0 || path.X+path.W > tabs.X {
		t.Fatal("long workspace covers the view switch", path, tabs)
	}
}
