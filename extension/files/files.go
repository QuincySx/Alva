package files

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	strictjson "github.com/QuincySx/Alva/platform/system/strictjson"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type fileTool struct {
	kind      string
	workspace *workspacefs.Workspace
	guard     *security.Guard
	backend   agentcontext.ReferenceBackend
	sessionID string
}

func FileTools(workspace *workspacefs.Workspace, guard *security.Guard, backend agentcontext.ReferenceBackend, sessionID string) []abi.Tool {
	var out []abi.Tool
	for _, name := range []string{"read_file", "write_file", "edit_file", "list_directory", "search_files"} {
		out = append(out, &fileTool{name, workspace, guard, backend, sessionID})
	}
	return out
}
func (t fileTool) Name() string { return t.kind }
func (t fileTool) Description() string {
	switch t.kind {
	case "read_file":
		return fmt.Sprintf("To read a whole UTF-8 file, pass only path. One call returns up to %d bytes or %d lines along with the file's sha256 snapshot reference. Use read_file (not context_read) to page workspace files: pass next_offset as offset and omit limit. Set limit only for a specific byte range. Offsets are zero-based UTF-8 byte positions; context_search can locate text in the snapshot.", maxReadBytes, maxReadLines)
	case "write_file":
		return "Atomically write the supplied UTF-8 content with host authorization and retain a backup of prior text. Success confirms the write and reports resulting_sha256 (plus previous_sha256 and changed_range when overwriting). Do not re-read a file whose content you already have in context."
	case "edit_file":
		return "Replace exact text in a UTF-8 file and retain a session backup. Multiple matches require all=true. Success reports previous_sha256, resulting_sha256, first_edit_byte, replacements, changed_range, unchanged_prefix_bytes, unchanged_suffix_bytes, and for localized edits a verified_excerpt with verified_range. If previous_sha256 matches a version already read in full, bytes outside changed_range are unchanged and need not be re-read. When a full read is needed, call read_file with only path."
	case "list_directory":
		return "List up to 256 immediate entries with names, types and regular-file sizes in bytes. No file contents are opened."
	default:
		return "Literal bounded text search in workspace files; reports scanned bytes/files and truncation, never claims exhaustive results beyond budget."
	}
}
func (t fileTool) ParametersSchema() json.RawMessage {
	switch t.kind {
	case "read_file":
		return json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":%d}},"required":["path"],"additionalProperties":false}`, maxReadBytes))
	case "list_directory":
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096}},"required":["path"],"additionalProperties":false}`)
	case "write_file":
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"content":{"type":"string"}},"required":["path","content"],"additionalProperties":false}`)
	case "edit_file":
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"old":{"type":"string"},"new":{"type":"string"},"all":{"type":"boolean"}},"required":["path","old","new"],"additionalProperties":false}`)
	default:
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"query":{"type":"string"}},"required":["path","query"],"additionalProperties":false}`)
	}
}

type fileArgs struct {
	Offset  int64  `json:"offset"`
	Limit   *int   `json:"limit"`
	Path    string `json:"path"`
	Content string `json:"content"`
	Old     string `json:"old"`
	New     string `json:"new"`
	All     bool   `json:"all"`
	Query   string `json:"query"`
}

func decodeFile(call wire.ToolCall, kind string) (fileArgs, error) {
	var args fileArgs
	if call.Name != kind {
		return args, errors.New("file tool identity mismatch")
	}
	allowed := map[string]bool{"path": true}
	required := []string{"path"}
	switch kind {
	case "read_file":
		allowed["offset"], allowed["limit"] = true, true
	case "write_file":
		allowed["content"] = true
		required = append(required, "content")
	case "edit_file":
		allowed["old"] = true
		allowed["new"] = true
		allowed["all"] = true
		required = append(required, "old", "new")
	case "search_files":
		allowed["query"] = true
		required = append(required, "query")
	}
	args, err := strictjson.DecodeObject[fileArgs](call.Arguments, strictjson.DecodeOptions{
		MaxBytes:   2 << 20,
		Allowed:    allowed,
		Required:   required,
		RejectNull: true,
	})
	if err != nil {
		return args, err
	}
	if args.Path == "" || len(args.Path) > 4096 || strings.ContainsRune(args.Path, 0) {
		return args, errors.New("invalid path")
	}
	return args, nil
}
func toolValue(call wire.ToolCall, value any) (wire.ToolResult, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return wire.ToolResult{}, err
	}
	return wire.ToolResult{CallID: call.ID, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(data)}}}, nil
}
func toolProblem(call wire.ToolCall, message string) (wire.ToolResult, error) {
	return wire.ToolResult{CallID: call.ID, IsError: true, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: message}}}, nil
}

func (t fileTool) Scheduling(wire.ToolCall) abi.Scheduling {
	access := abi.AccessRead
	if t.kind == "write_file" || t.kind == "edit_file" {
		access = abi.AccessWrite
	}
	resource := "native-filesystem"
	if t.workspace != nil {
		resource += ":" + t.workspace.Directory()
	}
	return abi.Scheduling{ConcurrentSafe: true, Resources: []abi.ResourceClaim{{Resource: resource, Access: access}}}
}
func (t fileTool) DescribeEffect(call wire.ToolCall) abi.Effect {
	access := abi.AccessRead
	kind := abi.EffectRead
	if !t.IsReadOnly(call) {
		access = abi.AccessWrite
		kind = abi.EffectWrite
	}
	args, err := decodeFile(call, t.kind)
	if err != nil {
		return abi.Effect{Kind: abi.EffectUnknown, Description: "Invalid native file arguments"}
	}
	return abi.Effect{Kind: kind, Description: t.Description(), Resources: []abi.ResourceClaim{{Resource: args.Path, Access: access}}}
}
func (t fileTool) IsReadOnly(wire.ToolCall) bool {
	return t.kind != "write_file" && t.kind != "edit_file"
}
