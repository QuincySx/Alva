// Package coding assembles Alva's coding instructions and workspace tools.
// The caller owns the workspace, permissions and session references.
package coding

import (
	"context"

	filetools "github.com/QuincySx/Alva/extension/files"
	"github.com/QuincySx/Alva/harness"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

const role = "You are Alva, a coding assistant. Follow the project's conventions and preserve unrelated changes. " +
	"Use the available tools to verify requested changes. Report what changed, which checks ran and what remains unverified."

const editing = "Use workspace-relative paths. Inspect files with read. For targeted changes, use write with edits, grouping changes to the same file in one edits array. Use content only for new files or complete rewrites."

// Install adds the coding recipe to a root builder. A nil workspace grants no
// file tools. The returned instances are the ones registered for child binding.
func Install(builder *harness.Builder, workspace *workspacefs.Workspace, guard *security.Guard, refs agentcontext.ReferenceBackend, sessionID string) []abi.Tool {
	builder.Plugin(instructions{files: workspace != nil})
	if workspace == nil {
		return nil
	}
	tools := filetools.FileTools(workspace, guard, refs, sessionID)
	for _, tool := range tools {
		builder.Tool(tool)
	}
	return tools
}

// A plugin contribution composes with the host's own Builder.SystemPrompt.
type instructions struct{ files bool }

func (instructions) Name() string { return "coding" }
func (p instructions) Register(_ context.Context, r *core.Registrar) error {
	prompt := role
	if p.files {
		prompt += "\n\n" + editing
	}
	return r.SystemPrompt(prompt)
}
