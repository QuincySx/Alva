//go:build desktop

package hubdesktop

import (
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks"
	"github.com/QuincySx/Alva/apps/hub/product"

	controls "github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const actionPanel = "plugin:actions"

type actionSelection struct {
	binding            workspaceTranscriptBinding
	row, source, value string
}

func (p *NativePage) stageAction(binding workspaceTranscriptBinding, text string) {
	if p.transcriptBinding() != binding || binding.session == "" || binding.child != "" || p.busy || p.workspaces.loading || text == "" {
		return
	}
	next, ok := mergeWorkspaceDraftText(p.model.Draft, text)
	if !ok {
		p.problem = "草稿过长，请先缩短内容"
		return
	}
	p.model.Draft = next
	p.markWorkspaceDraftEdited()
	p.composer.editor.Focus()
}

func (p *NativePage) actionPlugin() MiddlePlugin {
	var scope MiddleDocumentScope
	var showSource map[string]bool
	return MiddlePlugin{ID: "middle.actions", Name: "交互操作", Category: UIPluginDynamic, Surfaces: MiddleSurfaceTranscript,
		Scope: func(s MiddleDocumentScope) func() { prev := scope; scope = s; return func() { scope = prev } },
		Reset: func() { p.actionChoice = actionSelection{}; showSource = nil },
		Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"alva-ui": func(c *ui.Context, v *markdown.CodeBlockView) {
			b := p.transcriptBlocks[scope.RowID]
			if scope.Streaming && scope.ChildID == "" && b.Kind == product.BlockKindReply && b.Status == product.BlockStatusRunning && !b.Truncated {
				if sheet, ok := hub.PreviewActionSheet(scope.Text); ok {
					p.buildActionSheet(c, sheet, scope.RowID, false)
				} else {
					ui.Text(c, "…").TextColor(c.Theme().TextMuted)
				}
				return
			}
			if v.Open || len(v.Code()) > 2049 || scope.Streaming || scope.ChildID != "" || b.Kind != product.BlockKindReply || b.Status != product.BlockStatusCompleted || b.Truncated {
				markdown.DefaultCodeBlock(c, v)
				return
			}
			lastBody, hasFence := hub.LastActionSheetFence(scope.Text)
			codeBody := strings.TrimSuffix(strings.ReplaceAll(v.Code(), "\r\n", "\n"), "\n")
			if !hasFence || lastBody != codeBody {
				markdown.DefaultCodeBlock(c, v)
				return
			}
			sheet, ok := hub.ParseActionSheet(lastBody)
			if !ok {
				markdown.DefaultCodeBlock(c, v)
				return
			}
			rowKey := scope.SessionID + "\x00" + scope.BranchID + "\x00" + scope.RowID
			setSource := func(raw bool) {
				if showSource == nil {
					showSource = make(map[string]bool)
				}
				showSource[rowKey] = raw
			}
			if showSource[rowKey] {
				ui.Column(c.Key("alva-ui-source-"+rowKey)).FillWidth().MinWidth(0).Gap(6).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
						ui.Text(c, sheet.Title).Bold().Shrink(1).MinWidth(0).Wrap()
						ui.Spacer(c)
						blocks.SourceCapsule(c, blocks.SourceCapsuleProps{
							Key:          "alva-ui-capsule",
							RenderedText: "视图",
							SourceText:   "源码",
							RenderedName: "Show rendered alva-ui card",
							SourceName:   "Show alva-ui source",
							ShowingRaw:   true,
							OnSelect:     setSource,
						})
					})
					markdown.DefaultCodeBlock(c, v)
				})
				return
			}
			p.buildActionSheetWithToggle(c, sheet, scope.RowID, false, setSource)
		}}}
}

func (p *NativePage) currentSheet(bind workspaceTranscriptBinding, row, source string) bool {
	return bind == p.transcriptBinding() && !p.disabled["middle.actions"] && p.transcriptBlocks[row].Text == source && p.isLatestVisualReply(htmlBlockKey{session: bind.session, branch: bind.branch, row: row})
}
func (p *NativePage) savedActions() []string {
	if prefs := p.api().Preferences(); prefs != nil {
		return prefs.Snapshot().SavedActions.Labels()
	}
	return nil
}
func draftButton(c *ui.Context, key, label string, disabled bool, click func()) ui.Element {
	return controls.Button(c, label, controls.ButtonProps{Key: key, Disabled: disabled, Tooltip: "填入输入框 · " + label, OnClick: click}).MinWidth(0).MaxWidthPercent(100).Shrink(1)
}

