package hooks

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/QuincySx/Alva/extension/ptc"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestNestedScriptUsesPreToolPolicyUnderSerialLock(t *testing.T) {
	f := newFixture(t)
	entry := f.entry(t, "limit", PreToolUse, "block")
	entry.Matcher = "fixture"
	p := f.plugin(t, []Entry{entry}, nil)
	locks, err := core.NewToolLockRegistry(4)
	if err != nil {
		t.Fatal(err)
	}
	p.config.Locks = locks
	guard, err := security.NewGuard(f.cwd, nil, nil, security.NewPermissionManager(security.Ask, nil))
	if err != nil {
		t.Fatal(err)
	}
	invoked := false
	tool := &fixtureTool{execute: func(context.Context, abi.ToolExecutionContext, wire.ToolCall) (wire.ToolResult, error) {
		invoked = true
		return wire.ToolResult{}, nil
	}}
	script := ptc.New(guard, []abi.Tool{tool})
	script.Hooks = p
	n := 0
	model := modelFunc(func(ctx context.Context, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		n++
		if n == 1 {
			args, _ := json.Marshal(map[string]string{"script": `callTool("fixture",{})`})
			if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{ID: "script", Name: "run_script", Arguments: args}}); err != nil {
				return err
			}
		}
		return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
	})
	a, err := core.NewBuilder(model, f.log).Workspace(f.cwd).Plugin(p).Tool(tool).Tool(script).Middleware(script).Middleware(core.ToolLockMiddleware{Registry: locks}).Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := a.Run(ctx, []wire.Message{wire.TextMessage(wire.RoleUser, "go")}, discard); err != nil {
		t.Fatal(err)
	}
	if got := receipts(t, f); invoked || len(got) != 1 || got[0].Status != "blocked" {
		t.Fatalf("invoked=%t receipts=%v", invoked, got)
	}
}
