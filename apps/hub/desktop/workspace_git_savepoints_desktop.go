//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type workspaceFeaturesPane struct {
	requested, busy      bool
	showSavepointDetails bool
	// confirm opens the Git approval dialog for the detected candidate.
	confirm      bool
	revision     uint64
	problem      string
	restartHost  func(context.Context) error
	afterRestart func()
}

// detectWorkspaceGit runs once per settings visit unless asked again; it only
// locates an executable and runs `git --version` (never the macOS shim).
func (p *NativePage) detectWorkspaceGit(force bool) {
	v := &p.features
	if p.api().WorkspaceFeatures() == nil || v.busy || v.requested && !force {
		return
	}
	v.requested, v.busy, v.problem = true, true, ""
	go func() {
		err := p.api().WorkspaceFeatures().DetectGit(p.ctx)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = "无法检测 Git：" + err.Error()
			}
			p.refreshPresentation()
		})
	}()
}

func (p *NativePage) workspaceFeaturesAction(action func() error) {
	v := &p.features
	if p.api().WorkspaceFeatures() == nil || v.busy {
		return
	}
	v.busy, v.problem = true, ""
	go func() {
		err := action()
		p.dispatch(func() {
			v.busy, v.confirm = false, false
			if errors.Is(err, hub.ErrWorkspaceFeaturesConflict) {
				v.problem = "设置已在其他窗口更改，请重新确认。"
			} else if err != nil {
				v.problem = "操作失败：" + err.Error()
			}
			p.refreshPresentation()
		})
	}()
}

func (p *NativePage) enableWorkspaceGit() {
	revision := p.features.revision
	p.workspaceFeaturesAction(func() error { return p.api().WorkspaceFeatures().EnableGit(p.ctx, revision) })
}

func (p *NativePage) disableWorkspaceGit(revision uint64) {
	p.workspaceFeaturesAction(func() error { return p.api().WorkspaceFeatures().DisableGit(p.ctx, revision) })
}

func (p *NativePage) setWorkspaceSavepoints(revision uint64, on bool) {
	p.workspaceFeaturesAction(func() error { return p.api().WorkspaceFeatures().SetTurnChanges(p.ctx, revision, on) })
}

// workspaceGitRuntimeActive reports whether the currently running Hub backend
// actually serves Git capabilities (Worktrees / GitReview, or ActiveGit in
// embedded fixtures).
func (p *NativePage) workspaceGitRuntimeActive(view product.WorkspaceFeaturesView) bool {
	if p.client != nil {
		return p.api().HasWorktrees() || p.api().GitReview() != nil
	}
	return view.ActiveGit != "" || p.api().HasWorktrees() || p.api().GitReview() != nil
}

// workspaceGitPendingRestart reports whether the persisted Git approval state
// differs from the active runtime Git capability serving the current backend.
func (p *NativePage) workspaceGitPendingRestart(view product.WorkspaceFeaturesView) bool {
	if view.GitState == product.GitAccessStartup || view.GitState == product.GitAccessFailed {
		return false
	}
	if view.PendingRestart || view.GitState == product.GitAccessRestart || view.GitState == product.GitAccessStopping {
		return true
	}
	return view.Saved.Git.Enabled() != p.workspaceGitRuntimeActive(view)
}

func (p *NativePage) workspaceGitEffectiveState(view product.WorkspaceFeaturesView) string {
	if p.workspaceGitPendingRestart(view) {
		if view.Saved.Git.Enabled() {
			return product.GitAccessRestart
		}
		return product.GitAccessStopping
	}
	return view.GitState
}

func (p *NativePage) canRestartHost() bool {
	return p.features.restartHost != nil || (p.client != nil && p.client.CanRestartHost())
}

