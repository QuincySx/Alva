//go:build desktop

package hubdesktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const localAIToolsTitle = "本机 AI 工具"

type localEnginesPane struct {
	requested, busy bool
	// confirm is the vendor whose enablement awaits explicit confirmation.
	confirm      string
	revision     uint64
	manualVendor string
	manualPath   string
	modelDrafts  map[string]*string
	modelSynced  map[string]string
	problem      string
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
	if p.Service.LocalEngines == nil || v.busy || path == "" || v.manualVendor != vendor {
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
				v.manualVendor, v.manualPath = "", ""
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
			// From the source chooser, return to the manager on confirmation.
			if err == nil && p.connections.mode == "sources" {
				p.connections.localSelected = true
				p.cancelConnectionDraft()
			}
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
			} else {
				delete(v.modelDrafts, vendor)
				delete(v.modelSynced, vendor)
			}
			p.observeConnections()
		})
	}()
}

func splitLocalModelInput(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '\n' || r == '\r'
	})
}

func localEngineModelPlaceholder(vendor string) string {
	switch vendor {
	case "codex", "codex-acp":
		return "可选模型（逗号分隔，如 gpt-5.4, o3）"
	case "claude", "claude-acp":
		return "可选模型（逗号分隔，如 sonnet, opus）"
	case "pi":
		return "可选模型（逗号分隔，如 openai/gpt-4o, sonnet）"
	case "antigravity", "antigravity-cli":
		return "可选模型（逗号分隔）"
	default:
		return "可选模型（逗号分隔）"
	}
}

func (p *NativePage) saveLocalEngineModels(vendor string, revision uint64) {
	v := &p.connections.local
	if p.Service.LocalEngines == nil || v.busy {
		return
	}
	var raw string
	if ptr := v.modelDrafts[vendor]; ptr != nil {
		raw = *ptr
	}
	models := splitLocalModelInput(raw)
	v.busy, v.problem = true, ""
	go func() {
		err := p.Service.LocalEngines.SaveModels(p.ctx, revision, vendor, models)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = localEngineError(err)
			} else {
				delete(v.modelDrafts, vendor)
				delete(v.modelSynced, vendor)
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

// buildLocalEngines is the detail pane for the local agent source.
func (p *NativePage) buildLocalEngines(c *ui.Context) {
	if p.Service.LocalEngines == nil {
		return
	}
	v := &p.connections.local
	t := c.Theme()
	view := p.Service.LocalEngines.Snapshot()
	ui.Column(c.Key("local-agent-detail")).Label("Local CLIs").FillWidth().Grow(1).MinHeight(0).Gap(theme.Space3).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(theme.Space2).Shrink(0).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				ui.Text(c, localAIToolsTitle).Role(ui.RoleHeading).Level(2).FontSize(workspaceFontHeading).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal)
				kit.Help(c, localAIToolsTitle, "接入后，可在 Alva 里选择已登录的本机工具和账号发送任务。")
			})
			workspaceControlIconButton(c, "local-detect", "重新检测", "refresh-cw", "ghost", v.busy).Label("Detect local CLIs").Shrink(0).
				OnClick(func() { p.detectLocalEngines(true) })
		})
		ui.Scroll(c.Key("local-agent-rows")).Label("Local agent details viewport").FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Shrink(0).Padding(0, theme.Space2, theme.Space2, 0).Gap(theme.Space1).Children(func() {
				if view.Detecting || !view.Detected && v.busy {
					ui.Text(c, "正在检测…").Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(t.TextMuted)
				}
				if v.problem != "" {
					ui.Text(c, v.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).TextColor(t.Danger).Wrap()
				}
				for _, row := range view.Rows {
					missing := row.State == product.LocalEngineUnavailable && row.Saved == nil
					if missing && !view.Detected && v.manualVendor != row.Vendor {
						continue
					}
					kit.Divider(c, false)
					p.buildLocalEngineRow(c, view.Revision, row, missing && row.Supported)
				}
			})
		})
	})
}

