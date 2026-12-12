package product

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/shell"
	"github.com/QuincySx/Alva/integration/engine"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
)

// WorkspaceCommand is a read-only page of retained output. It carries
// neither an executable command object nor an input/environment reference.
type WorkspaceCommand struct {
	Command        string
	ExitCode       *int
	OutputComplete bool
	// Only shell jobs have a process identity and a live owner.
	JobID                  string
	State                  agentabi.TaskStatus
	Owned, Reaped          bool
	After, Next, HighWater uint64
	More                   bool
	Lines                  []WorkspaceOutputLine
}

type WorkspaceOutputLine struct {
	Stream, Text               string
	Binary, Limited, Continued bool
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
	var status shell.Status
	job := tab.URI
	if tab.Cursor != 0 {
		b, err := s.workspaceToolBlock(ctx, id, tab, engine.ToolCommand)
		if err != nil {
			return nil, err
		}
		if b.History != tab.Cursor || !b.Tool.OutputInTrace || b.NativeSessionID != native || b.Ref == nil || b.Ref.SessionID != native || b.Truncated {
			return nil, hub.ErrNotFound
		}
		callID := strings.TrimPrefix(b.ID, b.AttemptID+"/")
		if b.Tool.Name == "project_diagnostics" {
			return s.workspaceDiagnostic(ctx, id, native, callID, b, tab)
		}
		receipt, ok := shell.JobReceipt(b.Text, callID)
		if !ok {
			return nil, hub.ErrNotFound
		}
		result.Command, status = b.Tool.Command, receipt
		job = receipt.Task.ID
	}
	// A background receipt can still say running. Only a current owner
	// can report its subsequent live state.
	if s.Shells != nil {
		for _, current := range s.Shells.List(id, native) {
			if current.Status.Task.ID == job && (tab.Cursor == 0 || current.Status.Task.ToolUseID == status.Task.ToolUseID) {
				result.Owned = true
				status = current.Status
				break
			}
		}
	}
	if status.Task.ID == "" {
		return nil, hub.ErrNotFound
	}
	page, err := shell.ReadOutput(ctx, s.Repository, id, native, job, result.After, tab.HighWater)
	if err != nil {
		return nil, err
	}
	result.JobID, result.State, result.Reaped = job, status.Task.Status, status.Reaped
	result.ExitCode, result.OutputComplete = status.ExitCode, status.OutputComplete
	result.Next, result.HighWater, result.More = page.Next, page.HighWater, page.More
	for _, line := range page.Lines {
		result.Lines = append(result.Lines, WorkspaceOutputLine{Stream: line.Stream, Text: line.Text, Binary: line.Binary, Limited: line.Limited})
	}
	return result, nil
}

// Text is exactly the visible, bounded page, including stream attribution.
func (c *WorkspaceCommand) Text() string {
	var lines []string
	for _, line := range c.Lines {
		value := line.Text
		if line.Binary {
			value = "[二进制输出]"
		}
		if line.Continued {
			value = "… " + value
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
	if c.ExitCode != nil {
		label = fmt.Sprintf("退出码 %d", *c.ExitCode)
	}
	text := c.Text()
	if c.After != 0 || c.More || !c.OutputComplete {
		text = "[Partial output]\n" + text
	}
	return WorkspaceExcerpt{Label: label, Text: text, command: true}
}
