package coding

import (
	"context"
	"slices"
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

type captureModel struct{ request abi.ModelRequest }

func (m *captureModel) Stream(_ context.Context, req abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	m.request = req
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
}

func TestCodingIsOptInAndUsesOnlyGrantedFiles(t *testing.T) {
	for _, tc := range []struct {
		name          string
		coding, files bool
	}{
		{"general", false, false},
		{"coding without file grant", true, false},
		{"coding with file grant", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &captureModel{}
			session := core.NewMemorySession("test")
			root := t.TempDir()
			builder := harness.NewBuilder(model, session).Workspace(root)
			var files *workspacefs.Workspace
			var guard *security.Guard
			var refs agentcontext.ReferenceBackend
			if tc.files {
				var err error
				files, err = workspacefs.OpenWorkspace(root)
				if err != nil {
					t.Fatal(err)
				}
				defer files.Close()
				guard, err = security.NewGuard(root, nil, files, security.NewPermissionManager(security.Ask, nil))
				if err != nil {
					t.Fatal(err)
				}
				refs, err = agentcontext.NewMemoryReferences(session.ID(), 1<<20)
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.coding {
				bindings := Install(builder, files, guard, refs, session.ID())
				if !slices.Equal(bindings, builder.DeclaredTools()) {
					t.Fatal("child bindings differ from the registered file tool instances")
				}
			}
			agent, err := builder.SystemPrompt("host instruction").Build(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := agent.Run(t.Context(), []wire.Message{wire.TextMessage(wire.RoleUser, "hello")}, func(abi.Event) error { return nil }); err != nil {
				t.Fatal(err)
			}
			prompt := model.request.Messages[0].Text()
			if !strings.Contains(prompt, "host instruction") || !strings.Contains(prompt, "Alva Go.") ||
				strings.Contains(prompt, role) != tc.coding || strings.Contains(prompt, editing) != tc.files {
				t.Fatalf("unexpected system prompt %q", prompt)
			}
			want := []string{"context_read", "context_search"}
			if tc.files {
				want = append([]string{"read", "write", "list_directory", "search_files", "find_files"}, want...)
			}
			var names []string
			for _, tool := range model.request.Tools {
				names = append(names, tool.Name)
			}
			if !slices.Equal(names, want) {
				t.Fatalf("got tools %v, want %v", names, want)
			}
		})
	}
}