func (p *NativePage) buildLocalEngineRow(c *ui.Context, revision uint64, row product.LocalEngineRow, manual bool) {
	v := &p.connections.local
	t := c.Theme()
	showManual := v.manualVendor == row.Vendor
	version := row.Candidate.Version
	if row.Saved != nil {
		version = row.Saved.Version
	}
	status, reason, warning, color := "未检测到", row.Problem, "", t.TextMuted
	switch row.State {
	case product.LocalEngineAvailable:
		status = "未接入"
		if row.RequiresProfile && row.Candidate.ConfigDirectory == "" {
			status = "需在终端登录"
			reason = "请先在终端登录 " + row.Name + "。"
		}
	case product.LocalEngineEnabled:
		status, color = "已启用", t.Success
	case product.LocalEngineRestart:
		status, color = "重启后生效", t.Warning
	case product.LocalEngineFailed:
		status, warning, color = "无法启用", row.Problem, t.Danger
	case product.LocalEngineStartup:
		status = "由启动参数配置"
	case product.LocalEngineSoon:
		status = "即将支持"
	case product.LocalEngineUnavailable:
		if row.Candidate.Command != "" && row.Problem != "" {
			status, warning, color = "无法运行", row.Problem, t.Warning
		}
	}
	ui.Column(c.Key("local-" + row.Vendor)).Label("Local CLI " + row.Name).FillWidth().Gap(theme.Space1).Children(func() {
		ui.Row(c).FillWidth().MinHeight(48).Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
			brandAvatar(c, row.Brand, row.Name, 28)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, row.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal).
					SingleLine().Tooltip(version)
				if version != "" {
					ui.Text(c, version).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(t.TextMuted).SingleLine()
				}
			})
			ui.Text(c, status).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).TextColor(color).Width(112).Shrink(0).Tooltip(reason)
			ui.Row(c).Width(80).Shrink(0).Justify(ui.End).Children(func() {
				switch {
				case row.State == product.LocalEngineAvailable && (!row.RequiresProfile || row.Candidate.ConfigDirectory != ""):
					workspaceControlButton(c, "local-use-"+row.Vendor, "接入", "secondary", v.busy).Label("Use local " + row.Name + " account").
						OnClick(func() { v.confirm, v.revision, v.problem = row.Vendor, revision, "" })
				case row.State == product.LocalEngineEnabled || row.State == product.LocalEngineRestart || row.State == product.LocalEngineFailed:
					workspaceControlButton(c, "local-disable-"+row.Vendor, "停用", "ghost", v.busy).Label("Disable local " + row.Name).
						OnClick(func() { p.disableLocalEngine(row.Vendor, revision) })
				case manual && !showManual:
					workspaceControlButton(c, "local-manual", "手动选择", "ghost", v.busy).Label("Choose " + row.Name + " executable").
						Tooltip("手动选择可执行文件").OnClick(func() { v.manualVendor, v.manualPath, v.problem = row.Vendor, "", "" })
				}
			})
		})
		if row.State == product.LocalEngineEnabled && row.Saved != nil {
			synced := strings.Join(row.Saved.Models, ", ")
			if v.modelDrafts == nil {
				v.modelDrafts = make(map[string]*string)
			}
			if v.modelSynced == nil {
				v.modelSynced = make(map[string]string)
			}
			draftPtr := v.modelDrafts[row.Vendor]
			if prev, ok := v.modelSynced[row.Vendor]; !ok || prev != synced || draftPtr == nil {
				copyVal := synced
				draftPtr = &copyVal
				v.modelDrafts[row.Vendor] = draftPtr
				v.modelSynced[row.Vendor] = synced
			}
			ui.Row(c.Key("models")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Padding(0, 0, theme.Space2).Children(func() {
				workspaceControlInput(c, "local-models-"+row.Vendor, draftPtr).Label(row.Name + " models").
					Placeholder(localEngineModelPlaceholder(row.Vendor)).Grow(1).MinWidth(0).Disabled(v.busy)
				workspaceControlButton(c, "local-models-save-"+row.Vendor, "保存模型", "secondary", v.busy || *draftPtr == synced).
					Label("Save " + row.Name + " models").
					OnClick(func() { p.saveLocalEngineModels(row.Vendor, revision) })
			})
		}
		if showManual {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Padding(0, 0, theme.Space2).Children(func() {
				workspaceControlInput(c, "local-manual-path", &v.manualPath).Label(row.Name + " executable path").Placeholder("可执行文件的绝对路径").Grow(1).MinWidth(0).Disabled(v.busy)
				workspaceControlButton(c, "local-manual-cancel", "取消", "ghost", v.busy).Label("Cancel " + row.Name + " executable").
					OnClick(func() { v.manualVendor, v.manualPath, v.problem = "", "", "" })
				workspaceControlButton(c, "local-manual-check", "检查", "secondary", v.busy || strings.TrimSpace(v.manualPath) == "").Label("Check " + row.Name + " executable").
					OnClick(func() { p.checkLocalExecutable(row.Vendor) })
			})
		}
		if warning != "" {
			ui.Text(c, warning).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(color).Wrap()
		}
	})
}

