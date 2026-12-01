// INPUT: encoding/json, errors, strings, engine ToolDisplay helpers and shared JSON redaction
// OUTPUT: Codex item types (app-server and exec) and Claude/Pi tool names mapped to unbounded engine.ToolDisplay values; finishDisplay (redact every string, then bound) and tool Input redaction
// POS: [integration / native external-engine adapter] Each vendor's own tool presentation knowledge from what its events already carry; never result bodies; every transport finishes displays before emitting
package process

import (
	"encoding/json"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/redaction"
)

type displayFields map[string]json.RawMessage

func displayFieldsOf(raw []byte) displayFields {
	var fields displayFields
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "{") || json.Unmarshal([]byte(trimmed), &fields) != nil {
		return nil
	}
	return fields
}

func (f displayFields) text(keys ...string) string {
	for _, key := range keys {
		var value string
		if json.Unmarshal(f[key], &value) == nil && value != "" {
			return value
		}
	}
	return ""
}

// command reads a string command or an argv array.
func (f displayFields) command(key string) string {
	if value := f.text(key); value != "" {
		return value
	}
	var argv []string
	if json.Unmarshal(f[key], &argv) == nil {
		return strings.Join(argv, " ")
	}
	return ""
}

func (f displayFields) integer(keys ...string) *int {
	for _, key := range keys {
		var value *int
		if json.Unmarshal(f[key], &value) == nil && value != nil {
			return value
		}
	}
	return nil
}

func (f displayFields) objects(key string) []displayFields {
	var raws []json.RawMessage
	if json.Unmarshal(f[key], &raws) != nil {
		return nil
	}
	var values []displayFields
	for _, raw := range raws {
		if value := displayFieldsOf(raw); value != nil {
			values = append(values, value)
		}
	}
	return values
}

func other() *engine.ToolDisplay { return &engine.ToolDisplay{Kind: engine.ToolOther} }

// replaceDisplay is an old/new text replacement in a file.
func replaceDisplay(path, old, updated string) *engine.ToolDisplay {
	added, removed := engine.LineChanges(old, updated)
	display := engine.ToolDisplay{Kind: engine.ToolEdit, Path: path, Added: &added, Removed: &removed, Diff: &engine.ToolDiff{Old: old, New: updated, Partial: true}}
	if path != "" {
		display.Files = 1
	}
	return &display
}

// writeDisplay is a whole-file write whose previous content is unknown.
func writeDisplay(path, content string) *engine.ToolDisplay {
	added := engine.LineCount(content)
	display := engine.ToolDisplay{Kind: engine.ToolEdit, Path: path, Added: &added, Diff: &engine.ToolDiff{New: content}}
	if path != "" {
		display.Files = 1
	}
	return &display
}

// codexItemDisplay maps a Codex app-server item (started or completed).
func codexItemDisplay(itemType string, raw json.RawMessage) *engine.ToolDisplay {
	item := displayFieldsOf(raw)
	switch itemType {
	case "commandExecution":
		return &engine.ToolDisplay{Kind: engine.ToolCommand, Command: item.command("command"), ExitCode: item.integer("exitCode")}
	case "fileChange":
		changes := item.objects("changes")
		display := engine.ToolDisplay{Kind: engine.ToolEdit, Files: len(changes)}
		added, removed := 0, 0
		for i, change := range changes {
			diff := change.text("diff")
			kind := displayFieldsOf(change["kind"]).text("type")
			if kind == "" {
				kind = change.text("kind")
			}
			var old, updated string
			switch kind {
			case "add":
				updated = diff
				added += engine.LineCount(diff)
			case "delete":
				old = diff
				removed += engine.LineCount(diff)
			default:
				var plus, minus int
				old, updated, plus, minus = engine.UnifiedDiff(diff)
				added, removed = added+plus, removed+minus
			}
			if i == 0 {
				display.Path = change.text("path")
				display.Diff = &engine.ToolDiff{Old: old, New: updated, Partial: kind != "add" && kind != "delete"}
			}
		}
		if len(changes) > 0 {
			display.Added, display.Removed = &added, &removed
		}
		return &display
	case "webSearch":
		return &engine.ToolDisplay{Kind: engine.ToolSearch, Query: item.text("query")}
	case "imageView":
		return &engine.ToolDisplay{Kind: engine.ToolRead, Path: item.text("path")}
	case "collabToolCall", "collabAgentToolCall":
		return codexCollaborationDisplay(itemType, item)
	}
	return other()
}

