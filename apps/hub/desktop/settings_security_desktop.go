//go:build desktop

package hubdesktop

import (
	"context"
	"path/filepath"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/blocks"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// permissionDefaultRefresh bounds how stale the home composer's view of the
// application default may get while another window changes it.
const permissionDefaultRefresh = 3 * time.Second

// permissionDefaultState is this window's read of the committed tier new
// tasks start from. The session itself takes the stored value when created.
type permissionDefaultState struct {
	policy  hub.PermissionPolicy
	loaded  bool
	loading bool
	stale   bool
	epoch   uint64 // bumped by every accepted value; older reads are dropped
	readAt  time.Time
}

func (p *NativePage) acceptPermissionDefault(policy hub.PermissionPolicy) {
	d := &p.permissionDefault
	d.policy, d.loaded, d.stale, d.readAt = policy.Effective(), true, false, time.Now()
	d.epoch++
}

// observePermissionDefault reads the application default when it was never
// read, was marked stale, or is old while the home composer shows it.
func (p *NativePage) observePermissionDefault() {
	d := &p.permissionDefault
	if p.api().Operations == nil || p.api().Settings() == nil || d.loading {
		return
	}
	due := d.stale || time.Since(d.readAt) >= permissionDefaultRefresh && (!d.loaded || p.selected == "")
	if !due {
		return
	}
	d.loading, d.readAt = true, time.Now()
	epoch := d.epoch
	go func() {
		view, err := p.api().Settings().Load(p.ctx, product.SettingsScope{App: true})
		p.dispatch(func() {
			d.loading = false
			if err != nil || d.epoch != epoch {
				return
			}
			p.acceptPermissionDefault(view.DefaultPermission)
		})
	}()
}

// workspaceSecurityState holds the approvals list of the security page.
type workspaceSecurityState struct {
	epoch                          uint64 // settingsForm.epoch at the last read
	loaded                         bool
	loading                        bool
	approvals                      []product.WorkspaceApprovalView
	problem                        string
	revoking                       string
	revokeFailedKey, revokeProblem string
}

func initSecurityEditor(p *NativePage) {
	e := newSettingsEditor("security", 0)
	*e.str("permission") = string(p.settingsForm.view.DefaultPermission.Effective())
	p.settingsForm.editor = e
}

func (p *NativePage) securityDraft() hub.PermissionPolicy {
	if p.settingsForm.editor == nil {
		return ""
	}
	return hub.PermissionPolicy(*p.settingsForm.editor.str("permission")).Effective()
}

// saveDefaultPermission commits the draft tier. Raising it to Full first asks
// the same scope question as the composer.
func (p *NativePage) saveDefaultPermission() {
	f := &p.settingsForm
	saved, draft := f.view.DefaultPermission.Effective(), p.securityDraft()
	if f.saving || !f.loaded || draft == saved {
		return
	}
	run := func(confirmed bool) {
		notice := "已保存。新任务从「" + nativePermissionTitle(draft) + "」开始；已有任务保留各自的权限。"
		p.runSettings(notice, false, func(ctx context.Context, scope product.SettingsScope) (product.SettingsView, error) {
			return p.api().Settings().SaveDefaultPermission(ctx, scope, saved, draft, confirmed)
		})
	}
	if draft != hub.PermissionFull {
		run(false)
		return
	}
	f.confirm = &settingsConfirm{open: true, key: "default-full", message: "允许新任务中已启用的能力在各自工作区内自动执行？会计费的操作仍询问，敏感路径、越界限制和独立宿主批准仍有效。这只设置新任务的默认权限，已有任务不受影响。", action: "确认完全访问", run: func() { run(true) }}
}

func (p *NativePage) buildSecuritySettings(c *ui.Context) {
	p.ensureSettingsForm(initSecurityEditor)
	p.observeWorkspaceApprovals()
	f := &p.settingsForm
	settingsPageTitle(c, "权限与安全", "")
	settingsScroll(c, "security-settings-scroll", "Permissions and security settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			settingsGroup(c, "security-default", "新任务的默认权限", "", func() {
				// The rows keep their place while the form loads, so nothing
				// below them moves when the saved value arrives.
				ready := f.loaded && f.editor != nil
				ui.Column(c.Key("security-default-tiers")).Label("Default permission tiers").Role(ui.RoleRadioGroup).FocusGroup(ui.Vertical).FillWidth().Gap(theme.Space1).Children(func() {
					for _, tier := range nativePermissionTiers {
						selected := ready && p.securityDraft() == tier.policy
						option := blocks.QuestionOption(c, blocks.OptionView{Label: tier.title, Description: tier.hint, Selected: selected, Disabled: !ready || f.saving}, func() {
							*f.editor.str("permission"), f.notice, f.confirm = string(tier.policy), "", nil
						}, "security-default-"+string(tier.policy)).Role(ui.RoleRadio).Checked(selected).Padding(9, theme.Space3).Radius(theme.RadiusCtrl)
						switch {
						case selected:
							option.Background(workspacePalette(c).selection)
						case !option.IsDisabled() && option.Hovered():
							option.Background(workspacePalette(c).subtle)
						}
						if ready && selected {
							p.locateSetting("security-permission", option)
						}
					}
				})
				ui.Row(c.Key("security-default-actions")).FillWidth().Gap(theme.Space2).Justify(ui.End).AlignItems(ui.Center).Wrap().Children(func() {
					workspaceControlButton(c, "security-default-reload", "重新载入", "ghost", f.saving || f.loading).Label("Reload default permission").OnClick(p.reloadSettingsForm)
					dirty := ready && p.securityDraft() != f.view.DefaultPermission.Effective()
					p.workspaceControlAction(c, "security-default-save", "保存默认权限", "", "primary", f.saving, p.saveDefaultPermission, !dirty || f.loading).Label("Save default permission")
				})
				// The disabled rows already show the first load; its status line
				// would move everything below when the saved value arrives.
				if !f.loading || f.loaded {
					p.buildSettingsStatus(c)
				}
			})
			p.buildSecurityCurrentTask(c)
			p.buildSecurityNotchSection(c)
			p.buildWorkspaceApprovals(c)
		})
	})
}

