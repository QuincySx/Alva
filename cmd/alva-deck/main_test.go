package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/artideck"
)

func TestCLISubcommandsEndToEnd(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	// 1. digest on empty workspace returns empty string.
	var out, errBuf bytes.Buffer
	if err := run(ctx, []string{"digest", "--root", root}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("digest empty failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "" {
		t.Fatalf("expected empty digest, got %q", out.String())
	}

	// 2. init-demo creates 4 starter artifacts.
	out.Reset()
	if err := run(ctx, []string{"init-demo", "--root", root, "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("init-demo failed: %v", err)
	}
	var demos []artideck.ArtifactSummary
	if err := json.Unmarshal(out.Bytes(), &demos); err != nil {
		t.Fatalf("unmarshal init-demo: %v", err)
	}
	if len(demos) != 4 {
		t.Fatalf("expected 4 demo artifacts, got %d", len(demos))
	}

	// 3. list --json via global --root.
	out.Reset()
	if err := run(ctx, []string{"--root", root, "list", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	var listed []artideck.ArtifactSummary
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(listed) != 4 {
		t.Fatalf("expected 4 listed artifacts, got %d", len(listed))
	}

	// 4. read --id ui-artboard --json.
	out.Reset()
	if err := run(ctx, []string{"read", "--root", root, "--id", "ui-artboard", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("read failed: %v", err)
	}
	var a artideck.Artifact
	if err := json.Unmarshal(out.Bytes(), &a); err != nil {
		t.Fatalf("unmarshal read: %v", err)
	}
	if a.Kind != artideck.KindArtboard || len(a.Groups) == 0 || a.Revision != 1 {
		t.Fatalf("unexpected artboard read: %+v", a)
	}

	// 5. write from stdin.
	customJSON := `{"id":"custom-report","kind":"report","title":"Smoke Report","metrics":[{"label":"Pass","value":"1/1","tone":"success"}]}`
	out.Reset()
	if err := run(ctx, []string{"write", "--root", root, "--json"}, strings.NewReader(customJSON), &out, &errBuf); err != nil {
		t.Fatalf("write stdin failed: %v", err)
	}
	var written artideck.Artifact
	if err := json.Unmarshal(out.Bytes(), &written); err != nil {
		t.Fatalf("unmarshal write: %v", err)
	}
	if written.ID != "custom-report" || written.Revision != 1 {
		t.Fatalf("unexpected written artifact: %+v", written)
	}

	// 6. write from --file.
	fileArtifact := filepath.Join(t.TempDir(), "decision.json")
	if err := os.WriteFile(fileArtifact, []byte(`{"id":"file-decision","kind":"decision","title":"File Decision","sections":[{"title":"Context","body":"OK"}]}`), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	out.Reset()
	if err := run(ctx, []string{"write", "--root", root, "--file", fileArtifact}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("write --file failed: %v", err)
	}
	if !strings.Contains(out.String(), "file-decision") {
		t.Fatalf("expected file-decision in output, got %q", out.String())
	}

	// 7. panel-view --json.
	out.Reset()
	if err := run(ctx, []string{"panel-view", "--root", root, "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("panel-view failed: %v", err)
	}
	var pv artideck.DeclarativePanelView
	if err := json.Unmarshal(out.Bytes(), &pv); err != nil || pv.Schema != artideck.DeclarativePanelSchema || len(pv.Items) < 4 {
		t.Fatalf("unexpected panel-view: %s (err=%v)", out.String(), err)
	}

	// 8. feedback wait nonblocking before submit returns timeout.
	out.Reset()
	if err := run(ctx, []string{"feedback", "wait", "--root", root, "--id", "ui-artboard", "--timeout-ms", "0", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("feedback wait timeout failed: %v", err)
	}
	if !strings.Contains(out.String(), `"status": "timeout"`) {
		t.Fatalf("expected timeout status, got %s", out.String())
	}

	// 9. feedback --save then list, wait, ack, apply.
	fbJSON := `{"choices":{"palette":"calm-neutral"},"summary_note":"采用默认灰蓝方案"}`
	out.Reset()
	if err := run(ctx, []string{"feedback", "--root", root, "--id", "ui-artboard", "--save", "--json"}, strings.NewReader(fbJSON), &out, &errBuf); err != nil {
		t.Fatalf("feedback --save failed: %v", err)
	}
	var fbResp struct {
		ArtifactID string `json:"artifact_id"`
		Seq        uint64 `json:"seq"`
		Submitted  bool   `json:"submitted"`
		Summary    string `json:"summary"`
	}
	if err := json.Unmarshal(out.Bytes(), &fbResp); err != nil {
		t.Fatalf("unmarshal feedback save: %v", err)
	}
	if !fbResp.Submitted || fbResp.Seq != 1 || !strings.Contains(fbResp.Summary, "calm-neutral") {
		t.Fatalf("unexpected feedback save response: %+v", fbResp)
	}

	out.Reset()
	if err := run(ctx, []string{"feedback", "list", "--root", root, "--id", "ui-artboard", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("feedback list failed: %v", err)
	}
	var events []artideck.FeedbackEvent
	if err := json.Unmarshal(out.Bytes(), &events); err != nil || len(events) != 1 {
		t.Fatalf("unexpected feedback list: %s (err=%v)", out.String(), err)
	}

	out.Reset()
	if err := run(ctx, []string{"feedback", "wait", "--root", root, "--id", "ui-artboard", "--timeout-ms", "0", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("feedback wait submitted failed: %v", err)
	}
	if !strings.Contains(out.String(), `"status": "submitted"`) {
		t.Fatalf("expected submitted status, got %s", out.String())
	}

	out.Reset()
	if err := run(ctx, []string{"feedback", "ack", "--root", root, "--id", "ui-artboard", "--seq", "1", "--by", "cli", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("feedback ack failed: %v", err)
	}
	if !strings.Contains(out.String(), `"acked_seq": 1`) {
		t.Fatalf("expected acked_seq=1, got %s", out.String())
	}

	out.Reset()
	if err := run(ctx, []string{"feedback", "apply", "--root", root, "--id", "ui-artboard", "--seq", "1", "--by", "cli", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("feedback apply failed: %v", err)
	}
	if !strings.Contains(out.String(), `"applied_seq": 1`) {
		t.Fatalf("expected applied_seq=1, got %s", out.String())
	}

	out.Reset()
	if err := run(ctx, []string{"feedback", "--root", root, "--id", "ui-artboard", "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("feedback read failed: %v", err)
	}
	if !strings.Contains(out.String(), "采用默认灰蓝方案") {
		t.Fatalf("expected feedback summary note, got %s", out.String())
	}

	// 10. digest non-empty.
	out.Reset()
	if err := run(ctx, []string{"digest", "--root", root, "--json"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("digest failed: %v", err)
	}
	var dResp struct {
		Digest string `json:"digest"`
	}
	if err := json.Unmarshal(out.Bytes(), &dResp); err != nil || dResp.Digest == "" {
		t.Fatalf("expected non-empty digest json, got %s (err=%v)", out.String(), err)
	}

	// 11. mcp round-trip via CLI subcommand.
	mcpIn := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"deck_list","arguments":{}}}`,
	}, "\n") + "\n"
	out.Reset()
	if err := run(ctx, []string{"mcp", "--root", root}, strings.NewReader(mcpIn), &out, &errBuf); err != nil {
		t.Fatalf("mcp subcommand failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 MCP responses, got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[1], "custom-report") {
		t.Fatalf("expected custom-report in MCP deck_list output, got %s", lines[1])
	}
}
