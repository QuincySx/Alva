//go:build desktop

package hubdesktop

import (
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// workspaceDefaultModelState is this window's selector: its picker and the one
// in-flight save. The committed default itself lives in PreferencesService.
type workspaceDefaultModelState struct {
	open    bool
	saving  bool
	problem string
	picker  workspaceModelPickerState
	focus   ui.Handle
}

// workspaceRouteName is a route's display name: the connection model's name
// (else its exact ID) and the connection name while it still exists; a local
// engine shows its own name.
func (p *NativePage) workspaceRouteName(target hub.Target) string {
	if target.ModelID == "engine-default" {
		return hub.LocalEngineName(target.EngineID)
	}
	name := target.ModelID
	if id, ok := hub.ConnectionAccountID(target.AccountSource); ok && p.api().Connections() != nil {
		connections := p.api().Connections().Snapshot()
		for _, entry := range connections {
			if entry.ID != id {
				continue
			}
			for _, model := range entry.Models {
				if model.ID == target.ModelID && model.Name != "" {
					name = model.Name
					break
				}
			}
			return name + " · " + workspaceModelConnectionNames(connections)[id]
		}
	}
	return name
}

// workspaceDefaultModelLabel is the selector's button text and whether it is
// the unavailable explicit default.
func (p *NativePage) workspaceDefaultModelLabel() (string, bool) {
	if p.api().Preferences() == nil {
		return "不可用", true
	}
	saved := p.api().Preferences().Snapshot().DefaultModel
	if saved.IsZero() {
		if target, ok := p.api().FirstAvailableTarget(""); ok {
			return "自动 · " + workspaceDefaultModelShort(p, target), false
		}
		return workspaceAutomaticModel, false
	}
	target := saved.Target()
	for _, route := range p.api().AvailableTargets() {
		if product.ValidateConfiguredTarget(target, []hub.Target{route}) == nil {
			return workspaceDefaultModelShort(p, route), false
		}
	}
	return workspaceDefaultModelShort(p, target) + " · 不可用", true
}

func workspaceDefaultModelShort(p *NativePage, target hub.Target) string {
	if target.ModelID == "engine-default" {
		return hub.LocalEngineName(target.EngineID)
	}
	name := p.workspaceRouteName(target)
	if target.EngineID != "" && target.EngineID != "alva" {
		return name + " · " + hub.LocalEngineShortName(target.EngineID)
	}
	return name
}

func (p *NativePage) workspaceDefaultModelPicker() workspaceModelPickerHost {
	d := &p.connections.defaultModel
	description := "当前没有可用模型"
	if target, ok := p.api().FirstAvailableTarget(""); ok {
		description = "当前：" + workspaceDefaultModelShort(p, target)
	}
	var current hub.Target
	automatic := true
	if p.api().Preferences() != nil {
		if saved := p.api().Preferences().Snapshot().DefaultModel; !saved.IsZero() {
			current, automatic = saved.Target(), false
		}
	}
	return workspaceModelPickerHost{key: "default-model-picker", label: "Default model menu", state: &d.picker, open: &d.open, focus: &d.focus,
		current: current, automatic: description, autoCurrent: automatic, below: true, blocked: d.saving, choose: p.chooseDefaultModel}
}

func (p *NativePage) buildConnectionManagerHeader(c *ui.Context) {
	d := &p.connections.defaultModel
	label, unavailable := p.workspaceDefaultModelLabel()
	description := "新任务或新标签页未指定模型时使用。"
	problem := ""
	switch {
	case p.api().Preferences() == nil:
		problem = "当前未装配应用偏好存储，默认模型不可用。"
	case unavailable:
		problem = "默认模型已停用或删除。请为新任务选择其他模型，或改回自动。"
	}
	override := ""
	if !hub.IsUnconfiguredTarget(p.api().DefaultTarget()) {
		override = "本次启动参数已指定新任务的引擎（--default-engine），优先于这里的设置。"
	}
	for _, status := range []string{problem, override} {
		if status != "" {
			description += "\n" + status
		}
	}
	headerBorder := c.Theme().Border.Alpha(.55)
	ui.Column(c.Key("connection-manager-header")).Label("Connection manager header").FillWidth().Gap(theme.Space1).Shrink(0).
		Padding(0, 0, theme.Space3, 0).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, headerBorder, 0)
		}).Children(func() {
		width, _ := c.Size()
		var header ui.Element
		if width < 600 {
			header = ui.Column(c.Key("stacked-heading")).Gap(theme.Space1).AlignItems(ui.Start)
		} else {
			header = ui.Row(c.Key("heading")).Gap(theme.Space3).Justify(ui.SpaceBetween).AlignItems(ui.Center)
		}
		header.FillWidth().MinWidth(0).Children(func() {
			ui.Text(c, "模型与连接").Role(ui.RoleHeading).Level(1).FontSize(workspaceFontHeading).FontWeight(theme.FontWeightStrong).
				LineHeight(theme.LineNormal).SingleLine().Shrink(0)
			ui.Row(c.Key("default-selection")).Label("Default model selection").MinWidth(0).Shrink(1).AlignItems(ui.Center).Gap(theme.Space1).Children(func() {
				kit.Text(c, "新任务默认模型", kit.TextProps{Tone: kit.ToneSecondary, Key: "title"}).Shrink(0)
				props := kit.ButtonProps{Key: "default-model", Kind: kit.Ghost, TrailingIcon: icon.ChevronDown, Busy: d.saving, Disabled: p.api().Preferences() == nil,
					Tooltip: label + "。" + description,
					OnClick: func() {
						d.open = !d.open
						if d.open {
							d.focus.RequestFocus(c)
						}
					}}
				if unavailable {
					props.Icon = icon.Warning
				}
				palette := workspacePalette(c)
				pillBorder := c.Theme().Border.Alpha(.65)
				button := kit.Button(c, label, props).Label("Default model").
					Height(30).Padding(0, 10).Radius(theme.RadiusCtrl).
					Background(palette.subtle).TextColor(c.Theme().Text).
					MaxWidth(460).MinWidth(0).Shrink(1).AlignSelf(ui.Center).Expanded(d.open).
					DrawOver(func(painter *ui.Painter, r ui.Rect) {
						painter.Stroke(r, pillBorder, theme.RadiusCtrl, 1)
					})
				if button.Hovered() {
					button.Background(palette.hover)
				}
				p.buildWorkspaceModelPicker(c, button, p.workspaceDefaultModelPicker())
				if p.api().Preferences() == nil {
					kit.Help(c, "新任务默认模型", problem)
				}
			})
		})
		if problem != "" && p.api().Preferences() != nil || override != "" {
			ui.Row(c.Key("default-model-status")).Gap(theme.Space2).AlignItems(ui.Center).Wrap().Children(func() {
				if unavailable && p.api().Preferences() != nil {
					kit.Text(c, "默认模型已停用或删除", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneWarning, Key: "unavailable"}).Role(ui.RoleStatus)
				}
				if override != "" {
					kit.Text(c, "启动参数覆盖", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "override"}).Role(ui.RoleStatus)
				}
			})
		}
		if d.problem != "" {
			ui.Text(c, d.problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger).Wrap()
		}
	})
}