func codexCollaborationDisplay(itemType string, item displayFields) *engine.ToolDisplay {
	tool, sender := item.text("tool"), item.text("senderThreadId")
	states := displayFieldsOf(item["agentsStates"])
	display := other()
	var children []string
	_ = json.Unmarshal(item["receiverThreadIds"], &children)
	hasChild := len(children) == 1 && children[0] != "" && children[0] != sender
	if tool == "spawnAgent" || tool == "" && itemType == "collabToolCall" {
		display.Kind, display.Task = engine.ToolSubagent, item.text("prompt")
		display.DetachedChild = true
		if hasChild {
			display.ChildSessionID = children[0]
			display.Status = string(codexChildState(displayFieldsOf(states[children[0]]).text("status")))
		} else if item.text("status") == "failed" {
			display.Status = "failed"
		}
		return display
	}
	// Wait/close (and other collaboration receipts) report existing
	// threads. The product joins only identities it already observed.
	for _, child := range children {
		if child == "" || child == sender || len(display.ChildUpdates) == engine.MaxChildRuns {
			continue
		}
		if state := codexChildState(displayFieldsOf(states[child]).text("status")); state != "" {
			display.ChildUpdates = append(display.ChildUpdates, engine.ChildStatusUpdate{SessionID: child, State: state})
		}
	}
	return display
}

func codexChildState(status string) engine.ChildState {
	switch status {
	case "running":
		return engine.ChildRunning
	case "completed":
		return engine.ChildCompleted
	case "errored":
		return engine.ChildFailed
	case "interrupted", "shutdown":
		return engine.ChildCancelled
	default:
		return ""
	}
}

// codexExecDisplay maps a Codex exec JSONL item (snake_case fields).
func codexExecDisplay(itemKind string, item map[string]json.RawMessage) *engine.ToolDisplay {
	fields := displayFields(item)
	switch itemKind {
	case "command_execution":
		return &engine.ToolDisplay{Kind: engine.ToolCommand, Command: fields.command("command"), ExitCode: fields.integer("exit_code")}
	case "file_change":
		changes := fields.objects("changes")
		display := engine.ToolDisplay{Kind: engine.ToolEdit, Files: len(changes)}
		if len(changes) > 0 {
			display.Path = changes[0].text("path")
		}
		return &display
	}
	return other()
}

