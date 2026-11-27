// INPUT: The product new-task route, the committed application preference snapshot and redacted connection metadata
// OUTPUT: The Settings › 模型与连接 默认模型 selector (shared model picker host with the automatic row), route names and the save receipt
// POS: [L7 Hub UI] Edits only the app default through HubService.SetDefaultModel; it never moves a saved session or draft
//go:build desktop

package hubdesktop

import (
	"errors"
	"strings"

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
	if id, ok := hub.ConnectionAccount(target); ok && p.Service.Connections != nil {
		connections := p.Service.Connections.Snapshot()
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
	if p.Service.Preferences == nil {
		return "不可用", true
	}
	saved := p.Service.Preferences.Snapshot().DefaultModel
	if saved.IsZero() {
		if target, ok := p.Service.FirstAvailableTarget(""); ok {
			return "自动 · " + p.workspaceRouteName(target), false
		}
		return workspaceAutomaticModel, false
	}
	target := saved.Target()
	for _, route := range p.Service.AvailableTargets() {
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
	return p.workspaceRouteName(target) + " · " + strings.ToUpper(target.EngineID)
}

func (p *NativePage) workspaceDefaultModelPicker() workspaceModelPickerHost {
	d := &p.connections.defaultModel
	description := "当前没有可用模型"
	if target, ok := p.Service.FirstAvailableTarget(""); ok {
		description = "当前：" + p.workspaceRouteName(target)
	}
	var current hub.Target
	automatic := true
	if p.Service.Preferences != nil {
		if saved := p.Service.Preferences.Snapshot().DefaultModel; !saved.IsZero() {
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
	case p.Service.Preferences == nil:
		problem = "当前未装配应用偏好存储，默认模型不可用。"
	case unavailable:
		problem = "默认模型已停用或删除。请为新任务选择其他模型，或改回自动。"
	}
	override := ""
	if !hub.IsUnconfiguredTarget(p.Service.DefaultTarget) {
		override = "本次启动参数已指定新任务的引擎（--default-engine），优先于这里的设置。"
	}
	for _, status := range []string{problem, override} {
		if status != "" {
			description += "\n" + status
		}
	}
	ui.Column(c.Key("connection-manager-header")).Label("Connection manager header").FillWidth().Gap(theme.Space1).Shrink(0).Children(func() {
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
				props := kit.ButtonProps{Key: "default-model", Kind: kit.Ghost, TrailingIcon: icon.ChevronDown, Busy: d.saving, Disabled: p.Service.Preferences == nil,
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
				button := kit.Button(c, label, props).Label("Default model").
					TextColor(c.Theme().Text).MaxWidth(460).MinWidth(0).Shrink(1).AlignSelf(ui.Center).Expanded(d.open)
				p.buildWorkspaceModelPicker(c, button, p.workspaceDefaultModelPicker())
				if p.Service.Preferences == nil {
					kit.Help(c, "新任务默认模型", problem)
				}
			})
		})
		if unavailable || override != "" {
			ui.Row(c.Key("default-model-status")).Gap(theme.Space2).AlignItems(ui.Center).Wrap().Children(func() {
				if unavailable {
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
	if !d.open || d.saving || p.Service.Preferences == nil || index < 0 || index >= len(s.rows) {
		return
	}
	row := s.rows[index]
	var target hub.Target
	if !row.automatic {
		if row.chosen < 0 || row.chosen >= len(row.routes) {
			s.problem = "请先在输入框的模型参数中为这个模型选择可用 Agent。"
			return
		}
		target = row.routes[row.chosen]
		if p.Service.ValidateTarget(target) != nil {
			s.problem = "这条连接已更改或停用，请关闭后重新选择。"
			return
		}
	}
	base := p.Service.Preferences.Snapshot()
	d.open = false
	if row.automatic && base.DefaultModel.IsZero() || !row.automatic && !base.DefaultModel.IsZero() && hub.RouteKey(base.DefaultModel.Target()) == hub.RouteKey(target) {
		return
	}
	d.saving, d.problem = true, ""
	go func() {
		_, err := p.Service.SetDefaultModel(p.ctx, base, target)
		p.dispatch(func() {
			d.saving = false
			switch {
			case err == nil:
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
