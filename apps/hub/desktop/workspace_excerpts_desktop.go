//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

var errExcerptTooLarge = errors.New("片段超过 64 KiB，请缩小选择范围")

// A secondary dock is a reader. Only the session's composer owns the draft.
func (p *NativePage) buildWorkspaceExcerptButton(c *ui.Context, label string, capture func() (product.WorkspaceExcerpt, error)) {
	owner := p
	if p.dockParent != nil {
		owner = p.dockParent
	}
	observed := owner.detail.Session
	tab := p.workspaceActiveResource()
	if tab == nil || p.resources.popout != "" || observed.ID == "" || p.selected != observed.ID || owner.selected != observed.ID || observed.ActiveBranchID != tab.BranchID {
		return
	}
	epoch, generation, tabID := p.resources.epoch, owner.generation, tab.ID
	workspaceFileIconButton(c, icon.Chat, label, kit.IconButtonProps{Key: "add-excerpt", Disabled: owner.workspaceComposerTransferBlocked(), OnClick: func() {
		current := p.workspaceActiveResource()
		if current == nil || current.ID != tabID || p.resources.epoch != epoch || owner.generation != generation || owner.selected != observed.ID ||
			owner.detail.Session.ActiveBranchID != observed.ActiveBranchID || owner.detail.Session.Workspace != observed.Workspace || owner.workspaceComposerTransferBlocked() {
			return
		}
		if owner.workspaceTransferCapacity() < 1 {
			owner.problem = "每份草稿最多选择 8 个文件。"
			return
		}
		// Copy on click, never in the background or from a later disk revision.
		excerpt, err := capture()
		if err != nil {
			owner.problem = err.Error()
			return
		}
		owner.captureWorkspaceComposerInputs([]string{excerpt.Name()}, func(ctx context.Context, scope hub.ComposerDraftScope, _ string) (hub.ComposerFile, error) {
			if scope.Kind != "session" || scope.ID != observed.ID {
				return hub.ComposerFile{}, product.ErrExcerptScope
			}
			return owner.api().CaptureWorkspaceExcerpt(ctx, observed, excerpt)
		}, captureExcerpt)
	}})
}

func lineSpan(first, last int) string {
	if first == last {
		return fmt.Sprintf("L%d", first)
	}
	return fmt.Sprintf("L%d–%d", first, last)
}

func codeExcerpt(path string, state *editor.State) (product.WorkspaceExcerpt, error) {
	result := product.WorkspaceExcerpt{Path: path}
	var parts []string
	size := 0
	for _, s := range state.Selections() {
		if s.Empty() {
			continue
		}
		size += s.End() - s.Start()
		if size > product.MaxWorkspaceExcerptBytes {
			return result, errExcerptTooLarge
		}
		// Ranges are half open. A trailing newline belongs to the selected
		// line; never include a character from the following line.
		first := state.Buffer.Pos(s.Start()).Line + 1
		text := state.Buffer.Slice(s.Start(), s.End())
		end := first + strings.Count(strings.TrimSuffix(text, "\n"), "\n")
		result.Label = lineSpan(first, end)
		parts = append(parts, result.Label+"\n"+text)
	}
	if len(parts) == 0 {
		return result, errors.New("未选中代码")
	}
	if len(parts) == 1 {
		result.Text = strings.TrimPrefix(parts[0], result.Label+"\n")
	} else {
		result.Label = fmt.Sprintf("%d 处选区", len(parts))
		result.Text = strings.Join(parts, "\n\n")
	}
	return result, nil
}

func (p *NativePage) buildCodeExcerptButton(c *ui.Context, tab *hub.WorkspaceTab) {
	r := &p.resources
	state, path := r.code, workspacePreviewPath(tab)
	if state == nil || r.loading || r.problem != "" || r.page.Body.Title != path || r.page.Body.Offset != 0 {
		return
	}
	for _, selection := range state.Selections() {
		if !selection.Empty() {
			p.buildWorkspaceExcerptButton(c, "将选中代码加入对话", func() (product.WorkspaceExcerpt, error) {
				if p.resources.code != state || p.resources.page.Body.Title != path || p.workspaceFileDiffOpen() {
					return product.WorkspaceExcerpt{}, product.ErrExcerptScope
				}
				return codeExcerpt(path, state)
			})
			return
		}
	}
}

