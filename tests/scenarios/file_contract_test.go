package scenarios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestHubWorkspaceExcerptIsReadOnlyByCommittedReference(t *testing.T) {
	t.Parallel()
	for _, kind := range []provider.Kind{provider.OpenAIChatKind, provider.AnthropicKind} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "main.go")
			if err := os.WriteFile(path, []byte("// not-selected-before\nfunc String() {}\n// not-selected-after"), 0600); err != nil {
				t.Fatal(err)
			}
			model := newFakeModel(t, kind)
			h := openHub(t, liveConfig(t, model))
			s := h.create("excerpt", dir)
			f, err := h.service().CaptureWorkspaceExcerpt(t.Context(), s, product.WorkspaceExcerpt{Path: "main.go", Label: "L2", Text: "func String() {}"})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, []byte("// changed-on-disk"), 0600); err != nil {
				t.Fatal(err)
			}
			if model.calls() != 0 {
				t.Fatal("capturing the excerpt contacted the model")
			}
			uri := "composer://" + f.ID
			model.mu.Lock()
			model.script = []reply{call("selected", "context_read", jsonText(map[string]any{"uri": uri, "offset": 0})), text("reviewed")}
			model.mu.Unlock()
			if _, err = h.service().SubmitComposerFileDraft(t.Context(), s.ID, "review this selection", nil, nil, []product.ComposerFileSelection{product.SelectedComposerFile(f)}); err != nil {
				t.Fatal(err)
			}
			h.expect(s.ID, engine.Succeeded)
			if model.calls() != 2 || !model.request(1).has(uri) || !model.request(1).has("main.go L2.txt") || model.request(1).has("func String") {
				t.Fatal("first request must contain only the location and reference")
			}
			for _, req := range model.all() {
				for _, private := range []string{"not-selected", "changed-on-disk", f.SourcePath, f.WorkspaceBinding} {
					if req.has(private) {
						t.Fatal("unselected content or private attachment metadata reached model", req.N)
					}
				}
			}
			if got := model.request(2).toolResults()["selected"]; !strings.Contains(got, "func String() {}") || !strings.Contains(got, "main.go") || !strings.Contains(got, "L2") {
				t.Fatalf("snapshot unavailable: %s", got)
			}
		})
	}
}

// Inspect the actual provider payload, after all plugins and protocol conversion.
func checkFileContract(t *testing.T, request modelRequest) []string {
	t.Helper()
	type schema struct {
		Properties map[string]struct {
			Items *schema `json:"items"`
		} `json:"properties"`
	}
	type definition struct {
		Name       string
		Parameters schema
		Input      schema `json:"input_schema"`
	}
	var body struct {
		Tools []struct {
			definition
			Function *definition
		}
	}
	if err := json.Unmarshal(request.Body, &body); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	var names []string
	for _, tool := range body.Tools {
		name, params := tool.Name, tool.Input
		if f := tool.Function; f != nil {
			name, params = f.Name, f.Parameters
		}
		counts[name]++
		names = append(names, name)
		switch name {
		case "edit", "read_file", "read_files", "write_file", "write_files", "edit_file", "edit_files", "apply_patch":
			t.Fatalf("unexpected second file API %q in provider request", name)
		case "read":
			if _, ok := params.Properties["path"]; !ok {
				t.Fatal("read missing path")
			}
		case "write":
			entry := params.Properties["files"].Items
			if entry == nil || len(params.Properties) != 4 || len(entry.Properties) != 3 {
				t.Fatalf("unexpected write schema %+v", params)
			}
			for _, shape := range []*schema{&params, entry} {
				for _, key := range []string{"path", "content", "edits"} {
					if _, ok := shape.Properties[key]; !ok {
						t.Fatalf("write missing %q", key)
					}
				}
				edits := shape.Properties["edits"].Items
				if edits == nil {
					t.Fatal("write.edits missing items")
				}
				for _, key := range []string{"old", "new"} {
					if _, ok := edits.Properties[key]; !ok {
						t.Fatalf("write.edits missing %q", key)
					}
				}
			}
		}
	}
	if counts["read"] != 1 || counts["write"] != 1 {
		t.Fatalf("unexpected file tools %v", counts)
	}
	return names
}