func (p *NativePage) restartWorkspaceHost() {
	v := &p.features
	if v.busy || !p.canRestartHost() {
		return
	}
	if p.hostDisconnectedError() != nil {
		v.problem = "无法确认后台任务状态，请等待连接恢复后再重启后台服务。"
		return
	}
	active := false
	if p.resourceWindows != nil {
		active = p.resourceWindows.anyActive()
	} else if turns := p.api().Turns(); turns != nil {
		active = turns.AnyActive()
	}
	if active {
		v.problem = "还有任务在运行，请先停止任务或等待完成。"
		return
	}
	restart := v.restartHost
	if restart == nil {
		restart = p.client.RestartHost
	}
	v.busy, v.problem = true, ""
	if p.resourceWindows != nil {
		p.resourceWindows.restartingHost = true
		for page := range p.resourceWindows.pages {
			page.finishRecovery()
		}
	} else {
		p.finishRecovery()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := restart(ctx)
		cancel()
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				if p.resourceWindows != nil {
					p.resourceWindows.restartingHost = false
					for page := range p.resourceWindows.pages {
						page.termDeck.core.Park()
					}
				} else {
					p.termDeck.core.Park()
				}
				v.problem = "重启后台服务失败：" + err.Error()
				return
			}
			if v.afterRestart != nil {
				v.afterRestart()
				return
			}
			if p.window != nil {
				mygo.App.Quit()
			}
		})
	}()
}

// workspaceTurnChangesVisible keeps "查看改动" for Turns while savepoints record.
func (p *NativePage) workspaceTurnChangesVisible() bool {
	return p.api().Changes() != nil && p.api().Changes().Recording()
}

// workspaceTurnChangesOffered is "查看改动" for one Turn: never for a Turn
// that ran without a savepoint, whose notice already says why.
func (p *NativePage) workspaceTurnChangesOffered(turn string) bool {
	return turn != "" && p.workspaceTurnChangesVisible() && !p.transcriptSkipped[turn]
}

// workspaceFeatureCaption keeps the text itself as the accessible name.
func workspaceFeatureCaption(c *ui.Context, key, text string, color ui.Color) {
	ui.Text(c.Key(key), text).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(color).Wrap()
}

// buildWorkspaceFeatures is the "Git 与改动保存点" group of 数据与存储: both
// features keep their data on disk (managed worktrees and savepoints under the
// data directory) and were previously reachable only through launch flags.
func (p *NativePage) buildWorkspaceFeatures(c *ui.Context) {
	if p.api().WorkspaceFeatures() == nil {
		return
	}
	v := &p.features
	t := c.Theme()
	view := p.api().WorkspaceFeatures().Snapshot()
	settingsGroup(c, "git-savepoints", "Git 与改动保存点", "", func() {
		p.buildWorkspaceGitRow(c, view)
		kit.Divider(c, false)
		p.buildWorkspaceSavepointsRow(c, view)
		if v.problem != "" {
			ui.Text(c, v.problem).Label("Git and savepoint problem").Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger).Wrap()
		}
	})
}

