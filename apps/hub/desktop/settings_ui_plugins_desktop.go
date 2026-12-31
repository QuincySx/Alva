//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) pluginsPort() desktopapi.PluginsPort {
	if p.client != nil {
		return p.client.Plugins
	}
	if p.Service != nil && p.Service.Plugins != nil {
		return p.Service.Plugins
	}
	return nil
}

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
	filter    string
	installed []hub.ActionKit
	kits      hub.ActionKits
	revision  uint64
	disabled  hub.DisabledUIPlugins
	saving    bool
	problem   string

	// Installed Hub plugin packages (desktopapi.PluginsPort).
	packagesLoaded   bool
	packagesLoading  bool
	packagesBusy     bool
	packages         []hub.InstalledPlugin
	packagePath      string
	packagePathOpen  bool
	upgradeTargetID  string
	inspectReceipt   *hub.PluginInspectReceipt
	packageNotice    string
	packageProblem   string
	pendingClipboard string
	packageLoadGen   uint64
	packageActGen    uint64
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
		saved, err := p.api().Preferences().Update(p.ctx, update)
		if errors.Is(err, hub.ErrPreferenceConflict) {
			fresh, readErr := p.api().Preferences().Read(p.ctx)
			if readErr == nil {
				update.ExpectedRevision = fresh.Revision
				saved, err = p.api().Preferences().Update(p.ctx, update)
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
			} else {
				p.acceptPresentationPreferences(saved)
			}
			p.observeUIPlugins()
		})
	}()
}

func (p *NativePage) refreshInstalledPlugins() {
	port := p.pluginsPort()
	if port == nil {
		return
	}
	v := &p.uiPluginSettings
	if v.packagesLoading {
		return
	}
	v.packagesLoading = true
	v.packageLoadGen++
	gen := v.packageLoadGen
	go func() {
		items, err := port.List(p.ctx)
		p.dispatch(func() {
			if v.packageLoadGen != gen {
				return
			}
			v.packagesLoading = false
			v.packagesLoaded = true
			if err != nil {
				v.packageProblem = "读取扩展包失败：" + err.Error()
				return
			}
			v.packages = items
			p.syncInstalledPlugins(items)
		})
	}()
}

func (p *NativePage) inspectLocalPlugin(sourcePath string) {
	port := p.pluginsPort()
	v := &p.uiPluginSettings
	sourcePath = strings.TrimSpace(sourcePath)
	if port == nil || v.packagesBusy || sourcePath == "" {
		return
	}
	v.packagesBusy = true
	v.packageProblem = ""
	v.packageNotice = ""
	v.packageActGen++
	gen := v.packageActGen
	go func() {
		receipt, err := port.InspectInstall(p.ctx, sourcePath)
		p.dispatch(func() {
			if v.packageActGen != gen {
				return
			}
			v.packagesBusy = false
			if err != nil {
				v.packageProblem = "校验插件包失败：" + err.Error()
				return
			}
			if v.upgradeTargetID != "" && receipt.Manifest.ID != v.upgradeTargetID {
				v.packageProblem = fmt.Sprintf("升级包 ID 不匹配（期望 %s，实际 %s）", v.upgradeTargetID, receipt.Manifest.ID)
				return
			}
			cp := receipt
			v.inspectReceipt = &cp
		})
	}()
}