// claudeDisplay maps a Claude Code tool_use from its input; the result body
// is never stored, so the end display repeats it with an outcome.
func claudeDisplay(name string, raw json.RawMessage) *engine.ToolDisplay {
	input := displayFieldsOf(raw)
	switch name {
	case "Bash":
		return &engine.ToolDisplay{Kind: engine.ToolCommand, Command: input.text("command")}
	case "Read":
		return &engine.ToolDisplay{Kind: engine.ToolRead, Path: input.text("file_path")}
	case "Write":
		return writeDisplay(input.text("file_path"), input.text("content"))
	case "Edit":
		return replaceDisplay(input.text("file_path"), input.text("old_string"), input.text("new_string"))
	case "MultiEdit":
		var old, updated []string
		added, removed := 0, 0
		for _, edit := range input.objects("edits") {
			a, b := edit.text("old_string"), edit.text("new_string")
			plus, minus := engine.LineChanges(a, b)
			added, removed = added+plus, removed+minus
			old, updated = append(old, a), append(updated, b)
		}
		display := replaceDisplay(input.text("file_path"), strings.Join(old, "\n"), strings.Join(updated, "\n"))
		display.Added, display.Removed = &added, &removed
		return display
	case "Grep", "Glob":
		return &engine.ToolDisplay{Kind: engine.ToolSearch, Query: input.text("pattern"), Path: input.text("path")}
	case "WebSearch":
		return &engine.ToolDisplay{Kind: engine.ToolSearch, Query: input.text("query")}
	case "Task", "Agent":
		return &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: input.text("description", "prompt")}
	case "TodoWrite":
		display := engine.ToolDisplay{Kind: engine.ToolTodo}
		for _, todo := range input.objects("todos") {
			status := engine.TodoPending
			switch todo.text("status") {
			case "completed":
				status = engine.TodoCompleted
			case "in_progress":
				status = engine.TodoInProgress
			}
			display.Todos = append(display.Todos, engine.TodoItem{Text: todo.text("content"), Status: status})
		}
		return &display
	}
	return other()
}

// piDisplay maps a Pi tool_execution_start from its arguments.
func piDisplay(name string, raw json.RawMessage) *engine.ToolDisplay {
	args := displayFieldsOf(raw)
	switch name {
	case "bash":
		return &engine.ToolDisplay{Kind: engine.ToolCommand, Command: args.text("command")}
	case "read":
		return &engine.ToolDisplay{Kind: engine.ToolRead, Path: args.text("path")}
	case "write":
		return writeDisplay(args.text("path"), args.text("content"))
	case "edit":
		return replaceDisplay(args.text("path"), args.text("oldText"), args.text("newText"))
	case "grep", "find":
		return &engine.ToolDisplay{Kind: engine.ToolSearch, Query: args.text("pattern"), Path: args.text("path")}
	}
	return other()
}

// agyToolDisplay maps an Antigravity ACP tool_call/tool_call_update, normalizing
// the server's command/cwd/exitCode field variants (following stablyai/orca@d9f911ad).
func agyToolDisplay(kind, name, title string, rawInput, rawOutput, locations json.RawMessage) *engine.ToolDisplay {
	input := displayFieldsOf(rawInput)
	output := displayFieldsOf(rawOutput)
	firstLocation := func() string {
		var locs []struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(locations, &locs) == nil && len(locs) > 0 {
			return locs[0].Path
		}
		return ""
	}
	path := input.text("Path", "path", "file_path", "TargetFile", "AbsolutePath", "FilePath")
	if path == "" {
		path = firstLocation()
	}
	switch kind {
	case "execute":
		cmd := input.text("CommandLine", "command_line", "commandLine", "command")
		if cmd == "" {
			cmd = title
		}
		return &engine.ToolDisplay{Kind: engine.ToolCommand, Command: cmd, ExitCode: output.integer("exitCode", "exit_code")}
	case "read":
		return &engine.ToolDisplay{Kind: engine.ToolRead, Path: path}
	case "edit", "delete", "move":
		if oldText, newText := input.text("TargetContent", "old_string", "oldText"), input.text("ReplacementContent", "new_string", "newText"); oldText != "" || newText != "" {
			return replaceDisplay(path, oldText, newText)
		}
		if content := input.text("CodeContent", "Content", "content"); content != "" {
			return writeDisplay(path, content)
		}
		display := &engine.ToolDisplay{Kind: engine.ToolEdit, Path: path}
		if path != "" {
			display.Files = 1
		}
		return display
	case "search", "fetch":
		return &engine.ToolDisplay{Kind: engine.ToolSearch, Query: input.text("Query", "query", "Pattern", "pattern", "Url", "url"), Path: input.text("SearchPath", "Path", "path")}
	}
	if name == "invoke_subagent" || name == "subagent" {
		return &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: input.text("Prompt", "prompt", "Role", "role")}
	}
	return other()
}

