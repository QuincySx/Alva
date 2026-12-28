package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/platform/storage"
	strictjson "github.com/QuincySx/Alva/platform/system/strictjson"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// Workspace is selected by the host when constructing the tools. The
// provider owns a stable root for their lifetime and must enforce the
// supplied guard at the point of access. Neither provider selection nor a
// second set of tools is exposed to the model.
type Workspace interface {
	Directory() string
	ListDirectory(context.Context, string, *security.Guard) (workspacefs.DirectoryListing, error)
	Search(context.Context, string, string, *security.Guard) (workspacefs.SearchResult, error)
	ReadFile(context.Context, string, *security.Guard) ([]byte, error)
	Update(context.Context, string, *security.Guard, func([]byte, bool) ([]byte, error)) error
}

var _ Workspace = (*workspacefs.Workspace)(nil)

type fileTool struct {
	kind      string
	workspace Workspace
	guard     *security.Guard
	backend   agentcontext.ReferenceBackend
	sessionID string
}

// FileTools exposes one read and one mutation tool alongside listing and search.
// A write is either a single change or an ordered batch of the same changes.
func FileTools(workspace Workspace, guard *security.Guard, backend agentcontext.ReferenceBackend, sessionID string) []abi.Tool {
	return nativeTools(workspace, guard, backend, sessionID, "read", "write", "list_directory", "search_files")
}

// SingleFileTools supplies the original path-at-a-time contract for explicit integrations.
func SingleFileTools(workspace Workspace, guard *security.Guard, backend agentcontext.ReferenceBackend, sessionID string) []abi.Tool {
	return nativeTools(workspace, guard, backend, sessionID, "read_file", "write_file", "edit_file", "list_directory", "search_files")
}

