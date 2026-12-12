package product

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/QuincySx/Alva/extension/telemetry"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// TraceRequest is a logical request after BeforeModel, not an HTTP capture.
// Older observations have counts and fingerprints but no size breakdown.
type TraceRequest struct {
	ID             string                    `json:"request_id"`
	IdentityKnown  bool                      `json:"model_identity_known"`
	Version        int                       `json:"cache_base_fingerprint_version"`
	Base           string                    `json:"cache_base_fingerprint"`
	Schema         string                    `json:"tool_schema_fingerprint"`
	System         string                    `json:"prepared_system_fingerprint"`
	SystemMessages int                       `json:"system_message_count"`
	Messages       int                       `json:"message_count"`
	Tools          int                       `json:"tools_count_sent"`
	Profile        *telemetry.RequestProfile `json:"request_profile"`
}

// TraceStream contains only observed timings. A zero first output time is
// distinct from a stream that never produced visible output.
type TraceStream struct {
	ID          string `json:"request_id"`
	FirstOutput *int64 `json:"time_to_first_output_ms"`
	FirstToken  *int64 `json:"time_to_first_token_ms"`
	Duration    int64  `json:"stream_duration_ms"`
}

func (s TraceStep) auditRecord(kind string) TraceRecord {
	var found TraceRecord
	for _, r := range s.Records {
		if r.Role != "related" || r.Kind != "extension" || r.Type != kind {
			continue
		}
		if found.Sequence != 0 {
			return TraceRecord{}
		}
		found = r
	}
	return found
}

// Read at most three small optional records for the selected step. Missing,
// oversized or damaged observations never replace the actual model outcome.
func (d *TraceDetail) readModelDiagnostics(ctx context.Context, inspector engine.Inspector, scope engine.InspectionScope, step TraceStep) {
	read := func(record TraceRecord, dest any) bool {
		const limit = 12 << 10
		if record.URI == "" || record.Bytes > limit || record.Sequence == 0 {
			return false
		}
		var b strings.Builder
		var offset int64
		for range 8 {
			if ctx.Err() != nil {
				return false
			}
			page, err := inspector.Read(ctx, scope, record.URI, offset)
			if err != nil || page.Offset != offset || page.TotalBytes > limit || len(page.Text) > limit-b.Len() {
				return false
			}
			b.WriteString(page.Text)
			if !page.Truncated {
				var value abi.SessionRecord
				return json.Unmarshal([]byte(b.String()), &value) == nil && value.Kind == abi.RecordExtension && value.Sequence == record.Sequence && value.Namespace == "alva.kernel.audit" && value.SchemaVersion == 1 && value.Type == record.Type && json.Unmarshal(value.Payload, dest) == nil
			}
			if page.NextOffset <= offset {
				return false
			}
			offset = page.NextOffset
		}
		return false
	}
	start := func(record TraceRecord, id string) *TraceRequest {
		var q TraceRequest
		if id == "" || !read(record, &q) || q.ID != id || q.Version != 1 || q.SystemMessages < 0 || q.Messages < q.SystemMessages || q.Tools < 0 {
			return nil
		}
		for _, hash := range []string{q.Base, q.Schema, q.System} {
			if _, err := hex.DecodeString(hash); len(hash) != 64 || err != nil {
				return nil
			}
		}
		if p := q.Profile; p != nil {
			if len(p.Names) > min(64, q.Tools) || min(p.SystemBytes, p.UserBytes, p.AssistantBytes, p.ReasoningBytes, p.ArgumentBytes, p.ResultBytes, p.References, p.SchemaBytes) < 0 {
				return nil
			}
			for _, name := range p.Names {
				if !telemetry.ValidToolIdentifier(name) {
					return nil
				}
			}
		}
		return &q
	}
	d.Request = start(step.auditRecord("llm_call_start"), step.RequestID)
	if d.Request != nil && step.previousAudit.Sequence < step.First {
		d.Previous = start(step.previousAudit, step.PreviousRequestID)
	}
	var stream TraceStream
	if read(step.auditRecord("llm_stream_summary"), &stream) && stream.ID == step.RequestID && stream.Duration >= 0 {
		for _, ms := range []*int64{stream.FirstOutput, stream.FirstToken} {
			if ms != nil && (*ms < 0 || *ms > stream.Duration) {
				return
			}
		}
		d.Stream = &stream
	}
}
