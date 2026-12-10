package developer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBenchCLISystemPromptFile(t *testing.T) {
	received := make(chan []string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode model request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var prompts []string
		for _, message := range request.Messages {
			if message.Role == "system" {
				prompts = append(prompts, message.Content)
			}
		}
		received <- prompts
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	dir := t.TempDir()
	config := filepath.Join(dir, "routes.json")
	if err := os.WriteFile(config, []byte(fmt.Sprintf(`{"version":1,"routes":[{"id":"fixture","protocol":"openai_chat","endpoint":%q,"model":"fixture"}]}`, server.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "coding.md")
	const custom = "Verify the requested behavior before reporting completion."
	if err := os.WriteFile(file, []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(dir, "coding-task")
	if err := os.MkdirAll(filepath.Join(fixture, "repo"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture, "prompt.md"), []byte("Check this workspace."), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture, "checker.py"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	digest := releaseAuditDigest([]byte(custom))
	for _, tc := range []struct{ name, task, file, beforeDefault, digest string }{
		{"default", "coding-task", "", "", ""},
		{"custom", "coding-task", file, custom + "\n\n", digest},
		{"release task retains fixed instructions", "T06", file, custom + "\n\n" + releaseTaskSystem + "\n\n", digest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			args := []string{"bench", "--config", config, "--tasks", tc.task, "--fixtures", dir, "--run"}
			if tc.file != "" {
				args = append(args, "--system-prompt-file", tc.file)
			}
			err := RunCLI(t.Context(), args, strings.NewReader(""), &output, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			var report BenchReport
			if err := json.Unmarshal(output.Bytes(), &report); err != nil || report.SystemPromptSHA256 != tc.digest {
				t.Fatalf("unexpected system prompt digest %q: %v", report.SystemPromptSHA256, err)
			}
			select {
			case prompts := <-received:
				if len(prompts) != 1 || !strings.HasPrefix(prompts[0], tc.beforeDefault+"Alva Go.") {
					t.Fatalf("system instructions: %q", prompts)
				}
			default:
				t.Fatal("model did not receive a request")
			}
		})
	}
}

func TestBenchCLIColdPlanAndImport(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "routes.json")
	cfgJSON := `{"version":1,"routes":[{"id":"local","protocol":"openai_chat","endpoint":"http://127.0.0.1:3425/v1/chat/completions","model":"deepseek-v4.1-flash"}]}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	outPath := filepath.Join(tmp, "plan.json")
	err := RunCLI(context.Background(), []string{
		"bench",
		"--config", cfgPath,
		"--tasks", "T06",
		"--out", outPath,
	}, strings.NewReader(""), &stdout, &stderr)
	if err != nil {
		t.Fatalf("bench cold plan failed: %v (stderr=%s)", err, stderr.String())
	}
	loaded, err := LoadBenchReport(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Mode != "plan" || len(loaded.Tasks) != 1 || loaded.Tasks[0].TaskID != "T06" || loaded.Tasks[0].Status != "pending" {
		t.Fatalf("unexpected cold plan report: %+v", loaded)
	}

	// Verify bench-import CLI writes valid BenchReport JSON to stdout.
	runDir := filepath.Join(tmp, "pi", "hard-expr-eval", "1", "alva")
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(runDir, "result.json"), []byte(`{"task":"hard-expr-eval","trial":1,"arm":"alva","status":"pass","seconds":5.0,"calls":[{"status":200,"tool_count":5,"usage":{"prompt_tokens":1500,"completion_tokens":100,"total_tokens":1600,"prompt_tokens_details":{"cached_tokens":1200}}}]}`), 0644)

	stdout.Reset()
	stderr.Reset()
	if err := RunCLI(context.Background(), []string{
		"bench-import",
		"--pi-bench-dir", filepath.Join(tmp, "pi"),
	}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("bench-import failed: %v", err)
	}
	var imported BenchReport
	if err := json.Unmarshal(stdout.Bytes(), &imported); err != nil {
		t.Fatalf("invalid JSON from bench-import: %v", err)
	}
	if imported.Mode != "imported" || len(imported.Tasks) != 1 || imported.Tasks[0].TaskID != "hard-expr-eval" {
		t.Fatalf("unexpected imported CLI report: %+v", imported)
	}
}