func (p *NativePage) buildWorkspaceGitRow(c *ui.Context, view product.WorkspaceFeaturesView) {
	v := &p.features
	t := c.Theme()
	effectiveState := p.workspaceGitEffectiveState(view)
	executable, version := view.Candidate.Command, view.Candidate.Version
	switch effectiveState {
	case product.GitAccessEnabled, product.GitAccessRestart, product.GitAccessFailed:
		executable, version = view.Saved.Git.Executable, view.Saved.Git.Version
	case product.GitAccessStartup, product.GitAccessStopping:
		executable, version = view.ActiveGit, ""
	}
	ui.Column(c.Key("git-access")).Label("Git access").FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "Git 访问").FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5)
				if version != "" {
					ui.Text(c, version).Label("Git version " + version).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
				}
				if executable != "" {
					ui.Text(c, executable).Label("Git path " + executable).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
				}
			})
			switch effectiveState {
			case product.GitAccessEnabled:
				connectionStatusText(c, "已启用", true)
			case product.GitAccessRestart:
				connectionStatusText(c, "重启后生效", false)
			case product.GitAccessStopping:
				connectionStatusText(c, "重启后停用", false)
			case product.GitAccessFailed:
				connectionStatusText(c, "无法启用", false)
			case product.GitAccessStartup:
				connectionStatusText(c, "由启动参数配置", true)
			}
			detect := workspaceIconAction(c, "git-detect", "Detect Git", "refresh-cw").Disabled(v.busy || view.Detecting)
			if !v.busy && !view.Detecting {
				p.locateSetting("data-git", detect)
			}
			detect.OnClick(func() { p.detectWorkspaceGit(true) })
		})
		switch effectiveState {
		case product.GitAccessUndetected:
			text := "尚未检测 Git"
			if v.busy || view.Detecting {
				text = "正在检测本机 Git…"
			}
			workspaceFeatureCaption(c, "Git detection pending", text, t.TextMuted)
		case product.GitAccessAvailable:
			workspaceControlButton(c, "git-enable", "启用 Git 访问…", "secondary", v.busy).Label("Enable Git access").
				AlignSelf(ui.Start).OnClick(func() { v.confirm, v.revision, v.problem = true, view.Revision, "" })
		case product.GitAccessNeedsTools:
			ui.Row(c.Key("git-tools")).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "需要安装 Xcode 命令行工具").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Warning).Role(ui.RoleStatus)
				kit.Help(c, "Git 安装", "macOS 自带的 /usr/bin/git 是安装入口。在终端运行 xcode-select --install（或安装 Homebrew 的 git）后重新检测。")
			})
		case product.GitAccessUnavailable:
			workspaceFeatureCaption(c, "Git unavailable", view.GitProblem, t.TextMuted)
		case product.GitAccessEnabled:
			workspaceControlButton(c, "git-disable", "停用", "ghost", v.busy).Label("Disable Git access").Tooltip("停用后重启生效。").AlignSelf(ui.Start).OnClick(func() { p.disableWorkspaceGit(view.Revision) })
		case product.GitAccessRestart:
			ui.Row(c.Key("git-restart-actions")).Gap(8).AlignItems(ui.Center).Children(func() {
				if p.canRestartHost() {
					workspaceControlButton(c, "git-restart-host", "重启后台服务", "secondary", v.busy).Label("Restart Hub host").Tooltip("排空请求并停止后台 Hub，重新打开 Alva 后生效。").OnClick(func() { p.restartWorkspaceHost() })
				}
				workspaceControlButton(c, "git-disable", "撤销启用", "ghost", v.busy).Label("Withdraw Git access").OnClick(func() { p.disableWorkspaceGit(view.Revision) })
			})
		case product.GitAccessStopping:
			if p.canRestartHost() || view.Candidate.Usable() {
				ui.Row(c.Key("git-stopping-actions")).Gap(8).AlignItems(ui.Center).Children(func() {
					if p.canRestartHost() {
						workspaceControlButton(c, "git-restart-host", "重启后台服务", "secondary", v.busy).Label("Restart Hub host").Tooltip("排空请求并停止后台 Hub，重新打开 Alva 后生效。").OnClick(func() { p.restartWorkspaceHost() })
					}
					if view.Candidate.Usable() {
						workspaceControlButton(c, "git-enable", "重新启用…", "secondary", v.busy).Label("Enable Git access").
							OnClick(func() { v.confirm, v.revision, v.problem = true, view.Revision, "" })
					}
				})
			}
		case product.GitAccessFailed:
			workspaceFeatureCaption(c, "Git failed", view.GitProblem, t.Danger)
			workspaceControlButton(c, "git-disable", "停用", "ghost", v.busy).Label("Disable Git access").AlignSelf(ui.Start).OnClick(func() { p.disableWorkspaceGit(view.Revision) })
		}
	})
}

