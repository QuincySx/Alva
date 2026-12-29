package toolcalling

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// GateToolName is the stable abi.Tool name exposed to models for structured
// workflow gate outcomes.
const GateToolName = "submit_gate_result"

// GateDecision enumerates the allowed outcomes of a structured workflow gate.
type GateDecision string

const (
	GateDecisionPass   GateDecision = "pass"
	GateDecisionRework GateDecision = "rework"
	GateDecisionFail   GateDecision = "fail"
	GateDecisionHuman  GateDecision = "human"
)

// Valid reports whether d is one of the four canonical GateDecision values.
func (d GateDecision) Valid() bool {
	switch d {
	case GateDecisionPass, GateDecisionRework, GateDecisionFail, GateDecisionHuman:
		return true
	default:
		return false
	}
}

// GateSubmission is the validated structured decision recorded by GateTool.
type GateSubmission struct {
	Decision       GateDecision `json:"decision"`
	Route          []string     `json:"route,omitempty"`
	Reason         string       `json:"reason,omitempty"`
	ActionRequired string       `json:"action_required,omitempty"`
}

func cloneGateSubmission(in GateSubmission) GateSubmission {
	out := in
	if len(in.Route) > 0 {
		out.Route = append([]string(nil), in.Route...)
	} else {
		out.Route = nil
	}
	return out
}

// GateConfig configures route constraints and rework targeting for GateTool.
type GateConfig struct {
	AllowedRoutes []string `json:"allowed_routes,omitempty"`
	RejectTarget  string   `json:"reject_target,omitempty"`
}

// GateTool implements sdk/kernel/abi.Tool ("submit_gate_result") so agents can
// report explicit, schema-validated gate decisions without callers regex-parsing
// free-form prose.
type GateTool struct {
	allowedRoutes []string
	allowedSet    map[string]struct{}
	rejectTarget  string
	description   string
	schema        json.RawMessage
	last          atomic.Pointer[GateSubmission]
}

var _ abi.Tool = (*GateTool)(nil)

// NewGateTool constructs a prefix-cache-stable submit_gate_result tool from cfg.
func NewGateTool(cfg GateConfig) *GateTool {
	rejectTarget := strings.TrimSpace(cfg.RejectTarget)

	allowedSet := make(map[string]struct{}, len(cfg.AllowedRoutes))
	allowedRoutes := make([]string, 0, len(cfg.AllowedRoutes))
	for _, raw := range cfg.AllowedRoutes {
		label := strings.TrimSpace(raw)
		if label == "" {
			continue
		}
		if _, exists := allowedSet[label]; exists {
			continue
		}
		allowedSet[label] = struct{}{}
		allowedRoutes = append(allowedRoutes, label)
	}

	t := &GateTool{
		allowedRoutes: allowedRoutes,
		allowedSet:    allowedSet,
		rejectTarget:  rejectTarget,
	}
	t.description = buildGateDescription(allowedRoutes, rejectTarget)
	t.schema = buildGateSchema(allowedRoutes)
	return t
}

func buildGateDescription(allowedRoutes []string, rejectTarget string) string {
	var b strings.Builder
	b.WriteString("Submit a structured gate decision (pass, rework, fail, or human) for workflow routing. ")
	b.WriteString("Use decision=\"human\" only with a non-empty action_required describing what human intervention is needed.")
	if len(allowedRoutes) > 0 {
		fmt.Fprintf(&b, " Allowed route labels: [%s].", strings.Join(allowedRoutes, ", "))
	}
	if rejectTarget != "" {
		fmt.Fprintf(&b, " Rework routes to %q.", rejectTarget)
	} else {
		b.WriteString(" No reject target is configured; rework safely degrades to fail.")
	}
	return b.String()
}

func buildGateSchema(allowedRoutes []string) json.RawMessage {
	routeItems := map[string]any{
		"type":      "string",
		"minLength": 1,
	}
	if len(allowedRoutes) > 0 {
		routeItems["enum"] = allowedRoutes
	}
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"decision"},
		"properties": map[string]any{
			"decision": map[string]any{
				"type":        "string",
				"enum":        []string{string(GateDecisionPass), string(GateDecisionRework), string(GateDecisionFail), string(GateDecisionHuman)},
				"description": "Structured gate outcome: pass, rework, fail, or human.",
			},
			"route": map[string]any{
				"type":        "array",
				"items":       routeItems,
				"description": "Optional downstream route labels for pass or human decisions.",
			},
			"reason": map[string]any{
				"type":        "string",
				"description": "Concise explanation or verification evidence for this gate decision.",
			},
			"action_required": map[string]any{
				"type":        "string",
				"description": "Required non-empty description of human action when decision is human.",
			},
		},
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Sprintf("toolcalling: marshal gate schema: %v", err))
	}
	return json.RawMessage(raw)
}

// Config returns a defensive copy of the normalized GateConfig.
func (t *GateTool) Config() GateConfig {
	var routes []string
	if len(t.allowedRoutes) > 0 {
		routes = append([]string(nil), t.allowedRoutes...)
	}
	return GateConfig{
		AllowedRoutes: routes,
		RejectTarget:  t.rejectTarget,
	}
}

