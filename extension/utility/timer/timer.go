// INPUT: bytes, context, encoding/json, errors, io, time, kernel/abi and llm/wire
// OUTPUT: NewTool returning a portable cancellable sleep Tool
// POS: [L4 extension] Stateless waiting uses only the caller's context, without native storage, permissions, services or a new Plugin lifecycle.
package timer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// A nonzero size preserves distinct pointer identities for actual dispatch.
type tool struct{ identity byte }

func NewTool() abi.Tool { return &tool{} }

func (*tool) Name() string { return "sleep" }
func (*tool) Description() string {
	return "Actually wait for 0..300000 ms with cancellation; no background polling goroutine or held global host execution lease."
}
func (*tool) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["duration_ms"],"properties":{"duration_ms":{"type":"integer","minimum":0,"maximum":300000}}}`)
}
func (*tool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ExecutionMode: abi.Coordinator, ManagesOwnTimeout: true}
}
func (*tool) IsReadOnly(wire.ToolCall) bool { return true }
func (*tool) DescribeEffect(wire.ToolCall) abi.Effect {
	return abi.Effect{Kind: abi.EffectRead, Description: "Cancellable waiting only; no filesystem, network or session-state access"}
}
func (t *tool) Execute(ctx context.Context, execution abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	if execution.ActualTool != t || call.ID == "" || execution.CallID != call.ID || call.Name != t.Name() {
		return wire.ToolResult{}, errors.New("sleep requires its actual dispatched tool/call")
	}
	if err := ctx.Err(); err != nil {
		return wire.ToolResult{}, err
	}
	raw, err := durationArgument(call.Arguments)
	if err != nil {
		return wire.ToolResult{}, &abi.ToolFailedError{Reason: err.Error(), Cause: err}
	}
	var duration *int64
	if json.Unmarshal(raw, &duration) != nil || duration == nil || *duration < 0 || *duration > 300000 {
		err := errors.New("explicit sleep duration 0..300000ms required")
		return wire.ToolResult{}, &abi.ToolFailedError{Reason: err.Error(), Cause: err}
	}
	started := time.Now()
	timer := time.NewTimer(time.Duration(*duration) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return wire.ToolResult{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return wire.ToolResult{}, err
	}
	data, err := json.Marshal(struct {
		Requested int64 `json:"requested_ms"`
		Elapsed   int64 `json:"elapsed_ms"`
		Completed bool  `json:"completed"`
	}{*duration, time.Since(started).Milliseconds(), true})
	if err != nil {
		return wire.ToolResult{}, err
	}
	return wire.ToolResult{CallID: call.ID, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(data)}}}, nil
}

var errArguments = errors.New("sleep requires one bounded UTF-8 object with only duration_ms")

// durationArgument scans tokens with the standard library because this
// portable Tool may not import platform/system/strictjson. A map decode would
// silently keep the last of duplicate keys.
func durationArgument(arguments []byte) (json.RawMessage, error) {
	if len(arguments) > 4096 || !wire.ValidJSON(arguments) {
		return nil, errArguments
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errArguments
	}
	var raw json.RawMessage
	for decoder.More() {
		token, err := decoder.Token()
		if key, ok := token.(string); err != nil || !ok || key != "duration_ms" || raw != nil {
			return nil, errArguments
		}
		if err := decoder.Decode(&raw); err != nil {
			return nil, errArguments
		}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, errArguments
	}
	if _, err := decoder.Token(); err != io.EOF || raw == nil {
		return nil, errArguments
	}
	return raw, nil
}
