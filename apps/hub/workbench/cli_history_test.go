package workbench

import (
	"strings"
	"testing"
	"time"
)

func TestCLIHistorySearchAndHandoffPrompt(t *testing.T) {
	now := time.Now().UTC()
	idx := NewCLIHistoryIndex([]ExternalCLISession{
		{ID: "c1", Engine: "codex", Title: "Fix relay reconnect", Workspace: "/repo/alva", UpdatedAt: now.Add(-time.Minute), LastPrompt: "fix direct.go", LastReply: "tests green", TranscriptRef: "/tmp/t1.jsonl"},
		{ID: "c2", Engine: "claude", Title: "Review UI theme", Workspace: "/repo/ui", UpdatedAt: now, LastPrompt: "check dark tokens"},
	})

	hits := idx.Search(CLIHistoryQuery{Text: "relay", Engine: "codex"})
	if len(hits) != 1 || hits[0].ID != "c1" {
		t.Fatalf("expected c1 hit, got %+v", hits)
	}

	prompt := BuildCLIHandoffPrompt(hits[0], HandoffModeFull, "继续补齐单测")
	for _, mustContain := range []string{"codex", "不可信参考数据", "不要运行 `grep`", "继续补齐单测", "/tmp/t1.jsonl"} {
		if !strings.Contains(prompt, mustContain) {
			t.Fatalf("handoff prompt missing %q:\n%s", mustContain, prompt)
		}
	}
}
