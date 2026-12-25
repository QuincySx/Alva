// Package ptc provides an explicitly delegated, read-only programmatic tool.
// No tools are discovered by name from the ambient registry.
package ptc

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/extension/toolvalidation"
	sandbox "github.com/QuincySx/Alva/platform/sandbox/host"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// Hooks applies the host's command policy to each nested call.
type Hooks interface {
	abi.PrepareToolHook
	abi.AfterToolHook
}

type grant struct {
	runtime      abi.RuntimeContext
	run, session string
	registry     *abi.ToolRegistry
	names        map[string]bool
}
type Script struct {
	Hooks    Hooks
	Policies []Hooks
	guard    *security.Guard
	validate *toolvalidation.Plugin
	tools    map[string]abi.Tool
	mu       sync.Mutex
	scope    grant
}

// New accepts only host-selected, trusted read tools. Register the same
// instance as tool and outer model middleware to capture the final allowlist.
func New(guard *security.Guard, tools []abi.Tool) *Script {
	s := &Script{guard: guard, validate: toolvalidation.New(), tools: map[string]abi.Tool{}}
	for _, t := range tools {
		if t != nil && reflect.TypeOf(t).Comparable() && t.Name() != s.Name() {
			s.tools[t.Name()] = t
		}
	}
	return s
}
func (*Script) Name() string { return "run_script" }
func (s *Script) Description() string {
	var names []string
	for k := range s.tools {
		names = append(names, k)
	}
	sort.Strings(names)
	return "Run synchronous JavaScript in isolated QuickJS. Use callTool(name, args) up to 32 times with currently advertised read tools: " + strings.Join(names, ", ") + ". Use explicit limit or max_lines for large files. Returns plain text for read and parsed objects for search/list. Use print(value) or a final expression. No filesystem, network, shell, writes, promises or imports. Return a small summary."
}
func (*Script) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["script"],"properties":{"script":{"type":"string","minLength":1,"maxLength":64000}}}`)
}
func (*Script) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ExecutionMode: abi.SerialGlobal}
}
func (*Script) IsReadOnly(wire.ToolCall) bool { return true }
func (*Script) DescribeEffect(wire.ToolCall) abi.Effect {
	return abi.Effect{Kind: abi.EffectUnknown, Description: "Run isolated JavaScript with explicitly delegated workspace reads"}
}

func (s *Script) WrapModel(ctx context.Context, rt abi.RuntimeContext, req abi.ModelRequest, emit func(wire.StreamChunk) error, next abi.ModelFunc) error {
	g := grant{runtime: rt, run: rt.RunID, session: rt.InvocationSessionID, registry: rt.State.Tools(), names: map[string]bool{}}
	for _, d := range req.Tools {
		if req.Config.AllowsTool(d.Name) {
			g.names[d.Name] = true
		}
	}
	s.mu.Lock()
	s.scope = g
	s.mu.Unlock()
	return next(ctx, rt, req, emit)
}

func (s *Script) OnRunEnd(_ context.Context, rt abi.RuntimeContext, _ error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope.run == rt.RunID {
		s.scope = grant{}
	}
	return nil
}

func (s *Script) Execute(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	s.mu.Lock()
	g := s.scope
	s.mu.Unlock()
	if s.guard == nil || g.registry == nil || !g.names[s.Name()] || e.ActualTool != s || call.Name != s.Name() || e.RunID != g.run || e.SessionID != g.session || call.ID != e.CallID {
		return wire.ToolResult{}, errors.New("script outside authorized model turn")
	}
	var input struct {
		Script string `json:"script"`
	}
	if jsonv2.Unmarshal(call.Arguments, &input, jsonv2.RejectUnknownMembers(true)) != nil || len(input.Script) == 0 || len(input.Script) > 64000 {
		return failure(call, "expected 1..64000 UTF-8 bytes of JavaScript"), nil
	}
	policies := s.Policies
	if s.Hooks != nil {
		policies = append([]Hooks{s.Hooks}, policies...)
	}
	var trace []string
	attempts := 0
	var fatal error
	invoke := func(inner context.Context, raw []byte) (any, error) {
		if fatal != nil {
			return nil, fatal
		}
		attempts++
		if attempts > 32 {
			return nil, errors.New("script tool call limit reached")
		}
		var q struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"arguments"`
		}
		if !wire.ValidJSON(raw) || json.Unmarshal(raw, &q) != nil || len(q.Args) == 0 || q.Args[0] != '{' {
			return nil, errors.New("expected callTool(name, object)")
		}
		t := s.tools[q.Name]
		current, ok := g.registry.Get(q.Name)
		if !ok || t == nil || !g.names[q.Name] || current != t {
			return nil, errors.New("tool not delegated")
		}
		trace = append(trace, q.Name)
		sub := wire.ToolCall{ID: fmt.Sprintf("%s_ptc_%d", call.ID, len(trace)), Name: q.Name, Arguments: q.Args}
		for _, policy := range policies {
			prep, err := policy.PrepareTool(inner, abi.ToolPreparationContext{Runtime: g.runtime, ActualTool: t}, wire.CloneToolCall(sub))
			if err != nil {
				fatal = err
				return nil, errors.New("tool preparation failed")
			}
			if prep.Result != nil {
				return nil, errors.New("tool blocked by hook")
			}
			if prep.Arguments != nil {
				sub.Arguments = append(json.RawMessage(nil), prep.Arguments...)
			}
		}
		child := e
		child.CallID = sub.ID
		child.ActualTool = t
		child.Scheduling = t.Scheduling(sub)
		if err := s.validate.BeforeTool(inner, child, sub); err != nil {
			var blocked *abi.ToolBlockedError
			if !errors.As(err, &blocked) {
				fatal = err
			}
			return nil, err
		}
		effect := t.DescribeEffect(sub)
		if !t.IsReadOnly(sub) || effect.Kind != abi.EffectRead {
			return nil, errors.New("script requires a read-only tool")
		}
		if err := s.guard.Authorize(inner, child, sub, effect); err != nil {
			fatal = security.Recoverable(err)
			return nil, errors.New("nested tool denied")
		}
		// Freeze the authorized call even when a wrapper supplies different arguments.
		var execute abi.ToolFunc = func(c context.Context, _ abi.ToolExecutionContext, _ wire.ToolCall) (wire.ToolResult, error) {
			return t.Execute(c, child, wire.CloneToolCall(sub))
		}
		for i := len(policies) - 1; i >= 0; i-- {
			if wrapper, ok := policies[i].(abi.ToolWrapper); ok {
				next := execute
				execute = func(c context.Context, _ abi.ToolExecutionContext, _ wire.ToolCall) (wire.ToolResult, error) {
					return wrapper.WrapTool(c, child, wire.CloneToolCall(sub), next)
				}
			}
		}
		result, err := execute(inner, child, sub)
		for i := len(policies) - 1; i >= 0 && err == nil; i-- {
			err = policies[i].AfterTool(inner, child, wire.CloneToolCall(sub), &result)
		}
		if err != nil {
			fatal = err
			return nil, errors.New("nested tool failed")
		}
		if result.CallID != sub.ID || result.IsError {
			return nil, errors.New("tool returned an error")
		}
		for _, block := range result.Content {
			if block.Kind != wire.ContentText {
				continue
			}
			if len(block.Text) > 256<<10 {
				return nil, errors.New("tool response too large")
			}
			if decoder, ok := t.(interface {
				ScriptValue(wire.ToolCall, string) (any, error)
			}); ok {
				return decoder.ScriptValue(sub, block.Text)
			}
			return block.Text, nil
		}
		return nil, errors.New("no text result")
	}
	result, err := sandbox.RunToolScript(ctx, input.Script, invoke)
	if err != nil || fatal != nil {
		return wire.ToolResult{}, errors.Join(err, fatal)
	}
	data, err := json.Marshal(struct {
		Result string   `json:"result,omitempty"`
		Output []string `json:"output,omitempty"`
		Calls  []string `json:"calls,omitempty"`
		Error  string   `json:"error,omitempty"`
	}{result.Result, result.Output, trace, result.Error})
	if err != nil {
		return wire.ToolResult{}, err
	}
	return wire.ToolResult{CallID: call.ID, IsError: result.Error != "", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(data)}}}, nil
}
func failure(c wire.ToolCall, msg string) wire.ToolResult {
	return wire.ToolResult{CallID: c.ID, IsError: true, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: msg}}}
}
