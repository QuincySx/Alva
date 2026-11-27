// INPUT: Invalid terminal tool arguments in the public kitty pilot adapter.
// OUTPUT: Failed tool feedback and a corresponding receipt, without aborting the run.
// POS: Regression for a candidate answer write rejected by the old tool argument boundary.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestInvalidTerminalCommandRecordsRecoverableFeedback(t *testing.T) {
	tests := []struct {
		name      string
		arguments json.RawMessage
		detail    string
	}{
		{"malformed", json.RawMessage(`{"command":`), "not valid JSON"},
		{"empty", json.RawMessage(`{"command":" "}`), "nonempty"},
		{"oversized", json.RawMessage(`{"command":"` + strings.Repeat("a", maxShellArgBytes+1) + `"}`), "exceeds"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			receipts, err := os.Create(filepath.Join(t.TempDir(), "receipts.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer receipts.Close()
			var report result
			tool := terminal{record: &recorder{file: receipts, result: &report}}
			feedback, err := tool.Execute(t.Context(), abi.ToolExecutionContext{}, wire.ToolCall{
				ID: "cached-tool-call", Arguments: test.arguments,
			})
			if err != nil || !feedback.IsError || feedback.CallID != "cached-tool-call" {
				t.Fatalf("expected recoverable tool feedback, got %+v, %v", feedback, err)
			}
			if len(report.Trace) != 1 || report.Trace[0].Status != "failed" ||
				!strings.Contains(report.Trace[0].Detail, test.detail) || report.Trace[0].ExitCode != nil {
				t.Fatalf("expected a rejected command receipt with no Docker exit code, got %+v", report.Trace)
			}
		})
	}
}