func (p *NativePage) commitLocalPlugin(approve bool) {
	port := p.pluginsPort()
	v := &p.uiPluginSettings
	if port == nil || v.packagesBusy || v.inspectReceipt == nil {
		return
	}
	receipt := *v.inspectReceipt
	workspace := strings.TrimSpace(p.workspacePluginRoot())
	// Never issue a global ("") wildcard execution approval when no project workspace is active.
	effectiveApprove := approve && workspace != ""
	req := hub.PluginCommitRequest{
		StagingToken:     receipt.StagingToken,
		Enable:           true,
		Approve:          effectiveApprove,
		ApproveWorkspace: workspace,
	}
	v.packagesBusy = true
	v.packageProblem = ""
	v.packageNotice = ""
	v.packageActGen++
	gen := v.packageActGen
	go func() {
		installed, err := port.CommitInstall(p.ctx, req)
		var items []hub.InstalledPlugin
		if err == nil {
			items, _ = port.List(p.ctx)
		}
		p.dispatch(func() {
			if v.packageActGen != gen {
				return
			}
			v.packagesBusy = false
			if err != nil {
				v.packageProblem = "安装插件失败：" + err.Error()
				return
			}
			v.inspectReceipt = nil
			v.packagePath = ""
			v.packagePathOpen = false
			v.upgradeTargetID = ""
			if receipt.VersionChange == "upgrade" {
				v.packageNotice = fmt.Sprintf("已升级 %s 至 v%s", installed.Name, installed.Version)
			} else if !effectiveApprove && receipt.RequiresApproval {
				v.packageNotice = fmt.Sprintf("已安装 %s v%s（未授权工作区）", installed.Name, installed.Version)
			} else {
				v.packageNotice = fmt.Sprintf("已安装 %s v%s", installed.Name, installed.Version)
			}
			if items != nil {
				v.packagesLoaded = true
				v.packages = items
				p.syncInstalledPlugins(items)
			} else {
				p.refreshInstalledPlugins()
			}
		})
	}()
}

func (p *NativePage) setInstalledPluginEnabled(item hub.InstalledPlugin, enabled bool) {
	port := p.pluginsPort()
	v := &p.uiPluginSettings
	if port == nil || v.packagesBusy {
		return
	}
	v.packagesBusy = true
	v.packageProblem = ""
	v.packageNotice = ""
	v.packageActGen++
	gen := v.packageActGen
	go func() {
		_, err := port.SetEnabled(p.ctx, item.ID, item.Revision, enabled)
		var items []hub.InstalledPlugin
		if err == nil {
			items, _ = port.List(p.ctx)
		}
		p.dispatch(func() {
			if v.packageActGen != gen {
				return
			}
			v.packagesBusy = false
			if err != nil {
				v.packageProblem = "更新扩展包状态失败：" + err.Error()
				return
			}
			if !enabled {
				if p.miniapp.activePluginID == item.ID {
					p.exitMiniapp()
				}
				if p.workspaceReturn.miniappID == item.ID {
					p.workspaceReturn.miniappID = ""
					p.workspaceReturn.restoreMiniapp = false
				}
			}
			if items != nil {
				v.packages = items
				p.syncInstalledPlugins(items)
			} else {
				p.refreshInstalledPlugins()
			}
		})
	}()
}

func (p *NativePage) approveInstalledPlugin(item hub.InstalledPlugin) {
	port := p.pluginsPort()
	v := &p.uiPluginSettings
	if port == nil || v.packagesBusy {
		return
	}
	workspace := strings.TrimSpace(p.workspacePluginRoot())
	if workspace == "" {
		v.packageProblem = "未关联项目工作区，无法授权"
		return
	}
	v.packagesBusy = true
	v.packageProblem = ""
	v.packageNotice = ""
	v.packageActGen++
	gen := v.packageActGen
	go func() {
		err := port.Approve(p.ctx, item.ID, item.BundleSHA256, workspace)
		p.dispatch(func() {
			if v.packageActGen != gen {
				return
			}
			v.packagesBusy = false
			if err != nil {
				v.packageProblem = "授权失败：" + err.Error()
				return
			}
			v.packageNotice = "已授权 " + item.Name
		})
	}()
}

