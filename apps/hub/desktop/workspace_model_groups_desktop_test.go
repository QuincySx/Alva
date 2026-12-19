//go:build desktop

package hubdesktop

import (
	"testing"
)

func TestClassifyModelGroupsDetectsOpenRouterVendors(t *testing.T) {
	items := []modelGroupInput{
		{ID: "anthropic/claude-sonnet-4", Name: "Claude Sonnet 4"},
		{ID: "anthropic/claude-opus-4-6", Name: "Claude Opus 4.6"},
		{ID: "openai/gpt-5.4", Name: "GPT-5.4"},
		{ID: "google/gemini-2.5-pro", Name: "Gemini 2.5 Pro"},
		{ID: "deepseek/deepseek-r1", Name: "DeepSeek R1"},
		{ID: "qwen/qwen3-coder", Name: "Qwen3 Coder"},
	}
	got := classifyModelGroups(items, false)
	if got.Mode != modelGroupByVendor || !got.Active() {
		t.Fatalf("expected vendor grouping, got %+v", got)
	}
	wantOrder := []string{"Claude", "GPT", "Gemini", "DeepSeek", "Qwen"}
	if len(got.Buckets) != len(wantOrder) {
		t.Fatalf("buckets %+v, want %v", got.Buckets, wantOrder)
	}
	for i, label := range wantOrder {
		if got.Buckets[i].Label != label {
			t.Fatalf("bucket[%d]=%q, want %q", i, got.Buckets[i].Label, label)
		}
	}
	if got.Buckets[0].Count != 2 {
		t.Fatalf("Claude count=%d, want 2", got.Buckets[0].Count)
	}
}

func TestClassifyModelGroupsDetectsSubscriptionSeriesNewestFirst(t *testing.T) {
	items := []modelGroupInput{
		{ID: "engine-default", Name: "Codex 默认"},
		{ID: "gpt-6.0-mini", Name: "gpt-6.0-mini"},
		{ID: "gpt-6.1-terra", Name: "gpt-6.1-terra"},
		{ID: "gpt-6.1-sol", Name: "gpt-6.1-sol"},
		{ID: "gpt-6.2-astra", Name: "gpt-6.2-astra"},
		{ID: "gpt-6.2-sol", Name: "gpt-6.2-sol"},
		{ID: "gpt-6.3-astra", Name: "gpt-6.3-astra"},
		{ID: "o3", Name: "o3"},
	}
	got := classifyModelGroups(items, false)
	if got.Mode != modelGroupBySeries || !got.Active() {
		t.Fatalf("expected series grouping, got %+v", got)
	}
	wantOrder := []string{"6.3", "6.2", "6.1", "6.0", "o 系列"}
	if len(got.Buckets) != len(wantOrder) {
		t.Fatalf("buckets %+v, want %v", got.Buckets, wantOrder)
	}
	for i, label := range wantOrder {
		if got.Buckets[i].Label != label {
			t.Fatalf("bucket[%d]=%q, want %q", i, got.Buckets[i].Label, label)
		}
	}
	if got.Buckets[1].Count != 2 || got.Buckets[2].Count != 2 {
		t.Fatalf("unexpected series counts: %+v", got.Buckets)
	}
}
