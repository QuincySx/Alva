//go:build desktop

package hubdesktop

import (
	"fmt"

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
		*v = workspaceModelOptionsState{key: row.key, open: true, sequence: s.sequence, vision: row.imageCapable}
	}
	chosenTarget := row.routes[0]
	if row.chosen >= 0 && row.chosen < len(row.routes) {
		chosenTarget = row.routes[row.chosen]
	}
	if !v.effortDirty {
		v.effort = ""
		if p.workspaceSessionModelOptionsProblem() == "" {
			v.effort = p.workspaceTargetOptions(chosenTarget).Generation.ReasoningEffort
		}
	}
	picker := c.Resolve(s.optionsPanel)
	if !picker.Valid() {
		return
	}
	width, height := c.Size()
	panelWidth, left := workspaceModelOptionsWidth(width, picker.Bounds())
	t := c.Theme()
	kit.Popover(c.Key("options"), picker, &open, kit.PopoverProps{Label: "Model options", Width: panelWidth, Configure: func(panel ui.Element) {
		panel.Bind(&s.hoverOptionsPanel).MinWidth(0).MaxHeight(height - theme.Space2).Padding(theme.Space4)
		if left {
			panel.AttachTo(picker, ui.AnchorTopLeft, ui.AnchorTopRight).Margin(0, theme.Space3, 0, 0)
		} else {
			panel.AttachTo(picker, ui.AnchorTopRight, ui.AnchorTopLeft).Margin(0, 0, 0, theme.Space3)
		}
	}}, func() {
		ui.ScrollBoth(c.Key("contents")).Label("Model options contents").FillWidth().MinWidth(0).
			MaxHeight(max(0, height-theme.Space2-2*theme.Space4)).Padding(0).Children(func() {
			contentWidth := max(180, min(268, panelWidth-2*theme.Space4))
			ui.Column(c.Key("canonical-fields")).Width(contentWidth).Gap(14).Children(func() {
				ui.Column(c.Key("header-group")).FillWidth().Gap(2).Children(func() {
					ui.Row(c.Key("header")).Label("Model options header").FillWidth().MinWidth(0).Height(28).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, row.name).Label("Model options name").Grow(1).MinWidth(0).FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.4).SingleLine().TruncateMiddle()
						favorite := workspaceComposerIconButton(c.Key("favorite"), "star", "Favorite model in options: "+row.model, "收藏模型", workspaceIconControlSize).
							Checked(row.favorite).Disabled(s.saving || p.api().Connections() == nil).
							OnClick(func() { p.toggleWorkspaceModelFavorite(row.routes[0]) })
						if row.favorite {
							favorite.TextColor(t.Accent)
						}
					})
					ui.Text(c, row.source).Label("Model options source").FillWidth().MinWidth(0).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).SingleLine()
				})
				p.buildWorkspaceModelAgentField(c, row)
				ui.Column(c.Key("effort-field")).FillWidth().Gap(6).Children(func() {
					effortTitle := "思考强度"
					if v.effort != "" && v.effort != "low" && v.effort != "medium" && v.effort != "high" {
						effortTitle += " · " + composerReasoningEffortTag(v.effort)
					}
					effortSupported := p.workspaceModelConfig(chosenTarget.EngineID).ReasoningEffortSupported()
					optionsProblem := p.workspaceSessionModelOptionsProblem()
					scope := "模型默认"
					if p.selected != "" {
						scope = "当前会话"
					}
					if !effortSupported {
						scope = "不支持"
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, effortTitle).Label("Model options effort title").Grow(1).MinWidth(0).FontSize(workspaceFontCaption).FontWeight(600).TextColor(t.TextMuted).LineHeight(1.4)
						ui.Text(c, scope).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
					})
					effort := ui.Row(c.Key("effort")).Label("Model effort segments").Height(34).Padding(3).Gap(2).FillWidth().
						AlignItems(ui.Center).Radius(9).Background(workspacePalette(c).subtle).FocusGroup(ui.Horizontal)
					effort.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
						painter.Stroke(bounds, t.Border.Alpha(.6), 9, 1)
					})
					if effortSupported && optionsProblem != "" {
						effort.Focusable().Description(optionsProblem).Tooltip(optionsProblem)
					}
					effort.Children(func() {
						for _, choice := range []struct{ value, label string }{{"", "默认"}, {"low", "低"}, {"medium", "中"}, {"high", "高"}} {
							choiceVal := choice.value
							selected := v.effort == choiceVal
							button := ui.ButtonBase(c.Key(choice.label)).Label("Model effort: " + choice.label).Role(ui.RoleRadio).Checked(selected).
								Height(workspaceIconControlSize).Grow(1).Basis(0).Radius(7).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).
								Disabled(s.saving || !effortSupported || p.api().Connections() == nil || optionsProblem != "").
								OnClick(func() {
									if s.saving || selected {
										return
									}
									v.effort, v.effortDirty = choiceVal, true
									p.saveWorkspaceInlineEffort(chosenTarget, choiceVal)
								})
							color := t.TextMuted
							weight := 400
							if selected {
								button.Background(t.Surface)
								if !t.Dark {
									button.Shadow(0, 1, 2, 0, ui.Color{R: 0x20, G: 0x26, B: 0x35, A: 0x12})
								}
								color = t.Text
								weight = 600
							} else if button.Hovered() {
								color = t.Text
							}
							button.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
								if button.FocusVisible() {
									paintWorkspaceInputStroke(painter, bounds, 7, t, t.Border, true, false)
								} else if selected {
									painter.Stroke(bounds, t.Border.Alpha(.85), 7, 1)
								}
							}).Children(func() {
								ui.Text(c, choice.label).FontSize(workspaceFontBody).FontWeight(weight).LineHeight(1.5).TextColor(color).SingleLine()
							})
						}
					})
				})
				priceBadge := formatModelPriceCompact(row.promptPrice, row.completionPrice)
				if row.imageCapable || row.contextWindow > 0 || priceBadge != "" || row.zdr {
					ui.Row(c.Key("capabilities")).Label("Model capabilities").FillWidth().Wrap().Gap(6).Children(func() {
						if row.contextWindow > 0 {
							modelCapabilityBadge(c, "ctx", formatContextWindowCompact(row.contextWindow))
						}
						if row.imageCapable {
							modelCapabilityBadge(c, "vision", "视觉输入")
						}
						if priceBadge != "" {
							modelCapabilityBadge(c, "price", priceBadge)
						}
						if row.zdr {
							modelCapabilityBadgeColored(c, "zdr", "ZDR 零数据保留", t.Success)
						}
					})
				}
				scope, description := "模型默认", "保存后下一轮生效。"
				if p.selected != "" {
					scope, description = "当前会话", "可在模型设置中切换至模型默认。"
				}
				settingsHint := scope + " · " + description
				kit.Divider(c, false)
				workspaceControlIconButton(c, "model-settings", "更多设置…", "sliders-horizontal", "ghost", s.saving || row.chosen < 0 || p.api().Connections() == nil).
					Label("Edit model defaults: " + row.model).Tooltip(settingsHint).
					FillWidth().OnClick(func() {
					p.composer.closePopovers()
					p.openWorkspaceModelOptionScope(chosenTarget, scope)
					if v.effortDirty {
						if scope == "当前会话" {
							s.defaults.pendingEffort, s.defaults.hasPendingEffort = v.effort, true
						} else {
							s.defaults.effort = v.effort
						}
					}
					s.config = ""
				})
				if p.sessionModelOptions.problem != "" && p.workspaceSessionModelOptionsProblem() != "" {
					optionsProblem := p.workspaceSessionModelOptionsProblem()
					workspaceRetry(c, "retry-session-options", "重新加载会话参数", p.polling || p.busy, p.loadTail).Label("Reload observed session model options").
						FillWidth().Description(optionsProblem).Tooltip(optionsProblem)
				}
			})
		})
	})
	if !open && s.config == row.key {
		s.config, v.open = "", false
		s.hover.reset()
	}
}

