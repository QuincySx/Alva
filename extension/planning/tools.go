// INPUT: bytes, context, encoding/json, errors/io/reflect/utf8, strictjson, agent Task and ABI/wire; portable capability contracts
// OUTPUT: NewTaskTools binds six task Tools to TaskService with optional retained detail.
// POS: [L4 extension] Workflow operations and bounded references run without a native Plugin, database, Guard or lifecycle.
package planning

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/QuincySx/Alva/platform/system/strictjson"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type planningTool struct {
	service TaskService
	retain  func(context.Context, TaskRecord) (wire.Reference, error)
	name    string
}

// TaskToolsConfig selects business state and optional reference-first output.
// Without RetainDetail, complete task detail must fit the 16 KiB inline budget.
// A writer failure is never silently replaced by inline content.
type TaskToolsConfig struct {
	Service      TaskService
	RetainDetail func(context.Context, TaskRecord) (wire.Reference, error)
}

func NewTaskTools(config TaskToolsConfig) ([]abi.Tool, error) {
	if missingService(config.Service) {
		return nil, errors.New("task service required")
	}
	var tools []abi.Tool
	for _, name := range []string{"task_create", "task_get", "task_list", "task_update", "task_stop", "task_output"} {
		tools = append(tools, &planningTool{service: config.Service, retain: config.RetainDetail, name: name})
	}
	return tools, nil
}
func missingService(value TaskService) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Interface, reflect.Chan:
		return v.IsNil()
	}
	return false
}