// buildFileSelectionPopover renders a floating selection action bar over the
// file preview whenever code lines or diff lines are selected, offering
// one-click 「引用」 and 「问这块」 actions into the session Composer.
func (p *NativePage) buildFileSelectionPopover(c *ui.Context, tab *hub.WorkspaceTab, diffOpen bool) {
	if tab == nil {
		return
	}
	owner := p
	if p.dockParent != nil {
		owner = p.dockParent
	}
	observed := owner.detail.Session
	if p.resources.popout != "" || observed.ID == "" || p.selected != observed.ID || owner.selected != observed.ID || observed.ActiveBranchID != tab.BranchID {
		return
	}
	r := &p.resources
	var spanLabel string
	var capture func() (product.WorkspaceExcerpt, error)
	if diffOpen {
		diff := &r.fileChanges.diff
		if !diff.loaded || diff.problem != "" || diff.view == nil || diff.view.Comparing() {
			return
		}
		if sel, ok := diff.view.SelectedLines(); ok {
			which := "新"
			if sel.Side == editor.DiffOld {
				which = "旧"
			}
			spanLabel = which + " " + lineSpan(sel.Start+1, sel.End+1)
			req, view := diff.request, diff.view
			capture = func() (product.WorkspaceExcerpt, error) {
				return gitExcerpt(req, view)
			}
		}
	} else {
		state, path := r.code, workspacePreviewPath(tab)
		if state == nil || r.loading || r.problem != "" || r.page.Body.Title != path || r.page.Body.Offset != 0 {
			return
		}
		if excerpt, err := codeExcerpt(path, state); err == nil {
			spanLabel = excerpt.Label
			capture = func() (product.WorkspaceExcerpt, error) {
				if p.resources.code != state || p.resources.page.Body.Title != path || p.workspaceFileDiffOpen() {
					return product.WorkspaceExcerpt{}, product.ErrExcerptScope
				}
				return codeExcerpt(path, state)
			}
		}
	}
	if spanLabel == "" || capture == nil {
		return
	}
	epoch, generation, tabID := r.epoch, owner.generation, tab.ID
	trigger := func(askNow bool) {
		current := p.workspaceActiveResource()
		if current == nil || current.ID != tabID || p.resources.epoch != epoch || owner.generation != generation || owner.selected != observed.ID ||
			owner.detail.Session.ActiveBranchID != observed.ActiveBranchID || owner.detail.Session.Workspace != observed.Workspace || owner.workspaceComposerTransferBlocked() {
			return
		}
		if owner.workspaceTransferCapacity() < 1 {
			owner.problem = "每份草稿最多选择 8 个文件。"
			return
		}
		excerpt, err := capture()
		if err != nil {
			owner.problem = err.Error()
			return
		}
		owner.captureWorkspaceComposerInputs([]string{excerpt.Name()}, func(ctx context.Context, scope hub.ComposerDraftScope, _ string) (hub.ComposerFile, error) {
			if scope.Kind != "session" || scope.ID != observed.ID {
				return hub.ComposerFile{}, product.ErrExcerptScope
			}
			return owner.api().CaptureWorkspaceExcerpt(ctx, observed, excerpt)
		}, captureExcerpt)
		if askNow {
			if strings.TrimSpace(owner.model.Draft) == "" {
				owner.model.Draft = "请结合这段引用分析："
				if owner.drafts != nil {
					owner.drafts[owner.selected] = owner.model.Draft
				}
			}
			if owner.pane != "" {
				owner.setPane("")
			}
		}
	}
	pl := c.Theme()
	ui.Row(c.Key("file-selection-popover")).Label("Code selection actions").
		Shrink(0).FillWidth().Justify(ui.Center).Padding(6, 12, 10, 12).Children(func() {
		ui.Row(c.Key("file-selection-pill")).
			Padding(4, 6, 4, 12).Gap(8).AlignItems(ui.Center).Radius(999).
			Background(pl.Surface).Border(1, pl.Border.Alpha(.9)).
			Shadow(0, 4, 14, -2, ui.RGBA(15, 23, 42, .16)).Children(func() {
			kit.Text(c, "已选 "+spanLabel, kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, SingleLine: true, Key: "span"})
			kit.Button(c, "引用", kit.ButtonProps{
				Key:      "sel-cite",
				Kind:     kit.Secondary,
				Disabled: owner.workspaceComposerTransferBlocked(),
				OnClick:  func() { trigger(false) },
			}).Label("引用选中片段")
			workspaceControlAction(c, "sel-ask", "问这块", "message-square", "primary", false,
				func() { trigger(true) }, owner.workspaceComposerTransferBlocked()).Height(28).Label("问选中代码")
		})
	})
}

func diffLines(buffer *editor.Buffer, first, end int) (string, error) {
	if first < 0 || end < first || end > buffer.LineCount() {
		return "", product.ErrExcerptScope
	}
	at := func(i int) int {
		if i == buffer.LineCount() {
			return buffer.Len()
		}
		return buffer.Offset(editor.Pos{Line: i})
	}
	start, stop := at(first), at(end)
	if stop-start > product.MaxWorkspaceExcerptBytes {
		return "", errExcerptTooLarge
	}
	return buffer.Slice(start, stop), nil
}

