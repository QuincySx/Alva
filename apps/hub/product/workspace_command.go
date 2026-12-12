package product

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/shell"
	"github.com/QuincySx/Alva/integration/engine"
)

// WorkspaceCommand is a read-only page of retained output. It carries
// neither an executable command object nor an input/environment reference.
type WorkspaceCommand struct {
	Command string
	Status  shell.Status
	Output  shell.OutputPage
	After   uint64
	Owned   bool
}

func (s *HubService) workspaceCommand(ctx context.Context, id string, tab hub.WorkspaceTab) (*WorkspaceCommand, error) {
	branch, err := s.inspectionBranch(ctx, id, tab.BranchID, tab.Cursor == 0)
	if err != nil {
		return nil, err
	}
	if branch.Target.EngineID != applicationShellEngineID {
		return nil, hub.ErrNotFound
	}
	native := branch.NativeSessionID
	if tab.JobPath[0] != 0 {
		var path []ChildHop
		for _, link := range tab.JobPath {
			if link == 0 {
				break
			}
			path = append(path, ChildHop{LinkSequence: link})
		}
		_, scope, err := s.followInspectionPath(ctx, id, branch, path)
		if err != nil {
			return nil, err
		}
		native = scope.NativeID
	}
	result := &WorkspaceCommand{After: uint64(tab.Offset)}
	job := tab.URI
	if tab.Cursor != 0 {
		b, err := s.workspaceToolBlock(ctx, id, tab, engine.ToolCommand)
		if err != nil {
			return nil, err
		}
		if b.History != tab.Cursor || !b.Tool.OutputInTrace || b.NativeSessionID != native || b.Ref == nil || b.Ref.SessionID != native || b.Truncated {
			return nil, hub.ErrNotFound
		}
		receipt, ok := shell.JobReceipt(b.Text, strings.TrimPrefix(b.ID, b.AttemptID+"/"))
		if !ok {
			return nil, hub.ErrNotFound
		}
		result.Command, result.Status = b.Tool.Command, receipt
		job = receipt.Task.ID
	}
	// A background receipt can still say running. Only a current owner
	// can report its subsequent live state.
	if s.Shells != nil {
		for _, current := range s.Shells.List(id, native) {
			if current.Status.Task.ID == job && (tab.Cursor == 0 || current.Status.Task.ToolUseID == result.Status.Task.ToolUseID) {
				result.Owned = true
				result.Status = current.Status
				break
			}
		}
	}
	if result.Status.Task.ID == "" {
		return nil, hub.ErrNotFound
	}
	page, err := shell.ReadOutput(ctx, s.Repository, id, native, job, result.After, tab.HighWater)
	if err != nil {
		return nil, err
	}
	result.Output = page
	return result, nil
}

// Text is exactly the visible, bounded page, including stream attribution.
func (c *WorkspaceCommand) Text() string {
	var lines []string
	for _, line := range c.Output.Lines {
		value := line.Text
		if line.Binary {
			value = "[二进制输出]"
		}
		if line.Limited {
			value += " [输出已截断]"
		}
		lines = append(lines, line.Stream+" │ "+value)
	}
	return strings.Join(lines, "\n")
}

func (c *WorkspaceCommand) Excerpt() WorkspaceExcerpt {
	label := "输出片段"
	if c.Status.ExitCode != nil {
		label = fmt.Sprintf("退出码 %d", *c.Status.ExitCode)
	}
	text := c.Text()
	if c.After != 0 || c.Output.More || !c.Status.OutputComplete {
		text = "[Partial output]\n" + text
	}
	return WorkspaceExcerpt{Label: label, Text: text, command: true}
}
