package process

import (
	"encoding/json"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
)

var codexDriver = processDriver{
	transports:              []string{"", "exec", "app-server"},
	supportsReasoningEffort: true,
	name:                    "Codex",
	binary:                  "codex",
	profileEnv:              "CODEX_HOME",
	args:                    codexArgs,
	mapFrame:                (*mapper).codex,
}

func codexArgs(a *Adapter, request engine.Request, runID string, args []string) ([]string, error) {
	args = append(args, "exec", "--sandbox", "read-only")
	if request.ResumeSession != "" {
		args = append(args, "resume", request.ResumeSession)
	}
	args = append(args, "--json", "--skip-git-repo-check")
	if request.ResumeSession == "" {
		args = append(args, "-C", request.Workspace)
	}
	if request.Model != "" && request.Model != "engine-default" {
		args = append(args, "-m", request.Model)
	}
	if effort := request.Generation.ReasoningEffort; effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+effort)
	}
	args = append(args, "-")
	return args, nil
}

func (m *mapper) codex(kind string, frame map[string]json.RawMessage) ([]engine.Event, error) {
	switch kind {
	case "thread.started":
		return m.start(str(frame, "thread_id"))
	case "turn.completed":
		m.done = true
		// Codex counts cached input inside input_tokens.
		usage := decode(frame["usage"])
		m.usage = engine.Usage{InputTokens: number(usage, "input_tokens"), OutputTokens: number(usage, "output_tokens"), CachedInputTokens: optionalNumber(usage, "cached_input_tokens")}
		if m.usage.Validate() != nil {
			m.usage.CachedInputTokens = nil
		}
	case "turn.failed", "error":
		message := str(frame, "message")
		if message == "" {
			message = str(decode(frame["error"]), "message")
		}
		if message == "" {
			message = "External engine reported an error"
		}
		if kind == "error" && (strings.Contains(strings.ToLower(message), "retry") || strings.Contains(strings.ToLower(message), "reconnect")) {
			return []engine.Event{{Kind: engine.Error, Text: boundedText(message, 4096), Recoverable: true}}, nil
		}
		m.failure = boundedText(message, 4096)
	case "item.started", "item.updated", "item.completed":
		item := decode(frame["item"])
		id := str(item, "id")
		itemKind := str(item, "type")
		if itemKind == "agent_message" {
			text := str(item, "text")
			if kind == "item.completed" {
				return m.text(id, text, true)
			}
			return m.text(id, text, false)
		}
		if itemKind == "command_execution" || itemKind == "file_change" || itemKind == "mcp_tool_call" {
			name := itemKind
			if custom := str(item, "name"); custom != "" {
				name = custom
			}
			if kind == "item.completed" {
				failed := str(item, "status") == "failed"
				var code *int
				_ = json.Unmarshal(item["exit_code"], &code)
				if code != nil && *code != 0 {
					failed = true
				}
				return m.toolEnd(id, name, failed, codexExecDisplay(itemKind, item))
			}
			if kind == "item.started" {
				return m.toolStart(id, name, item["arguments"], codexExecDisplay(itemKind, item))
			}
		}
	}
	return nil, nil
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
