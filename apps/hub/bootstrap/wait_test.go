// INPUT: Actual shared Hub bootstrap, persistent product/native ports and local-only SSE tool fixtures.
// OUTPUT: Restarted same-Turn waits, once-only resolution, yielded calls, and effective recipe validation including workspace approvals.
// POS: [L7 integration] Verifies the product owner and native Controller together without paid models or replayed input.
package bootstrap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitReply(w http.ResponseWriter, tool, args, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	delta := map[string]any{"content": text}
	finish := "stop"
	if tool != "" {
		finish = "tool_calls"
		delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "wait-call", "type": "function", "function": map[string]string{"name": tool, "arguments": args}}}}
	}
	data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
}
func waitStatus(t *testing.T, a *Application, id string, status engine.Outcome) product.WaitView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		d, err := a.Store.Detail(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !a.Runtime.SessionActive(id) && d.Session.Status != hub.Running {
			if d.Session.Status != status {
				h, _ := a.Store.History(t.Context(), id, 0, 128)
				raw, _ := json.Marshal(h)
				t.Fatalf("status %s want %s: %s", d.Session.Status, status, raw)
			}
			v, e := a.Service.Waits(t.Context(), id)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("actual Hub owner did not exit")
	return product.WaitView{}
}
func waitConfig(t *testing.T, endpoint string) Config {
	return Config{OpenStores: testStores, OpenMemory: LocalMemory, OpenBindings: LocalBindings, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: endpoint, Model: "fixture"}}
}
func waitTarget(v product.WaitView) product.WaitTarget {
	return product.WaitTarget{BranchID: v.BranchID, TurnID: v.TurnID, Revision: v.Snapshot.Revision}
}
func resolveFirst(t *testing.T, a *Application, id string, v product.WaitView, result string) {
	t.Helper()
	r := v.Snapshot.State.Requests[0]
	if err := a.Service.ResolveWait(t.Context(), id, product.WaitResolution{Target: waitTarget(v), RequestID: r.ID, Binding: r.Binding, Result: json.RawMessage(result)}); err != nil {
		t.Fatal(err)
	}
}
func TestHubWaitExternalRestartSameTurnAndRecipe(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			waitReply(w, "await_external", `{"request":{"job":"external-result"}}`, "")
			return
		}
		var body any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		data, _ := json.Marshal(body)
		if !bytes.Contains(data, []byte("resolved-external")) {
			t.Error("result not delivered", string(data))
		}
		waitReply(w, "", "", "continued")
	}))
	defer server.Close()
	config := waitConfig(t, server.URL)
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()
	s, err := a.Service.Create(t.Context(), "durable wait", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Service.EnableDurableWaits(t.Context(), s.ID, true); err != nil {
		t.Fatal(err)
	}
	original, err := a.Service.Submit(t.Context(), s.ID, "one original prompt", nil)
	if err != nil {
		t.Fatal(err)
	}
	view := waitStatus(t, a, s.ID, engine.Waiting)
	if view.TurnID != original || len(view.Snapshot.State.Requests) != 1 || view.CanResume || calls.Load() != 1 {
		t.Fatal(view, calls.Load())
	}
	if _, err = a.Service.Submit(t.Context(), s.ID, "bypass", nil); err == nil {
		t.Fatal("new input bypassed wait")
	}
	d, _ := a.Store.Detail(t.Context(), s.ID)
	if _, err = a.Store.Switch(t.Context(), s.ID, d.Branches[0].Target, "cannot switch waiting"); err == nil {
		t.Fatal("waiting route changed")
	}
	if err = a.Store.SetPersistentMemory(t.Context(), s.ID, true); err == nil {
		t.Fatal("waiting recipe mutated")
	}
	closeApp(t, a)
	changed := config
	changed.Provider.Headers = map[string]string{"X-Recipe": "changed"}
	a, err = Open(t.Context(), changed)
	if err != nil {
		t.Fatal(err)
	}
	view, err = a.Service.Waits(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || view.TurnID != original || view.Status != engine.Waiting {
		t.Fatal("restart executed or lost checkpoint", view, calls.Load())
	}
	r := view.Snapshot.State.Requests[0]
	bad := product.WaitResolution{Target: waitTarget(view), RequestID: r.ID, Binding: strings.Repeat("0", 64), Result: json.RawMessage(`{"value":"resolved-external"}`)}
	if err = a.Service.ResolveWait(t.Context(), s.ID, bad); err == nil {
		t.Fatal("wrong binding accepted")
	}
	resolveFirst(t, a, s.ID, view, `{"value":"resolved-external"}`)
	view, err = a.Service.Waits(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Service.ResumeWait(t.Context(), s.ID, waitTarget(view)); err == nil {
		t.Fatal("different process recipe continued")
	}
	if calls.Load() != 1 {
		t.Fatal("invalid recipe called model")
	}
	closeApp(t, a)
	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	view, err = a.Service.Waits(t.Context(), s.ID)
	if err != nil || !view.CanResume {
		t.Fatal(view, err)
	}
	stale := waitTarget(view)
	stale.Revision--
	if _, err = a.Service.ResumeWait(t.Context(), s.ID, stale); !errors.Is(err, durable.ErrConflict) {
		t.Fatal(err)
	}
	resumed, err := a.Service.ResumeWait(t.Context(), s.ID, waitTarget(view))
	if err != nil || resumed != original {
		t.Fatal(resumed, err)
	}
	waitStatus(t, a, s.ID, engine.Succeeded)
	if calls.Load() != 2 {
		t.Fatal("model request replayed", calls.Load())
	}
	history, err := a.Store.History(t.Context(), s.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	inputs := 0
	attempts := map[string]bool{}
	waiting, completed := 0, 0
	for _, e := range history {
		if e.Input != "" {
			inputs++
		}
		if e.Event.Kind == engine.SessionStarted {
			attempts[e.AttemptID] = true
		}
		if e.Event.Kind == engine.Completed {
			if e.Event.Outcome == engine.Waiting {
				waiting++
			}
			if e.Event.Outcome == engine.Succeeded {
				completed++
			}
		}
	}
	turn, err := a.Store.BranchTurn(t.Context(), s.ID, view.BranchID)
	if err != nil || turn.ID != original || turn.Sequence != 1 || inputs != 1 || len(attempts) != 2 || waiting != 1 || completed != 1 {
		t.Fatal(turn, inputs, attempts, waiting, completed, err)
	}
	if _, err = a.Service.ResumeWait(t.Context(), s.ID, waitTarget(view)); err == nil {
		t.Fatal("continued a delivered checkpoint twice")
	}
}
func TestHubWaitApprovalAndQuestion(t *testing.T) {
	for _, kind := range []string{"approval", "question"} {
		t.Run(kind, func(t *testing.T) {
			workspace := t.TempDir()
			var calls atomic.Int32
			tool, args := "write_file", `{"path":"once.txt","content":"approved once"}`
			if kind == "question" {
				tool, args = "ask_human", `{"question":"Choose explicitly","options":[{"label":"First"},{"label":"Second"}]}`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := calls.Add(1)
				if kind == "approval" && attempt == 2 {
					waitReply(w, tool, `{ "content" : "approved once", "path" : "once.txt" }`, "")
				} else if attempt <= 2 {
					waitReply(w, tool, args, "")
				} else {
					waitReply(w, "", "", "resolved once")
				}
			}))
			defer server.Close()
			a, err := Open(t.Context(), waitConfig(t, server.URL))
			if err != nil {
				t.Fatal(err)
			}
			defer closeApp(t, a)
			s, err := a.Service.Create(t.Context(), kind, workspace)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "question" {
				if err = a.Store.SetToolEnabled(t.Context(), s.ID, "interaction", true, false); err != nil {
					t.Fatal(err)
				}
			}
			if err = a.Service.EnableDurableWaits(t.Context(), s.ID, true); err != nil {
				t.Fatal(err)
			}
			if _, err = a.Service.Submit(t.Context(), s.ID, "explicit wait", nil); err != nil {
				t.Fatal(err)
			}
			view := waitStatus(t, a, s.ID, engine.Waiting)
			if len(view.Snapshot.State.Requests) != 1 || view.Snapshot.State.Requests[0].Kind != kind {
				t.Fatal(view)
			}
			// The call that yielded shows waiting, not failed, until its Turn
			// continues; then every call of the Turn shows completed.
			toolStatuses := func(want product.BlockStatus) {
				t.Helper()
				chunk, err := a.Service.Transcripts.Tail(t.Context(), s.ID)
				if err != nil {
					t.Fatal(err)
				}
				w := product.NewTranscriptWindow(0)
				w.Reset(chunk)
				tools := 0
				for _, b := range w.Blocks() {
					if b.Kind == product.BlockKindTool {
						tools++
						if b.Status != want {
							t.Fatalf("tool block %s shows %s, want %s", b.ID, b.Status, want)
						}
					}
				}
				if tools == 0 {
					t.Fatal("no tool block projected")
				}
			}
			toolStatuses(product.BlockStatusWaiting)
			if _, err = os.Stat(filepath.Join(workspace, "once.txt")); !os.IsNotExist(err) {
				t.Fatal("side effect before approval", err)
			}
			result := `{"allow":true}`
			if kind == "question" {
				result = `{"selected":[2]}`
			}
			resolveFirst(t, a, s.ID, view, result)
			view, err = a.Service.Waits(t.Context(), s.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = a.Service.ResumeWait(t.Context(), s.ID, waitTarget(view)); err != nil {
				t.Fatal(err)
			}
			waitStatus(t, a, s.ID, engine.Succeeded)
			if calls.Load() != 3 {
				t.Fatal("requests repeated", calls.Load())
			}
			toolStatuses(product.BlockStatusCompleted)
			if kind == "approval" {
				data, err := os.ReadFile(filepath.Join(workspace, "once.txt"))
				if err != nil || string(data) != "approved once" {
					t.Fatal(string(data), err)
				}
			}
		})
	}
}

func TestHubWaitApprovalWithInheritedWorkspaceGrant(t *testing.T) {
	for _, mode := range []string{"same-process", "restart"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			workspace := t.TempDir()
			path := filepath.Join(workspace, "review.txt")
			if err := os.WriteFile(path, []byte("before approval"), 0600); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) <= 2 {
					waitReply(w, "edit_file", `{"path":"review.txt","old":"before approval","new":"approved edit"}`, "")
					return
				}
				waitReply(w, "", "", "approved edit completed")
			}))
			defer server.Close()
			config := waitConfig(t, server.URL)
			a, err := Open(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { closeApp(t, a) }()
			app, err := a.Store.AppSettings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			app.Capabilities.Tools.Shell = hub.ShellSettings{Executable: "/bin/sh", Enabled: true}
			if _, err = a.Store.SaveAppSettings(ctx, app.Revision, app.Capabilities); err != nil {
				t.Fatal(err)
			}
			session, err := a.Service.Create(ctx, "inherited workspace approval", workspace)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = a.Service.Settings.Approve(ctx, session.ID, hub.CapabilityShell, "", true); err != nil {
				t.Fatal(err)
			}
			raw, err := a.Store.Settings(ctx, session.ID)
			if err != nil || raw.OverridesCapabilities() || !raw.DurableWaits {
				t.Fatal("session must inherit application tools and retain durable waiting", raw, err)
			}
			effective, err := a.Service.EffectiveSettings(ctx, session.ID)
			if err != nil || !effective.Tools.Shell.Enabled || !effective.Tools.Shell.HostAccessApproved {
				t.Fatal("actual execution must receive the granted shell setting", effective, err)
			}
			turn, err := a.Service.Submit(ctx, session.ID, "edit the file after asking", nil)
			if err != nil {
				t.Fatal(err)
			}
			view := waitStatus(t, a, session.ID, engine.Waiting)
			if view.TurnID != turn || view.CanResume || len(view.Snapshot.State.Requests) != 1 || view.Snapshot.State.Requests[0].Kind != "approval" {
				t.Fatal(view)
			}
			resolveFirst(t, a, session.ID, view, `{"allow":true}`)
			if mode == "restart" {
				closeApp(t, a)
				a, err = Open(ctx, config)
				if err != nil {
					t.Fatal(err)
				}
				if err = a.Service.Settings.RevokeWorkspaceApproval(ctx, session.Workspace, hub.CapabilityShell, ""); err != nil {
					t.Fatal(err)
				}
				view = waitStatus(t, a, session.ID, engine.Waiting)
				if view.CanResume || view.ResumeProblem == "" {
					t.Fatal("revoked workspace grant did not disable continuation", view)
				}
				if _, err = a.Service.ResumeWait(ctx, session.ID, waitTarget(view)); err == nil {
					t.Fatal("continued with a revoked workspace grant")
				}
				if _, err = a.Service.Settings.Approve(ctx, session.ID, hub.CapabilityShell, "", true); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "before approval" || calls.Load() != 1 {
				t.Fatal("recording an approval or blocking a changed recipe executed work", string(data), calls.Load(), err)
			}
			view = waitStatus(t, a, session.ID, engine.Waiting)
			if !view.CanResume || view.ResumeProblem != "" {
				t.Fatal("unchanged effective recipe was blocked", view)
			}
			if resumed, err := a.Service.ResumeWait(ctx, session.ID, waitTarget(view)); err != nil || resumed != turn {
				t.Fatal("same Turn did not resume", resumed, err)
			}
			waitStatus(t, a, session.ID, engine.Succeeded)
			data, err = os.ReadFile(path)
			if err != nil || string(data) != "approved edit" || calls.Load() != 3 {
				t.Fatal("expected one approved edit followed by completion", string(data), calls.Load(), err)
			}
		})
	}
}

func TestWaitReceiptSkipsCallIDsItCannotCarry(t *testing.T) {
	requests := []durable.Request{{CallID: "ask"}, {CallID: strings.Repeat("c", 257)}, {CallID: ""}, {CallID: "bad\x00id"}, {CallID: "edit"}}
	calls := yieldedCalls(requests)
	if strings.Join(calls, ",") != "ask,edit" {
		t.Fatal("receipt calls", calls)
	}
	receipt := engine.WaitCheckpoint{Revision: 1, Requests: len(requests), ExpiresAt: 1, Calls: calls}
	if err := receipt.Validate(); err != nil {
		t.Fatal("an over-long call ID failed the whole wait", err)
	}
}
