package process

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
)

var piDriver = processDriver{
	transports:              []string{"", "exec", "rpc"},
	acceptsFiles:            true,
	supportsReasoningEffort: true,
	name:                    "Pi",
	binary:                  "pi",
	profileEnv:              "PI_CODING_AGENT_DIR",
	args:                    piArgs,
	mapFrame:                (*mapper).pi,
}

func piArgs(a *Adapter, request engine.Request, runID string, args []string) ([]string, error) {
	args = append(args, "--print", "--mode", "json", "--session-dir", filepath.Join(a.config.StateDirectory, "sessions"), "--tools", "read,grep,find,ls", "--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates", "--no-themes", "--no-context-files", "--no-approve", "--offline")
	if request.ResumeSession != "" {
		path, err := a.piSession(request)
		if err != nil {
			return nil, err
		}
		args = append(args, "--session", path)
	} else {
		path, err := a.piFreshSession(runID)
		if err != nil {
			return nil, err
		}
		args = append(args, "--session", path)
	}
	if request.Model != "" && request.Model != "engine-default" {
		args = append(args, "--model", request.Model)
	}
	if provider := piProviderArg(request.Provider); provider != "" && !strings.Contains(request.Model, "/") {
		args = append(args, "--provider", provider)
	}
	if effort := request.Generation.ReasoningEffort; effort != "" {
		args = append(args, "--thinking", piThinkingLevel(effort))
	}
	return args, nil
}

func piProviderArg(provider string) string {
	switch provider {
	case "", "cli-account", "engine-default":
		return ""
	case "openai_responses", "openai_chat":
		return "openai"
	case "gemini":
		return "google"
	default:
		return provider
	}
}

func piThinkingLevel(effort string) string {
	if effort == "none" {
		return "off"
	}
	return effort
}

func (m *mapper) pi(kind string, frame map[string]json.RawMessage) ([]engine.Event, error) {
	if m.done {
		switch kind {
		case "session", "agent_start", "agent_end", "agent_settled", "turn_start", "turn_end", "message_start", "message_update", "message_end", "tool_execution_start", "tool_execution_update", "tool_execution_end", "auto_retry_start", "auto_retry_end", "compaction_start", "compaction_end":
			return nil, errors.New("Pi emitted execution output after its settled result")
		}
	}
	switch kind {
	case "session":
		return m.start(str(frame, "id"))
	case "message_start":
		if str(decode(frame["message"]), "role") == "assistant" {
			delete(m.texts, m.current)
			m.current = ""
			_ = m.messageID()
		}
	case "message_update":
		event := decode(frame["assistantMessageEvent"])
		switch str(event, "type") {
		case "text_delta":
			id := m.messageID()
			delta := str(event, "delta")
			if len(delta) > (1<<20)-len(m.texts[id]) {
				return nil, errors.New("Pi active message exceeds 1 MiB")
			}
			return m.text(id, m.texts[id]+delta, false)
		case "error":
			m.pending = str(decode(event["error"]), "errorMessage")
			if m.pending == "" {
				m.pending = "Pi assistant stream failed"
			}
		}
	case "message_end":
		message := decode(frame["message"])
		if str(message, "role") != "assistant" {
			return nil, nil
		}
		id := m.messageID()
		defer func() { delete(m.texts, id); m.current = "" }()
		switch str(message, "stopReason") {
		case "error", "aborted", "length":
			m.piAborted = str(message, "stopReason") == "aborted"
			m.pending = str(message, "errorMessage")
			if m.pending == "" {
				m.pending = "Pi assistant ended with " + str(message, "stopReason")
			}
			return nil, nil
		}
		m.pending = ""
		m.piAborted = false
		var content []map[string]json.RawMessage
		_ = json.Unmarshal(message["content"], &content)
		var text strings.Builder
		for _, block := range content {
			if str(block, "type") == "text" {
				part := str(block, "text")
				if len(part) > (1<<20)-text.Len() {
					return nil, errors.New("Pi completed message exceeds 1 MiB")
				}
				text.WriteString(part)
			}
		}
		// Pi's input leaves out cacheRead and cacheWrite. pi-ai starts both at
		// 0 for every provider and only some providers fill them, so 0 and 0
		// cannot tell "no cache hit" from "not reported"; treat it as not
		// reported rather than show a 0% hit rate.
		usage := decode(message["usage"])
		read, write := optionalNumber(usage, "cacheRead"), optionalNumber(usage, "cacheWrite")
		if (read == nil || *read == 0) && (write == nil || *write == 0) {
			read, write = nil, nil
		}
		m.usage.Add(inclusiveUsage(number(usage, "input"), number(usage, "output"), read, write))
		if m.piWholeMessage {
			if text.Len() == 0 {
				return nil, nil
			}
			return []engine.Event{{Kind: engine.Message, ID: id, Text: text.String()}}, nil
		}
		return m.text(id, text.String(), true)
	case "tool_execution_start":
		return m.toolStart(str(frame, "toolCallId"), str(frame, "toolName"), frame["args"], piDisplay(str(frame, "toolName"), frame["args"]))
	case "tool_execution_end":
		return m.toolEnd(str(frame, "toolCallId"), str(frame, "toolName"), boolean(frame, "isError"), nil)
	case "auto_retry_start":
		return []engine.Event{{Kind: engine.Error, Recoverable: true, Text: "Pi 遇到临时问题，正在重试…"}}, nil
	case "auto_retry_end":
		if !boolean(frame, "success") {
			m.failure = "Pi retry exhausted"
			m.pending = ""
		}
	case "agent_settled":
		// agent_end closes only a low-level run. Overflow recovery and
		// queued work can continue even when willRetry is false.
		m.done = true
		if boolean(frame, "aborted") {
			m.piAborted = true
			m.failure = "Pi reported an aborted native result"
		}
	}
	return nil, nil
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
