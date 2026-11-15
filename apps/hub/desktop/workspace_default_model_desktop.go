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
		if entry, found := p.Service.Connections.Connection(id); found {
			for _, model := range entry.Models {
				if model.ID == target.ModelID && model.Name != "" {
					name = model.Name
				}
			}
			return name + " · " + entry.Name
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
			return "自动 · " + p.workspaceRouteModelName(target), false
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

// workspaceRouteModelName is workspaceRouteName without the connection name.
func (p *NativePage) workspaceRouteModelName(target hub.Target) string {
	name, _, _ := strings.Cut(p.workspaceRouteName(target), " · ")
	return name
}

// workspaceDefaultModelShort follows the design's "<model> · <ENGINE>" label.
func workspaceDefaultModelShort(p *NativePage, target hub.Target) string {
	if target.ModelID == "engine-default" {
		return hub.LocalEngineName(target.EngineID)
	}
	return p.workspaceRouteModelName(target) + " · " + strings.ToUpper(target.EngineID)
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

func (p *NativePage) buildWorkspaceDefaultModel(c *ui.Context) {
	d := &p.connections.defaultModel
	label, unavailable := p.workspaceDefaultModelLabel()
	description := "新任务、新标签页在没有自己的模型时使用它；已保存的任务和草稿不受影响。"
	switch {
	case p.Service.Preferences == nil:
		description = "当前未装配应用偏好存储，默认模型不可用。"
	case unavailable:
		description = "默认模型已停用或删除；新任务会显示不可用，不会自动换成其他模型。请选择其他模型或改回自动。"
	case !hub.IsUnconfiguredTarget(p.Service.DefaultTarget):
		description = "本次启动参数已指定新任务的引擎（--default-engine），优先于这里的设置。"
	}
	ui.Row(c.Key("default-selection")).Label("Default model selection").Shrink(0).MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "默认模型").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted).SingleLine()
		// DefaultModel: Button Content=Trailing, Kind=Secondary (design 23).
		props := kit.ButtonProps{Key: "default-model", TrailingIcon: icon.ChevronDown, Busy: d.saving, Disabled: p.Service.Preferences == nil, Tooltip: description,
			OnClick: func() {
				d.open = !d.open
				if d.open {
					d.focus.RequestFocus(c)
				}
			}}
		if unavailable {
			props.Icon = icon.Warning
		}
		button := kit.Button(c, label, props).Label("Default model").Description(description).MaxWidth(280).MinWidth(0).Expanded(d.open)
		p.buildWorkspaceModelPicker(c, button, p.workspaceDefaultModelPicker())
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