// LastSubmission atomically returns a copy of the last validated GateSubmission.
// Returns (zero, false) if no valid submission has been recorded since creation
// or the most recent Reset.
func (t *GateTool) LastSubmission() (GateSubmission, bool) {
	ptr := t.last.Load()
	if ptr == nil {
		return GateSubmission{}, false
	}
	return cloneGateSubmission(*ptr), true
}

// Reset atomically clears any previously recorded submission.
func (t *GateTool) Reset() {
	t.last.Store(nil)
}

// Validate enforces all gate invariants and returns the normalized submission.
// When decision is rework and RejectTarget is empty, degraded is true and the
// returned submission's Decision is safely degraded to fail with an explicit
// Reason explaining the degradation.
func (t *GateTool) Validate(in GateSubmission) (normalized GateSubmission, degraded bool, err error) {
	decision := GateDecision(strings.ToLower(strings.TrimSpace(string(in.Decision))))
	if !decision.Valid() {
		return GateSubmission{}, false, fmt.Errorf(
			"invalid gate decision %q: must be one of pass, rework, fail, human",
			strings.TrimSpace(string(in.Decision)),
		)
	}

	reason := strings.TrimSpace(in.Reason)
	actionRequired := strings.TrimSpace(in.ActionRequired)

	var route []string
	if len(in.Route) > 0 {
		route = make([]string, 0, len(in.Route))
		for i, raw := range in.Route {
			label := strings.TrimSpace(raw)
			if label == "" {
				return GateSubmission{}, false, fmt.Errorf("route[%d] must be non-empty", i)
			}
			route = append(route, label)
		}
	}

	if decision == GateDecisionRework && t.rejectTarget == "" {
		decision = GateDecisionFail
		degraded = true
		if reason != "" {
			reason = fmt.Sprintf("rework degraded to fail (no reject target configured): %s", reason)
		} else {
			reason = "rework degraded to fail: no reject target configured"
		}
	}

	if decision == GateDecisionHuman && actionRequired == "" {
		return GateSubmission{}, false, errors.New("human decision requires non-empty action_required")
	}

	if (decision == GateDecisionPass || decision == GateDecisionHuman) && len(t.allowedSet) > 0 && len(route) > 0 {
		for _, label := range route {
			if _, ok := t.allowedSet[label]; !ok {
				return GateSubmission{}, false, fmt.Errorf(
					"route label %q is not in allowed routes [%s]",
					label,
					strings.Join(t.allowedRoutes, ", "),
				)
			}
		}
	}

	return GateSubmission{
		Decision:       decision,
		Route:          route,
		Reason:         reason,
		ActionRequired: actionRequired,
	}, degraded, nil
}

func (t *GateTool) Name() string                      { return GateToolName }
func (t *GateTool) Description() string               { return t.description }
func (t *GateTool) ParametersSchema() json.RawMessage { return t.schema }
func (t *GateTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ConcurrentSafe: false}
}
func (t *GateTool) DescribeEffect(wire.ToolCall) abi.Effect {
	return abi.Effect{
		Kind:        abi.EffectWrite,
		Description: "Record structured workflow gate decision",
	}
}
func (t *GateTool) IsReadOnly(wire.ToolCall) bool { return false }

func (t *GateTool) Execute(ctx context.Context, _ abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return wire.ToolResult{}, err
	}
	raw := bytes.TrimSpace(call.Arguments)
	if len(raw) == 0 {
		return gateToolError(call.ID, "arguments JSON object is required"), nil
	}

	var in GateSubmission
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return gateToolError(call.ID, fmt.Sprintf("invalid gate arguments: %v", err)), nil
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return gateToolError(call.ID, "invalid gate arguments: unexpected trailing data"), nil
	}

	normalized, degraded, err := t.Validate(in)
	if err != nil {
		return gateToolError(call.ID, err.Error()), nil
	}

	stored := cloneGateSubmission(normalized)
	t.last.Store(&stored)

	ack := struct {
		Accepted       bool         `json:"accepted"`
		Decision       GateDecision `json:"decision"`
		DegradedFrom   GateDecision `json:"degraded_from,omitempty"`
		RejectTarget   string       `json:"reject_target,omitempty"`
		Route          []string     `json:"route,omitempty"`
		Reason         string       `json:"reason,omitempty"`
		ActionRequired string       `json:"action_required,omitempty"`
	}{
		Accepted:       true,
		Decision:       normalized.Decision,
		Route:          normalized.Route,
		Reason:         normalized.Reason,
		ActionRequired: normalized.ActionRequired,
	}
	if degraded {
		ack.DegradedFrom = GateDecisionRework
	}
	if normalized.Decision == GateDecisionRework && t.rejectTarget != "" {
		ack.RejectTarget = t.rejectTarget
	}

	payload, err := json.Marshal(ack)
	if err != nil {
		return wire.ToolResult{}, err
	}
	return wire.ToolResult{
		CallID:  call.ID,
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(payload)}},
	}, nil
}

func gateToolError(callID, msg string) wire.ToolResult {
	return wire.ToolResult{
		CallID:  callID,
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: msg}},
		IsError: true,
	}
}