func (p *NativePage) copyInstalledPluginMCP(item hub.InstalledPlugin) {
	port := p.pluginsPort()
	v := &p.uiPluginSettings
	if port == nil || v.packagesBusy {
		return
	}
	workspace := p.workspacePluginRoot()
	v.packagesBusy = true
	v.packageProblem = ""
	v.packageNotice = ""
	v.packageActGen++
	gen := v.packageActGen
	go func() {
		cfg, err := port.ExternalMCPConfigJSON(p.ctx, item.ID, workspace)
		p.dispatch(func() {
			if v.packageActGen != gen {
				return
			}
			v.packagesBusy = false
			if err != nil {
				v.packageProblem = "生成 MCP 配置失败：" + err.Error()
				return
			}
			v.pendingClipboard = cfg
			v.packageNotice = "已复制 MCP 配置"
		})
	}()
}

func (p *NativePage) uninstallInstalledPlugin(item hub.InstalledPlugin) {
	port := p.pluginsPort()
	v := &p.uiPluginSettings
	if port == nil || v.packagesBusy {
		return
	}
	// Release any active miniapp session/lease for this plugin BEFORE Uninstall
	// so PluginsService.Uninstall's lease drain does not self-deadlock on our own live lease.
	if p.miniapp.activePluginID == item.ID {
		p.exitMiniapp()
	}
	if p.workspaceReturn.miniappID == item.ID {
		p.workspaceReturn.miniappID = ""
		p.workspaceReturn.restoreMiniapp = false
	}
	v.packagesBusy = true
	v.packageProblem = ""
	v.packageNotice = ""
	v.packageActGen++
	gen := v.packageActGen
	go func() {
		err := port.Uninstall(p.ctx, item.ID)
		var items []hub.InstalledPlugin
		if err == nil {
			items, _ = port.List(p.ctx)
		}
		p.dispatch(func() {
			if v.packageActGen != gen {
				return
			}
			v.packagesBusy = false
			if err != nil {
				v.packageProblem = "卸载扩展包失败：" + err.Error()
				return
			}
			if p.miniapp.activePluginID == item.ID {
				p.exitMiniapp()
			}
			if p.workspaceReturn.miniappID == item.ID {
				p.workspaceReturn.miniappID = ""
				p.workspaceReturn.restoreMiniapp = false
			}
			v.packageNotice = "已卸载 " + item.Name
			if items != nil {
				v.packages = items
				p.syncInstalledPlugins(items)
			} else {
				p.refreshInstalledPlugins()
			}
		})
	}()
}

func pluginShortDigest(digest string) string {
	if len(digest) <= 12 {
		return digest
	}
	return digest[:12] + "…"
}