// buildSecurityCurrentTask shows the selected task's own tier with the same
// control as the composer; a change applies from its next Turn.
func (p *NativePage) buildSecurityCurrentTask(c *ui.Context) {
	t := c.Theme()
	settingsGroup(c, "security-task", "当前任务", "", func() {
		if p.selected == "" {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "尚未选择任务").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.TextMuted).Grow(1).MinWidth(0)
				workspaceControlButton(c, "settings-choose-session", "选择任务", "secondary", p.busy || p.paneBusy).Label("Choose settings session").
					OnClick(func() { p.openWorkspaceSessionChooser(p.workspaceSettingsCategory()) })
			})
			return
		}
		if !p.workspaceNavigationDetailReady() || p.chat.Busy {
			ui.Text(c, "当前任务正在读取…").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
			return
		}
		engineID := p.workspaceComposerTarget().EngineID
		label, description := p.workspacePermissionDescription(engineID)
		if nativePermissionEngine(engineID) && p.workspacePlanEnabled() {
			label = "只读计划 · 权限档仍为" + nativePermissionTitle(p.workspacePermissionPolicy())
			description = "计划模式开启时下一轮只读；计划模式不改变权限档，关闭后按该权限执行。"
		}
		ui.Row(c.Key("security-permission")).FillWidth().AlignItems(ui.Center).Padding(8, 0).Gap(12).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				ui.Text(c, p.workspaceTitle()+" · "+label).FontSize(workspaceFontBody).LineHeight(1.5).MinWidth(0).Wrap()
				if nativePermissionEngine(engineID) {
					description += "修改从这个任务的下一轮开始生效。"
				}
				kit.Help(c, label, description)
			})
			if !nativePermissionEngine(engineID) {
				return
			}
			anchor := workspaceControlIconButton(c, "settings-permission", "修改", "shield-check", "secondary", !p.workspacePermissionCanChange()).
				Label("Settings permission policy").OnClick(func() {
				p.composer.confirmFull = false
				p.composer.permissionOpen = !p.composer.permissionOpen
			})
			p.buildNativePermissionMenu(c, anchor)
		})
	})
}