func (p *NativePage) buildActionSheet(c *ui.Context, s hub.ActionSheet, row string, panel bool) {
	p.buildActionSheetWithToggle(c, s, row, panel, nil)
}

func (p *NativePage) buildActionSheetWithToggle(c *ui.Context, s hub.ActionSheet, row string, panel bool, setSource func(bool)) {
	bind := p.transcriptBinding()
	source := p.transcriptBlocks[row].Text
	active := p.currentSheet(bind, row, source)
	current := func() bool {
		return p.currentSheet(bind, row, source) && (!panel || !p.resourcePanels.unavailable(actionPanel))
	}
	choice := ""
	if a := p.actionChoice; a.binding == bind && a.row == row && a.source == source {
		choice = a.value
	}
	card := ui.Column(c).FillWidth().MinWidth(0).Gap(theme.Space2)
	if !panel {
		edge := c.Theme().Border.Alpha(.75)
		card.Padding(12, 16).Radius(12).Background(workspacePalette(c).subtle).
			DrawOver(func(pt *ui.Painter, r ui.Rect) { pt.Stroke(r, edge, 12, 1) })
	}
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			ui.Text(c, s.Title).Bold().Shrink(1).MinWidth(0).Wrap()
			if active && panel {
				ui.Spacer(c)
				if kit, ok := hub.ParseActionKit(s.Title + "|" + strings.Join(s.Actions, "|")); ok {
					p.offerActionKit(c, kit, bind, row, source)
				}
			}
			if !panel && (setSource != nil || (active && !p.resourcePanels.unavailable(actionPanel))) {
				ui.Spacer(c)
				if setSource != nil {
					blocks.SourceCapsule(c, blocks.SourceCapsuleProps{
						Key:          "alva-ui-capsule",
						RenderedText: "视图",
						SourceText:   "源码",
						RenderedName: "Show rendered alva-ui card",
						SourceName:   "Show alva-ui source",
						ShowingRaw:   false,
						OnSelect:     setSource,
					})
				}
				if active && !p.resourcePanels.unavailable(actionPanel) {
					controls.IconButton(c, icon.Panel, "在资料栏打开", controls.IconButtonProps{Key: "actions-panel", OnClick: func() {
						if current() && !p.resourcePanels.unavailable(actionPanel) {
							p.openWorkspaceResource(hub.WorkspaceTab{Kind: actionPanel, Title: "快捷操作", BranchID: bind.branch, URI: s.ID})
						}
					}})
				}
			}
		})
		for _, f := range s.Facts {
			ui.Row(c).FillWidth().Gap(theme.Space3).Children(func() {
				ui.Text(c, f[0]).Width(104).TextColor(c.Theme().TextMuted).FontSize(workspaceFontBody).MinWidth(0).Shrink(1).Wrap()
				ui.Text(c, f[1]).FontSize(workspaceFontBody).MinWidth(0).Shrink(1).Wrap()
			})
		}
		if !active {
			if len(s.Actions) == 0 {
				return
			}
			ui.Text(c, strings.Join(append(slices.Clone(s.Options), s.Actions...), " · ")).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).Wrap()
			return
		}
		if len(s.Options) > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space3).Wrap().Children(func() {
				ui.Text(c, s.Choice).Width(104).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted).Wrap()
				controls.RadioGroup(c.Key("choice"), s.Choice, true, func() {
					for _, v := range s.Options {
						controls.Radio(c, &choice, v, v, controls.RadioProps{Key: "opt:" + v}).Label("选择" + s.Choice + " · " + v).MaxWidthPercent(100).OnChange(func() {
							if current() {
								p.actionChoice = actionSelection{bind, row, source, v}
							}
						})
					}
				}).Wrap().MinWidth(0).MaxWidthPercent(100).Gap(theme.Space3)
			})
		}
		actions := ui.Row(c).FillWidth().Gap(theme.Space2)
		if panel {
			actions.Column()
		} else {
			actions.Wrap()
		}
		actions.Children(func() {
			for _, label := range s.Actions {
				r := ui.Row(c.Key("ask:" + label)).AlignItems(ui.Center).Gap(theme.Space1).MinWidth(0).MaxWidthPercent(100)
				if panel {
					r.FillWidth()
				}
				r.Children(func() {
					b := draftButton(c, "ask", label, p.busy || s.Choice != "" && choice == "", func() {
						if !current() {
							return
						}
						text := label
						if s.Choice != "" {
							if choice == "" || choice != p.actionChoice.value {
								return
							}
							text += " · " + s.Choice + "：" + choice
						}
						p.stageAction(bind, text)
					})
					if panel {
						b.Grow(1)
						if !slices.Contains(p.savedActions(), label) {
							p.actionBookmark(c, label, false, current)
						}
					}
				})
			}
		})
	})
}

