// INPUT: Shared WorkspaceFeaturesService snapshot (detected Git, saved choices, effective state), hub disclosure lines and native MyGo/Kit controls
// OUTPUT: The 数据与存储 "Git 与改动保存点" section: Git detection/enable/disable with the truthful confirmation dialog and the live savepoint switch
// POS: [L7 Hub UI] Page-local view state only; detection, saving and the Git owner/recorder wiring stay in the product service and bootstrap
//go:build desktop

package hubdesktop

import (
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

type workspaceFeaturesPane struct {
	requested, busy bool
	// confirm opens the Git approval dialog for the detected candidate.
	confirm  bool
	revision uint64
	problem  string
}

// detectWorkspaceGit runs once per settings visit unless asked again; it only
// locates an executable and runs `git --version` (never the macOS shim).
func (p *NativePage) detectWorkspaceGit(force bool) {
	v := &p.features
	if p.Service.WorkspaceFeatures == nil || v.busy || v.requested && !force {
		return
	}
	v.requested, v.busy, v.problem = true, true, ""
	go func() {
		err := p.Service.WorkspaceFeatures.DetectGit(p.ctx)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = "无法检测 Git：" + err.Error()
			}
		})
	}()
}

func (p *NativePage) workspaceFeaturesAction(action func() error) {
	v := &p.features
	if p.Service.WorkspaceFeatures == nil || v.busy {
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
		})
	}()
}

func (p *NativePage) enableWorkspaceGit() {
	revision := p.features.revision
	p.workspaceFeaturesAction(func() error { return p.Service.WorkspaceFeatures.EnableGit(p.ctx, revision) })
}

func (p *NativePage) disableWorkspaceGit(revision uint64) {
	p.workspaceFeaturesAction(func() error { return p.Service.WorkspaceFeatures.DisableGit(p.ctx, revision) })
}

func (p *NativePage) setWorkspaceSavepoints(revision uint64, on bool) {
	p.workspaceFeaturesAction(func() error { return p.Service.WorkspaceFeatures.SetTurnChanges(p.ctx, revision, on) })
}

// workspaceTurnChangesVisible keeps "查看改动" for Turns while savepoints record.
func (p *NativePage) workspaceTurnChangesVisible() bool {
	return p.Service.Changes != nil && p.Service.Changes.Recording()
}

// workspaceFeatureCaption keeps the text itself as the accessible name.
func workspaceFeatureCaption(c *ui.Context, key, text string, color ui.Color) {
	ui.Text(c.Key(key), text).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(color).Wrap()
}

// buildWorkspaceFeatures is the "Git 与改动保存点" group of 数据与存储: both
// features keep their data on disk (managed worktrees and savepoints under the
// data directory) and were previously reachable only through launch flags.
func (p *NativePage) buildWorkspaceFeatures(c *ui.Context) {
	if p.Service.WorkspaceFeatures == nil {
		return
	}
	v := &p.features
	t := c.Theme()
	view := p.Service.WorkspaceFeatures.Snapshot()
	settingsGroup(c, "git-savepoints", "Git 与改动保存点", "用于 Git 仓库、Worker 工作树隔离与采纳，以及查看和撤销每一轮的文件改动。", func() {
		p.buildWorkspaceGitRow(c, view)
		ui.Box(c).FillWidth().Height(1).Background(t.Border)
		p.buildWorkspaceSavepointsRow(c, view)
		if v.problem != "" {
			ui.Text(c, v.problem).Label("Git and savepoint problem").Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger).Wrap()
		}
	})
}