// chooseDefaultModel saves the chosen row (or the automatic row) as the app
// default from the committed snapshot the menu showed; it never edits a draft.
func (p *NativePage) chooseDefaultModel(index int) {
	d := &p.connections.defaultModel
	s := &d.picker
	if !d.open || d.saving || p.api().Preferences() == nil || index < 0 || index >= len(s.rows) {
		return
	}
	row := s.rows[index]
	var target hub.Target
	if !row.automatic {
		if row.chosen < 0 || row.chosen >= len(row.routes) {
			s.problem = "当前没有可用的执行器，请先启用对应连接或本机工具。"
			return
		}
		target = row.routes[row.chosen]
		var invalid bool
		if p.isHosted() {
			invalid = product.ValidateConfiguredTarget(target, p.api().AvailableTargets()) != nil
		} else {
			invalid = p.api().ValidateTarget(target) != nil
		}
		if invalid {
			s.problem = "这条连接已更改或停用，请关闭后重新选择。"
			return
		}
	}
	base := p.api().Preferences().Snapshot()
	d.open = false
	if row.automatic && base.DefaultModel.IsZero() || !row.automatic && !base.DefaultModel.IsZero() && hub.RouteKey(base.DefaultModel.Target()) == hub.RouteKey(target) {
		return
	}
	d.saving, d.problem = true, ""
	go func() {
		updated, err := p.api().SetDefaultModel(p.ctx, base, target)
		p.dispatch(func() {
			d.saving = false
			switch {
			case err == nil:
				p.acceptPresentationPreferences(updated)
				p.refreshPresentation()
			case errors.Is(err, hub.ErrPreferenceConflict):
				d.problem = "默认模型已在其他窗口更改，这里显示的是最新设置；如需更换请重新选择。"
			case errors.Is(err, product.ErrRouteUnavailable):
				d.problem = "这个模型已不可用，默认模型未更改；请重新选择。"
			default:
				d.problem = "默认模型未保存：" + err.Error()
			}
		})
	}()
}
