package product

import (
	"strings"
	"testing"
)

func TestBotCoordinatorPromptPresetAndDispatchFormatter(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"hub_team", `action="routes"`, `action="digest"`, `action="wait"`, "Waiting", "check_in", "review then guide", "Skip routine checks", "only the requested sample", "supervisor applies the standard", "one enqueue_review per supervisor", "including all reports", "escalate only", ".alva-deck/", "Never bypass", "hub_companion", "draft", "never store certificates"} {
		if !strings.Contains(DefaultBotCoordinatorInstructions, want) {
			t.Fatalf("DefaultBotCoordinatorInstructions missing %q", want)
		}
	}

	full := FormatBotDispatchPrompt("codex/gpt-5", "/repo/alva", "Architect", "排查并发竞态")
	for _, want := range []string{"hub_team", "路由：codex/gpt-5", "工作区：/repo/alva", "伙伴：Architect", "排查并发竞态"} {
		if !strings.Contains(full, want) {
			t.Fatalf("FormatBotDispatchPrompt(full) = %q missing %q", full, want)
		}
	}

	minimal := FormatBotDispatchPrompt("", "", "", "")
	if !strings.Contains(minimal, "hub_team") {
		t.Fatalf("FormatBotDispatchPrompt(minimal) = %q", minimal)
	}
}