func (p *NativePage) actionBookmark(c *ui.Context, label string, saved bool, current func() bool) {
	title := "收藏操作 · " + label
	if saved {
		title = "移除收藏 · " + label
	}
	controls.IconButton(c, icon.Star, title, controls.IconButtonProps{Key: "save", Selected: saved, Disabled: p.uiPluginSettings.saving, OnClick: func() {
		if current() && saved == slices.Contains(p.savedActions(), label) {
			if !saved && len(p.savedActions()) >= 12 {
				p.uiPluginSettings.problem = "最多收藏 12 个操作"
				return
			}
			p.savePanelPreference(hub.PreferenceUpdate{Action: &hub.ActionPreference{Label: label, Remove: saved}})
		}
	}})
}

func (p *NativePage) actionPanelPlugin() RightPanelPlugin {
	return RightPanelPlugin{ID: "right.actions", Name: "快捷操作", Entries: []RightPanelEntry{{Kind: actionPanel, Title: "快捷操作", Icon: icon.Agent, Available: p.actionPanelAvailable}},
		Views: []RightPanelView{{Kind: actionPanel, Icon: "message-square", Load: func(*hub.WorkspaceTab) {}, Build: p.buildActionPanel}}}
}

// Do not add an empty launcher entry to every workspace.
func (p *NativePage) actionPanelAvailable() bool {
	if p.pinnedPanels().Contains(actionPanel) || len(p.savedActions()) > 0 {
		return true
	}
	_, _, ok := p.latestActionSheet()
	return ok
}

func (p *NativePage) latestActionSheet() (hub.ActionSheet, string, bool) {
	if !p.disabled["middle.actions"] {
		for i := len(p.model.Messages) - 1; i >= 0; i-- {
			row := p.model.Messages[i].ID
			b := p.transcriptBlocks[row]
			if b.Kind == product.BlockKindUser {
				break
			}
			if b.Kind != product.BlockKindReply {
				continue
			}
			if b.Status == product.BlockStatusRunning && !b.Truncated && !p.transcript.MoreAfter() {
				s, ok := hub.PreviewActionSheet(b.Text)
				return s, row, ok
			}
			s, ok := hub.ReplyActionSheet(b.Text)
			return s, row, ok && p.currentSheet(p.transcriptBinding(), row, b.Text)
		}
	}
	return hub.ActionSheet{}, "", false
}
func (p *NativePage) buildActionPanel(c *ui.Context, tab *hub.WorkspaceTab) {
	bind := p.transcriptBinding()
	if bind.branch != tab.BranchID {
		return
	}
	ui.Scroll(c.Key(tab.ID)).Grow(1).FillWidth().MinHeight(0).Padding(12).Gap(12).Children(func() {
		s, row, ok := p.latestActionSheet()
		shown := ok && (tab.URI == "" || tab.URI == s.ID)
		if shown {
			p.buildActionSheet(c, s, row, true)

		}
		saved := p.savedActions()
		if len(saved) > 0 {
			ui.Text(c, "已收藏").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		} else if !shown {
			ui.Text(c, "暂无快捷操作").TextColor(c.Theme().TextMuted)
		}
		for _, label := range saved {
			ui.Row(c.Key(label)).Gap(theme.Space1).FillWidth().AlignItems(ui.Center).Children(func() {
				current := func() bool {
					return p.transcriptBinding() == bind && !p.resourcePanels.unavailable(actionPanel) && slices.Contains(p.savedActions(), label)
				}
				draftButton(c, "reuse", label, p.busy, func() {
					if current() {
						p.stageAction(bind, label)
					}
				}).Grow(1)
				p.actionBookmark(c, label, true, current)
			})
		}
		if msg := p.uiPluginSettings.problem; msg != "" {
			ui.Text(c, msg).TextColor(c.Theme().Danger).Wrap()
		}
	})
}