func (t *planningTool) Name() string { return t.name }
func (t *planningTool) Description() string {
	return map[string]string{"task_create": "Create a manual workflow task through the configured Service; no process/agent is started and no output path invented.", "task_get": "Get task metadata and bounded complete detail, inline or retained under the host output policy.", "task_list": "Page real same-session manual tasks, with exact status filtering and revision.", "task_update": "Update title/description/owner/metadata/dependencies/status or append a note reference through the configured Service. Strict transitions/dependency DAG; not execution.", "task_stop": "Cancel a manual workflow record, not an operating-system process or agent. Use the actual execution owner's stop API for those.", "task_output": "Return bounded references to explicitly appended workflow output notes, not synthetic process output."}[t.name]
}
func (*planningTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ExecutionMode: abi.SerialGlobal}
}
func (t *planningTool) IsReadOnly(wire.ToolCall) bool {
	return t.name == "task_get" || t.name == "task_list" || t.name == "task_output"
}
func (t *planningTool) DescribeEffect(wire.ToolCall) abi.Effect {
	kind := abi.EffectWrite
	if t.IsReadOnly(wire.ToolCall{}) {
		kind = abi.EffectRead
	}
	return abi.Effect{Kind: kind, Description: "Read or change host-bound workflow bookkeeping only; not permission policy or process execution"}
}
func (t *planningTool) ParametersSchema() json.RawMessage {
	properties := map[string]any{}
	str := func(key string, n int) { properties[key] = map[string]any{"type": "string", "maxLength": n} }
	var required []string
	switch t.name {
	case "task_create":
		str("subject", 512)
		str("description", 4096)
		str("owner", 128)
		required = []string{"subject"}
	case "task_get", "task_stop":
		str("task_id", 64)
		required = []string{"task_id"}
	case "task_output":
		str("task_id", 64)
		properties["after"] = map[string]any{"type": "integer", "minimum": 0}
		properties["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 8}
		required = []string{"task_id"}
	case "task_list":
		str("status", 32)
		properties["after"] = map[string]any{"type": "integer", "minimum": 0}
		properties["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 20}
	case "task_update":
		str("task_id", 64)
		str("subject", 512)
		str("description", 4096)
		str("owner", 128)
		str("status", 32)
		str("append_output", 64<<10)
		required = []string{"task_id"}
	}
	if t.name == "task_create" || t.name == "task_update" {
		properties["metadata"] = map[string]any{"type": "object"}
		properties["blocked_by"] = map[string]any{"type": "array", "maxItems": 20, "items": map[string]any{"type": "string", "maxLength": 64}}
	}
	value := map[string]any{"type": "object", "additionalProperties": false, "properties": properties}
	if len(required) > 0 {
		value["required"] = required
	}
	encoded, _ := json.Marshal(value)
	return encoded
}

type arguments struct {
	Subject      *string             `json:"subject"`
	Description  *string             `json:"description"`
	Owner        *string             `json:"owner"`
	AppendOutput *string             `json:"append_output"`
	ID           string              `json:"task_id"`
	Status       agentabi.TaskStatus `json:"status"`
	Metadata     json.RawMessage     `json:"metadata"`
	BlockedBy    []string            `json:"blocked_by"`
	After        int                 `json:"after"`
	Limit        int                 `json:"limit"`
}

var planningToolDecodeSpecs = map[string]struct {
	allowed  map[string]bool
	required []string
}{
	"task_create": {
		allowed:  map[string]bool{"subject": true, "description": true, "owner": true, "metadata": true, "blocked_by": true},
		required: []string{"subject"},
	},
	"task_get": {
		allowed:  map[string]bool{"task_id": true},
		required: []string{"task_id"},
	},
	"task_stop": {
		allowed:  map[string]bool{"task_id": true},
		required: []string{"task_id"},
	},
	"task_output": {
		allowed:  map[string]bool{"task_id": true, "after": true, "limit": true},
		required: []string{"task_id"},
	},
	"task_list": {
		allowed: map[string]bool{"status": true, "after": true, "limit": true},
	},
	"task_update": {
		allowed:  map[string]bool{"task_id": true, "subject": true, "description": true, "owner": true, "status": true, "append_output": true, "metadata": true, "blocked_by": true},
		required: []string{"task_id"},
	},
}

func modelFailure(err error) error { return &abi.ToolFailedError{Reason: err.Error(), Cause: err} }

func (t *planningTool) decode(raw json.RawMessage) (arguments, error) {
	spec := planningToolDecodeSpecs[t.name]
	a, err := strictjson.DecodeObject[arguments](raw, strictjson.DecodeOptions{
		MaxBytes:   128 << 10,
		Allowed:    spec.allowed,
		Required:   spec.required,
		RejectNull: true,
	})
	if err != nil {
		return a, err
	}
	if a.Status != "" && a.Status != agentabi.TaskPending && a.Status != agentabi.TaskRunning && !a.Status.Terminal() {
		return a, errors.New("unknown actual task status")
	}
	if len(a.Metadata) > 0 {
		var object map[string]any
		if json.Unmarshal(a.Metadata, &object) != nil || object == nil {
			return a, errors.New("task metadata must be object")
		}
	}
	switch t.name {
	case "task_create":
		if a.Subject == nil || *a.Subject == "" || len(*a.Subject) > 512 {
			return a, errors.New("bounded planning task subject required")
		}
		if a.Description != nil && len(*a.Description) > 4096 || a.Owner != nil && len(*a.Owner) > 128 || len(a.BlockedBy) > 20 || len(a.Metadata) > 4096 {
			return a, errors.New("planning task field exceeds limit")
		}
	case "task_get", "task_stop":
		if a.ID == "" || len(a.ID) > 64 {
			return a, errors.New("bounded task_id required")
		}
	case "task_update":
		if a.ID == "" || len(a.ID) > 64 {
			return a, errors.New("bounded task_id required")
		}
		if a.Subject != nil && (*a.Subject == "" || len(*a.Subject) > 512) || a.Description != nil && len(*a.Description) > 4096 || a.Owner != nil && len(*a.Owner) > 128 || a.AppendOutput != nil && len(*a.AppendOutput) > 64<<10 || len(a.BlockedBy) > 20 || len(a.Metadata) > 4096 {
			return a, errors.New("planning task field exceeds limit")
		}
	case "task_output":
		if a.ID == "" || len(a.ID) > 64 {
			return a, errors.New("bounded task_id required")
		}
		if a.Limit == 0 {
			a.Limit = 4
		}
		if a.After < 0 || a.Limit < 1 || a.Limit > 8 {
			return a, errors.New("bounded task output cursor/limit required")
		}
	case "task_list":
		if a.Limit == 0 {
			a.Limit = 10
		}
		if a.After < 0 || a.Limit < 1 || a.Limit > 20 {
			return a, errors.New("bounded task cursor/limit required")
		}
	}
	return a, nil
}
func (t *planningTool) Execute(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	var zero wire.ToolResult
	if e.ActualTool != t || call.ID == "" || e.CallID != call.ID || call.Name != t.name {
		return zero, errors.New("planning requires actual dispatched tool/call identity")
	}
	a, err := t.decode(call.Arguments)
	if err != nil {
		return zero, modelFailure(err)
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	value := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	var body any
	var committed *TaskRecord
	finishError := func(err error) (wire.ToolResult, error) {
		if committed != nil {
			return zero, &CommittedError{Operation: t.name, CallID: call.ID, TaskID: committed.Task.ID, Err: err}
		}
		return zero, err
	}
	switch t.name {
	case "task_create":
		task, err := t.service.Create(ctx, CreateRequest{Title: value(a.Subject), Description: value(a.Description), Owner: value(a.Owner), Metadata: a.Metadata, BlockedBy: a.BlockedBy})
		if err != nil {
			return zero, correlateCommit(err, t.name, call.ID)
		}
		committed = &task
		body, err = t.detail(ctx, task)
		if err != nil {
			return finishError(err)
		}
	case "task_update", "task_stop":
		status := a.Status
		if t.name == "task_stop" {
			status = agentabi.TaskCancelled
		}
		task, err := t.service.Update(ctx, UpdateRequest{ID: a.ID, Title: a.Subject, Description: a.Description, Owner: a.Owner, Status: status, Metadata: a.Metadata, BlockedBy: a.BlockedBy, AppendOutput: a.AppendOutput})
		if err != nil {
			return zero, correlateCommit(err, t.name, call.ID)
		}
		committed = &task
		body, err = t.detail(ctx, task)
		if err != nil {
			return finishError(err)
		}
	case "task_get", "task_output":
		task, found, err := t.service.Get(ctx, a.ID)
		if err != nil {
			return zero, err
		}
		if !found {
			return result(call.ID, map[string]any{"found": false, "task_id": a.ID}, true)
		}
		if t.name == "task_get" {
			body, err = t.detail(ctx, task)
			if err != nil {
				return zero, err
			}
		} else {
			if a.After < 0 || a.After > len(task.Output) || a.Limit < 1 || a.Limit > 8 {
				return zero, modelFailure(errors.New("bounded task output cursor/limit required"))
			}
			end := min(len(task.Output), a.After+a.Limit)
			body = map[string]any{"task_id": a.ID, "references": task.Output[a.After:end], "next": end, "has_more": end < len(task.Output), "notice": "Only explicitly appended manual workflow notes, not process execution logs"}
		}
	case "task_list":
		page, err := t.service.List(ctx, a.Status, a.After, a.Limit)
		if err != nil {
			return zero, err
		}
		items := []any{}
		for _, r := range page.Tasks {
			items = append(items, map[string]any{"id": r.Task.ID, "kind": r.Task.Kind, "status": r.Task.Status})
		}
		body = map[string]any{"tasks": items, "next": page.Next, "has_more": page.HasMore, "revision": page.Revision}
	}
	if err := ctx.Err(); err != nil {
		return finishError(err)
	}
	valueResult, err := result(call.ID, body, false)
	if err != nil {
		return finishError(err)
	}
	return valueResult, nil
}
func result(id string, body any, isError bool) (wire.ToolResult, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return wire.ToolResult{}, err
	}
	if len(raw) > 16<<10 {
		return wire.ToolResult{}, errors.New("planning receipt metadata exceeds 16 KiB; page fewer references")
	}
	return wire.ToolResult{CallID: id, IsError: isError, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(raw)}}}, nil
}
func (t *planningTool) detail(ctx context.Context, task TaskRecord) (any, error) {
	raw, err := json.Marshal(task)
	if err != nil {
		return nil, err
	}
	if len(raw) > 128<<10 {
		return nil, errors.New("configured planning detail exceeds 128 KiB")
	}
	if t.retain == nil {
		return map[string]any{"task_id": task.Task.ID, "status": task.Task.Status, "kind": task.Task.Kind, "detail": task}, nil
	}
	ref, err := t.retain(ctx, task)
	if err != nil {
		return nil, err
	}
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	return map[string]any{"task_id": task.Task.ID, "status": task.Task.Status, "kind": task.Task.Kind, "detail": ref}, nil
}
