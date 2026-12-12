package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const maxBatchFiles = 32

// A batch entry has exactly the same shape as the flat, single-file form.
// Keep the common properties visible at the root for function-calling clients.
const changeProperties = `"path":{"type":"string","minLength":1,"maxLength":4096},"edits":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"object","properties":{"old":{"type":"string","minLength":1},"new":{"type":"string"},"all":{"type":"boolean"}},"required":["old","new"],"additionalProperties":false}},"content":{"type":"string"}`
const changeSchema = `{"type":"object","properties":{` + changeProperties + `},"required":["path"],"oneOf":[{"required":["edits"]},{"required":["content"]}],"additionalProperties":false}`
const writeSchema = `{"type":"object","properties":{` + changeProperties + `,"files":{"type":"array","minItems":1,"maxItems":32,"items":` + changeSchema + `}},"maxProperties":2,"anyOf":[{"required":["path","edits"]},{"required":["path","content"]},{"required":["files"],"maxProperties":1}],"additionalProperties":false}`

type writeInput struct {
	Path    *string           `json:"path"`
	Content *string           `json:"content"`
	Edits   []json.RawMessage `json:"edits"`
	Files   []json.RawMessage `json:"files"`
}

type fileChange struct {
	args fileArgs
	call wire.ToolCall
}

func (t fileTool) batchChanges(call wire.ToolCall) ([]fileChange, error) {
	if t.kind != "write" || call.Name != t.kind {
		return nil, errors.New("file tool identity mismatch")
	}
	opts := strictjson.DecodeOptions{MaxBytes: 2 << 20, RejectNull: true}
	input, err := strictjson.DecodeObject[writeInput](call.Arguments, opts)
	if err != nil {
		return nil, fmt.Errorf("invalid write arguments: %w", err)
	}
	if input.Files == nil {
		change, err := input.change(call.ID)
		if err != nil {
			return nil, err
		}
		return []fileChange{change}, nil
	}
	if input.Path != nil || input.Content != nil || input.Edits != nil || len(input.Files) == 0 || len(input.Files) > maxBatchFiles {
		return nil, fmt.Errorf("pass files alone with 1 to %d entries", maxBatchFiles)
	}
	seen := make(map[string]bool, len(input.Files))
	changes := make([]fileChange, 0, len(input.Files))
	for i, raw := range input.Files {
		entry, err := strictjson.DecodeObject[writeInput](raw, opts)
		if err != nil {
			return nil, fmt.Errorf("files[%d]: %w", i, err)
		}
		change, err := entry.change(call.ID)
		if err != nil {
			return nil, fmt.Errorf("files[%d]: %w", i, err)
		}
		path := change.args.Path
		if t.workspace != nil && !filepath.IsAbs(path) {
			path = filepath.Join(t.workspace.Directory(), path)
		}
		path = filepath.Clean(path)
		if seen[path] {
			return nil, fmt.Errorf("files[%d]: group changes to a path in one entry", i)
		}
		seen[path] = true
		changes = append(changes, change)
	}
	return changes, nil
}

func (e writeInput) change(id string) (fileChange, error) {
	if e.Files != nil || e.Path == nil || *e.Path == "" || len(*e.Path) > 4096 || strings.ContainsRune(*e.Path, 0) || (e.Content == nil) == (e.Edits == nil) {
		return fileChange{}, errors.New("provide path and exactly one of edits or content")
	}
	change := fileChange{args: fileArgs{Path: *e.Path}, call: wire.ToolCall{ID: id}}
	if e.Content != nil {
		if len(*e.Content) > 1<<20 {
			return fileChange{}, errors.New("content exceeds 1 MiB")
		}
		change.call.Name = "write_file"
		change.args.Content = *e.Content
		return change, nil
	}
	if len(e.Edits) == 0 || len(e.Edits) > 64 {
		return fileChange{}, errors.New("provide 1 to 64 exact replacements in edits")
	}
	change.call.Name = "edit_file"
	for i, rawEdit := range e.Edits {
		spec, err := strictjson.DecodeObject[editSpec](rawEdit, strictjson.DecodeOptions{Required: []string{"old", "new"}, RejectNull: true})
		if err != nil || spec.Old == "" {
			return fileChange{}, fmt.Errorf("edits[%d] needs nonempty old text and explicit new text", i)
		}
		change.args.Edits = append(change.args.Edits, spec)
	}
	return change, nil
}

// PermissionRuleInputs keeps existing deny/ask rules scoped to the actual
// operation on each path, even when a write mixes edits and replacements.
func (t fileTool) PermissionRuleInputs(call wire.ToolCall) map[string][]string {
	if t.kind == "read" {
		args, err := decodeFile(call, t.kind)
		if err != nil {
			return nil
		}
		return map[string][]string{"read_file": {args.Path}}
	}
	changes, err := t.batchChanges(call)
	if err != nil {
		return nil // Invalid arguments cannot execute.
	}
	inputs := make(map[string][]string)
	for _, change := range changes {
		for _, name := range []string{t.kind, change.call.Name, change.call.Name + "s"} {
			inputs[name] = append(inputs[name], change.args.Path)
		}
	}
	return inputs
}

type changeResult struct {
	Path    string          `json:"path"`
	Status  string          `json:"status"`
	Receipt json.RawMessage `json:"receipt,omitempty"`
	Error   string          `json:"error,omitempty"`
}

func (t fileTool) executeBatch(ctx context.Context, call wire.ToolCall) (wire.ToolResult, error) {
	changes, err := t.batchChanges(call)
	if err != nil {
		return toolProblem(call, err.Error())
	}
	results := make([]changeResult, len(changes))
	for i, change := range changes {
		results[i] = changeResult{Path: change.args.Path, Status: "skipped"}
	}
	failed := false
	for i, change := range changes {
		child := t
		child.kind = change.call.Name
		result, err := child.executeOne(ctx, change.call, change.args)
		if err != nil {
			// Host faults can happen after rename. Preserve the cause and the
			// completed prefix even when the kernel settles an execution error.
			return wire.ToolResult{}, fmt.Errorf("%s: first %d entries applied; check files[%d] (%q) before retrying; remaining %d entries skipped: %w", t.kind, i, i, change.args.Path, len(changes)-i-1, err)
		}
		if result.IsError {
			results[i].Status = "failed"
			results[i].Error = result.Content[0].Text
			failed = true
			break
		}
		results[i].Status = "applied"
		results[i].Receipt = json.RawMessage(result.Content[0].Text)
	}
	out, err := toolValue(call, map[string]any{"files": results})
	out.IsError = failed
	return out, err
}
