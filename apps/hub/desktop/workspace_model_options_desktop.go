// INPUT: Canonical model-option fields and session/branch-bound committed preference observations.
// OUTPUT: Revision-safe session facts, preserved row drafts and explicit session/default scope editing.
// POS: [L7 Hub UI] Unsupported Context/vision editing stays disabled; browsing never selects or sends.
//go:build desktop

package hubdesktop

import (
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceModelOptionsState struct {
	key, effort               string
	open, effortDirty, vision bool
	sequence                  uint64
}

// Kept apart from the advanced settings editor: observing a committed option
// must never replace a user's unrelated, unsaved configuration fields.
type workspaceSessionModelOptionsState struct {
	sessionID, branchID, problem string
	value                        hub.SessionModelOptionsSnapshot
	ready                        bool
	epoch                        uint64
}

func (p *NativePage) workspaceSessionModelOptionsProblem() string {
	if p.selected == "" {
		return ""
	}
	v := &p.sessionModelOptions
	if v.ready && v.sessionID == p.selected && p.detail.Session.ID == p.selected && v.branchID == p.detail.Session.ActiveBranchID {
		return ""
	}
	if v.problem != "" {
		return "会话参数读取失败：" + v.problem
	}
	return "会话参数尚未就绪。"
}

func (p *NativePage) failWorkspaceSessionModelOptions(id string, generation, epoch uint64, problem string) {
	if p.selected != id || p.generation != generation || p.sessionModelOptions.epoch != epoch {
		return
	}
	p.sessionModelOptions.ready, p.sessionModelOptions.problem = false, problem
}

func (p *NativePage) acceptWorkspaceSessionModelOptions(id string, generation uint64, branch string, epoch uint64, owner string, value hub.SessionModelOptionsSnapshot) bool {
	v := &p.sessionModelOptions
	if p.selected != id || p.generation != generation || p.detail.Session.ID != id || p.detail.Session.ActiveBranchID != branch || v.epoch != epoch {
		return false
	}
	if owner != id {
		p.failWorkspaceSessionModelOptions(id, generation, epoch, "会话参数归属不匹配。")
		return false
	}
	if err := value.Validate(); err != nil {
		p.failWorkspaceSessionModelOptions(id, generation, epoch, err.Error())
		return false
	}
	if v.sessionID == id && v.value.Revision > value.Revision {
		return false
	}
	v.sessionID, v.branchID, v.value, v.ready, v.problem = id, branch, value.Clone(), true, ""
	return true
}

// Keep the options beside the entire picker. When neither side holds the
// canonical width, use the larger outside strip rather than cover model rows.
func workspaceModelOptionsWidth(viewWidth float32, picker ui.Rect) (float32, bool) {
	left := max(0, picker.X-16)
	right := max(0, viewWidth-picker.X-picker.W-16)
	if left >= 300 {
		return 300, true
	}
	if right >= 300 {
		return 300, false
	}
	if left >= right {
		return left, true
	}
	return right, false
}

func (p *NativePage) buildWorkspaceModelOptions(c *ui.Context, anchor ui.Element, row *workspaceModelRow) {
	s := &p.composer.modelPicker
	v := &s.inlineOptions
	open := s.config == row.key
	if !open {
		if s.config == "" || v.key == row.key {
			v.open = false
		}
		return
	}
	if !v.open || v.key != row.key || v.sequence != s.sequence {
		*v = workspaceModelOptionsState{key: row.key, open: true, sequence: s.sequence}
		if p.Service.Connections != nil {
			for _, connection := range p.Service.Connections.Snapshot() {
				for _, model := range connection.Models {
					if hub.ModelPreferenceKey(connection.Target(model)) == hub.ModelPreferenceKey(row.routes[0]) {
						v.vision = model.ImageCapable
					}
				}
			}
		}
	}
	if !v.effortDirty {
		v.effort = ""
		if p.workspaceSessionModelOptionsProblem() == "" {
			v.effort = p.workspaceTargetOptions(row.routes[0]).Generation.ReasoningEffort
		}
	}
	picker := c.Resolve(s.optionsPanel)
	if !picker.Valid() {
		return
	}
	width, height := c.Size()
	panelWidth, left := workspaceModelOptionsWidth(width, picker.Bounds())
	t := c.Theme()
	kit.Popover(c.Key("options"), anchor, &open, kit.PopoverProps{Label: "Model options", Width: panelWidth, Configure: func(panel ui.Element) {
		panel.MinWidth(0).MaxHeight(height - theme.Space2).Padding(theme.Space4)
		if left {
			panel.AttachTo(picker, ui.AnchorTopLeft, ui.AnchorTopRight).Margin(0, theme.Space3, 0, 0)
		} else {
			panel.AttachTo(picker, ui.AnchorTopRight, ui.AnchorTopLeft).Margin(0, 0, 0, theme.Space3)
		}
	}}, func() {
		ui.ScrollBoth(c.Key("contents")).Label("Model options contents").FillWidth().MinWidth(0).
			MaxHeight(max(0, height-theme.Space2-2*theme.Space4)).Padding(0).Children(func() {
			ui.Column(c.Key("canonical-fields")).Width(268).Gap(16).Children(func() {
				ui.Row(c.Key("header")).Label("Model options header").FillWidth().MinWidth(0).Height(32).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, row.name).Label("Model options name").Grow(1).MinWidth(0).FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5).SingleLine()
					favorite := workspaceComposerIconButton(c.Key("favorite"), "star", "Favorite model in options: "+row.model, "收藏模型", workspaceIconControlSize).
						Checked(row.favorite).Disabled(s.saving || p.Service.Connections == nil).
						OnClick(func() { p.toggleWorkspaceModelFavorite(row.routes[0]) })
					if row.favorite {
						favorite.TextColor(t.Accent)
					}
				})
				ui.Text(c, row.source).Label("Model options source").FillWidth().MinWidth(0).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
				p.buildWorkspaceModelAgentField(c, row)
				effortTitle := "思考程度"
				if v.effort != "" && v.effort != "low" && v.effort != "medium" && v.effort != "high" {
					effortTitle += " · " + v.effort
				}
				ui.Text(c, effortTitle).Label("Model options effort title").FillWidth().FontSize(workspaceFontBody).LineHeight(1.5)
				generation := false
				if row.chosen >= 0 && row.chosen < len(row.routes) {
					generation = p.workspaceModelConfig(row.routes[row.chosen].EngineID).SupportsGeneration
				}
				optionsProblem := p.workspaceSessionModelOptionsProblem()
				effort := ui.Row(c.Key("effort")).Label("Model effort segments").Height(36).Padding(4).Gap(4).AlignSelf(ui.Start).
					AlignItems(ui.Center).Radius(8).Background(workspacePalette(c).subtle).FocusGroup(ui.Horizontal)
				if generation && optionsProblem != "" {
					effort.Focusable().Description(optionsProblem).Tooltip(optionsProblem)
				}
				effort.Children(func() {
					for _, choice := range []struct{ value, label string }{{"", "默认"}, {"low", "低"}, {"medium", "中"}, {"high", "高"}} {
						selected := v.effort == choice.value
						button := ui.ButtonBase(c.Key(choice.label)).Label("Model effort: "+choice.label).Role(ui.RoleRadio).Checked(selected).
							Height(workspaceIconControlSize).Padding(0, 8).Radius(8).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).
							Disabled(!generation || s.saving || p.Service.Connections == nil || optionsProblem != "").
							OnClick(func() { v.effort, v.effortDirty = choice.value, true })
						color := t.Text
						if selected {
							button.Background(t.Surface)
							color = t.Accent
						}
						button.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
							if button.FocusVisible() {
								painter.Stroke(bounds, t.Accent, 8, 2)
							} else if selected {
								painter.Stroke(bounds, t.Border, 8, 1)
							}
						}).Children(func() {
							ui.Text(c, choice.label).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(color).SingleLine()
						})
					}
				})
				ui.Column(c.Key("context")).Label("Model context field").FillWidth().Gap(8).Children(func() {
					ui.Text(c, "Context 上限 · token").FontSize(workspaceFontBody).LineHeight(1.5)
					unknown := "未声明"
					workspaceControlInput(c, "limit", &unknown).Label("Model context limit").FillWidth().Disabled(true)
				})
				ui.Row(c.Key("vision")).Label("Model vision setting").FillWidth().Height(40).Padding(8, 0).Gap(8).AlignItems(ui.Center).
					Tooltip("只展示模型连接已声明的视觉能力。此处不可修改。").Children(func() {
					ui.Text(c, "视觉输入").FontSize(workspaceFontBody).LineHeight(1.5).Grow(1)
					workspaceControlSwitch(c, "switch", &v.vision, true).Label("Model vision input")
				})
				scope, description := "模型默认", "保存后下一轮生效。"
				if p.selected != "" {
					scope, description = "当前会话", "可在模型设置中切换至模型默认。"
				}
				settingsHint := scope + " · " + description
				workspaceControlIconButton(c, "model-settings", "模型设置", "sliders-horizontal", "ghost", s.saving || row.chosen < 0 || p.Service.Connections == nil).
					Label("Edit model defaults: " + row.model).Tooltip(settingsHint).
					FillWidth().OnClick(func() {
					p.openWorkspaceModelOptionScope(row.routes[row.chosen], scope)
					if v.effortDirty {
						if scope == "当前会话" {
							s.defaults.pendingEffort, s.defaults.hasPendingEffort = v.effort, true
						} else {
							s.defaults.effort = v.effort
						}
					}
					s.config = ""
				})
				if p.sessionModelOptions.problem != "" && optionsProblem != "" {
					workspaceControlButton(c, "retry-session-options", "重新加载会话参数", "secondary", p.polling || p.busy).Label("Reload observed session model options").
						FillWidth().Description(optionsProblem).Tooltip(optionsProblem).OnClick(p.loadTail)
				}
			})
		})
	})
	if !open && s.config == row.key {
		s.config, v.open = "", false
	}
}

func (p *NativePage) buildWorkspaceModelAgentField(c *ui.Context, row *workspaceModelRow) {
	s := &p.composer.modelPicker
	ui.Column(c.Key("agent-field")).Label("Model Agent field").FillWidth().Gap(8).Children(func() {
		ui.Text(c, "Agent").FontSize(workspaceFontBody).LineHeight(1.5)
		options := make([]kit.Option[string], len(row.routes))
		for i, route := range row.routes {
			options[i] = kit.Option[string]{Value: hub.RouteKey(route), Label: strings.ToUpper(route.EngineID)}
		}
		selected := ""
		if row.chosen >= 0 {
			selected = options[row.chosen].Value
		}
		kit.Select(c, &selected, options, kit.SelectProps{
			Key: "agent-select", Label: "Model Agent", Placeholder: "选择 Agent", Disabled: s.saving, PopupMaxHeight: 216,
		}).FillWidth().OnChange(func() {
			for i, option := range options {
				if option.Value == selected {
					row.chosen = i
					return
				}
			}
		})
	})
}