func (p *NativePage) buildWorkspaceGitRow(c *ui.Context, view product.WorkspaceFeaturesView) {
	v := &p.features
	t := c.Theme()
	executable, version := view.Candidate.Command, view.Candidate.Version
	switch view.GitState {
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
			switch view.GitState {
			case product.GitAccessEnabled:
				connectionPill(c, "已启用", true)
			case product.GitAccessRestart:
				connectionPill(c, "重启后生效", false)
			case product.GitAccessStopping:
				connectionPill(c, "重启后停用", false)
			case product.GitAccessFailed:
				connectionPill(c, "无法启用", false)
			case product.GitAccessStartup:
				connectionPill(c, "由启动参数配置", true)
			}
			detect := workspaceIconAction(c, "git-detect", "Detect Git", "refresh-cw").Disabled(v.busy || view.Detecting)
			detect.OnClick(func() { p.detectWorkspaceGit(true) })
		})
		switch view.GitState {
		case product.GitAccessUndetected:
			text := "尚未检测本机 Git，点右上角检测。"
			if v.busy || view.Detecting {
				text = "正在检测本机 Git…"
			}
			workspaceFeatureCaption(c, "Git detection pending", text, t.TextMuted)
		case product.GitAccessAvailable:
			workspaceFeatureCaption(c, "Git available", "已找到 Git，尚未启用。启用前会说明 Alva 会用它做什么。", t.TextMuted)
			workspaceControlButton(c, "git-enable", "启用 Git 访问…", "secondary", v.busy).Label("Enable Git access").
				OnClick(func() { v.confirm, v.revision, v.problem = true, view.Revision, "" })
		case product.GitAccessNeedsTools:
			ui.Text(c, "需要安装 Xcode 命令行工具").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Warning)
			workspaceFeatureCaption(c, "Git tools hint", "macOS 自带的 /usr/bin/git 只是安装入口，Alva 不会运行它以免弹出系统安装框。在终端运行 xcode-select --install（或安装 Homebrew 的 git）后点右上角重新检测。", t.TextMuted)
		case product.GitAccessUnavailable:
			workspaceFeatureCaption(c, "Git unavailable", view.GitProblem+"。安装 Git 后点右上角重新检测。", t.TextMuted)
		case product.GitAccessEnabled:
			workspaceFeatureCaption(c, "Git enabled", "Git 仓库、Worker 工作树隔离与 Git 仓库里的保存点可用；每次隔离和采纳仍需你单独确认。停用后重启生效。", t.TextMuted)
			workspaceControlButton(c, "git-disable", "停用", "ghost", v.busy).Label("Disable Git access").OnClick(func() { p.disableWorkspaceGit(view.Revision) })
		case product.GitAccessRestart:
			workspaceFeatureCaption(c, "Git restart", "已保存。Git 访问在 Alva 启动时建立，由工作树、仓库导航、会话 Tab 和 Git 保存点共用，运行中不能替换；重启 Alva 后启用。", t.TextMuted)
			workspaceControlButton(c, "git-disable", "撤销启用", "ghost", v.busy).Label("Withdraw Git access").OnClick(func() { p.disableWorkspaceGit(view.Revision) })
		case product.GitAccessStopping:
			workspaceFeatureCaption(c, "Git stopping", "已停用。本次运行仍保留正在使用的 Git，以免打断进行中的隔离或采纳；重启 Alva 后停用。", t.TextMuted)
			if view.Candidate.Usable() {
				workspaceControlButton(c, "git-enable", "重新启用…", "secondary", v.busy).Label("Enable Git access").
					OnClick(func() { v.confirm, v.revision, v.problem = true, view.Revision, "" })
			}
		case product.GitAccessFailed:
			workspaceFeatureCaption(c, "Git failed", view.GitProblem+"。可停用后重新检测并启用。", t.Danger)
			workspaceControlButton(c, "git-disable", "停用", "ghost", v.busy).Label("Disable Git access").OnClick(func() { p.disableWorkspaceGit(view.Revision) })
		case product.GitAccessStartup:
			workspaceFeatureCaption(c, "Git startup", "本次由 --git-executable 与 --git-host-approved 启动参数配置，优先于这里的设置。", t.TextMuted)
		}
	})
}

func (p *NativePage) buildWorkspaceSavepointsRow(c *ui.Context, view product.WorkspaceFeaturesView) {
	v := &p.features
	t := c.Theme()
	on := view.TurnChanges == product.TurnChangesOn || view.TurnChanges == product.TurnChangesStartup
	locked := view.TurnChanges == product.TurnChangesStartup || view.TurnChanges == product.TurnChangesUnsupported
	ui.Column(c.Key("savepoints")).Label("Turn savepoint settings").FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "改动保存点").FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).Grow(1).MinWidth(0)
			if view.TurnChanges == product.TurnChangesStartup {
				connectionPill(c, "由启动参数配置", true)
			}
			value := on
			workspaceControlSwitch(c, "savepoints-switch", &value, v.busy || locked).Label("Turn savepoints").OnChange(func() {
				p.setWorkspaceSavepoints(view.Revision, value)
			})
		})
		for i, line := range hub.TurnChangesDisclosure(p.Service.DataDirectory) {
			workspaceFeatureCaption(c, "Savepoint disclosure "+string(rune('1'+i)), line, t.TextMuted)
		}
		switch view.TurnChanges {
		case product.TurnChangesUnsupported:
			workspaceFeatureCaption(c, "Savepoints unsupported", "当前存储不支持保存点。", t.TextMuted)
		case product.TurnChangesOff:
			workspaceFeatureCaption(c, "Savepoints off", "开启后立即对新发送的轮次生效；关闭后不再记录新的轮次，已有保存点保留，重新开启即可查看和撤销。", t.TextMuted)
		}
		if view.ActiveGit == "" {
			color := t.TextMuted
			if on {
				color = t.Warning
			}
			workspaceFeatureCaption(c, "Savepoints need Git", "Git 仓库里的保存点需要 Git 访问；本次运行未启用 Git，开启保存点后在 Git 仓库里发送会被拒绝并说明原因。", color)
		}
	})
}

// buildWorkspaceGitConfirm is the one explicit Git host approval.
func (p *NativePage) buildWorkspaceGitConfirm(c *ui.Context) {
	v := &p.features
	if !v.confirm || p.Service.WorkspaceFeatures == nil {
		return
	}
	candidate := p.Service.WorkspaceFeatures.Snapshot().Candidate
	cancel := func() {
		if !v.busy {
			v.confirm = false
		}
	}
	kit.Dialog(c, &v.confirm, kit.DialogProps{Label: "Git access confirmation", Width: 560}, func() {
		kit.DialogHeader(c, "启用 Git 访问？", "", nil)
		lines := append(hub.GitAccessDisclosure(candidate), "保存后需重启 Alva 生效：Git 访问在启动时建立，由工作树、仓库导航、会话 Tab 和 Git 保存点共用，运行中不能替换。")
		for i, line := range lines {
			kit.Text(c, line, kit.TextProps{Key: "git-disclosure-" + string(rune('a'+i))})
		}
		if v.problem != "" {
			ui.Text(c, v.problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger)
		}
		kit.DialogFooter(c, func() {
			kit.Button(c, "取消", kit.ButtonProps{Key: "git-confirm-cancel", Disabled: v.busy, OnClick: cancel}).Label("Cancel Git access")
			kit.Button(c, "启用", kit.ButtonProps{Key: "git-confirm", Kind: kit.Primary, Busy: v.busy, Disabled: !candidate.Usable(), OnClick: p.enableWorkspaceGit}).Label("Confirm Git access")
		})
	})
}