func (p *NativePage) securityNotchDataDir() string {
	if p.notchHUD != nil && p.notchHUD.dataDir != "" {
		return p.notchHUD.dataDir
	}
	if p.Service != nil {
		return p.Service.DataDirectory
	}
	return ""
}

func (p *NativePage) securityNotchConfig() NotchConfig {
	if p.notchHUD != nil {
		return p.notchHUD.Config()
	}
	return loadNotchConfig(p.securityNotchDataDir())
}

func (p *NativePage) saveSecurityNotchConfig(cfg NotchConfig) {
	if p.notchHUD != nil {
		p.notchHUD.SetConfig(cfg)
		return
	}
	_ = saveNotchConfig(p.securityNotchDataDir(), cfg)
}

func (p *NativePage) buildSecurityNotchSection(c *ui.Context) {
	if !notchSupportedPlatform() && p.notchHUD == nil {
		return
	}
	cfg := p.securityNotchConfig()
	settingsGroup(c, "security-notch", "刘海状态与审批", "", func() {
		ui.Row(c.Key("notch-enable-row")).FillWidth().AlignItems(ui.Center).Padding(4, 0).Gap(12).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				kit.Text(c, "在刘海显示运行状态与审批", kit.TextProps{SingleLine: true, Key: "label"})
				kit.Help(c, "刘海审批", "有待审批或运行中的任务时，在屏幕顶部刘海处展开提示，可直接允许或拒绝，无需切换应用。")
			})
			enabled := cfg.Enabled
			kit.Switch(c, &enabled, "Enable macOS notch approvals", kit.SwitchProps{
				Key: "security-notch-enabled",
			}).OnChange(func() {
				cfg.Enabled = enabled
				p.saveSecurityNotchConfig(cfg)
			})
		})
		if cfg.Enabled {
			ui.Row(c.Key("notch-style-row")).FillWidth().AlignItems(ui.Center).Padding(4, 0).Gap(12).Children(func() {
				kit.Text(c, "外观样式", kit.TextProps{Tone: kit.ToneSecondary, SingleLine: true, Key: "style-label"}).Grow(1)
				styleVal := "刘海"
				if cfg.Style == NotchStyleCapsule {
					styleVal = "胶囊"
				}
				workspaceControlSelect(c, "security-notch-style", &styleVal, []string{"刘海", "胶囊"}).
					Label("Notch HUD style").Width(112).OnChange(func() {
					if styleVal == "胶囊" {
						cfg.Style = NotchStyleCapsule
					} else {
						cfg.Style = NotchStyleNotch
					}
					p.saveSecurityNotchConfig(cfg)
				})
				if p.notchHUD != nil {
					previewLabel := "预览审批"
					if p.notchHUD.previewActive {
						previewLabel = "收起预览"
					}
					kit.Button(c, previewLabel, kit.ButtonProps{
						Key:     "security-notch-preview",
						Kind:    kit.Secondary,
						OnClick: p.notchHUD.TriggerPreview,
					}).Label("Toggle notch approval preview")
				}
			})
		}
	})
}

// observeWorkspaceApprovals reads the recorded approvals when the page opens
// or the settings form reloaded or saved.
func (p *NativePage) observeWorkspaceApprovals() {
	s := &p.security
	if p.api().Settings() == nil || s.loading || s.revoking != "" || s.loaded && s.epoch == p.settingsForm.epoch {
		return
	}
	s.loading, s.epoch = true, p.settingsForm.epoch
	epoch := s.epoch
	go func() {
		approvals, err := p.api().Settings().WorkspaceApprovals(p.ctx)
		p.dispatch(func() {
			s.loading = false
			if s.epoch != epoch {
				return
			}
			s.loaded, s.approvals, s.problem = true, approvals, ""
			if err != nil {
				s.approvals, s.problem = nil, err.Error()
			}
		})
	}()
}