func nativeTools(workspace Workspace, guard *security.Guard, backend agentcontext.ReferenceBackend, sessionID string, names ...string) []abi.Tool {
	if storage.Missing(workspace) {
		workspace = nil
	}
	var out []abi.Tool
	for _, name := range names {
		out = append(out, &fileTool{name, workspace, guard, backend, sessionID})
	}
	return out
}
func (t fileTool) Name() string { return t.kind }
func (t fileTool) Description() string {
	switch t.kind {
	case "write":
		return "Use a workspace-relative path with exactly one of edits or content. Use edits [{old, new}] for one or more exact, non-overlapping replacements in the original. Each old must match once unless all=true. Use content for new files or full rewrites. For multiple files pass files alone, one such entry per path. Each file is atomic. On failure check applied/failed/skipped before retrying."
	case "read", "read_file":
		return fmt.Sprintf("Read a UTF-8 workspace file by relative path (up to %d bytes or %d lines). Returns text and a snapshot reference. Continue with start_line from next_line or offset from next_offset. Use only one pagination mode.", maxReadBytes, maxReadLines)
	case "write_file":
		return "Atomically write UTF-8 content for new files or full rewrites, retaining a backup of prior text. Use edit_file for targeted changes." +
			" Success reports resulting_sha256 (plus previous_sha256 and changed_range when overwriting). Do not re-read a file whose content you already have in context."
	case "edit_file":
		return "Replace exact text in an existing UTF-8 file and retain a session backup. Pass old and new for one edit (all=true for multiple matches). Group disjoint changes to the same file in one atomic call using the edits array." +
			" Success reports previous_sha256, resulting_sha256, replacements, changed_range, and for localized edits a compact verified_excerpt. If previous_sha256 matches a version already read in full, unchanged bytes need not be re-read."
	case "list_directory":
		return "List up to 256 immediate entries with names, types and regular-file sizes in bytes. No file contents are opened."
	default:
		return "Literal bounded text search in workspace files; reports scanned bytes/files and truncation, never claims exhaustive results beyond budget."
	}
}
func (t fileTool) ParametersSchema() json.RawMessage {
	switch t.kind {
	case "write":
		return json.RawMessage(writeSchema)
	case "read", "read_file":
		return json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"offset":{"type":"integer","description":"Starting byte offset (0-based).","minimum":0},"limit":{"type":"integer","description":"Maximum bytes to return.","minimum":1,"maximum":%d},"start_line":{"type":"integer","description":"First line to read (1-based).","minimum":1},"max_lines":{"type":"integer","description":"Maximum lines to return.","minimum":1,"maximum":%d}},"required":["path"],"additionalProperties":false}`, maxReadBytes, maxReadLines))
	case "list_directory":
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096}},"required":["path"],"additionalProperties":false}`)
	case "write_file":
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"content":{"type":"string"}},"required":["path","content"],"additionalProperties":false}`)
	case "edit_file":
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"old":{"type":"string"},"new":{"type":"string"},"all":{"type":"boolean"},"edits":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"object","properties":{"old":{"type":"string","minLength":1},"new":{"type":"string"},"all":{"type":"boolean"}},"required":["old","new"],"additionalProperties":false}}},"required":["path"],"anyOf":[{"required":["old","new"]},{"required":["edits"]}],"additionalProperties":false}`)
	default:
		return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"query":{"type":"string"}},"required":["path","query"],"additionalProperties":false}`)
	}
}

type editSpec struct {
	Old string `json:"old"`
	New string `json:"new"`
	All bool   `json:"all"`
}

type fileArgs struct {
	Offset    *int64     `json:"offset"`
	Limit     *int       `json:"limit"`
	StartLine *int       `json:"start_line"`
	MaxLines  *int       `json:"max_lines"`
	Path      string     `json:"path"`
	Content   string     `json:"content"`
	Old       *string    `json:"old"`
	New       *string    `json:"new"`
	All       *bool      `json:"all"`
	Edits     []editSpec `json:"edits"`
	Query     string     `json:"query"`
}

func decodeFile(call wire.ToolCall, kind string) (fileArgs, error) {
	var args fileArgs
	if call.Name != kind {
		return args, errors.New("file tool identity mismatch")
	}
	allowed := map[string]bool{"path": true}
	required := []string{"path"}
	switch kind {
	case "read", "read_file":
		allowed["offset"], allowed["limit"] = true, true
		allowed["start_line"], allowed["max_lines"] = true, true
	case "write_file":
		allowed["content"] = true
		required = append(required, "content")
	case "edit_file":
		allowed["old"] = true
		allowed["new"] = true
		allowed["all"] = true
		allowed["edits"] = true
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
	if kind == "edit_file" {
		hasSingle := args.Old != nil || args.New != nil || args.All != nil
		hasBatch := len(args.Edits) > 0
		if hasSingle && hasBatch {
			return args, errors.New("cannot mix old/new with edits")
		}
		if hasBatch {
			if len(args.Edits) > 64 {
				return args, errors.New("too many edits")
			}
		} else if args.Old == nil || args.New == nil {
			return args, errors.New("edit_file requires old and new or edits")
		}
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

func (t fileTool) Scheduling(call wire.ToolCall) abi.Scheduling {
	access := abi.AccessRead
	if !t.IsReadOnly(call) {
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
	if t.kind == "write" {
		changes, err := t.batchChanges(call)
		if err != nil {
			return abi.Effect{Kind: abi.EffectUnknown, Description: "Invalid file change"}
		}
		claims := make([]abi.ResourceClaim, len(changes))
		for i, change := range changes {
			claims[i] = abi.ResourceClaim{Resource: change.args.Path, Access: abi.AccessWrite}
		}
		return abi.Effect{Kind: abi.EffectWrite, Description: t.Description(), Resources: claims}
	}
	args, err := decodeFile(call, t.kind)
	if err != nil {
		return abi.Effect{Kind: abi.EffectUnknown, Description: "Invalid native file arguments"}
	}
	return abi.Effect{Kind: kind, Description: t.Description(), Resources: []abi.ResourceClaim{{Resource: args.Path, Access: access}}}
}
func (t fileTool) IsReadOnly(wire.ToolCall) bool {
	return t.kind != "write_file" && t.kind != "edit_file" && t.kind != "write"
}
