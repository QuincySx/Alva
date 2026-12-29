//go:build desktop

package hubdesktop

import (
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const conversationTabWidth = 116

func (p *NativePage) buildWorkspaceConversationTabs(c *ui.Context) bool {
	s := &p.workspaces
	const gap = 2
	strip := tabStrip(c, ui.Row(c.Key("conversation-tabs")).Label("Conversation tabs")).
		Grow(1).Basis(0).MinWidth(0).Gap(gap).Clip()
	width := tabStripWidth(c, strip)
	tabs := s.tabs.Tabs
	open := make([]int, 0, len(tabs))
	active := 0
	for i, tab := range tabs {
		if tab.Archived || tab.Unavailable {
			continue
		}
		if tab.ID == s.tabID {
			active = len(open)
		}
		open = append(open, i)
	}
	leading := false
	// Keep a contiguous window in saved order. Below the width of a short
	// title and a close target, use the existing history menu alone.
	if len(open) > 0 && width >= 72 {
		count := min(len(open), max(1, int((width+gap)/(conversationTabWidth+gap))))
		start := min(max(0, active-count/2), len(open)-count)
		limit := min(180, (width+gap)/float32(count)-gap)
		leading = tabs[open[start]].ID == s.tabID
		strip.Children(func() {
			for _, i := range open[start : start+count] {
				p.buildWorkspaceConversationTab(c, tabs[i], limit)
			}
		})
	}
	anchor := workspaceIconAction(c, "conversation-history", "Find worktree conversation", "chevron-down").Tooltip("全部会话与归档").Disabled(p.busy || s.loading).
		OnClick(func() { s.historyOpen = !s.historyOpen })
	p.buildWorkspaceConversationHistory(c, anchor)
	return leading
}

func (p *NativePage) buildWorkspaceConversationTab(c *ui.Context, tab hub.ConversationTab, limit float32) {
	t := c.Theme()
	active, disabled := tab.ID == p.workspaces.tabID, p.busy || p.workspaces.loading
	fill, glyph, title, weight := ui.Transparent, t.TextMuted, t.TextMuted, 400
	if active {
		fill, glyph, title, weight = t.Surface, t.Accent, t.Text, 500
	}
	if disabled {
		glyph, title = t.TextMuted, t.TextMuted
	}
	const inset, iconGap, closeGap, closeWidth = 6, 6, 4, 24
	controls := float32(2*inset + closeGap + closeWidth)
	showIcon := limit >= conversationTabWidth
	if showIcon {
		controls += workspaceIconSize + iconGap
	}
	textWidth, _ := c.MeasureText(0, ui.Span{Text: tab.Title, Font: t.Font, Size: workspaceFontBody, Weight: weight})
	item := tabStyle(c, ui.Row(c.Key(tab.ID)), fill, inset).Width(min(limit, controls+textWidth+1)).Gap(closeGap)
	if !active && !disabled && (item.Hovered() || item.FocusWithin()) {
		item.Background(workspaceToolbarHoverFill(c))
	}
	item.Children(func() {
		choose := ui.ButtonBase(c.Key("activate")).Label("Select conversation " + tab.ID).Role(ui.RoleTab).AccessSelected(active).
			Height(workspaceNavigationRowHeight).MinWidth(0).Grow(1).Padding(0).Gap(iconGap).AlignItems(ui.Center).
			Disabled(disabled).OnClick(func() { p.selectWorkspaceConversationTab(tab.ID) })
		if textWidth > limit-controls {
			choose.Tooltip(tab.Title)
		} else {
			choose.Value(tab.Title)
		}
		choose.Children(func() {
			if showIcon {
				ui.Icon(c, workspaceIcon("message-square")).Size(workspaceIconSize, workspaceIconSize).TextColor(glyph).Shrink(0)
			}
			ui.Text(c, tab.Title).FontSize(workspaceFontBody).FontWeight(weight).LineHeight(1.5).TextColor(title).SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
		})
		kit.InlineAction(c, icon.Close, "Archive conversation "+tab.ID, kit.InlineActionProps{
			Key: "close", Tooltip: "关闭并归档 · " + tab.Title, Disabled: disabled, OnClick: func() { p.closeWorkspaceConversationTab(tab.ID) },
		}).Size(closeWidth, workspaceNavigationRowHeight).Shrink(0)
	})
}

func (p *NativePage) buildWorkspaceConversationHistory(c *ui.Context, anchor ui.Element) {
	s := &p.workspaces
	_, height := c.Size()
	bounds := anchor.Bounds()
	available := max(160, height-bounds.Y-bounds.H-16)
	kit.Popover(c.Key("conversation-history-menu"), anchor, &s.historyOpen, kit.PopoverProps{Label: "Worktree conversations menu", Width: 320, Configure: func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorBottomRight, ui.AnchorTopRight).MaxWidthPercent(95).MaxHeight(available).Margin(6, 0, 0, 0)
	}}, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			workspaceControlInput(c, "conversation-history-query", &s.historyQuery).Label("Search worktree conversations").Placeholder("搜索会话")
			var tabs []hub.ConversationTab
			query := strings.ToLower(s.historyQuery)
			for _, tab := range s.tabs.Tabs {
				if tab.Unavailable {
					continue
				}
				if query == "" || strings.Contains(strings.ToLower(tab.Title), query) {
					tabs = append(tabs, tab)
				}
			}
			if len(tabs) == 0 {
				ui.Text(c, "没有匹配的会话").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
				return
			}
			state := &p.workspacesHistoryList
			state.Key = func(i int) any { return tabs[i].ID }
			state.Label = func(i int) string { return tabs[i].Title }
			ui.List(c.Key("conversation-history-list"), state, len(tabs), func(i int) {
				tab := tabs[i]
				label, icon := tab.Title, "message-square"
				if tab.Archived {
					label, icon = "已归档 · "+label, "clock"
				}
				row := workspaceAction(c, tab.ID, label, icon, tab.ID == s.tabID).Height(workspaceNavigationRowHeight).
					Label("Restore conversation " + tab.ID).Disabled(p.busy || s.loading).OnClick(func() { s.historyOpen = false; p.selectWorkspaceConversationTab(tab.ID) })
				// workspaceAction reserves two insets and an icon gap.
				const controls = 2*8 + workspaceIconSize + 8
				textWidth, _ := c.MeasureText(0, ui.Span{Text: label, Font: c.Theme().Font, Size: workspaceFontBody})
				if width := row.LayoutBounds().W; width > 0 && textWidth > width-controls {
					row.Tooltip(tab.Title)
				} else {
					row.Value(label)
				}
			}).Height(min(float32(len(tabs))*(workspaceNavigationRowHeight+2)-2, 224)).FillWidth().Gap(2)
		})
	})
}

