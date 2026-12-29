//go:build desktop

package hubdesktop

import (
	"errors"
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

const workspaceModelDetailWidth = 264

// Allow long connection names and model IDs to wrap inside the outside strip.
// Keep the complete value accessible even when the final line is ellipsized.
func modelDetailText(c *ui.Context, value string, size float32, weight, lines int) ui.Element {
	text := ui.Text(c, value).Description(value).FontSize(size).FontWeight(weight).MinWidth(0).MaxLines(lines).TruncateMiddle()
	if text.Hovered() {
		width, _ := c.MeasureText(0, ui.Span{Text: value, Font: c.Theme().Font, Size: size, Weight: weight})
		if width > text.Bounds().W {
			text.Tooltip(value)
		}
	}
	return text
}

// Keep the options beside the entire picker. When neither side holds the
// canonical width, use the larger outside strip rather than cover model rows.
func workspaceModelOptionsWidth(viewWidth float32, picker ui.Rect) (float32, bool) {
	left := max(0, picker.X-16)
	right := max(0, viewWidth-picker.X-picker.W-16)
	if left >= workspaceModelDetailWidth {
		return workspaceModelDetailWidth, true
	}
	if right >= workspaceModelDetailWidth {
		return workspaceModelDetailWidth, false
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
	// One subscription row can combine a configured ACP route and a newly
	// discovered Codex route. Only the chosen route determines editability.
	discovered := s.codex.candidate(chosenTarget)
	if !v.effortDirty {
		v.effort = ""
		if p.workspaceSessionModelOptionsProblem() == "" {
			v.effort = p.workspaceTargetOptions(chosenTarget).Generation.ReasoningEffort
			if discovered {
				if effort, ok := s.codex.efforts[hub.RouteKey(chosenTarget)]; ok {
					v.effort = effort
				}
			}
		}
	}
	picker := c.Resolve(s.optionsPanel)
	if !picker.Valid() {
		return
	}
	width, height := c.Size()
	panelWidth, left := workspaceModelOptionsWidth(width, picker.Bounds())
	t := c.Theme()
	palette := modelPickerPalette(c)
	kit.Popover(c.Key("options"), picker, &open, kit.PopoverProps{Label: "Model options", Width: panelWidth, Configure: func(panel ui.Element) {
		panel.Bind(&s.hoverOptionsPanel).MinWidth(0).MaxHeight(height - theme.Space2).Padding(theme.Space4).Background(palette.surface)
		panel.PointerPosition()
		if left {
			panel.AttachTo(picker, ui.AnchorTopLeft, ui.AnchorTopRight).Margin(0, theme.Space3, 0, 0)
		} else {
			panel.AttachTo(picker, ui.AnchorTopRight, ui.AnchorTopLeft).Margin(0, 0, 0, theme.Space3)
		}
	}}, func() {
		ui.ScrollBoth(c.Key("contents")).Label("Model options contents").FillWidth().MinWidth(0).
			MaxHeight(max(0, height-theme.Space2-2*theme.Space4)).Padding(0).Children(func() {
			contentWidth := max(164, panelWidth-2*theme.Space4)
			ui.Column(c.Key("canonical-fields")).Width(contentWidth).Gap(10).Children(func() {
				name := workspacePickerModelName(row)
				ui.Column(c.Key("header-group")).FillWidth().Gap(2).Children(func() {
					ui.Row(c.Key("header")).Label("Model options header").FillWidth().MinWidth(0).MinHeight(28).Gap(7).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, workspaceIcon(row.icon)).Size(16, 16).Shrink(0).TextColor(t.Text)
						modelDetailText(c, name, workspaceFontSubtitle, 600, 3).Label("Model options name").Grow(1)
						if discovered {
							return
						}
						favorite := workspaceComposerIconButton(c.Key("favorite"), "star", "Favorite model in options: "+row.model, "收藏模型", workspaceIconControlSize).
							Checked(row.favorite).Disabled(s.saving || p.api().Connections() == nil).
							OnClick(func() { p.toggleWorkspaceModelFavorite(chosenTarget) })
						if row.favorite {
							favorite.TextColor(palette.accent)
						}
					})
					if row.model != name && row.model != "engine-default" {
						modelDetailText(c, row.model, 12, 400, 2).Label("Model options ID").FillWidth().TextColor(t.TextMuted)
					}
				})
				kit.Divider(c, false)
				ui.Row(c.Key("source")).Label("Model options source").Description(row.source).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "来源").FontSize(12).TextColor(t.TextMuted).Shrink(0)
					modelDetailText(c, row.source, 12, 400, 2).Grow(1).TextAlign(ui.End)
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
						ui.Text(c, effortTitle).Label("Model options effort title").Grow(1).MinWidth(0).FontSize(12).TextColor(t.TextMuted).LineHeight(1.4)
						ui.Text(c, scope).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
					})
					effort := ui.Row(c.Key("effort")).Label("Model effort segments").Height(32).Padding(2).Gap(2).FillWidth().
						AlignItems(ui.Center).Radius(8).Background(palette.rail).FocusGroup(ui.Horizontal)
					if effortSupported && optionsProblem != "" {
						effort.Focusable().Description(optionsProblem).Tooltip(optionsProblem)
					}
					saving := s.saving || s.codex != nil && s.codex.saving
					effort.Children(func() {
						for _, choice := range []struct{ value, label string }{{"", "默认"}, {"low", "低"}, {"medium", "中"}, {"high", "高"}} {
							choiceVal := choice.value
							selected := v.effort == choiceVal
							button := ui.ButtonBase(c.Key(choice.label)).Label("Model effort: " + choice.label).Role(ui.RoleRadio).Checked(selected).
								Height(workspaceIconControlSize).Grow(1).Basis(0).Radius(7).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).
								Disabled(saving || !effortSupported || p.api().Connections() == nil || optionsProblem != "").
								OnClick(func() {
									if saving || selected {
										return
									}
									if discovered {
										s.codex.stageEffort(chosenTarget, choiceVal)
										return
									}
									v.effort, v.effortDirty = choiceVal, true
									p.saveWorkspaceInlineEffort(chosenTarget, choiceVal)
								})
							if discovered && effortSupported {
								button.Tooltip("选用模型时保存到" + scope)
							}
							color := t.TextMuted
							weight := 400
							if selected {
								button.Background(palette.surface)
								if !t.Dark {
									button.Shadow(0, 1, 2, 0, ui.Color{R: 0x20, G: 0x26, B: 0x35, A: 0x12})
								}
								color = t.Text
								weight = 500
							} else if button.Hovered() {
								button.Background(palette.hover)
								color = t.Text
							}
							button.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
								if button.FocusVisible() {
									paintWorkspaceInputStroke(painter, bounds, 7, t, t.Border, true, false)
								}
							}).Children(func() {
								ui.Text(c, choice.label).FontSize(12).FontWeight(weight).LineHeight(1.5).TextColor(color).SingleLine()
							})
						}
					})
				})
				if discovered {
					return
				}
				priceBadge := formatModelPriceCompact(row.promptPrice, row.completionPrice)
				if row.capabilities != "" || row.contextWindow > 0 || priceBadge != "" || row.zdr {
					ui.Row(c.Key("capabilities")).Label("Model capabilities").FillWidth().Wrap().Gap(6).Children(func() {
						if row.contextWindow > 0 {
							modelCapabilityBadge(c, "ctx", formatContextWindowCompact(row.contextWindow))
						}
						if row.capabilities != "" {
							modelCapabilityBadge(c, "inputs", row.capabilities+"输入")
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
				workspaceControlIconButton(c, "model-settings", "模型设置", "sliders-horizontal", "ghost", s.saving || row.chosen < 0 || p.api().Connections() == nil).
					Label("Edit model defaults: " + row.model).Tooltip(settingsHint).
					FillWidth().Height(28).Justify(ui.Start).Padding(0).OnClick(func() {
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
		s.hover.Reset()
	}
}

func modelCapabilityBadge(c *ui.Context, key, text string) {
	modelCapabilityBadgeColored(c, key, text, c.Theme().TextMuted)
}

func modelCapabilityBadgeColored(c *ui.Context, key, text string, color ui.Color) {
	ui.Text(c.Key("cap-"+key), text).FontSize(workspaceFontCaption).TextColor(color).SingleLine()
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
	sequence := s.sequence
	s.saving, s.problem = true, ""
	p.commitWorkspaceEffort(target, effort, func(err error) {
		s.saving = false
		if sequence != s.sequence {
			return
		}
		s.inlineOptions.effortDirty = false
		if err != nil {
			s.problem = err.Error()
		}
	})
}

// commitWorkspaceEffort runs done on the UI thread after the write is visible.
// An empty effort is an explicit reset, distinct from an untouched model.
func (p *NativePage) commitWorkspaceEffort(target hub.Target, effort string, done func(error)) {
	if problem := p.workspaceSessionModelOptionsProblem(); problem != "" {
		done(errors.New(problem))
		return
	}
	conns := p.api().Connections()
	if conns == nil || !p.workspaceModelConfig(target.EngineID).ReasoningEffortSupported() {
		done(errors.New("当前执行器不支持设置思考强度。"))
		return
	}
	options := p.workspaceTargetOptions(target)
	if options.Generation.ReasoningEffort == effort {
		done(nil)
		return
	}
	options.Generation.ReasoningEffort = effort
	if err := options.ValidateTarget(target); err != nil {
		done(err)
		return
	}
	if p.selected != "" {
		edit := hub.SessionModelOptionsUpdate{
			SessionID:        p.selected,
			BranchID:         p.detail.Session.ActiveBranchID,
			Target:           target,
			ExpectedRevision: p.sessionModelOptions.value.Revision,
			Options:          &options,
		}
		generation, epoch := p.generation, p.sessionModelOptions.epoch
		go func() {
			value, err := p.api().SaveSessionModelOptions(p.ctx, edit)
			p.dispatch(func() {
				if err == nil {
					if p.acceptWorkspaceSessionModelOptions(edit.SessionID, generation, edit.BranchID, epoch, edit.SessionID, value) {
						p.sessionModelOptions.epoch++
					} else {
						err = errors.New("会话参数已变化，请重新查看。")
					}
				}
				done(err)
			})
		}()
		return
	}
	pref := conns.ModelPreference(target)
	pref.Options.Generation.ReasoningEffort = effort
	go func() {
		_, err := conns.SaveModelPreference(p.ctx, target, pref)
		p.dispatch(func() {
			if err != nil || !p.isHosted() {
				done(err)
				return
			}
			p.presentation.afterRefresh = append(p.presentation.afterRefresh, func() {
				if p.presentation.disconnectedErr != nil || p.api().Connections() == nil || p.api().Connections().ModelPreference(target).Options.Generation.ReasoningEffort != effort {
					done(errors.New("模型参数已变化，请重新查看。"))
					return
				}
				done(nil)
			})
			p.refreshPresentation()
		})
	}()
}

func (p *NativePage) buildWorkspaceModelAgentField(c *ui.Context, row *workspaceModelRow) {
	s := &p.composer.modelPicker
	t := c.Theme()
	if len(row.routes) == 1 {
		name := hub.LocalEngineShortName(row.routes[0].EngineID)
		ui.Row(c.Key("agent-field")).Label("Model Agent field").FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "执行器").FontSize(12).TextColor(t.TextMuted).Shrink(0)
			modelDetailText(c, name, workspaceFontBody, 600, 2).Label("Model executor name").Grow(1).TextAlign(ui.End)
		})
		return
	}
	palette := modelPickerPalette(c)
	ui.Column(c.Key("agent-field")).Label("Model Agent field").FillWidth().Gap(6).Children(func() {
		ui.Text(c, "执行器").FontSize(12).TextColor(t.TextMuted).LineHeight(1.4)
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
					FillWidth().Height(30).Padding(0, 8).Gap(7).Radius(7).AlignItems(ui.Center).Disabled(s.saving || s.codex != nil && s.codex.saving || p.workspacePickerBlocked()).
					OnClick(func() {
						if s.saving || s.codex != nil && s.codex.saving || selected || p.workspacePickerBlocked() {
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
						// The ACP executor can already have a model which the
						// official Codex subscription has only just discovered.
						if s.codex.candidate(r) {
							for i := range s.rows {
								if &s.rows[i] == row {
									p.chooseWorkspaceModel(i)
									break
								}
							}
							return
						}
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
					choice.Background(palette.selected).TextColor(palette.accent)
				} else if choice.Hovered() || choice.FocusVisible() {
					choice.Background(palette.hover).TextColor(t.Text)
				} else {
					choice.TextColor(t.Text)
				}
				choice.Children(func() {
					ui.Icon(c, workspaceIcon(iconName)).Size(14, 14).Shrink(0)
					modelDetailText(c, name, workspaceFontBody, 400, 1).Grow(1)
					if selected {
						ui.Icon(c, workspaceIcon("check")).Size(14, 14).TextColor(palette.accent)
					}
				})
			}
		})
	})
}