func (p *NativePage) buildInstalledPluginPackagesGroup(c *ui.Context) {
	if p.pluginsPort() == nil {
		return
	}
	v := &p.uiPluginSettings
	if v.pendingClipboard != "" {
		c.WriteClipboard(v.pendingClipboard)
		c.Announce("已复制 MCP 配置")
		v.pendingClipboard = ""
	}
	if !v.packagesLoaded && !v.packagesLoading {
		p.refreshInstalledPlugins()
	}

	t := c.Theme()
	pl := theme.Of(c)

	settingsGroup(c, "installed-packages", "已安装扩展包", "", func() {
		// Top actions row.
		ui.Row(c.Key("pkg-actions")).Height(40).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			kit.Button(c, "安装本地插件…", kit.ButtonProps{
				Key:      "pkg-install-open",
				Kind:     kit.Secondary,
				Icon:     kiticon.Plus,
				Disabled: v.packagesBusy,
				OnClick: func() {
					v.packagePathOpen = true
					v.upgradeTargetID = ""
					v.inspectReceipt = nil
					v.packageProblem = ""
				},
			})
			ui.Box(c.Key("pkg-actions-spacer")).Grow(1)
			kit.IconButton(c, kiticon.Refresh, "刷新扩展包", kit.IconButtonProps{
				Key:  "pkg-refresh",
				Busy: v.packagesLoading,
				OnClick: func() {
					p.refreshInstalledPlugins()
				},
			})
		})

		// Local path inspector input.
		if v.packagePathOpen {
			ui.Box(c).FillWidth().Height(1).Background(t.Border.Alpha(.4))
			ui.Row(c.Key("pkg-path-row")).FillWidth().Padding(8, 0).AlignItems(ui.Center).Gap(8).Children(func() {
				label := "插件包路径"
				if v.upgradeTargetID != "" {
					label = "升级包路径"
				}
				ui.Box(c.Key("pkg-path-wrap")).Grow(1).MinWidth(0).Children(func() {
					kit.Input(c, &v.packagePath, kit.InputProps{
						Key:         "pkg-path-input",
						Label:       label,
						Placeholder: "本地目录 / .tar.gz / .zip 路径",
					})
				})
				kit.Button(c, "检查", kit.ButtonProps{
					Key:      "pkg-inspect",
					Kind:     kit.Primary,
					Busy:     v.packagesBusy,
					Disabled: strings.TrimSpace(v.packagePath) == "",
					OnClick: func() {
						p.inspectLocalPlugin(v.packagePath)
					},
				})
				kit.Button(c, "取消", kit.ButtonProps{
					Key:  "pkg-path-cancel",
					Kind: kit.Ghost,
					OnClick: func() {
						v.packagePathOpen = false
						v.upgradeTargetID = ""
						v.inspectReceipt = nil
						v.packageProblem = ""
					},
				})
			})
		}

		// Phase-2 confirmation card.
		if r := v.inspectReceipt; r != nil {
			ui.Column(c.Key("pkg-receipt")).FillWidth().Padding(10, 12).Gap(8).
				Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Border(1, theme.UI(pl.Border)).Children(func() {
				ui.Row(c.Key("pkg-receipt-top")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, r.Manifest.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
					ui.Text(c, r.Manifest.ID).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
					verText := "v" + r.Manifest.Version
					if r.OldVersion != "" && r.OldVersion != r.Manifest.Version {
						verText = "v" + r.OldVersion + " → v" + r.Manifest.Version
					}
					workspacePluginChip(c, "receipt-ver", verText, theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
					if r.NativeProcess {
						workspacePluginChip(c, "receipt-native", "原生进程", theme.UI(pl.WarningBg), theme.UI(pl.Warning))
					}
					if r.RequiresApproval {
						workspacePluginChip(c, "receipt-approval", "需确认授权", theme.UI(pl.WarningBg), theme.UI(pl.Warning))
					}
				})
				ui.Row(c.Key("pkg-receipt-meta")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "SHA-256 "+pluginShortDigest(r.BundleSHA256)).
						FontSize(workspaceFontCaption).TextColor(t.TextMuted).Tooltip(r.BundleSHA256)
					caps := r.CapabilitiesAdded
					if len(caps) == 0 {
						caps = r.Manifest.Capabilities
					}
					for _, capName := range caps {
						workspacePluginChip(c, "rcap:"+capName, capName, theme.UI(pl.Surface), theme.UI(pl.Secondary))
					}
				})
				if m := r.Manifest.Miniapp; m != nil {
					stateDirs := r.Manifest.EffectiveMiniappStateDirs()
					ui.Row(c.Key("pkg-receipt-miniapp")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, "入口").FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
						workspacePluginChip(c, "rminiapp-entry", m.Entry, theme.UI(pl.Surface), theme.UI(pl.Secondary))
						if len(stateDirs) > 0 {
							ui.Text(c, "状态目录").FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
							for _, dir := range stateDirs {
								workspacePluginChip(c, "rminiapp-state:"+dir, dir, theme.UI(pl.Surface), theme.UI(pl.Secondary))
							}
						}
						if len(m.MediaDirs) > 0 {
							ui.Text(c, "媒体目录").FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
							for _, dir := range m.MediaDirs {
								workspacePluginChip(c, "rminiapp-media:"+dir, dir, theme.UI(pl.Surface), theme.UI(pl.Secondary))
							}
						}
					})
				}
				if req := r.Manifest.Requires; req != nil && (len(req.MCP) > 0 || len(req.Connectors) > 0 || len(req.Tools) > 0) {
					ui.Row(c.Key("pkg-receipt-requires")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						if len(req.MCP) > 0 {
							ui.Text(c, "MCP").FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
							for _, id := range req.MCP {
								workspacePluginChip(c, "rreq-mcp:"+id, id, theme.UI(pl.WarningBg), theme.UI(pl.Warning))
							}
						}
						if len(req.Connectors) > 0 {
							ui.Text(c, "连接器").FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
							for _, id := range req.Connectors {
								workspacePluginChip(c, "rreq-conn:"+id, id, theme.UI(pl.WarningBg), theme.UI(pl.Warning))
							}
						}
						if len(req.Tools) > 0 {
							ui.Text(c, "工具").FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
							for _, name := range req.Tools {
								workspacePluginChip(c, "rreq-tool:"+name, name, theme.UI(pl.WarningBg), theme.UI(pl.Warning))
							}
						}
					})
				}
				ui.Row(c.Key("pkg-receipt-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					confirmLabel := "确认安装"
					if r.VersionChange == "upgrade" {
						confirmLabel = "确认升级"
					}
					kit.Button(c, confirmLabel, kit.ButtonProps{
						Key:     "pkg-commit",
						Kind:    kit.Primary,
						Busy:    v.packagesBusy,
						OnClick: func() { p.commitLocalPlugin(true) },
					})
					kit.Button(c, "取消", kit.ButtonProps{
						Key:      "pkg-receipt-cancel",
						Kind:     kit.Ghost,
						Disabled: v.packagesBusy,
						OnClick:  func() { v.inspectReceipt = nil },
					})
				})
			})
		}

		// Installed packages list.
		if len(v.packages) == 0 {
			ui.Box(c).FillWidth().Height(1).Background(t.Border.Alpha(.4))
			ui.Row(c.Key("pkg-empty")).Height(36).FillWidth().AlignItems(ui.Center).Children(func() {
				label := "暂无已安装扩展包"
				if v.packagesLoading {
					label = "正在读取…"
				}
				ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
			})
		} else {
			for _, item := range v.packages {
				item := item
				ui.Box(c).FillWidth().Height(1).Background(t.Border.Alpha(.4))
				ui.Row(c.Key("pkg:"+item.ID)).MinHeight(42).FillWidth().Padding(4, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Row(c.Key("pkg-id:" + item.ID)).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, item.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Tooltip(item.ID)
						workspacePluginChip(c, "pkg-ver:"+item.ID, "v"+item.Version, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
					})
					if item.Manifest.Miniapp != nil && item.Enabled {
						kit.Button(c, "打开应用", kit.ButtonProps{
							Key:      "pkg-open-miniapp:" + item.ID,
							Kind:     kit.Secondary,
							Disabled: v.packagesBusy,
							OnClick:  func() { p.openMiniapp(item.ID) },
						})
					}
					kit.Button(c, "授权", kit.ButtonProps{
						Key:      "pkg-approve:" + item.ID,
						Kind:     kit.Ghost,
						Disabled: v.packagesBusy || strings.TrimSpace(p.workspacePluginRoot()) == "",
						Tooltip:  map[bool]string{true: "需先关联项目工作区", false: "授权当前项目工作区执行"}[strings.TrimSpace(p.workspacePluginRoot()) == ""],
						OnClick:  func() { p.approveInstalledPlugin(item) },
					})
					if item.Manifest.MCP != nil {
						kit.Button(c, "复制 MCP", kit.ButtonProps{
							Key:      "pkg-mcp:" + item.ID,
							Kind:     kit.Ghost,
							Disabled: v.packagesBusy,
							OnClick:  func() { p.copyInstalledPluginMCP(item) },
						})
					}
					kit.Button(c, "升级…", kit.ButtonProps{
						Key:      "pkg-upgrade:" + item.ID,
						Kind:     kit.Ghost,
						Disabled: v.packagesBusy,
						OnClick: func() {
							v.packagePathOpen = true
							v.upgradeTargetID = item.ID
							v.inspectReceipt = nil
							v.packageProblem = ""
						},
					})
					kit.Button(c, "卸载", kit.ButtonProps{
						Key:      "pkg-uninstall:" + item.ID,
						Kind:     kit.Danger,
						Disabled: v.packagesBusy,
						OnClick:  func() { p.uninstallInstalledPlugin(item) },
					})
					on := item.Enabled
					kit.Switch(c, &on, "启用扩展包"+item.Name, kit.SwitchProps{
						Key:      "pkg-enabled:" + item.ID,
						Disabled: v.packagesBusy,
					}).OnChange(func() {
						p.setInstalledPluginEnabled(item, on)
					})
				})
			}
		}

		if v.packageNotice != "" {
			ui.Row(c.Key("pkg-notice")).FillWidth().Padding(4, 0).Children(func() {
				ui.Text(c, v.packageNotice).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(theme.UI(pl.Success))
			})
		}
		if v.packageProblem != "" {
			ui.Row(c.Key("pkg-problem")).FillWidth().Padding(4, 0).Children(func() {
				ui.Text(c, v.packageProblem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Danger)
			})
		}
	})
}

