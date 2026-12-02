// INPUT: Antigravity ACP argument, event and tool contracts
// OUTPUT: Antigravity ACP process driver
// POS: [integration / engine] Owns protocol-specific translation for Antigravity ACP.
package process

import (
	"encoding/json"

	"github.com/QuincySx/Alva/integration/engine"
)

var agyACPDriver = processDriver{
	transports:       []string{"acp"},
	nativeTransports: []string{"acp"},
	accountLabel:     "Antigravity",
	composeNative:    composeAgyNativeEnvironment,
	verifyNative:     agyNativeProfile,
	name:             "Antigravity ACP",
	binary:           "agy",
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
