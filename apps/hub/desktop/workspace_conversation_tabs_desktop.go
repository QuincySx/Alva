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

func (p *NativePage) buildWorkspaceConversationTabs(c *ui.Context) {
	s := &p.workspaces
	ui.ScrollHorizontal(c.Key("conversation-tabs")).Label("Conversation tabs").Height(workspaceNavigationRowHeight).Grow(1).MinWidth(0).Children(func() {
		ui.Row(c).Height(workspaceNavigationRowHeight).Gap(4).Children(func() {
			for _, tab := range append([]hub.ConversationTab(nil), s.tabs.Tabs...) {
				if tab.Archived || tab.Unavailable {
					continue
				}
				tab := tab
				fill := workspacePalette(c).subtle
				if tab.ID == s.tabID {
					fill = c.Theme().Surface
				}
				ui.Row(c.Key(tab.ID)).MaxWidth(180).Shrink(0).Height(workspaceNavigationRowHeight).Padding(0, 8).Gap(8).Radius(8).Background(fill).AlignItems(ui.Center).Children(func() {
					color := c.Theme().TextMuted
					if tab.ID == s.tabID {
						color = c.Theme().Text
					}
					kit.Button(c, tab.Title, kit.ButtonProps{Key: "activate", Kind: kit.Ghost, Icon: icon.Chat, Disabled: p.busy || s.loading,
						OnClick: func() { p.selectWorkspaceConversationTab(tab.ID) }}).
						Label("Select conversation " + tab.ID).Tooltip(tab.Title).Role(ui.RoleTab).MinWidth(0).Grow(1).Shrink(1).Height(workspaceNavigationRowHeight).
						Padding(0).Gap(8).Justify(ui.Start).Selected(tab.ID == s.tabID).Background(fill).TextColor(color)
					kit.InlineAction(c, icon.Close, "Archive conversation "+tab.ID, kit.InlineActionProps{Key: "close", Tooltip: "关闭并归档 · " + tab.Title,
						Disabled: p.busy || s.loading, OnClick: func() { p.closeWorkspaceConversationTab(tab.ID) }}).Size(16, workspaceNavigationRowHeight)

				})
			}
			workspaceIconAction(c, "conversation-add", "New worktree conversation", "plus").Tooltip("新会话").Disabled(p.busy || s.loading).OnClick(p.newWorkspaceConversationTab)
		})
	})
	anchor := workspaceIconAction(c, "conversation-history", "Find worktree conversation", "chevron-down").Tooltip("全部会话与归档").Disabled(p.busy || s.loading).
		OnClick(func() { s.historyOpen = !s.historyOpen })
	p.buildWorkspaceConversationHistory(c, anchor)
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
				workspaceAction(c, tab.ID, label, icon, tab.ID == s.tabID).Height(workspaceNavigationRowHeight).Tooltip(tab.Title).
					Label("Restore conversation " + tab.ID).Disabled(p.busy || s.loading).OnClick(func() { s.historyOpen = false; p.selectWorkspaceConversationTab(tab.ID) })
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