func modelCapabilityBadge(c *ui.Context, key, text string) {
	modelCapabilityBadgeColored(c, key, text, c.Theme().TextMuted)
}

func modelCapabilityBadgeColored(c *ui.Context, key, text string, color ui.Color) {
	ui.Row(c.Key("cap-"+key)).Height(24).Padding(0, 8).Radius(theme.RadiusPill).Background(workspacePalette(c).subtle).AlignItems(ui.Center).Children(func() {
		ui.Text(c, text).FontSize(workspaceFontCaption).TextColor(color).SingleLine()
	})
}

func formatContextWindowCompact(tokens int) string {
	if tokens >= 1000000 {
		return fmt.Sprintf("%.1fM 上下文", float64(tokens)/1000000)
	}
	if tokens >= 1000 {
		return fmt.Sprintf("%dK 上下文", tokens/1000)
	}
	return fmt.Sprintf("%d 上下文", tokens)
}

func (p *NativePage) saveWorkspaceInlineEffort(target hub.Target, effort string) {
	s := &p.composer.modelPicker
	if s.saving || p.api().Connections() == nil {
		return
	}
	if problem := p.workspaceSessionModelOptionsProblem(); problem != "" {
		s.problem = problem
		s.inlineOptions.effortDirty = false
		return
	}
	if p.selected != "" {
		options := p.workspaceTargetOptions(target)
		options.Generation.ReasoningEffort = effort
		if err := options.ValidateTarget(target); err != nil {
			s.problem = err.Error()
			return
		}
		edit := hub.SessionModelOptionsUpdate{
			SessionID:        p.selected,
			BranchID:         p.detail.Session.ActiveBranchID,
			Target:           target,
			ExpectedRevision: p.sessionModelOptions.value.Revision,
			Options:          &options,
		}
		s.saving, s.problem = true, ""
		generation, optionsEpoch := p.generation, p.sessionModelOptions.epoch
		go func() {
			value, err := p.api().SaveSessionModelOptions(p.ctx, edit)
			p.dispatch(func() {
				s.saving = false
				s.inlineOptions.effortDirty = false
				if p.selected != edit.SessionID || p.generation != generation || p.detail.Session.ActiveBranchID != edit.BranchID {
					return
				}
				if err != nil {
					s.problem = err.Error()
					return
				}
				if p.acceptWorkspaceSessionModelOptions(edit.SessionID, generation, edit.BranchID, optionsEpoch, edit.SessionID, value) {
					p.sessionModelOptions.epoch++
				}
			})
		}()
		return
	}
	pref := p.api().Connections().ModelPreference(target)
	pref.Options.Generation.ReasoningEffort = effort
	if err := pref.Options.ValidateTarget(target); err != nil {
		s.problem = err.Error()
		return
	}
	p.saveWorkspaceModelPreference(target, pref, false)
	s.inlineOptions.effortDirty = false
}

