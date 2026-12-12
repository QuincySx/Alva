package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
		{"headless with workspace", []string{"--workspace", workspace}, false, true, false},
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
					strings.Contains(system, "write with edits") != tc.files ||
					strings.Contains(system, "Use content") != tc.files ||
					strings.Contains(system, "ask_human") != tc.repl ||
					strings.Contains(system, "project-specific-rule") != tc.project {
					t.Errorf("unexpected CLI system instructions %q", system)
				}
				names := make(map[string]bool)
				for _, tool := range req.Tools {
					if names[tool.Function.Name] {
						t.Errorf("duplicate tool %q", tool.Function.Name)
					}
					names[tool.Function.Name] = true
				}
				for _, legacy := range []string{"edit", "read_file", "read_files", "write_file", "write_files", "edit_file", "edit_files", "apply_patch"} {
					if names[legacy] {
						t.Errorf("unexpected file API %q", legacy)
					}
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

func TestLiveCLIWriteUsesEditsOrContentForOneOrManyFiles(t *testing.T) {
	workspace := t.TempDir()
	compatPut(t, workspace, "a.txt", "one\ntwo\nthree\n")
	compatPut(t, workspace, "b.txt", "replace this file")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			cliCompatibilityReply(w, "inspect", "read", `{"path":"a.txt"}`)
		case 2:
			cliCompatibilityReply(w, "one", "write", `{"path":"a.txt","edits":[{"old":"one","new":"ONE"}]}`)
		case 3:
			cliCompatibilityReply(w, "whole", "write", `{"path":"b.txt","content":"complete\n"}`)
		case 4:
			cliCompatibilityReply(w, "multiple", "write", `{"files":[{"path":"a.txt","edits":[{"old":"two","new":"TWO"},{"old":"three","new":"THREE"}]},{"path":"c.txt","content":""}]}`)
		default:
			workflowReply(w, "", "", "fixture complete")
		}
	}))
	defer server.Close()
	output, _, err := workflowRun(t, "--live", "--endpoint", server.URL, "--model", "fixture", "--workspace", workspace, "--permission-mode", "accept_edits", "--prompt", "test the file contract")
	if err != nil || calls.Load() != 5 || !strings.Contains(output, "fixture complete") {
		t.Fatal(calls.Load(), output, err)
	}
	for path, want := range map[string]string{"a.txt": "ONE\nTWO\nTHREE\n", "b.txt": "complete\n", "c.txt": ""} {
		got, err := os.ReadFile(filepath.Join(workspace, path))
		if err != nil || string(got) != want {
			t.Errorf("unexpected %s: %q (%v)", path, got, err)
		}
	}
}
