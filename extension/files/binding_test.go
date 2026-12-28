package files

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// Two providers may present the same logical path. A call cannot reroute
// itself by naming a provider or by changing its session.
type overlayWorkspace struct {
	Workspace
	data []byte
}

func (w *overlayWorkspace) ReadFile(_ context.Context, _ string, _ *security.Guard) ([]byte, error) {
	return w.data, nil
}
func (w *overlayWorkspace) Update(_ context.Context, _ string, _ *security.Guard, change func([]byte, bool) ([]byte, error)) error {
	next, err := change(w.data, w.data != nil)
	if err == nil {
		w.data = next
	}
	return err
}

func TestWorkspaceBoundBeforeToolRegistration(t *testing.T) {
	local, guard, refs, _ := fileFixture(t)
	path := filepath.Join(local.Directory(), "note.txt")
	if err := os.WriteFile(path, []byte("disk"), 0600); err != nil {
		t.Fatal(err)
	}
	other := &overlayWorkspace{Workspace: local, data: []byte("overlay")}
	for _, build := range []func(Workspace, *security.Guard, agentcontext.ReferenceBackend, string) []abi.Tool{FileTools, SingleFileTools} {
		first, second := build(local, guard, refs, "native"), build(other, guard, refs, "native")
		if len(first) != len(second) {
			t.Fatal("different tool count")
		}
		bound := map[string]abi.Tool{}
		for i, tool := range second {
			original := first[i]
			if tool.Name() != original.Name() || tool.Description() != original.Description() || !bytes.Equal(tool.ParametersSchema(), original.ParametersSchema()) {
				t.Fatalf("model-facing contract changed for %s", tool.Name())
			}
			bound[tool.Name()] = tool
		}
		other.data = []byte("overlay")
		result, err := executeFile(t, local, bound, second[0].Name(), `{"path":"note.txt"}`)
		if err != nil || result.IsError || len(result.Content) == 0 || !strings.Contains(result.Content[len(result.Content)-1].Text, "overlay") {
			t.Fatal(result, err)
		}
		result, err = executeFile(t, local, bound, second[1].Name(), `{"path":"note.txt","content":"new"}`)
		if err != nil || result.IsError || string(other.data) != "new" {
			t.Fatal(result, err)
		}
		result, err = executeFile(t, local, bound, second[1].Name(), `{"path":"note.txt","provider":"local","content":"wrong"}`)
		if (err == nil && !result.IsError) || string(other.data) != "new" {
			t.Fatal("model changed the binding", result, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "disk" {
			t.Fatal("other provider modified the local file", err)
		}
	}
	var missing *workspacefs.Workspace
	tools := FileTools(missing, guard, refs, "native")
	if _, err := executeFile(t, local, map[string]abi.Tool{"read": tools[0]}, "read", `{"path":"note.txt"}`); err == nil {
		t.Fatal("typed nil provider should fail closed")
	}
}