func (p *NativePage) buildWorkspaceModelAgentField(c *ui.Context, row *workspaceModelRow) {
	s := &p.composer.modelPicker
	t := c.Theme()
	ui.Column(c.Key("agent-field")).Label("Model Agent field").FillWidth().Gap(6).Children(func() {
		ui.Text(c, "执行器").FontSize(workspaceFontCaption).FontWeight(600).TextColor(t.TextMuted).LineHeight(1.4)
		ui.Column(c.Key("executors")).Label("Model Agent").FillWidth().Gap(2).Children(func() {
			for i, route := range row.routes {
				idx := i
				r := route
				selected := row.chosen == idx
				name := hub.LocalEngineShortName(r.EngineID)
				iconName := "cpu"
				if r.EngineID != "alva" {
					iconName = workspaceBrandIconName(hub.LocalEngineBrand(r.EngineID), "terminal")
				}
				choice := ui.ButtonBase(c.Key(fmt.Sprintf("exec-%d-%s", idx, r.EngineID))).Label("Use executor: "+name).Role(ui.RoleRadio).Checked(selected).
					FillWidth().Height(30).Padding(0, 8).Gap(7).Radius(7).AlignItems(ui.Center).Disabled(s.saving || p.workspacePickerBlocked()).
					OnClick(func() {
						if s.saving || selected || p.workspacePickerBlocked() {
							return
						}
						if problem := p.workspaceGoalTargetProblem(r); problem != "" {
							s.problem = problem
							return
						}
						if p.workspaceTargetOptions(r).ValidateTarget(r) != nil {
							s.problem = "请先调整与此执行器不兼容的模型参数。"
							return
						}
						row.chosen = idx
						s.inlineOptions.effortDirty = false
						if p.api().Connections() != nil {
							pref := p.api().Connections().ModelPreference(r)
							if pref.PreferredEngine != r.EngineID {
								pref.PreferredEngine = r.EngineID
								p.saveWorkspaceModelPreference(r, pref, false)
							}
						}
						// If this model is already active, switch immediately to the new executor.
						current := p.workspaceComposerTarget()
						if workspaceModelIdentity(current) == row.key && hub.RouteKey(current) != hub.RouteKey(r) {
							if p.selected == "" {
								p.composer.target = r
								p.composer.context = p.pane + "\x00" + p.workspace + "\x00" + p.selected + "\x00" + p.detail.Session.ActiveBranchID + "\x00" + hub.RouteKey(r)
								p.markWorkspaceDraftEdited()
							} else {
								p.switchBranch(r)
							}
						}
					})
				if selected {
					choice.Background(workspacePalette(c).selection).TextColor(t.Accent)
				} else if choice.Hovered() || choice.FocusVisible() {
					choice.Background(workspacePalette(c).subtle).TextColor(t.Text)
				} else {
					choice.Background(t.Surface).TextColor(t.Text)
				}
				choice.Children(func() {
					ui.Icon(c, workspaceIcon(iconName)).Size(14, 14).Shrink(0)
					ui.Text(c, name).FontSize(workspaceFontBody).Grow(1).MinWidth(0).SingleLine()
					if selected {
						ui.Icon(c, workspaceIcon("check")).Size(14, 14).TextColor(t.Accent)
					}
				})
			}
		})
	})
}