func (p *NativePage) revokeWorkspaceApproval(approval product.WorkspaceApprovalView) {
	s := &p.security
	if s.revoking != "" || s.loading {
		return
	}
	key := approvalKey(approval.WorkspaceApproval)
	s.revoking, s.revokeFailedKey, s.revokeProblem = key, "", ""
	go func() {
		err := p.api().Settings().RevokeWorkspaceApproval(p.ctx, approval.Workspace, approval.Kind, approval.Item)
		p.dispatch(func() {
			s.revoking = ""
			if err != nil {
				s.revokeFailedKey, s.revokeProblem = key, err.Error()
				return
			}
			// Read again; the composer's pending-approval line reads again too.
			s.loaded, p.mcpNotice.loaded = false, false
		})
	}()
}

func approvalKey(a hub.WorkspaceApproval) string {
	return a.Workspace + "\x00" + a.Kind + "\x00" + a.Item
}

func approvalKindLabel(kind string) string {
	switch kind {
	case hub.CapabilityMCP:
		return "MCP 服务器"
	case hub.CapabilityAEP:
		return "扩展插件"
	case hub.CapabilityHook:
		return "Hook"
	case hub.CapabilityDiagnostic:
		return "诊断"
	case hub.CapabilityShell:
		return "Shell"
	case hub.CapabilityWeb:
		return "网页工具"
	case hub.CapabilityBrowser:
		return "浏览器工具"
	case hub.CapabilityDecoder:
		return "媒体解码器"
	}
	return kind
}

func approvalTitle(a product.WorkspaceApprovalView) string {
	title := approvalKindLabel(a.Kind)
	switch {
	case a.Name != "":
		title += " · " + a.Name
	case a.Item != "":
		title += " · " + a.Item
	}
	return title
}

// buildWorkspaceApprovals lists approvals grouped by workspace, each with revoke.
func (p *NativePage) buildWorkspaceApprovals(c *ui.Context) {
	s := &p.security
	t := c.Theme()
	settingsGroup(c, "security-approvals", "已批准的工作区", "批准适用于当时的配置。修改配置后需重新批准，撤销从下一轮开始生效。", func() {
		switch {
		case s.loading && !s.loaded:
			ui.Text(c, "正在读取已批准的项目…").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
		case s.loaded && len(s.approvals) == 0 && s.problem == "":
			ui.Text(c, "还没有在任何工作区批准过需要宿主访问的项目。").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
		}
		if s.problem != "" {
			ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Danger).Wrap()
		}
		workspace := ""
		for _, approval := range s.approvals {
			approval := approval
			if approval.Workspace != workspace {
				if workspace != "" {
					kit.Divider(c, false)
				}
				workspace = approval.Workspace
				ui.Row(c.Key("approval-workspace-" + workspace)).FillWidth().Gap(theme.Space2).AlignItems(ui.Start).Children(func() {
					kit.Icon(c, icon.Folder, kit.IconProps{Key: "folder"}).TextColor(t.TextMuted).Shrink(0)
					ui.Column(c.Key("workspace-copy")).Grow(1).MinWidth(0).Children(func() {
						kit.Text(c, filepath.Base(workspace), kit.TextProps{Strong: true, Key: "name"})
						kit.Text(c, workspace, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "path"}).Selectable()
					})
				})
			}
			detail := "已批准 · " + time.UnixMilli(approval.ApprovedAt).Local().Format("2006-01-02 15:04")
			tone := kit.ToneSecondary
			if !approval.Current {
				detail = "配置已变化或已移除，这条批准不再生效"
				tone = kit.ToneWarning
			}
			key := approvalKey(approval.WorkspaceApproval)
			kit.SettingRow(c, kit.SettingRowProps{Title: approvalTitle(approval), Subtitle: detail, SubtitleTone: tone, Key: "approval-" + key}, func() {
				workspaceControlButton(c, "revoke-"+key, "撤销", "ghost", s.revoking != "" || s.loading).
					Label("Revoke approval " + approval.Kind + " " + approval.Item + " in " + approval.Workspace).
					OnClick(func() { p.revokeWorkspaceApproval(approval) })
			}).Padding(theme.Space1, 0, theme.Space1, theme.Space6)
			if s.revokeFailedKey == key {
				kit.Text(c, "撤销失败："+s.revokeProblem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "revoke-failed-" + key}).
					Role(ui.RoleStatus).PaddingStart(theme.Space6)
			}
		}
	})
}
