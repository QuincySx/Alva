package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveCLIDefaultsToCoding(t *testing.T) {
	workspace := t.TempDir()
	compatPut(t, workspace, "AGENTS.md", "project-specific-rule")
	compatPut(t, workspace, "rules.json", `{"version":1,"rules":["agents"]}`)
	for _, tc := range []struct {
		name                 string
		args                 []string
		repl, files, project bool
	}{
		{"headless", nil, false, false, false},
		{"volatile REPL", []string{"--repl", "--workspace", workspace}, true, true, false},
		{"native REPL with rules", []string{"--repl", "--workspace", workspace, "--data-dir", filepath.Join(t.TempDir(), "private"), "--compat-config", "rules.json"}, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []struct{ Role, Content string }
					Tools    []struct{ Function struct{ Name string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					http.Error(w, "invalid fixture request", http.StatusBadRequest)
					return
				}
				var system string
				for _, message := range req.Messages {
					if message.Role == "system" {
						system += message.Content
					}
				}
				if strings.Count(system, "Alva, a coding assistant") != 1 ||
					strings.Contains(system, "workspace-relative paths") != tc.files ||
					strings.Contains(system, "ask_human") != tc.repl ||
					strings.Contains(system, "project-specific-rule") != tc.project {
					t.Errorf("unexpected CLI system instructions %q", system)
				}
				names := make(map[string]bool)
				for _, tool := range req.Tools {
					names[tool.Function.Name] = true
				}
				if names["read"] != tc.files || names["write"] != tc.files || names["ask_human"] != tc.repl || names["execute_shell"] {
					t.Errorf("unexpected tool grants %v", names)
				}
				workflowReply(w, "", "", "fixture complete")
			}))
			defer server.Close()
			args := []string{"--live", "--endpoint", server.URL, "--model", "fixture", "--prompt", "inspect"}
			var out strings.Builder
			if err := run(t.Context(), append(args, tc.args...), strings.NewReader("/quit\n"), &out, io.Discard); err != nil || !strings.Contains(out.String(), "fixture complete") {
				t.Fatal(out.String(), err)
			}
		})
	}
}