// The offline page can propose one visible label. Only a native click
// can insert it, and the ordinary composer still owns submission.
func (p *NativePage) buildVisualAction(c *ui.Context, key htmlBlockKey, label string) {
	if p.disabled["middle.actions"] || !hub.ValidActionLabel(label) {
		return
	}
	bind, epoch := p.transcriptBinding(), p.html.epoch
	draftButton(c, "widget-draft", label, p.busy, func() {
		h := p.html
		if !p.disabled["middle.actions"] && !p.disabled["middle.html"] && h.epoch == epoch && h.liveKey == key && h.state == htmlLive && h.offer == label && p.isLatestVisualReply(key) {
			p.stageAction(bind, label)
		}
	})
}

// A plugin is just the reviewed title and visible commands. Session facts,
// option values, JavaScript and access rights never enter the manifest.
func (p *NativePage) offerActionKit(c *ui.Context, kit hub.ActionKit, bind workspaceTranscriptBinding, row, source string) {
	kits := p.uiPluginSettings.installed
	for _, old := range kits {
		if old.Manifest == kit.Manifest {
			ui.Text(c, "已安装").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).Wrap()
			return
		}
		if old.Title == kit.Title {
			ui.Text(c, "已安装同名操作面板").TextColor(c.Theme().TextMuted)
			return
		}
	}
	controls.IconButton(c, icon.Plus, "安装为操作面板", controls.IconButtonProps{Key: "install-actions", Disabled: len(kits) >= 8 || p.uiPluginSettings.saving, Tooltip: "安装为操作面板 · 仅保留标题与操作文字，所有工作区可用", OnClick: func() {
		if p.currentSheet(bind, row, source) && !p.resourcePanels.unavailable(actionPanel) {
			p.changeActionKit(kit, false)
		}
	}})
}
func (p *NativePage) changeActionKit(kit hub.ActionKit, remove bool) {
	p.savePanelPreference(hub.PreferenceUpdate{Kit: &hub.KitUpdate{Manifest: kit.Manifest, Remove: remove}})
}
func (p *NativePage) syncActionKits(next hub.ActionKits) {
	v := &p.uiPluginSettings
	p.resourcePanels = slices.DeleteFunc(p.resourcePanels, func(panel workspacePanel) bool { return panel.generated })
	v.kits = next
	v.installed = next.List()
	for _, kit := range v.installed {
		title := "操作 · " + kit.Title
		plugin := RightPanelPlugin{ID: kit.PluginID, Name: title, Entries: []RightPanelEntry{{Kind: kit.Kind, Title: title, Icon: icon.Agent}}, Views: []RightPanelView{{Kind: kit.Kind, Icon: "message-square", Load: func(*hub.WorkspaceTab) {}, Build: func(c *ui.Context, tab *hub.WorkspaceTab) {
			bind := p.transcriptBinding()
			if tab.BranchID != bind.branch {
				return
			}
			ui.Scroll(c.Key(tab.ID)).FillWidth().Grow(1).MinHeight(0).Padding(12).Gap(theme.Space2).Children(func() {
				ui.Text(c, kit.Title).Bold().Wrap()
				for _, label := range kit.Actions {
					draftButton(c, "command:"+label, label, p.busy, func() {
						if !p.resourcePanels.unavailable(kit.Kind) {
							p.stageAction(bind, label)
						}
					}).FillWidth()
				}
			})
		}}}}
		if err := p.RegisterRightPanelPlugin(plugin); err != nil {
			v.problem = "操作面板注册失败：" + err.Error()
			continue
		}
		p.resourcePanels[len(p.resourcePanels)-1].generated = true
	}
}