func (p *NativePage) buildUIPluginSettings(c *ui.Context) {
	p.observeUIPlugins()
	ui.Row(c.Key("plugin-header")).FillWidth().PaddingEnd(theme.Space3).Gap(16).AlignItems(ui.Center).Children(func() {
		settingsPageTitle(c, "界面插件", "")
		ui.Spacer(c).Grow(1)
		ui.Column(c).Width(222).MinWidth(0).Children(func() {
			kit.Input(c, &p.uiPluginSettings.filter, kit.InputProps{Label: "Filter interface plugins", Placeholder: "搜索界面插件", Key: "filter", Leading: kiticon.Search})
		})
	})
	query := strings.ToLower(strings.TrimSpace(p.uiPluginSettings.filter))
	settingsScroll(c, "ui-plugins-scroll", "界面插件列表").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			p.buildInstalledPluginPackagesGroup(c)
			matches := 0
			for _, group := range []struct {
				key, name string
				items     []UIPluginDescriptor
			}{{"middle", "中间渲染", p.MiddlePlugins()}, {"panels", "右侧面板", p.RightPanelPlugins()}, {"previews", "右侧预览", p.RightPreviewPlugins()}} {
				items := group.items
				if query != "" {
					items = nil
					for _, item := range group.items {
						if strings.Contains(strings.ToLower(group.name+" "+item.Name+" "+item.ID), query) {
							items = append(items, item)
						}
					}
				}
				if len(items) == 0 {
					continue
				}
				matches += len(items)
				settingsGroup(c, group.key, group.name, "", func() {
					for _, item := range items {
						ui.Row(c.Key(item.ID)).Height(32).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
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
								ui.Text(c, category).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).SingleLine().Shrink(0)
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
			if query != "" && matches == 0 {
				kit.EmptyState(c, kit.EmptyStateProps{Title: "没有匹配的界面插件", Icon: kiticon.Search, Key: "empty", Action: func() {
					kit.Button(c, "清除搜索", kit.ButtonProps{Kind: kit.Ghost, Key: "clear", OnClick: func() { p.uiPluginSettings.filter = "" }}).Label("Clear plugin filter").AlignSelf(ui.Center)
				}})
			}
			if msg := p.uiPluginSettings.problem; msg != "" {
				ui.Text(c, msg).TextColor(c.Theme().Danger)
			}
		})
	})
}
