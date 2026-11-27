// INPUT: testing, platform/storage RecordEntry and sdk/kernel/abi record vocabulary.
// OUTPUT: Inspector page classification and visibility regressions.
// POS: [L6 application shared] Pages filter presentation only; they never alter record facts.
package inspection

import (
	"testing"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

func TestGroupClassifiesNativeMetadataWithoutChangingFacts(t *testing.T) {
	cases := []struct {
		name  string
		entry storage.RecordEntry
		want  string
	}{
		{"model intent", storage.RecordEntry{Namespace: "alva.kernel", SchemaVersion: 1, Kind: abi.RecordModelIntent}, "LLM"},
		{"tool outcome", storage.RecordEntry{Namespace: "alva.kernel", SchemaVersion: 1, Kind: abi.RecordToolOutcome}, "Tools"},
		{"middleware batch", storage.RecordEntry{Kind: abi.RecordExtension, Namespace: "alva.kernel.audit", SchemaVersion: 1, Type: "middleware_hook_batch"}, "Middleware"},
		{"llm audit", storage.RecordEntry{Kind: abi.RecordExtension, Namespace: "alva.kernel.audit", SchemaVersion: 1, Type: "llm_request"}, "LLM"},
		{"unknown schema falls back", storage.RecordEntry{Namespace: "alva.kernel", SchemaVersion: 2, Kind: abi.RecordModelIntent}, "Other"},
	}
	for _, tc := range cases {
		if got := Group(tc.entry); got != tc.want {
			t.Fatalf("%s: Group() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestVisibleShowsEverythingForEmptyOrAllPages(t *testing.T) {
	entry := storage.RecordEntry{Namespace: "alva.kernel", SchemaVersion: 1, Kind: abi.RecordToolIntent}
	if !Visible(entry, "") || !Visible(entry, "All") || !Visible(entry, "Tools") {
		t.Fatal("matching or unscoped page hid a record")
	}
	if Visible(entry, "LLM") {
		t.Fatal("LLM page displayed a tool record")
	}
}
