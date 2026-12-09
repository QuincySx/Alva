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

const editFiles = "edit_files"
const writeFiles = "write_files"
const maxBatchFiles = 32
const editFilesSchema = `{"type":"object","properties":{"files":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"edits":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"object","properties":{"old":{"type":"string","minLength":1},"new":{"type":"string"},"all":{"type":"boolean"}},"required":["old","new"],"additionalProperties":false}}},"required":["path","edits"],"additionalProperties":false}}},"required":["files"],"additionalProperties":false}`
const writeFilesSchema = `{"type":"object","properties":{"files":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"content":{"type":"string"}},"required":["path","content"],"additionalProperties":false}}},"required":["files"],"additionalProperties":false}`

func isBatchTool(name string) bool { return name == editFiles || name == writeFiles }

type fileChange struct {
	args fileArgs
	call wire.ToolCall
}

func (t fileTool) batchChanges(call wire.ToolCall) ([]fileChange, error) {
	if call.Name != t.kind || !isBatchTool(t.kind) {
		return nil, errors.New("file tool identity mismatch")
	}
	type batch struct {
		Files []json.RawMessage `json:"files"`
	}
	envelope, err := strictjson.DecodeObject[batch](call.Arguments, strictjson.DecodeOptions{MaxBytes: 2 << 20, Required: []string{"files"}, RejectNull: true})
	if err != nil || len(envelope.Files) == 0 || len(envelope.Files) > maxBatchFiles {
		return nil, fmt.Errorf("provide 1 to %d files within 2 MiB", maxBatchFiles)
	}
	seen := make(map[string]bool, len(envelope.Files))
	changes := make([]fileChange, 0, len(envelope.Files))
	for i, raw := range envelope.Files {
		change, err := decodeChange(t.kind, raw)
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
		change.call.ID = call.ID
		changes = append(changes, change)
	}
	return changes, nil
}

func decodeChange(kind string, raw json.RawMessage) (fileChange, error) {
	type entry struct {
		Path    string            `json:"path"`
		Content *string           `json:"content"`
		Edits   []json.RawMessage `json:"edits"`
	}
	e, err := strictjson.DecodeObject[entry](raw, strictjson.DecodeOptions{Required: []string{"path"}, RejectNull: true})
	if err != nil || e.Path == "" || len(e.Path) > 4096 || strings.ContainsRune(e.Path, 0) {
		return fileChange{}, errors.New("provide a valid path and either content or edits")
	}
	change := fileChange{args: fileArgs{Path: e.Path}, call: wire.ToolCall{Arguments: raw}}
	if kind == writeFiles {
		if e.Content == nil || e.Edits != nil || len(*e.Content) > 1<<20 {
			return fileChange{}, errors.New("content requires a standalone UTF-8 write of at most 1 MiB")
		}
		change.call.Name = "write_file"
		change.args.Content = *e.Content
		return change, nil
	}
	if e.Content != nil || len(e.Edits) == 0 || len(e.Edits) > 64 {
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

// PermissionRuleInputs preserves single-file deny/ask rules when the guard
// reviews a batch as one invocation.
func (t fileTool) PermissionRuleInputs(call wire.ToolCall) map[string][]string {
	if !isBatchTool(t.kind) {
		return nil
	}
	changes, err := t.batchChanges(call)
	if err != nil {
		return nil // Invalid arguments cannot execute.
	}
	inputs := make(map[string][]string)
	for _, change := range changes {
		inputs[t.kind] = append(inputs[t.kind], change.args.Path)
		inputs[change.call.Name] = append(inputs[change.call.Name], change.args.Path)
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
