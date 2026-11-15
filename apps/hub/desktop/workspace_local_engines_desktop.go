// INPUT: Shared LocalEnginesService snapshot (detected CLIs, saved choices, live state) and native MyGo controls
// OUTPUT: "检测到本机 CLI" section of the connection manager, the "使用本机账号" confirmation sheet and manual executable check
// POS: [L7 Hub UI] Page-local view state only; detection, saving and registration stay in the product service and bootstrap
//go:build desktop

package hubdesktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

type localEnginesPane struct {
	requested, busy bool
	// confirm is the vendor whose enablement awaits explicit confirmation.
	confirm    string
	revision   uint64
	manual     bool
	manualPath string
	problem    string
}

// detectLocalEngines runs once per settings visit unless asked again; it only
// locates executables and runs `--version`.
func (p *NativePage) detectLocalEngines(force bool) {
	v := &p.connections.local
	if p.Service.LocalEngines == nil || v.busy || v.requested && !force {
		return
	}
	v.requested, v.busy, v.problem = true, true, ""
	go func() {
		err := p.Service.LocalEngines.Detect(p.ctx)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = "无法检测本机 CLI：" + err.Error()
			}
		})
	}()
}

func (p *NativePage) checkLocalExecutable(vendor string) {
	v := &p.connections.local
	path := strings.TrimSpace(v.manualPath)
	if p.Service.LocalEngines == nil || v.busy || path == "" {
		return
	}
	v.busy, v.problem = true, ""
	go func() {
		candidate, err := p.Service.LocalEngines.ProbeExecutable(p.ctx, vendor, path)
		p.dispatch(func() {
			v.busy = false
			switch {
			case err != nil:
				v.problem = "检查失败：" + err.Error()
			case !candidate.Usable():
				v.problem = hub.LocalEngineName(vendor) + "：" + candidate.Problem
			default:
				v.manual = false
			}
		})
	}()
}

func (p *NativePage) enableLocalEngine() {
	v := &p.connections.local
	vendor, revision := v.confirm, v.revision
	if p.Service.LocalEngines == nil || v.busy || vendor == "" {
		return
	}
	v.busy, v.problem = true, ""
	go func() {
		err := p.Service.LocalEngines.Enable(p.ctx, revision, vendor)
		p.dispatch(func() {
			v.busy, v.confirm = false, ""
			if err != nil {
				v.problem = localEngineError(err)
			}
			p.observeConnections()
		})
	}()
}

func (p *NativePage) disableLocalEngine(vendor string, revision uint64) {
	v := &p.connections.local
	if p.Service.LocalEngines == nil || v.busy {
		return
	}
	v.busy, v.problem = true, ""
	go func() {
		err := p.Service.LocalEngines.Disable(p.ctx, revision, vendor)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = localEngineError(err)
			}
			p.observeConnections()
		})
	}()
}

func localEngineError(err error) string {
	if errors.Is(err, hub.ErrLocalEnginesConflict) {
		return "本机 CLI 设置已在其他窗口更改，请重新确认。"
	}
	return "操作失败：" + err.Error()
}

// localPathSummary keeps the home prefix short and the tail readable.
func localPathSummary(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home+string(filepath.Separator)) {
		path = "~" + path[len(home):]
	}
	if len([]rune(path)) <= 24 {
		return path
	}
	return "…" + string(filepath.Separator) + filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path))
}

// buildLocalEngines is the design's "检测到本机 CLI" block in the left column.
func (p *NativePage) buildLocalEngines(c *ui.Context) {
	if p.Service.LocalEngines == nil {
		return
	}
	v := &p.connections.local
	t := c.Theme()
	view := p.Service.LocalEngines.Snapshot()
	ui.Column(c).Label("Local CLIs").FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "检测到本机 CLI").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).Grow(1)
			workspaceIconAction(c, "local-detect", "Detect local CLIs", "refresh-cw").Disabled(v.busy).OnClick(func() { p.detectLocalEngines(true) })
		})
		if view.Detecting || !view.Detected && v.busy {
			ui.Text(c, "正在检测…").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
		}
		// The first supported CLI that was not found offers a hand-chosen executable.
		var missing *product.LocalEngineRow
		for _, row := range view.Rows {
			if row.State == product.LocalEngineUnavailable && row.Saved == nil {
				if missing == nil && row.Supported && view.Detected {
					entry := row
					missing = &entry
				}
				continue
			}
			p.buildLocalEngineRow(c, view.Revision, row)
		}
		if missing != nil {
			name, vendor := missing.Name, missing.Vendor
			ui.Text(c, "未检测到 "+name).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
			if !v.manual {
				workspaceControlButton(c, "local-manual", "手动选择可执行文件", "ghost", v.busy).Label("Choose " + name + " executable").OnClick(func() { v.manual = true })
			} else {
				workspaceControlInput(c, "local-manual-path", &v.manualPath).Label(name + " executable path").Placeholder("可执行文件的绝对路径").FillWidth()
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					workspaceControlButton(c, "local-manual-cancel", "取消", "ghost", v.busy).Label("Cancel " + name + " executable").OnClick(func() { v.manual, v.problem = false, "" })
					workspaceControlButton(c, "local-manual-check", "检查", "secondary", v.busy || strings.TrimSpace(v.manualPath) == "").Label("Check " + name + " executable").OnClick(func() { p.checkLocalExecutable(vendor) })
				})
			}
		}
		if v.problem != "" {
			ui.Text(c, v.problem).FontSize(workspaceFontCaption).LineHeight(1.5).Role(ui.RoleStatus).TextColor(t.Danger)
		}
	})
}

