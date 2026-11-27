// INPUT: Explicit message Turn selection and shared revision-bound change review/undo services
// OUTPUT: Existing Kit Dialog with bounded file list, before/after pages and a confirmed undo action; a skipped Turn shows only its reason
// POS: [L7 presentation] Read-only until explicit confirmation; closing a review never stops or starts execution
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

type workspaceTurnChangesState struct {
	open, busy, confirm                bool
	session, turn, problem, path, side string
	generation, epoch                  uint64
	value                              hub.TurnChanges
	page                               product.TurnChangeFilePage
	offset                             int
	list                               ui.ListState
	cancel                             context.CancelFunc
	undoCancel                         context.CancelFunc
	writing, cancelRequested           bool
	back                               []int
}

func (s *workspaceTurnChangesState) closeReview() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.open = false
}

func (p *NativePage) openTurnChanges(turn string) {
	if p.Service.Changes == nil || p.selected == "" || turn == "" || p.busy {
		return
	}
	s := &p.turnChanges
	if s.cancel != nil {
		s.cancel()
	}
	epoch := s.epoch + 1
	*s = workspaceTurnChangesState{open: true, session: p.selected, turn: turn, generation: p.generation, epoch: epoch}
	p.readTurnChanges()
}

func (p *NativePage) readTurnChanges() {
	s := &p.turnChanges
	if !s.open || p.Service.Changes == nil || p.busy {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.cancel = cancel
	s.epoch++
	epoch, session, turn, generation := s.epoch, s.session, s.turn, s.generation
	s.busy, s.confirm, s.problem = true, false, ""
	go func() {
		value, err := p.Service.Changes.Review(ctx, session, turn)
		p.dispatch(func() {
			if !s.open || s.epoch != epoch || p.selected != session || p.generation != generation {
				return
			}
			s.busy = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.value = value
			s.path = ""
			s.page = product.TurnChangeFilePage{}
		})
	}()
}

func (p *NativePage) readTurnChangeFile(path, side string, offset int) {
	s := &p.turnChanges
	if s.busy || p.busy || !s.open {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.cancel = cancel
	s.epoch++
	epoch, session, turn, generation, revision := s.epoch, s.session, s.turn, s.generation, s.value.Revision
	s.busy, s.problem = true, ""
	go func() {
		page, err := p.Service.Changes.File(ctx, session, turn, revision, path, side, offset)
		p.dispatch(func() {
			if !s.open || s.epoch != epoch || p.selected != session || p.generation != generation {
				return
			}
			s.busy = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			if path != s.path || side != s.side || offset == 0 {
				s.back = nil
			} else if offset == s.page.Next && offset > s.offset {
				s.back = append(s.back, s.offset)
			} else if len(s.back) > 0 && offset == s.back[len(s.back)-1] {
				s.back = s.back[:len(s.back)-1]
			}
			s.path, s.side, s.offset, s.page = path, side, offset, page
		})
	}()
}

func (p *NativePage) undoTurnChanges() {
	s := &p.turnChanges
	if !s.open || !s.confirm || s.busy || p.busy || s.value.State != "ready" || len(s.value.Files) == 0 {
		return
	}
	s.epoch++
	epoch, session, turn, generation, revision := s.epoch, s.session, s.turn, s.generation, s.value.Revision
	s.busy, p.busy, s.problem = true, true, ""
	ctx, cancel := context.WithCancel(p.ctx)
	s.undoCancel = cancel
	s.writing, s.cancelRequested = true, false
	// Runtime joins an admitted file action before application storage can close.
	go func() {
		err := p.Service.Turns.UndoChanges(ctx, session, turn, revision)
		cancel()
		p.dispatch(func() {
			p.busy = false
			if s.epoch == epoch {
				s.writing = false
				s.undoCancel = nil
			}
			if !s.open || s.epoch != epoch || p.selected != session || p.generation != generation {
				return
			}
			s.busy, s.confirm = false, false
			if err != nil {
				s.problem = err.Error()
				return
			}
			p.readTurnChanges()
		})
	}()
}

func (p *NativePage) buildTurnChanges(c *ui.Context) {
	s := &p.turnChanges
	if !s.open || s.session != p.selected || s.generation != p.generation {
		s.closeReview()
		return
	}
	props := kit.DialogProps{Label: "Turn changes dialog", Width: 640, DismissLocked: s.writing, OnDismiss: s.closeReview}
	props.Header = func() { kit.DialogHeader(c, "本轮改动", "", nil) }
	props.Footer = func() {
		if s.confirm {
			kit.Text(c, fmt.Sprintf("撤销这 %d 个文件的本轮改动？文件若已有后续修改会拒绝覆盖。", len(s.value.Files)), kit.TextProps{Role: kit.RoleCaption})
		}
		kit.DialogFooter(c, func() {
			if s.writing && s.undoCancel != nil {
				kit.Button(c, "取消操作", kit.ButtonProps{Key: "changes-cancel", Disabled: s.cancelRequested, OnClick: func() { s.cancelRequested = true; s.undoCancel() }}).Label("Cancel Turn undo")
			}
			kit.Button(c, "关闭", kit.ButtonProps{Key: "changes-close", Disabled: s.writing, OnClick: s.closeReview})
			if s.confirm {
				kit.Button(c, "确认撤销", kit.ButtonProps{Key: "changes-confirm", Kind: kit.Danger, Busy: s.writing, Disabled: p.busy || s.busy, OnClick: p.undoTurnChanges}).Label("Confirm undo Turn changes")
			} else {
				kit.Button(c, "撤销本轮改动", kit.ButtonProps{Key: "changes-undo", Kind: kit.Danger, Disabled: s.busy || p.busy || s.value.State != "ready" || len(s.value.Files) == 0 || p.workspaceComposerRunning(), OnClick: func() { s.confirm = true }}).Label("Review undo Turn changes")
			}
		})
	}
	kit.Dialog(c.Key("turn-changes"), &s.open, props, func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			label := fmt.Sprintf("%d 个文件", len(s.value.Files))
			if s.value.Revision == 0 {
				label = "此轮尚无已保存的快照"
			}
			if s.value.State == "undone" {
				label = "已撤销 · 会话记录保留"
			}
			if s.value.State == "recording" {
				label = "保存点尚未结算"
			}
			if s.value.State == "waiting" {
				label = "等待继续 · 暂不可撤销"
			}
			if s.value.State == "skipped" {
				label = "本轮未记录保存点 · 不可查看或撤销"
			}
			kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
			ui.Box(c).Grow(1)
			kit.Button(c, "刷新", kit.ButtonProps{Key: "changes-refresh", Kind: kit.Ghost, Busy: s.busy, Disabled: p.busy, OnClick: p.readTurnChanges}).Label("Refresh Turn changes")
		})
		if s.value.Scope != "" {
			scope := "工作区文件；不撤销网络操作、会话记录或工作区外修改。"
			if s.value.Scope == "git-unignored" {
				scope = "Git 已跟踪与未忽略文件；不改变忽略项、分支或索引。"
			}
			kit.Text(c, scope, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
		if s.value.Problem != "" {
			kit.Text(c, s.value.Problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
		if len(s.value.Files) > 0 {
			s.list.Key = func(i int) any { return s.value.Files[i].Path }
			s.list.Label = func(i int) string { return s.value.Files[i].Path }
			ui.List(c.Key("changed-files"), &s.list, len(s.value.Files), func(i int) {
				file := s.value.Files[i]
				workspaceAction(c, file.Path, file.Path, "file-text", file.Path == s.path).FillWidth().Height(workspaceNavigationRowHeight).Disabled(s.busy || p.busy).Label("Review changed file " + file.Path).OnClick(func() { p.readTurnChangeFile(file.Path, "after", 0) })
			}).Height(min(float32(len(s.value.Files))*workspaceNavigationRowHeight, 196)).FillWidth()
		}
		if s.path != "" {
			ui.Row(c).Gap(4).Children(func() {
				for _, item := range []struct{ side, label string }{{"before", "修改前"}, {"after", "修改后"}} {
					item := item
					kit.Button(c, item.label, kit.ButtonProps{Key: item.side, Kind: kit.Ghost, Disabled: s.busy || p.busy, OnClick: func() { p.readTurnChangeFile(s.path, item.side, 0) }}).Selected(s.side == item.side).Label("Turn file " + item.side)
				}
			})
			if s.page.Binary {
				kit.Text(c, fmt.Sprintf("二进制文件 · %d 字节", s.page.Size), kit.TextProps{Role: kit.RoleCaption})
			} else {
				height := min(max(float32(strings.Count(s.page.Text, "\n")+1)*18+16, 36), 180)
				ui.Scroll(c.Key("change-file-page")).FillWidth().Height(height).Children(func() { buildToolMono(c, "turn-change-file", s.page.Text) })
			}
			if !s.page.Binary && (len(s.back) > 0 || s.page.More) {
				ui.Row(c).Gap(8).Children(func() {
					kit.Button(c, "上一页", kit.ButtonProps{Key: "file-previous", Kind: kit.Ghost, Disabled: s.busy || p.busy || len(s.back) == 0, OnClick: func() { p.readTurnChangeFile(s.path, s.side, s.back[len(s.back)-1]) }})
					kit.Button(c, "下一页", kit.ButtonProps{Key: "file-next", Kind: kit.Ghost, Disabled: s.busy || p.busy || !s.page.More, OnClick: func() { p.readTurnChangeFile(s.path, s.side, s.page.Next) }})
				})
			}
		}
		if s.problem != "" {
			ui.Text(c, s.problem).Label("Turn changes problem").Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(c.Theme().Danger).Wrap()
		}
	})
}
