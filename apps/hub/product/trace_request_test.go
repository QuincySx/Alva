package product

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/extension/telemetry"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestTraceRequestObservationsRequireMatchingIdentityAndStayOptional(t *testing.T) {
	t.Parallel()
	f := newTraceFixture(t)
	hash := strings.Repeat("1", 64)
	profile := TraceRequest{Version: 1, Base: hash, Schema: hash, System: hash, Messages: 4, SystemMessages: 1, Tools: 2}
	appendCall := func(id string, fields ...TraceRequest) {
		t.Helper()
		f.append(t, abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: id}})
		for _, r := range fields {
			data, _ := json.Marshal(r)
			if _, err := f.log.AppendRecords(t.Context(), []abi.SessionRecord{{Kind: abi.RecordExtension, Namespace: "alva.kernel.audit", Type: "llm_call_start", SchemaVersion: 1, Payload: data}}); err != nil {
				t.Fatal(err)
			}
		}
		f.append(t, abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: id, Status: abi.OutcomeSucceeded, Usage: &wire.Usage{InputTokens: 12}}})
	}
	profile.ID = "old"
	appendCall("old", profile)
	appendCall("wrong", profile)
	profile.ID = "safe"
	profile.Profile = &telemetry.RequestProfile{Names: []string{"read", "write"}}
	appendCall("safe", profile)
	profile.ID = "duplicate"
	appendCall("duplicate", profile, profile)
	profile.ID = "invalid"
	profile.Profile.Names = []string{"bad\nname"}
	appendCall("invalid", profile)
	appendCall("no-telemetry")
	w := NewTraceWindow(0)
	f.tail(t, w)
	for _, id := range []string{"old", "wrong", "safe", "duplicate", "invalid", "no-telemetry"} {
		step, ok := w.Step("model/" + id)
		if !ok {
			t.Fatalf("missing model step %s", id)
		}
		d, err := f.s.Traces.Detail(t.Context(), f.target(), step)
		if err != nil || d.Usage == nil || d.Usage.InputTokens != 12 || d.Result != "" || d.Truncated {
			t.Fatalf("optional data affected outcome: %+v %v", d, err)
		}
		if id == "old" {
			if d.Request == nil || d.Request.Profile != nil {
				t.Fatal("legacy counts were lost or fabricated")
			}
		} else if id == "safe" {
			if d.Request == nil || d.Request.Profile == nil || d.Previous != nil {
				t.Fatal("skipped across an invalid previous request", d)
			}
		} else if d.Request != nil {
			t.Fatalf("invalid audit was exposed: %s %+v", id, d.Request)
		}
	}
}