// agyHeadlessToolDisplay maps an Antigravity headless stream-json tool step
// (official `tool_info.parameters` / `subagent_info` per antigravity.google/docs/cli/headless).
func agyHeadlessToolDisplay(name string, params, subagentInfo json.RawMessage) *engine.ToolDisplay {
	input := displayFieldsOf(params)
	switch name {
	case "run_command", "execute", "execute_shell":
		return &engine.ToolDisplay{Kind: engine.ToolCommand, Command: input.text("CommandLine", "command_line", "commandLine", "command")}
	case "read_file", "view_file", "view_file_outline", "view_code_item":
		return &engine.ToolDisplay{Kind: engine.ToolRead, Path: input.text("Path", "AbsolutePath", "path", "file_path")}
	case "write_file", "write_to_file":
		return writeDisplay(input.text("Path", "TargetFile", "path", "file_path"), input.text("Content", "CodeContent", "content"))
	case "edit_file", "replace_file_content", "multi_replace_file_content":
		path := input.text("Path", "TargetFile", "path", "file_path")
		if oldText, newText := input.text("TargetContent", "Target", "old_string"), input.text("ReplacementContent", "Replacement", "new_string"); oldText != "" || newText != "" {
			return replaceDisplay(path, oldText, newText)
		}
		display := &engine.ToolDisplay{Kind: engine.ToolEdit, Path: path}
		if path != "" {
			display.Files = 1
		}
		return display
	case "grep_search", "find_by_name", "search_web", "list_dir":
		return &engine.ToolDisplay{Kind: engine.ToolSearch, Query: input.text("Query", "Pattern", "query", "pattern"), Path: input.text("SearchPath", "SearchDirectory", "DirectoryPath", "Path", "path")}
	case "invoke_subagent", "subagent":
		display := &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: input.text("Prompt", "prompt", "Role", "role")}
		if sub := displayFieldsOf(subagentInfo); sub != nil {
			if subs := sub.objects("subagents"); len(subs) > 0 {
				if cid := subs[0].text("conversation_id"); cid != "" {
					display.ChildSessionID = cid
				}
				if display.Task == "" {
					display.Task = subs[0].text("role", "type_name")
				}
			}
		}
		return display
	}
	return other()
}

// settledDisplay is the end display of a call whose result body is not
// stored: the start display, with an agent call's outcome from its error flag.
func settledDisplay(start *engine.ToolDisplay, isError bool) *engine.ToolDisplay {
	if start == nil {
		return other()
	}
	display := engine.CloneToolDisplay(start)
	if display.Kind == engine.ToolSubagent && display.Status == "" {
		display.Status = "completed"
		if isError {
			display.Status = "failed"
		}
	}
	return display
}

// finishDisplay redacts every display string with the run's configured
// secrets and the record markers, and only then bounds it, so a secret cut by
// a field bound cannot leave a prefix behind. It never fails: if the secrets
// cannot be prepared, only the kind is kept.
func finishDisplay(raw *engine.ToolDisplay, secrets []string) *engine.ToolDisplay {
	if raw == nil {
		return nil
	}
	redactor, err := redaction.NewRedactor(secrets...)
	if err != nil {
		return &engine.ToolDisplay{Kind: engine.BoundToolDisplay(engine.ToolDisplay{Kind: raw.Kind}).Kind}
	}
	return engine.BoundToolDisplay(engine.MapToolDisplayStrings(*raw, redactor.Text))
}

// redactToolInput redacts tool arguments as JSON with the run's secrets; an
// input that cannot be redacted or outgrows the event bound is dropped (the
// private journal keeps it).
func redactToolInput(input json.RawMessage, secrets []string) json.RawMessage {
	if len(input) == 0 {
		return input
	}
	clean, err := redaction.RedactJSON(input, secrets...)
	if err != nil || len(clean) > 16<<10 {
		return nil
	}
	return clean
}
