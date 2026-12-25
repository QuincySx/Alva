//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) uiPluginsSummary() string {
	total, on := 0, 0
	for _, list := range [][]UIPluginDescriptor{p.MiddlePlugins(), p.RightPanelPlugins(), p.RightPreviewPlugins()} {
		for _, item := range list {
			total++
			if item.Enabled {
				on++
			}
		}
	}
	if total == 0 {
		return "未配置"
	}
	return fmt.Sprintf("%d 个，%d 个已启用", total, on)
}

type uiPluginSettings struct {
	installed []hub.ActionKit
	kits      hub.ActionKits
	revision  uint64
	disabled  hub.DisabledUIPlugins
	saving    bool
	problem   string
}

func (p *NativePage) observeUIPlugins() {
	if p.api().Operations == nil || p.api().Preferences() == nil {
		return
	}
	saved := p.api().Preferences().Snapshot()
	v := &p.uiPluginSettings
	if saved.Revision == v.revision {
		return
	}
	old := v.disabled
	v.revision, v.disabled = saved.Revision, saved.DisabledUIPlugins
	if v.kits != saved.ActionKits {
		p.syncActionKits(saved.ActionKits)
	}
	if old == saved.DisabledUIPlugins {
		return
	}
	for _, group := range []struct {
		list []UIPluginDescriptor
		set  func(string, bool) bool
	}{{p.MiddlePlugins(), p.SetMiddlePluginEnabled}, {p.RightPanelPlugins(), p.SetRightPanelPluginEnabled}, {p.RightPreviewPlugins(), p.SetRightPreviewPluginEnabled}} {
		for _, d := range group.list {
			if old.Enabled(d.ID) != v.disabled.Enabled(d.ID) {
				group.set(d.ID, v.disabled.Enabled(d.ID))
			}
		}
	}
}
func (p *NativePage) saveUIPlugin(id string, enabled bool) {
	p.savePanelPreference(hub.PreferenceUpdate{UIPlugin: &hub.UIPluginPreference{ID: id, Enabled: enabled}})
}
func (p *NativePage) savePanelPreference(update hub.PreferenceUpdate) {
	v := &p.uiPluginSettings
	if v.saving || p.api().Preferences() == nil {
		return
	}
	v.saving, v.problem = true, ""
	update.ExpectedRevision = p.api().Preferences().Snapshot().Revision
	go func() {

		_, err := p.api().Preferences().Update(p.ctx, update)
		if errors.Is(err, hub.ErrPreferenceConflict) {
			fresh, readErr := p.api().Preferences().Read(p.ctx)
			if readErr == nil {
				update.ExpectedRevision = fresh.Revision
				_, err = p.api().Preferences().Update(p.ctx, update)
			} else {
				err = readErr
			}
		}
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				if update.PanelPin != nil {
					p.resources.tabNotice = workspaceResourceProblem(err, "保存固定面板失败：")
				} else {
					v.problem = "保存插件设置失败：" + err.Error()
				}
			}
			p.observeUIPlugins()
		})
	}()
}
func (p *NativePage) buildUIPluginSettings(c *ui.Context) {
	p.observeUIPlugins()
	settingsPageTitle(c, "界面插件", "")
	settingsScroll(c, "ui-plugins-scroll", "界面插件列表").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			for _, group := range []struct {
				key, name string
				items     []UIPluginDescriptor
			}{{"middle", "中间渲染", p.MiddlePlugins()}, {"panels", "右侧面板", p.RightPanelPlugins()}, {"previews", "右侧预览", p.RightPreviewPlugins()}} {
				settingsGroup(c, group.key, group.name, "", func() {
					for _, item := range group.items {
						ui.Row(c.Key(item.ID)).Height(40).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, item.Name).Grow(1).MinWidth(0).SingleLine().Tooltip(item.Name)
							var category string
							switch item.Category {
							case UIPluginDynamic:
								category = "动态渲染"
							case UIPluginBlock:
								category = "消息块"
							case UIPluginMedia:
								category = "多媒体"
							}
							if category != "" {
								ui.Text(c, category).TextColor(c.Theme().TextMuted)
							}
							for _, installed := range p.uiPluginSettings.installed {
								if item.ID == installed.PluginID {
									workspaceIconAction(c, "remove", "移除插件 · "+installed.Title, "x").OnClick(func() { p.changeActionKit(installed, true) })
								}
							}
							on := item.Enabled
							kit.Switch(c, &on, "启用"+item.Name, kit.SwitchProps{Key: "enabled", Disabled: p.api().Preferences() == nil || p.uiPluginSettings.saving}).OnChange(func() { p.saveUIPlugin(item.ID, on) })
						})
					}
				})
			}
			if msg := p.uiPluginSettings.problem; msg != "" {
				ui.Text(c, msg).TextColor(c.Theme().Danger)
			}
		})
	})
}