func (p *NativePage) buildWorkspaceSavepointsRow(c *ui.Context, view product.WorkspaceFeaturesView) {
	v := &p.features
	t := c.Theme()
	on := view.TurnChanges == product.TurnChangesOn || view.TurnChanges == product.TurnChangesStartup
	locked := view.TurnChanges == product.TurnChangesStartup || view.TurnChanges == product.TurnChangesUnsupported
	disclosure := product.TurnChangesDisclosure(p.api().DataDirectory())
	ui.Column(c.Key("savepoints")).Label("Turn savepoint settings").FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "改动保存点").FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).MinWidth(0)
			kit.Help(c, "改动保存点开关", disclosure[0])
			ui.Spacer(c).Grow(1)
			if view.TurnChanges == product.TurnChangesStartup {
				connectionStatusText(c, "由启动参数配置", true)
			}
			value := on
			control := workspaceControlSwitch(c, "savepoints-switch", &value, v.busy || locked).Label("Turn savepoints").OnChange(func() {
				p.setWorkspaceSavepoints(view.Revision, value)
			})
			if !v.busy {
				p.locateSetting("data-savepoint", control)
			}
		})
		if view.TurnChanges == product.TurnChangesUnsupported {
			workspaceFeatureCaption(c, "Savepoints unsupported", "当前存储不支持保存点。", t.TextMuted)
		}
		if on && !p.workspaceGitRuntimeActive(view) {
			ui.Row(c.Key("savepoints-git-required")).AlignItems(ui.Center).Gap(6).Children(func() {
				workspaceFeatureCaption(c, "Savepoints need Git", "Git 仓库的保存点不可用", t.Warning)
				kit.Help(c, "Git 仓库的保存点", "启用 Git 访问后才能记录 Git 仓库的保存点。当前任务仍可发送。")
			})
		}
		chevron, label := "chevron-right", "查看保存位置与限制"
		if v.showSavepointDetails {
			chevron, label = "chevron-down", "收起保存位置与限制"
		}
		workspaceControlIconButton(c, "savepoint-details", label, chevron, "ghost").Label("Savepoint storage and limits").
			AlignSelf(ui.Start).Expanded(v.showSavepointDetails).OnClick(func() { v.showSavepointDetails = !v.showSavepointDetails })
		if v.showSavepointDetails {
			for i, line := range disclosure[1:] {
				workspaceFeatureCaption(c, "Savepoint disclosure "+strconv.Itoa(i+2), line, t.TextMuted)
			}
		}
	})
}

// buildWorkspaceGitConfirm is the one explicit Git host approval.
func (p *NativePage) buildWorkspaceGitConfirm(c *ui.Context) {
	v := &p.features
	if !v.confirm || p.api().WorkspaceFeatures() == nil {
		return
	}
	candidate := p.api().WorkspaceFeatures().Snapshot().Candidate
	cancel := func() {
		if !v.busy {
			v.confirm = false
		}
	}
	props := kit.DialogProps{Label: "Git access confirmation", Width: 560, DismissLocked: v.busy}
	props.Header = func() { kit.DialogHeader(c, "启用 Git 访问？", "", nil) }
	props.Footer = func() {
		kit.DialogFooter(c, func() {
			kit.Button(c, "取消", kit.ButtonProps{Key: "git-confirm-cancel", Disabled: v.busy, OnClick: cancel}).Label("Cancel Git access").AutoFocus()
			kit.Button(c, "启用", kit.ButtonProps{Key: "git-confirm", Kind: kit.Primary, Busy: v.busy, Disabled: !candidate.Usable(), OnClick: p.enableWorkspaceGit}).Label("Confirm Git access")
		})
	}
	kit.Dialog(c.Key("git-access-confirm"), &v.confirm, props, func() {
		lines := append(product.GitAccessDisclosure(candidate), "保存后需重启 Alva 生效：Git 访问在启动时建立，由工作树、仓库导航、会话 Tab 和 Git 保存点共用，运行中不能替换。")
		for i, line := range lines {
			kit.Text(c, line, kit.TextProps{Key: "git-disclosure-" + string(rune('a'+i))})
		}
		if v.problem != "" {
			ui.Text(c, v.problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger)
		}
	})
}
