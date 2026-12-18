package process

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
)

var agyCLIDriver = processDriver{
	transports:              []string{"", "exec"},
	nativeTransports:        []string{"", "exec"},
	accountLabel:            "Antigravity CLI",
	composeNative:           composeAgyNativeEnvironment,
	verifyNative:            agyNativeProfile,
	privateEnv:              agyCLIPrivateEnv,
	encodePrompt:            agyEncodePrompt,
	supportsReasoningEffort: true,
	name:                    "Antigravity CLI",
	binary:                  "agy",
	args:                    agyCLIArgs,
	mapFrame:                (*mapper).antigravityCLI,
}

func agyCLIArgs(a *Adapter, request engine.Request, runID string, args []string) ([]string, error) {
	// Official headless streaming mode per antigravity.google/docs/cli/headless:
	// session-only no-paid-credits, stdin NDJSON user prompt, sandbox enabled,
	// no --dangerously-skip-permissions.
	args = append(args, "--settings", agySessionSettings, "--input-format", "stream-json", "--output-format", "stream-json", "--sandbox")
	if request.ResumeSession != "" {
		args = append(args, "--conversation", request.ResumeSession)
	}
	if request.Model != "" && request.Model != "engine-default" {
		args = append(args, "--model", request.Model)
	}
	if effort := request.Generation.ReasoningEffort; effort != "" {
		args = append(args, "--effort", agyEffortLevel(effort))
	}
	return args, nil
}

func agyEffortLevel(effort string) string {
	if effort == "minimal" {
		return "low"
	}
	return effort
}

// antigravityCLI maps official `agy --output-format stream-json` NDJSON lines
// (init / step_update / result per antigravity.google/docs/cli/headless).
func (m *mapper) antigravityCLI(_ string, frame map[string]json.RawMessage) ([]engine.Event, error) {
	eventKind := str(frame, "event")
	switch eventKind {
	case "init":
		if m.done {
			return nil, errors.New("Antigravity CLI emitted init after result")
		}
		if cid := str(frame, "conversation_id"); cid != "" {
			return m.start(cid)
		}
		return nil, nil

	case "step_update":
		if m.done {
			return nil, errors.New("Antigravity CLI emitted step_update after result")
		}
		step := decode(frame["step_update"])
		if step == nil {
			return nil, errors.New("Antigravity CLI malformed step_update")
		}
		var out []engine.Event
		if cid := str(step, "conversation_id"); cid != "" {
			started, err := m.start(cid)
			if err != nil {
				return nil, err
			}
			out = append(out, started...)
		}
		stepType := str(step, "step_type")
		stepIndex := number(step, "step_index")
		state := str(step, "state")
		switch stepType {
		case "agent_response":
			if delta := str(step, "text_delta"); delta != "" {
				id := fmt.Sprintf("step-%d", stepIndex)
				m.texts[id] += delta
				out = append(out, chunkText(engine.MessageDelta, id, delta)...)
			}
		case "tool":
			id := fmt.Sprintf("step-%d", stepIndex)
			toolInfo := decode(step["tool_info"])
			name := str(step, "tool_name")
			if name == "" && toolInfo != nil {
				name = str(toolInfo, "name")
			}
			if name == "" {
				name = "tool"
			}
			var params json.RawMessage
			if toolInfo != nil {
				params = toolInfo["parameters"]
			}
			display := agyHeadlessToolDisplay(name, params, step["subagent_info"])
			if _, exists := m.tools[id]; !exists {
				started, err := m.toolStart(id, name, params, display)
				if err != nil {
					return nil, err
				}
				out = append(out, started...)
			}
			if state == "DONE" {
				isErr := toolInfo != nil && len(toolInfo["error"]) > 0 && strings.TrimSpace(string(toolInfo["error"])) != "null"
				ended, err := m.toolEnd(id, name, isErr, nil)
				if err != nil {
					return nil, err
				}
				out = append(out, ended...)
			}
		}
		return out, nil

	case "result":
		if m.done {
			return nil, errors.New("Antigravity CLI emitted duplicate result")
		}
		res := decode(frame["result"])
		if res == nil {
			return nil, errors.New("Antigravity CLI malformed result")
		}
		var out []engine.Event
		if cid := str(res, "conversation_id"); cid != "" {
			started, err := m.start(cid)
			if err != nil {
				return nil, err
			}
			out = append(out, started...)
		}
		m.done = true
		if usage := decode(res["usage"]); usage != nil {
			m.usage = engine.Usage{
				InputTokens:       number(usage, "input_tokens"),
				OutputTokens:      number(usage, "output_tokens"),
				CachedInputTokens: optionalNumber(usage, "cache_read_tokens"),
			}
			if m.usage.Validate() != nil {
				m.usage.CachedInputTokens = nil
			}
		}
		status := str(res, "status")
		if status != "SUCCESS" {
			msg := strings.TrimSpace(str(res, "error"))
			if msg == "" {
				msg = "Antigravity CLI ended with status " + status
			}
			m.failure = boundedText(msg, 4096)
			return out, nil
		}
		if len(m.texts) == 0 {
			if response := str(res, "response"); response != "" {
				msg, err := m.text("", response, true)
				if err != nil {
					return nil, err
				}
				out = append(out, msg...)
			}
		}
		return out, nil
	}
	return nil, nil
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

func agyEncodePrompt(input string) ([]byte, error) {
	return json.Marshal(map[string]any{"event": "user", "message": map[string]any{"content": input}})
}
func agyCLIPrivateEnv(a *Adapter) (map[string]string, error) {
	home, err := private.EnsureDir(filepath.Join(a.config.StateDirectory, "home"))
	if err != nil {
		return nil, err
	}
	return composeAgyPrivateEnvironment(home, a.config.Env, runtime.GOOS == "windows")
}