func TestHubNativeReadWriteContractAndMixedBatch(t *testing.T) {
	t.Parallel()
	for _, kind := range []provider.Kind{provider.OpenAIChatKind, provider.AnthropicKind} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("red\nblue\n"), 0600); err != nil {
				t.Fatal(err)
			}
			model := newFakeModel(t, kind,
				call("read-a", "read", `{"path":"a.txt"}`),
				call("group", "write", `{"files":[{"path":"a.txt","edits":[{"old":"red","new":"绿"},{"old":"blue","new":"cyan"}]},{"path":"b.txt","content":"fresh"},{"path":"c.txt","edits":[{"old":"missing","new":"x"}]},{"path":"d.txt","content":"never"}]}`),
				text("review the partial batch"),
			)
			h := openHub(t, liveConfig(t, model))
			s := h.create("file contract", dir)
			if err := h.service().SetPermissionPolicy(t.Context(), s.ID, hub.PermissionFull, true); err != nil {
				t.Fatal(err)
			}
			h.send(s.ID, "change selected files")
			h.expect(s.ID, engine.Succeeded)
			if model.calls() != 3 {
				t.Fatalf("unexpected model requests %d", model.calls())
			}
			index := 0
			var previous *product.TraceRequest
			for _, step := range h.trace(s.ID) {
				if step.Kind != product.TraceStepModel {
					continue
				}
				index++
				names := checkFileContract(t, model.request(index))
				if !slices.Contains(names, "execute_shell") {
					t.Fatalf("default Hub session missing built-in shell tool: %v", names)
				}
				target := product.TraceTarget{SessionID: s.ID, BranchID: s.ActiveBranchID}
				detail, err := h.service().Traces.Detail(t.Context(), target, step)
				r := detail.Request
				if err != nil || r == nil || r.Profile == nil || r.ID != step.RequestID || detail.Stream == nil || r.Tools != len(names) || !slices.Equal(names, r.Profile.Names) {
					t.Fatalf("trace and provider tools diverged: request %d, %v, %+v, %v, %v", index, names, r, detail.Stream, err)
				}
				if r.Profile.UserBytes < len("change selected files") || r.Profile.SchemaBytes == 0 || r.Profile.SystemBytes == 0 {
					t.Fatalf("missing prepared request sizes %+v", r.Profile)
				}
				if previous != nil {
					if detail.Previous == nil || detail.Previous.ID != previous.ID || r.Schema != previous.Schema || r.Messages <= previous.Messages || r.Profile.ArgumentBytes <= previous.Profile.ArgumentBytes || r.Profile.ResultBytes <= previous.Profile.ResultBytes {
						t.Fatalf("comparison did not follow adjacent calls: prior %+v, current %+v", previous.Profile, r.Profile)
					}
				} else if detail.Previous != nil {
					t.Fatal("first request gained a prior call")
				}
				previous = r
			}
			if index != 3 {
				t.Fatalf("inspected %d calls", index)
			}
			for name, want := range map[string]string{"a.txt": "绿\ncyan\n", "b.txt": "fresh"} {
				if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
					t.Fatalf("%s got %q, %v", name, got, err)
				}
			}
			for _, name := range []string{"c.txt", "d.txt"} {
				if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Fatalf("unexpected write to %s: %v", name, err)
				}
			}
			result := model.request(3).toolResults()["group"]
			for _, word := range []string{"applied", "failed", "skipped"} {
				if !strings.Contains(result, word) {
					t.Fatalf("missing %q in write receipt %s", word, result)
				}
			}
			block := toolBlock(t, h.blocks(s.ID), "group")
			if block.Tool == nil || block.Tool.Path != "" || block.Tool.Files != 4 || block.Tool.Diff != nil {
				t.Fatalf("batch summary %+v", block.Tool)
			}
			if r := block.Tool.FileReceipt; r == nil || r.Applied != 2 || r.FailedPath != "c.txt" || r.Failure == "" {
				t.Fatalf("batch receipt %+v", r)
			}
			// Subsequent changes on disk must not change the original review.
			if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("later"), 0600); err != nil {
				t.Fatal(err)
			}
			tab := hub.WorkspaceTab{ID: "review", Kind: "tool-diff", Title: "review", BranchID: s.ActiveBranchID, URI: block.ID, Cursor: block.History}
			page, err := h.service().WorkspaceResource(t.Context(), s.ID, tab)
			if err != nil || page.ToolDiff == nil || len(page.ToolDiff.Changes) != 4 {
				t.Fatalf("review %+v ref %+v error %v", page.ToolDiff, block.Ref, err)
			}
			changes := page.ToolDiff.Changes
			for i, status := range []engine.FileChangeStatus{engine.ChangeApplied, engine.ChangeApplied, engine.ChangeFailed, engine.ChangeSkipped} {
				if changes[i].Status != status || changes[i].Path != []string{"a.txt", "b.txt", "c.txt", "d.txt"}[i] {
					t.Fatalf("mismatched change %d: %+v", i, changes[i])
				}
			}
			if parts := changes[0].Fragments; len(parts) != 2 || parts[0].Old != "red" || parts[0].New != "绿" || !parts[0].Partial || parts[1].New != "cyan" {
				t.Fatalf("partial edits %+v", parts)
			}
			if parts := changes[1].Fragments; len(parts) != 1 || !parts[0].Whole || parts[0].New != "fresh" {
				t.Fatalf("whole write %+v", parts)
			}
			if model.calls() != 3 {
				t.Fatal("review replayed the model")
			}
		})
	}
}
