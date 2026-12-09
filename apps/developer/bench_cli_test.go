package developer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
