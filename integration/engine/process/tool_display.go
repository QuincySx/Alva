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
