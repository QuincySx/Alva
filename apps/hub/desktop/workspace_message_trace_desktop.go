//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

type messageTraceLink struct {
	target product.TraceTarget
	focus  uint64
	hint   product.TraceHint
}

func (p *NativePage) messageTraceLink(binding workspaceTranscriptBinding, block product.Block) (messageTraceLink, bool) {
	var link messageTraceLink
	if !p.transcriptBindingCurrent(binding) || binding.session == "" || block.SessionID != binding.session ||
		block.History == 0 || block.Kind != product.BlockKindUser && block.Kind != product.BlockKindReply ||
		block.Kind == product.BlockKindReply && block.Status != product.BlockStatusCompleted {
		return link, false
	}
	link.hint.Message = block.Kind
	if binding.child != "" {
		child := p.subagentConversation(binding.child)
		if child == nil || !child.located || binding.child != p.subagents.view || child.target.SessionID != binding.session ||
			len(child.target.Path) == 0 || block.NativeSessionID == "" || child.row.ChildSessionID != block.NativeSessionID {
			return link, false
		}
		if block.Kind == product.BlockKindReply && (block.Ref == nil || block.Ref.SessionID != block.NativeSessionID || block.Ref.Sequence != block.History) {
			return link, false
		}
		// Child transcripts already use the child's native sequence as History.
		link.target, link.focus = child.target, block.History
		return link, true
	}
	native := block.NativeSessionID
	if block.Ref != nil && block.Ref.SessionID != "" {
		if native != "" && native != block.Ref.SessionID {
			return link, false
		}
		native = block.Ref.SessionID
	}
	if native == "" || p.subagentViewing() {
		return link, false
	}
	var external bool
	for _, branch := range p.detail.Branches {
		if branch.SessionID != binding.session || branch.NativeSessionID != native {
			continue
		}
		if link.target.BranchID != "" {
			return link, false
		}
		link.target = product.TraceTarget{SessionID: binding.session, BranchID: branch.ID}
		external = slices.Contains(hub.LocalEngineVendors, branch.Target.EngineID)
	}
	if link.target.BranchID == "" || !external && block.Name == "interjection" {
		return link, false
	}
	link.hint.Turn, link.hint.History = block.Turn, block.History
	switch {
	case external:
		// TraceHistory is scoped to an execution attempt within a turn.
		if block.TurnID == "" || block.AttemptID == "" {
			return link, false
		}
		// CLI event references are opaque. The public trace is indexed by
		// committed Hub history, independently of any CLI session cursor.
		link.focus = block.History
	case block.Kind == product.BlockKindReply:
		if block.Ref != nil && block.Ref.SessionID == native {
			link.focus = block.Ref.Sequence
		}
	case block.AttemptID != "" && block.Turn != 0:
		// An interjection can add a second user record. Never use a later
		// reference to guess which of those inputs started this attempt.
		var interjection uint64
		for _, b := range p.transcriptBlocks {
			if b.AttemptID != block.AttemptID || b.SessionID != block.SessionID || b.TurnID != block.TurnID {
				continue
			}
			if b.Name == "interjection" && (interjection == 0 || b.History < interjection) {
				interjection = b.History
			}
			if b.Ref == nil || b.Ref.SessionID != native || b.Ref.Sequence == 0 {
				continue
			}
			if link.focus == 0 || b.Ref.Sequence < link.focus {
				link.focus, link.hint.History = b.Ref.Sequence, b.History
			}
		}
		if interjection != 0 && link.hint.History >= interjection {
			return link, false
		}
	}
	return link, link.focus != 0
}

func (p *NativePage) messageTraceMenu(m *ui.Menu, binding workspaceTranscriptBinding, block product.Block) {
	link, ok := p.messageTraceLink(binding, block)
	if !ok {
		return
	}
	key := fmt.Sprintf("message-trace:%q:%q:%d:%q:%q:%q:%d", binding.session, binding.branch, binding.generation, binding.child, block.ID, link.target.BranchID, link.focus)
	if m.Item("在轨迹中查看").ID(key).Chosen() {
		p.revealTrace(link.target, link.focus, link.hint, false)
	}
}

// Read-only task and interjection bubbles have no edit or fork menu.
func (p *NativePage) traceBubbleActions(c *ui.Context, binding workspaceTranscriptBinding, block product.Block) func(bool) {
	if _, ok := p.messageTraceLink(binding, block); !ok {
		return nil
	}
	return func(visible bool) {
		more := workspaceMessageIconButton(c, "user-more", "User message actions "+block.ID, "ellipsis", "更多操作").
			Menu(func(m *ui.Menu) { p.messageTraceMenu(m, binding, block) })
		if !visible {
			more.Opacity(0)
		}
	}
}