func (p *NativePage) buildLocalEngineRow(c *ui.Context, revision uint64, row product.LocalEngineRow) {
	v := &p.connections.local
	t := c.Theme()
	version, command := row.Candidate.Version, row.Candidate.Command
	if row.Saved != nil {
		version, command = row.Saved.Version, row.Saved.Command
	}
	ui.Column(c.Key("local-" + row.Vendor)).Label("Local CLI " + row.Name).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			connectionAvatar(c, row.Name, 28)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, row.Name).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).SingleLine()
				if version != "" {
					ui.Text(c, version).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
				}
				if command != "" {
					ui.Text(c, localPathSummary(command)).Label("Local CLI path " + command).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
				}
			})
		})
		switch row.State {
		case product.LocalEngineAvailable:
			if row.Candidate.ConfigDirectory == "" {
				ui.Text(c, "未找到 "+row.Name+" 的本机登录目录，请先在终端登录 "+row.Name+"。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
				return
			}
			workspaceControlButton(c, "local-use-"+row.Vendor, "使用本机账号", "secondary", v.busy).Label("Use local " + row.Name + " account").FillWidth().
				OnClick(func() { v.confirm, v.revision, v.problem = row.Vendor, revision, "" })
		case product.LocalEngineEnabled, product.LocalEngineRestart, product.LocalEngineFailed:
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				switch row.State {
				case product.LocalEngineEnabled:
					connectionPill(c, "已启用", true)
				case product.LocalEngineRestart:
					connectionPill(c, "重启后生效", false)
				default:
					connectionPill(c, "无法启用", false)
				}
				ui.Box(c).Grow(1)
				workspaceControlButton(c, "local-disable-"+row.Vendor, "停用", "ghost", v.busy).Label("Disable local " + row.Name).
					OnClick(func() { p.disableLocalEngine(row.Vendor, revision) })
			})
			switch row.State {
			case product.LocalEngineRestart:
				ui.Text(c, "已保存。本次运行已注册另一份 "+row.Name+" 配置，重启 Alva 后使用新的设置。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
			case product.LocalEngineFailed:
				ui.Text(c, row.Problem).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger)
			}
		case product.LocalEngineStartup:
			ui.Row(c).Children(func() { connectionPill(c, "由启动参数配置", true) })
		case product.LocalEngineSoon:
			ui.Row(c).Children(func() { connectionPill(c, "即将支持", false) })
		default:
			if row.Problem != "" {
				ui.Text(c, row.Problem).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
			}
		}
	})
}

// buildLocalEngineConfirm is the one explicit host/account approval: the CLI
// runs commands in the user's workspaces with the user's own local account.
func (p *NativePage) buildLocalEngineConfirm(c *ui.Context) {
	v := &p.connections.local
	t := c.Theme()
	var row product.LocalEngineRow
	for _, candidate := range p.Service.LocalEngines.Snapshot().Rows {
		if candidate.Vendor == v.confirm {
			row = candidate
		}
	}
	cancel := func() {
		if !v.busy {
			v.confirm = ""
		}
	}
	c.OnShortcut(0, ui.KeyEscape, cancel)
	ui.Column(c).Label("Local CLI confirmation").FillWidth().MaxWidth(560).Shrink(0).Padding(24).Gap(12).
		Radius(16).Background(t.Surface).DrawOver(func(painter *ui.Painter, r ui.Rect) { painter.Stroke(r, t.Border, 16, 1) }).Children(func() {
		ui.Text(c, "使用本机 "+row.Name+" 账号？").FontSize(workspaceFontHeading).FontWeight(600).LineHeight(1.5)
		lines := []string{
			row.Name + "（" + row.Candidate.Version + "）将在你选择的工作区中以你的系统权限读写文件、运行命令。",
			"可执行文件：" + row.Candidate.Command,
			"账号：使用本机 " + row.Name + " 的登录（" + row.Candidate.ConfigDirectory + "）。该目录只由 " + row.Name + " 自己读取，Alva 不读取、不保存其中的登录信息。",
		}
		if engine, err := hub.DefaultLocalEngine(row.Candidate, 0); err == nil && engine.CodexSandbox == "workspaceWrite" && engine.CodexApprovalPolicy == "onRequest" {
			lines = append(lines, "默认策略：只有工作区可写、网络关闭；需要更多权限时 "+row.Name+" 会先请你批准。")
		}
		lines = append(lines, "启用后它会出现在输入框的模型选择里，可随时在这里停用。")
		for _, line := range lines {
			ui.Text(c, line).FontSize(workspaceFontBody).LineHeight(1.5)
		}
		if v.problem != "" {
			ui.Text(c, v.problem).Role(ui.RoleStatus).TextColor(t.Danger)
		}
		ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
			workspaceControlButton(c, "local-confirm-cancel", "取消", "secondary", v.busy).Label("Cancel local engine").OnClick(cancel)
			workspaceControlButton(c, "local-confirm", "使用本机账号", "primary", v.busy || !row.Candidate.Usable()).Label("Confirm local engine").OnClick(p.enableLocalEngine)
		})
	})
}