func (p *NativePage) buildWorkspaceDeveloperImport(c *ui.Context) {
	s := &p.workspaces
	if !s.importOpen {
		return
	}
	props := kit.DialogProps{Label: "Import repository dialog", DismissLocked: p.busy}
	props.Header = func() { kit.DialogHeader(c, "导入 Git 仓库", "", nil) }
	props.Footer = func() {
		kit.DialogFooter(c, func() {
			kit.Button(c, "取消", kit.ButtonProps{Key: "repository-cancel", Disabled: p.busy, OnClick: func() { s.importOpen = false }})
			kit.Button(c, "导入", kit.ButtonProps{Key: "repository-confirm", Kind: kit.Primary, Busy: p.busy, Disabled: s.importPath == "", OnClick: p.confirmWorkspaceDeveloperImport}).Label("Import repository")
		})
	}
	kit.Dialog(c.Key("repository-import"), &s.importOpen, props, func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			input := workspaceControlInput(c, "repository-path", &s.importPath).Label("Repository path").Placeholder("Git 仓库的绝对路径").Grow(1).MinWidth(0).Disabled(p.busy).Bind(&s.importInput)
			input.OnSubmit(p.confirmWorkspaceDeveloperImport)
			if s.importFocus {
				s.importInput.Focus(c)
				s.importFocus = false
			}
			if p.window != nil {
				workspaceControlIconButton(c, "repository-browse", "选择文件夹…", "folder", "secondary", p.busy).Label("Browse repository folder").OnClick(func() {
					if p.busy || p.window == nil {
						return
					}
					p.busy = true
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: p.window, Title: "选择 Git 仓库文件夹", Directory: true})
						p.dispatch(func() {
							p.busy = false
							if err != nil {
								s.importProblem = err.Error()
								return
							}
							if len(paths) > 0 && paths[0] != "" {
								s.importPath = paths[0]
								s.importProblem = ""
							}
						})
					}()
				})
			}
		})
		if s.importProblem != "" {
			ui.Text(c, s.importProblem).Role(ui.RoleStatus).Label("Repository import problem").FontSize(workspaceFontCaption).TextColor(c.Theme().Danger)
		}
	})
}
