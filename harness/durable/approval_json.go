// INPUT: Explicit built-in instances, actual tool execution, strict JSON and raw approval identity.
// OUTPUT: Opt-in argument identity for durable approvals of parsed JSON tools.
// POS: [L5 optional harness] Matches equivalent argument objects while preserving the reviewed bytes and actual execution call.
package durable

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// JSONApprovalMiddleware opts in exact, explicitly supplied tool pointers whose
// behavior depends only on parsed JSON values. All calls still execute with
// their original arguments. Install it before the approval middleware.
func JSONApprovalMiddleware(tools []abi.Tool) abi.Middleware {
	return jsonApprovalTools(slices.Clone(tools))
}

type jsonApprovalTools []abi.Tool

func (jsonApprovalTools) Name() string { return "durable-json-approval-arguments" }

type jsonApprovalKey struct{}

type jsonApprovalArguments struct {
	session, run, call, tool string
	raw, canonical           string
}

func (tools jsonApprovalTools) WrapTool(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall, next abi.ToolFunc) (wire.ToolResult, error) {
	actual := reflect.ValueOf(e.ActualTool)
	if actual.Kind() == reflect.Pointer && !actual.IsNil() && slices.Contains(tools, e.ActualTool) {
		if canonical := canonicalApprovalHash(call.Arguments); canonical != "" {
			identity := jsonApprovalArguments{e.SessionID, e.RunID, call.ID, call.Name, approvalSHA256(call.Arguments), canonical}
			ctx = context.WithValue(ctx, jsonApprovalKey{}, identity)
		}
	}
	return next(ctx, e, call)
}

func canonicalApprovalHash(raw json.RawMessage) string {
	if len(raw) > 256<<10 || strictjson.Validate(raw) != nil {
		return ""
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil || !unambiguousApprovalKeys(object) {
		return ""
	}
	canonical, err := json.Marshal(object)
	if err != nil {
		return ""
	}
	return approvalSHA256(canonical)
}

func unambiguousApprovalKeys(value any) bool {
	switch value := value.(type) {
	case map[string]any:
		seen := make(map[string]bool, len(value))
		for key, child := range value {
			folded := strings.Map(func(r rune) rune {
				first := r
				for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
					first = min(first, folded)
				}
				return first
			}, key)
			if seen[folded] || !unambiguousApprovalKeys(child) {
				return false
			}
			seen[folded] = true
		}
	case []any:
		for _, child := range value {
			if !unambiguousApprovalKeys(child) {
				return false
			}
		}
	}
	return true
}

func approvalSHA256(raw []byte) string {
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func boundCanonicalApprovalHash(ctx context.Context, r security.ApprovalRequest) string {
	identity, _ := ctx.Value(jsonApprovalKey{}).(jsonApprovalArguments)
	if identity.session == r.SessionID && identity.run == r.RunID && identity.call == r.CallID && identity.tool == r.ToolName && identity.raw == r.ArgumentsSHA256 {
		return identity.canonical
	}
	return ""
}