func prefixChange(text, prefix string) string {
	if text == "" {
		return ""
	}
	return prefix + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n"+prefix) + "\n"
}

// Work from the two displayed buffers. A staged hunk and a worktree hunk
// can refer to different versions and line numbers in the same file.
func gitExcerpt(request hub.GitDiffRequest, view *editor.DiffState) (product.WorkspaceExcerpt, error) {
	result := product.WorkspaceExcerpt{Path: request.Path}
	if view == nil || view.Comparing() {
		return result, errors.New("正在计算差异")
	}
	side := "未暂存"
	if request.Side == hub.GitDiffStaged {
		side = "已暂存"
	}
	if sel, ok := view.SelectedLines(); ok {
		buffer, which := view.New, "新"
		if sel.Side == editor.DiffOld {
			buffer, which = view.Old, "旧"
		}
		result.Label = side + " · " + which + " " + lineSpan(sel.Start+1, sel.End+1)
		text, err := diffLines(buffer, sel.Start, sel.End+1)
		result.Text = text
		return result, err
	}
	hunks := view.Hunks()
	if len(hunks) == 0 {
		return result, errors.New("没有可添加的改动")
	}
	i, inside := view.CurrentHunk()
	if !inside || i < 0 || i >= len(hunks) {
		return result, product.ErrExcerptScope
	}
	h := hunks[i]
	old, err := diffLines(view.Old, h.OldStart, h.OldEnd)
	if err != nil {
		return result, err
	}
	updated, err := diffLines(view.New, h.NewStart, h.NewEnd)
	if err != nil {
		return result, err
	}
	if len(old)+len(updated) > product.MaxWorkspaceExcerptBytes {
		return result, errExcerptTooLarge
	}
	rangeStart := func(start, end int) int {
		if start == end {
			return start
		}
		return start + 1
	}
	result.Label = fmt.Sprintf("%s · 改动 %d", side, i+1)
	header := fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", rangeStart(h.OldStart, h.OldEnd), h.OldEnd-h.OldStart, rangeStart(h.NewStart, h.NewEnd), h.NewEnd-h.NewStart)
	if request.OrigPath != "" {
		header = fmt.Sprintf("Renamed from %q\n", request.OrigPath) + header
	}
	lines := func(text, prefix string) string {
		value := prefixChange(text, prefix)
		if text != "" && !strings.HasSuffix(text, "\n") {
			value += "\\ No newline at end of file\n"
		}
		return value
	}
	result.Text = header + lines(old, "-") + lines(updated, "+")
	return result, nil
}

func (p *NativePage) buildGitExcerptButton(c *ui.Context, request hub.GitDiffRequest, view *editor.DiffState) {
	if view == nil || view.Comparing() {
		return
	}
	label := "将当前改动加入对话"
	if _, ok := view.SelectedLines(); ok {
		label = "将选中差异行加入对话"
	} else if _, inside := view.CurrentHunk(); !inside {
		return
	}
	p.buildWorkspaceExcerptButton(c, label, func() (product.WorkspaceExcerpt, error) {
		if view != p.git.diffView && view != p.resources.gitPinned.view && view != p.resources.fileChanges.diff.view {
			return product.WorkspaceExcerpt{}, product.ErrExcerptScope
		}
		return gitExcerpt(request, view)
	})
}

func toolExcerpt(path string, diff *engine.ToolDiff, file *engine.FileChange, part *engine.FileChangeFragment, index int) (product.WorkspaceExcerpt, error) {
	result := product.WorkspaceExcerpt{Path: path, Label: "改动片段"}
	if diff == nil {
		return result, product.ErrExcerptScope
	}
	if len(diff.Old)+len(diff.New) > product.MaxWorkspaceExcerptBytes {
		return result, errExcerptTooLarge
	}
	if file != nil && part != nil {
		status, _ := toolChangeStatus(file.Status)
		result.Label = fmt.Sprintf("修改 %d · %s", index+1, status)
		if part.Whole {
			result.Label = "整写 · " + status
			result.Text = fmt.Sprintf("Requested content (%d bytes)\n%s", len(diff.New), diff.New)
			return result, nil
		}
		if part.All {
			result.Label += " · 全部匹配"
		}
		// Preserve the exact replacement boundaries, including a missing
		// trailing newline. The diff viewer adds display-only line endings.
		edit := struct {
			Old string `json:"old"`
			New string `json:"new"`
			All bool   `json:"all,omitempty"`
		}{diff.Old, diff.New, part.All}
		body, err := json.Marshal(edit)
		result.Text = `{"edits":[` + string(body) + `]}`
		return result, err
	}
	result.Text = prefixChange(diff.Old, "-") + prefixChange(diff.New, "+")
	return result, nil
}
