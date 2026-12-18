package process

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
)

var claudeDriver = processDriver{
	transports:              []string{"", "exec", "stream-json"},
	nativeTransports:        []string{"stream-json"},
	accountLabel:            "Claude",
	composeNative:           composeClaudeNativeEnvironment,
	verifyNative:            claudeNativeProfile,
	supportsPrompt:          true,
	supportsReasoningEffort: true,
	name:                    "Claude Code",
	binary:                  "claude",
	profileEnv:              "CLAUDE_CONFIG_DIR",
	args:                    claudeArgs,
	mapFrame:                (*mapper).claude,
}

func claudeArgs(a *Adapter, request engine.Request, runID string, args []string) ([]string, error) {
	if a.claudeStream() {
		// "manual" is explicit so a user defaultMode such as bypassPermissions
		// cannot silently skip the prompts this transport exists to carry. User
		// allow/deny rules still decide first; only the remaining "ask" outcomes
		// reach the host. --safe-mode stays: it keeps hooks, plugins and MCP off.
		args = append(args, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--permission-mode", "manual", "--permission-prompt-tool", "stdio", "--safe-mode", "--include-partial-messages")
	} else {
		args = append(args, "-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "dontAsk", "--safe-mode", "--include-partial-messages")
	}
	if prompt := a.appendedSystemPrompt(request); prompt != "" {
		args = append(args, "--append-system-prompt", prompt)
	}
	if request.MaxTurns != 0 {
		args = append(args, "--max-turns", strconv.Itoa(request.MaxTurns))
	}
	if request.ResumeSession != "" {
		args = append(args, "--resume", request.ResumeSession)
	}
	if request.Model != "" && request.Model != "engine-default" {
		args = append(args, "--model", request.Model)
	}
	if effort := request.Generation.ReasoningEffort; effort != "" {
		mapped, err := claudeEffortLevel(effort)
		if err != nil {
			return nil, err
		}
		args = append(args, "--effort", mapped)
	}
	return args, nil
}

func claudeEffortLevel(effort string) (string, error) {
	switch effort {
	case "low", "medium", "high", "max":
		return effort, nil
	case "minimal":
		return "low", nil
	case "xhigh":
		return "max", nil
	default:
		return "", fmt.Errorf("%w: Claude Code does not support reasoning effort %q", engine.ErrUnsupported, effort)
	}
}

func (m *mapper) claude(kind string, frame map[string]json.RawMessage) ([]engine.Event, error) {
	// A print run owns exactly one native turn. Informational system frames may
	// follow its result, but execution output cannot reopen or replace that turn.
	if m.done {
		switch kind {
		case "assistant", "user", "stream_event", "result", "error":
			return nil, errors.New("Claude emitted execution output after its native result")
		case "system":
			if str(frame, "subtype") == "init" {
				return nil, errors.New("Claude restarted after its native result")
			}
		}
	}
	if id := str(frame, "session_id"); id != "" && m.session != "" && id != m.session {
		return nil, errors.New("Claude changed native session identity")
	}
	switch kind {
	case "system":
		if str(frame, "subtype") == "init" {
			return m.start(str(frame, "session_id"))
		}
	case "stream_event":
		event := decode(frame["event"])
		switch str(event, "type") {
		case "message_start":
			m.current = ""
			_ = m.messageID()
		case "content_block_delta":
			delta := decode(event["delta"])
			if str(delta, "type") == "text_delta" {
				id := m.messageID()
				text := m.texts[id] + str(delta, "text")
				return m.text(id, text, false)
			}
		}
	case "assistant", "user":
		message := decode(frame["message"])
		var content []map[string]json.RawMessage
		if err := json.Unmarshal(message["content"], &content); err != nil {
			return nil, errors.New("Claude message content is invalid")
		}
		var result []engine.Event
		var text strings.Builder
		for _, block := range content {
			switch str(block, "type") {
			case "text":
				if kind == "assistant" {
					text.WriteString(str(block, "text"))
				}
			case "tool_use":
				events, err := m.toolStart(str(block, "id"), str(block, "name"), block["input"], claudeDisplay(str(block, "name"), block["input"]))
				if err != nil {
					return nil, err
				}
				result = append(result, events...)
			case "tool_result":
				id := str(block, "tool_use_id")
				events, err := m.toolEnd(id, m.tools[id], boolean(block, "is_error"), nil)
				if err != nil {
					return nil, err
				}
				result = append(result, events...)
			}
		}
		if text.Len() > 0 {
			events, err := m.text(m.messageID(), text.String(), true)
			if err != nil {
				return nil, err
			}
			result = append(result, events...)
		}
		return result, nil
	case "result":
		m.done = true
		subtype := str(frame, "subtype")
		if subtype != "success" || boolean(frame, "is_error") {
			m.failure = "Claude returned a non-success native result"
		}
		// Claude's input_tokens leave out cache reads and cache creation.
		usage := decode(frame["usage"])
		m.usage = inclusiveUsage(number(usage, "input_tokens"), number(usage, "output_tokens"), optionalNumber(usage, "cache_read_input_tokens"), optionalNumber(usage, "cache_creation_input_tokens"))
		if m.session == "" && str(frame, "session_id") != "" {
			return m.start(str(frame, "session_id"))
		}
	case "error":
		m.failure = "Claude returned a fatal native error"
	}
	return nil, nil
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