// buildLocalAccountSources shows the same installed agents in the source
// chooser. Both entries use the same explicit enablement sheet.
func (p *NativePage) buildLocalAccountSources(c *ui.Context) {
	v := &p.connections.local
	t := c.Theme()
	view := p.Service.LocalEngines.Snapshot()
	caption := func(text string, color ui.Color) {
		ui.Text(c, text).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(color).Wrap()
	}
	ui.Column(c.Key("local-accounts")).Label("Local agent accounts").FillWidth().Padding(0, 0, 4, 32).Gap(4).Children(func() {
		if view.Detecting || !view.Detected && v.busy {
			caption("正在检测本机 CLI…", t.TextMuted)
		}
		for _, row := range view.Rows {
			ui.Row(c.Key("account-" + row.Vendor)).Label("Local account " + row.Name).FillWidth().MinHeight(44).Gap(8).AlignItems(ui.Center).Children(func() {
				brandAvatar(c, row.Brand, row.Name, 28)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, row.Name).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).SingleLine()
					detail := row.Candidate.Version
					command := row.Candidate.Command
					if row.Saved != nil {
						detail, command = row.Saved.Version, row.Saved.Command
					}
					if command != "" {
						detail = strings.TrimPrefix(detail+" · "+localPathSummary(command), " · ")
					}
					switch {
					case row.State == product.LocalEngineUnavailable && view.Detected:
						detail = "未检测到"
					case row.State == product.LocalEngineAvailable && row.RequiresProfile && row.Candidate.ConfigDirectory == "":
						detail = "需在终端登录"
					case row.State == product.LocalEngineFailed && row.Problem != "":
						detail = row.Problem
					}
					if detail != "" {
						ui.Text(c, detail).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
					}
				})
				switch row.State {
				case product.LocalEngineAvailable:
					if !row.RequiresProfile || row.Candidate.ConfigDirectory != "" {
						workspaceControlButton(c, "use", "接入 "+row.Name, "secondary", v.busy).Label("Use local " + row.Name + " account").
							OnClick(func() { v.confirm, v.revision, v.problem = row.Vendor, view.Revision, "" })
					}
				case product.LocalEngineEnabled:
					connectionStatusText(c, "已启用", true)
				case product.LocalEngineRestart:
					connectionStatusText(c, "重启后生效", false)
				case product.LocalEngineFailed:
					connectionStatusText(c, "无法启用", false)
				case product.LocalEngineStartup:
					connectionStatusText(c, "由启动参数配置", true)
				case product.LocalEngineSoon:
					connectionStatusText(c, "即将支持", false)
				}
			})
		}
		if v.problem != "" {
			ui.Text(c, v.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger).Wrap()
		}
	})
}

func (p *NativePage) localEngineConfirmationRow() product.LocalEngineRow {
	for _, candidate := range p.Service.LocalEngines.Snapshot().Rows {
		if candidate.Vendor == p.connections.local.confirm {
			return candidate
		}
	}
	return product.LocalEngineRow{}
}

func (p *NativePage) cancelLocalEngineConfirmation() {
	if v := &p.connections.local; !v.busy {
		v.confirm = ""
	}
}

func localEngineConfirmationTitle(name string) string {
	return "允许 Alva 使用这台电脑上的 " + name + "？"
}

func (p *NativePage) buildLocalEngineConfirmationContent(c *ui.Context, row product.LocalEngineRow) {
	v := &p.connections.local
	t := c.Theme()
	ui.Text(c, row.Name+"（"+row.Candidate.Version+"）将在你选择的工作区中以你的系统权限读写文件、运行命令。").FontSize(workspaceFontBody).LineHeight(1.5).Wrap()
	for _, line := range product.LocalEngineDisclosure(row.Candidate) {
		ui.Text(c, line).FontSize(workspaceFontBody).LineHeight(1.5).Wrap()
	}
	ui.Text(c, "可执行文件："+row.Candidate.Command).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
	if v.problem != "" {
		ui.Text(c, v.problem).Role(ui.RoleStatus).TextColor(t.Danger)
	}
}

func (p *NativePage) buildLocalEngineConfirmationActions(c *ui.Context, row product.LocalEngineRow) {
	v := &p.connections.local
	kit.DialogFooter(c, func() {
		workspaceControlButton(c, "local-confirm-cancel", "取消", "secondary", v.busy).Label("Cancel local engine").OnClick(p.cancelLocalEngineConfirmation)
		workspaceControlButton(c, "local-confirm", "接入 "+row.Name, "primary", v.busy || !row.Candidate.Usable()).Label("Confirm local engine").OnClick(p.enableLocalEngine)
	}).Shrink(0)
}
