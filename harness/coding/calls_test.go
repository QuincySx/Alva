package coding

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/harness"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type dialectModel struct {
	format, script string
	turn           int
	last           string
}

func (m *dialectModel) Stream(ctx context.Context, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	m.turn++
	if m.format == "hermes" && (len(r.Tools) > 0 || !strings.Contains(r.Messages[0].Text(), "run_script")) {
		return fmt.Errorf("invalid Hermes prompt")
	}
	if m.turn == 1 {
		args, _ := json.Marshal(map[string]string{"script": m.script})
		if m.format == "native" {
			if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{ID: "c1", Name: "run_script", Arguments: args}}); err != nil {
				return err
			}
		} else {
			text := `<tool_call>{"name":"run_script","arguments":` + string(args) + `}</tool_call>`
			if m.format == "dsml" {
				text = `<｜DSML｜calls><｜DSML｜invoke name="run_script"><｜DSML｜parameter name="script" string="true">` + m.script + `</｜DSML｜parameter></｜DSML｜invoke></｜DSML｜calls>`
			}
			for _, ch := range text {
				if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: string(ch)}); err != nil {
					return err
				}
			}
		}
	} else {
		data, _ := json.Marshal(r.Messages[len(r.Messages)-1])
		m.last = string(data)
		if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "done"}); err != nil {
			return err
		}
	}
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
}

func TestProgrammaticCalls(t *testing.T) {
	for _, format := range []string{"native", "dsml", "hermes"} {
		t.Run(format, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "note"), []byte("private intermediate"), 0600); err != nil {
				t.Fatal(err)
			}
			w, err := workspacefs.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			approvals := 0
			guard, err := security.NewGuard(root, nil, w, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
				approvals++
				return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
			})))
			if err != nil {
				t.Fatal(err)
			}
			session := core.NewMemorySession("ptc")
			refs, err := agentcontext.NewMemoryReferences(session.ID(), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			m := &dialectModel{format: format, script: `
 if(typeof fetch!=="undefined"||typeof readFile!=="undefined")throw Error("ambient");
 let blocked=0;
 try{callTool("write",{path:"note",content:"changed"})}catch(e){blocked++}
 try{callTool("run_script",{script:"1"})}catch(e){blocked++}
 const x=callTool("list_directory",{path:"."});
 const page=callTool("read",{path:"note"});
 const matches=callTool("search_files",{path:".",query:"private"});
 if(blocked===2 && x.entries.length===1 && page.includes("private") && matches.matches.length===1) print("SCRIPT_OK");
 "end"`}
			b := harness.NewBuilder(m, session).Workspace(root)
			tools := Install(b, w, guard, refs, session.ID())
			if err := (Calls{Format: format, PTC: true}).Install(b, guard, tools); err != nil {
				t.Fatal(err)
			}
			agent, err := b.Plugin(harness.NewSecurityPlugin(guard, b.DeclaredTools())).Build(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := agent.Run(t.Context(), []wire.Message{wire.TextMessage(wire.RoleUser, "test")}, func(abi.Event) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if m.turn != 2 || approvals != 1 || !strings.Contains(m.last, "SCRIPT_OK") || strings.Contains(m.last, "private intermediate") {
				t.Fatalf("turns=%d approvals=%d result=%.700s", m.turn, approvals, m.last)
			}
			if data, _ := os.ReadFile(filepath.Join(root, "note")); string(data) != "private intermediate" {
				t.Fatal("write escaped")
			}
		})
	}
}
