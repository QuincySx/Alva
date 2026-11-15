// INPUT: The shared settings form owner, SettingsService (default tier, workspace approvals), the selected task's committed tier and Alva Kit rows
// OUTPUT: Settings › 权限与安全: new-task default tier (draft → confirmed Save → receipt), the current task's tier control and per-workspace approvals with revoke
// POS: [L7 Hub UI] Works without a task; never changes an existing session's tier from the default and never grants host access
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
	if p.Service == nil || p.Service.Settings == nil || d.loading {
		return
	}
	due := d.stale || time.Since(d.readAt) >= permissionDefaultRefresh && (!d.loaded || p.selected == "")
	if !due {
		return
	}
	d.loading, d.readAt = true, time.Now()
	epoch := d.epoch
	go func() {
		view, err := p.Service.Settings.Load(p.ctx, product.SettingsScope{App: true})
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
	epoch     uint64 // settingsForm.epoch at the last read
	loaded    bool
	loading   bool
	approvals []product.WorkspaceApprovalView
	problem   string
	revoking  string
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
			return p.Service.Settings.SaveDefaultPermission(ctx, scope, saved, draft, confirmed)
		})
	}
	if draft != hub.PermissionFull {
		run(false)
		return
	}
	f.confirm = &settingsConfirm{key: "default-full", message: "允许新任务中已启用的能力在各自工作区内自动执行？会计费的操作仍询问，敏感路径、越界限制和独立宿主批准仍有效。这只设置新任务的默认权限，已有任务不受影响。", action: "确认完全访问", run: func() { run(true) }}
}

func (p *NativePage) buildSecuritySettings(c *ui.Context) {
	p.ensureSettingsForm(initSecurityEditor)
	p.observeWorkspaceApprovals()
	f := &p.settingsForm
	settingsPageTitle(c, "权限与安全", "权限以真实操作和执行范围为准；正在运行的一轮保持原样。")
	ui.Scroll(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			settingsGroup(c, "security-default", "新任务的默认权限", "新建任务、草稿和标签页从这里开始；已有任务保留各自保存的权限。只对 Alva 引擎生效，外部引擎按各自的配置运行。", func() {
				// The rows keep their place while the form loads, so nothing
				// below them moves when the saved value arrives.
				ready := f.loaded && f.editor != nil
				ui.Column(c.Key("security-default-tiers")).Label("Default permission tiers").FillWidth().Gap(8).Children(func() {
					for _, tier := range nativePermissionTiers {
						tier := tier
						blocks.QuestionOption(c, blocks.OptionView{Label: tier.title, Description: tier.hint, Selected: ready && p.securityDraft() == tier.policy, Disabled: !ready || f.saving}, func() {
							*f.editor.str("permission"), f.notice, f.confirm = string(tier.policy), "", nil
						}, "security-default-"+string(tier.policy))
					}
				})
				ui.Row(c.Key("security-default-actions")).FillWidth().Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
					workspaceControlButton(c, "security-default-reload", "重新载入", "secondary", f.saving).Label("Reload default permission").OnClick(func() {
						f.loaded, f.problem, f.errors, f.notice, f.confirm = false, "", nil, "", nil
						f.epoch++
						p.loadSettingsForm()
					})
					dirty := ready && p.securityDraft() != f.view.DefaultPermission.Effective()
					p.workspaceControlAction(c, "security-default-save", "保存", "", "primary", f.saving, p.saveDefaultPermission, !dirty || f.loading).Label("Save default permission")
				})
				// The disabled rows already show the first load; its status line
				// would move everything below when the saved value arrives.
				if !f.loading || f.loaded {
					p.buildSettingsStatus(c)
				}
			})
			p.buildSecurityCurrentTask(c)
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
				ui.Text(c, "尚未选择任务。选择任务后，可在这里查看并修改它自己的权限。").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).Wrap()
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
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, p.workspaceTitle()+" · "+label).FontSize(workspaceFontBody).LineHeight(1.5).Wrap()
				ui.Text(c, description).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
				if nativePermissionEngine(engineID) {
					ui.Text(c, "修改只保存这个任务的权限，从下一轮开始生效。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
				}
			})
			if !nativePermissionEngine(engineID) {
				return
			}
			anchor := workspaceControlIconButton(c, "settings-permission", "修改", "shield-check", "secondary", !p.workspacePlanCanChange()).
				Label("Settings permission policy").OnClick(func() { p.composer.permissionOpen = !p.composer.permissionOpen })
			p.buildNativePermissionMenu(c, anchor)
		})
	})
}

// observeWorkspaceApprovals reads the recorded approvals when the page opens
// or the settings form reloaded or saved.
func (p *NativePage) observeWorkspaceApprovals() {
	s := &p.security
	if p.Service.Settings == nil || s.loading || s.revoking != "" || s.loaded && s.epoch == p.settingsForm.epoch {
		return
	}
	s.loading, s.epoch = true, p.settingsForm.epoch
	epoch := s.epoch
	go func() {
		approvals, err := p.Service.Settings.WorkspaceApprovals(p.ctx)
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
	s.revoking, s.problem = approvalKey(approval.WorkspaceApproval), ""
	go func() {
		err := p.Service.Settings.RevokeWorkspaceApproval(p.ctx, approval.Workspace, approval.Kind, approval.Item)
		p.dispatch(func() {
			s.revoking = ""
			if err != nil {
				s.problem = err.Error()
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
	settingsGroup(c, "security-approvals", "已批准的工作区", "MCP 服务器、扩展插件、Hooks 等会访问本机或网络的项目按工作区批准，批准绑定当时的配置，配置改变后要重新批准。撤销后从下一轮起不再运行。", func() {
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
				workspace = approval.Workspace
				kit.ResourceRow(c, filepath.Base(workspace), kit.ResourceRowProps{Kind: kit.ResourceDirectory, Detail: workspace, Key: "approval-workspace-" + workspace})
			}
			detail := "已批准 · " + time.UnixMilli(approval.ApprovedAt).Local().Format("2006-01-02 15:04")
			if !approval.Current {
				detail = "配置已变化或已移除，这条批准不再生效"
			}
			key := approvalKey(approval.WorkspaceApproval)
			kit.ListRow(c, approvalTitle(approval), kit.ListRowProps{Description: detail, Indent: 1, Key: "approval-" + key, Trailing: func() {
				workspaceControlButton(c, "revoke-"+key, "撤销", "ghost", s.revoking != "" || s.loading).
					Label("Revoke approval " + approval.Kind + " " + approval.Item + " in " + approval.Workspace).
					OnClick(func() { p.revokeWorkspaceApproval(approval) })
			}})
		}
	})
}
