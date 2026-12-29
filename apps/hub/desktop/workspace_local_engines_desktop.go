//go:build desktop

package hubdesktop

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/modelmenu"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const localAIToolsTitle = "本机 AI 工具"

type localEnginesPane struct {
	requested, busy bool
	// confirm is the vendor whose enablement awaits explicit confirmation.
	confirm           string
	revision          uint64
	manualVendor      string
	manualPath        string
	customVendor      string
	installMenuVendor string
	modelsRequested   map[string]bool
	modelsExpanded    map[string]bool
	modelDrafts       map[string]*string
	modelGroupFilter  map[string]string
	modelSearchQuery  map[string]*string
	problem           string
}

// detectLocalEngines runs once per settings visit unless asked again; it only
// locates executables and runs `--version`.
func (p *NativePage) detectLocalEngines(force bool) {
	v := &p.connections.local
	if p.api().LocalEngines() == nil || v.busy || v.requested && !force {
		return
	}
	v.requested, v.busy, v.problem = true, true, ""
	go func() {
		err := p.api().LocalEngines().Detect(p.ctx)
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
	if p.api().LocalEngines() == nil || v.busy || path == "" || v.manualVendor != vendor {
		return
	}
	v.busy, v.problem = true, ""
	go func() {
		candidate, err := p.api().LocalEngines().ProbeExecutable(p.ctx, vendor, path)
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
	if p.api().LocalEngines() == nil || v.busy || vendor == "" {
		return
	}
	v.busy, v.problem = true, ""
	go func() {
		err := p.api().LocalEngines().Enable(p.ctx, revision, vendor)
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
			if err == nil {
				p.refreshPresentation()
				p.refreshLocalEngineModels(vendor, false)
			}
		})
	}()
}

func (p *NativePage) disableLocalEngine(vendor string, revision uint64) {
	v := &p.connections.local
	if p.api().LocalEngines() == nil || v.busy {
		return
	}
	v.busy, v.problem = true, ""
	go func() {
		err := p.api().LocalEngines().Disable(p.ctx, revision, vendor)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = localEngineError(err)
			} else {
				delete(v.modelDrafts, vendor)
				delete(v.modelsRequested, vendor)
				p.refreshPresentation()
			}
			p.observeConnections()
		})
	}()
}

func (p *NativePage) refreshLocalEngineModels(vendor string, force bool) {
	v := &p.connections.local
	if p.api().LocalEngines() == nil {
		return
	}
	if v.modelsRequested == nil {
		v.modelsRequested = make(map[string]bool)
	}
	if v.modelsRequested[vendor] && !force {
		return
	}
	v.modelsRequested[vendor] = true
	go func() {
		_, err := p.api().LocalEngines().RefreshModels(p.ctx, vendor)
		p.dispatch(func() {
			if err != nil && force {
				v.problem = hub.LocalEngineName(vendor) + " 获取模型失败：" + err.Error()
			}
			if err == nil {
				p.refreshPresentation()
			}
			p.observeConnections()
		})
	}()
}

func (p *NativePage) toggleLocalEngineModel(vendor string, revision uint64, current []string, modelID string) {
	v := &p.connections.local
	if p.api().LocalEngines() == nil || v.busy {
		return
	}
	next := make([]string, 0, len(current)+1)
	found := false
	for _, existing := range current {
		if existing == modelID {
			found = true
			continue
		}
		next = append(next, existing)
	}
	if !found {
		next = append(next, modelID)
	}
	v.busy, v.problem = true, ""
	go func() {
		err := p.api().LocalEngines().SaveModels(p.ctx, revision, vendor, next)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = localEngineError(err)
			} else {
				p.refreshPresentation()
			}
			p.observeConnections()
		})
	}()
}

func (p *NativePage) addLocalEngineCustomModels(vendor string, revision uint64, current []string) {
	v := &p.connections.local
	if p.api().LocalEngines() == nil || v.busy {
		return
	}
	var raw string
	if ptr := v.modelDrafts[vendor]; ptr != nil {
		raw = *ptr
	}
	added := splitLocalModelInput(raw)
	if len(added) == 0 {
		return
	}
	next := append(append([]string(nil), current...), added...)
	v.busy, v.problem = true, ""
	go func() {
		err := p.api().LocalEngines().SaveModels(p.ctx, revision, vendor, next)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = localEngineError(err)
			} else {
				if ptr := v.modelDrafts[vendor]; ptr != nil {
					*ptr = ""
				}
				p.refreshPresentation()
			}
			p.observeConnections()
		})
	}()
}

func (p *NativePage) installLocalEngine(vendor, method string) {
	v := &p.connections.local
	if p.api().LocalEngines() == nil || v.busy {
		return
	}
	v.busy, v.installMenuVendor, v.problem = true, "", ""
	go func() {
		err := p.api().LocalEngines().Install(p.ctx, vendor, method)
		p.dispatch(func() {
			v.busy = false
			if err != nil {
				v.problem = err.Error()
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
		return "添加自定义模型 ID（如 o3-pro）"
	case "claude", "claude-acp":
		return "添加自定义模型 ID（如 claude-opus-4-6）"
	case "pi":
		return "添加自定义模型 ID（如 openrouter/deepseek-r1）"
	default:
		return "添加自定义模型 ID（可选）"
	}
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
	if p.api().LocalEngines() == nil {
		return
	}
	v := &p.connections.local
	t := c.Theme()
	view := p.api().LocalEngines().Snapshot()
	detecting := view.Detecting || !view.Detected && v.busy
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
				if v.problem != "" {
					ui.Text(c, v.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).TextColor(t.Danger).Wrap()
				}
				for _, row := range view.Rows {
					missing := row.State == product.LocalEngineUnavailable && row.Saved == nil
					kit.Divider(c, false)
					installing := view.InstallingVendor == row.Vendor
					rowPending := (row.Detecting || (detecting && !row.Detected)) && row.Saved == nil && !installing
					p.buildLocalEngineRow(c, view.Revision, row, view.Installers, missing && row.Supported && row.Detected, rowPending, installing, view.InstallingMethod)
				}
			})
		})
	})
}

func (p *NativePage) buildLocalEngineRow(c *ui.Context, revision uint64, row product.LocalEngineRow, installers []string, manual, pending, installing bool, installMethod string) {
	v := &p.connections.local
	t := c.Theme()
	showManual := v.manualVendor == row.Vendor
	canInstall := manual && row.NPMPackage != "" && len(installers) > 0
	version := row.Candidate.Version
	if row.Saved != nil {
		version = row.Saved.Version
	}
	status, reason, warning, color := "未检测到", row.Problem, "", t.TextMuted
	if installing {
		status, reason = "安装中…", "正在通过 "+installMethod+" 安装 "+row.NPMPackage
	} else if pending {
		status, reason = "", ""
	} else {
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
			} else if row.NPMPackage != "" {
				reason = "未找到 " + row.Binary + "（支持通过 mise / npm 安装 " + row.NPMPackage + "）"
			}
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
			if status != "" {
				pillBg := workspacePalette(c).subtle
				dotColor := color
				if color == t.Success || color == t.Warning || color == t.Danger {
					pillBg = color.Alpha(.10)
				}
				pill := ui.Row(c.Key("status-pill")).Shrink(0).Height(22).Padding(0, 8).Gap(5).Radius(theme.RadiusPill).
					Background(pillBg).AlignItems(ui.Center).Tooltip(reason)
				pill.Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dotColor)
					ui.Text(c, status).FontSize(workspaceFontCaption).LineHeight(1.3).TextColor(color).SingleLine()
				})
			}
			ui.Row(c).MinWidth(80).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(4).Children(func() {
				switch {
				case installing:
					p.workspaceLoadingIcon(c.Key("installing"), 14, t.TextMuted).Label("正在安装 " + row.Name)
				case pending:
					p.workspaceLoadingIcon(c.Key("detecting"), 14, t.TextMuted).Label("正在检测 " + row.Name)
				case row.State == product.LocalEngineAvailable && (!row.RequiresProfile || row.Candidate.ConfigDirectory != ""):
					workspaceControlButton(c, "local-use-"+row.Vendor, "接入", "secondary", v.busy).Label("Use local " + row.Name + " account").
						OnClick(func() { v.confirm, v.revision, v.problem = row.Vendor, revision, "" })
				case row.State == product.LocalEngineEnabled || row.State == product.LocalEngineRestart || row.State == product.LocalEngineFailed:
					if row.State == product.LocalEngineEnabled && row.Saved != nil {
						expanded := v.modelsExpanded[row.Vendor]
						lbl := "模型"
						if len(row.Saved.Models) > 0 {
							lbl = "模型 · " + strconv.Itoa(len(row.Saved.Models))
						}
						if expanded {
							lbl = "收起"
						}
						workspaceControlButton(c, "local-models-toggle-"+row.Vendor, lbl, "ghost", v.busy).
							Label("Manage " + row.Name + " models").
							Tooltip("可选：管理已保存模型（启动时也可直接选）").
							Expanded(expanded).
							OnClick(func() {
								if v.modelsExpanded == nil {
									v.modelsExpanded = make(map[string]bool)
								}
								v.modelsExpanded[row.Vendor] = !expanded
							})
					}
					workspaceControlButton(c, "local-disable-"+row.Vendor, "停用", "ghost", v.busy).Label("Disable local " + row.Name).
						OnClick(func() { p.disableLocalEngine(row.Vendor, revision) })
				case manual && !showManual:
					if canInstall {
						btn := workspaceControlButton(c, "local-install-"+row.Vendor, "安装", "secondary", v.busy).Label("Install " + row.Name).
							Expanded(v.installMenuVendor == row.Vendor).
							OnClick(func() {
								if v.installMenuVendor == row.Vendor {
									v.installMenuVendor = ""
								} else {
									v.installMenuVendor = row.Vendor
								}
							})
						p.buildLocalInstallMenu(c, btn, row, installers)
					}
					workspaceControlButton(c, "local-manual", "手动选择", "ghost", v.busy).Label("Choose " + row.Name + " executable").
						Tooltip("手动选择可执行文件").OnClick(func() { v.manualVendor, v.manualPath, v.installMenuVendor, v.problem = row.Vendor, "", "", "" })
				}
			})
		})
		if row.State == product.LocalEngineEnabled && row.Saved != nil {
			p.refreshLocalEngineModels(row.Vendor, false)
			if !v.modelsExpanded[row.Vendor] {
				return
			}
			selectedSet := make(map[string]bool, len(row.Saved.Models))
			for _, id := range row.Saved.Models {
				selectedSet[id] = true
			}
			var catalog []string
			seen := make(map[string]bool)
			appendUnique := func(ids []string) {
				for _, id := range ids {
					if id != "" && !seen[id] {
						seen[id] = true
						catalog = append(catalog, id)
					}
				}
			}
			appendUnique(row.DiscoveredModels)
			appendUnique(row.Saved.Models)
			appendUnique(hub.SuggestedLocalModels(row.Vendor))
			if v.modelDrafts == nil {
				v.modelDrafts = make(map[string]*string)
			}
			draftPtr := v.modelDrafts[row.Vendor]
			if draftPtr == nil {
				empty := ""
				draftPtr = &empty
				v.modelDrafts[row.Vendor] = draftPtr
			}
			ui.Column(c.Key("models")).FillWidth().Gap(theme.Space2).Padding(0, 0, theme.Space2, 40).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
					ui.Text(c, "可选模型").FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted).Grow(1)
					if row.DiscoveringModels {
						p.workspaceLoadingIcon(c.Key("discovering-models"), 12, t.TextMuted).Label("正在获取 " + row.Name + " 模型")
					} else {
						workspaceControlIconButton(c, "local-models-refresh-"+row.Vendor, "获取模型", "refresh-cw", "ghost", v.busy).
							Label("Refresh " + row.Name + " models").
							OnClick(func() { p.refreshLocalEngineModels(row.Vendor, true) })
					}
				})
				if len(catalog) > 0 {
					if v.modelGroupFilter == nil {
						v.modelGroupFilter = make(map[string]string)
					}
					if v.modelSearchQuery == nil {
						v.modelSearchQuery = make(map[string]*string)
					}
					searchPtr := v.modelSearchQuery[row.Vendor]
					if searchPtr == nil {
						empty := ""
						searchPtr = &empty
						v.modelSearchQuery[row.Vendor] = searchPtr
					}
					if len(catalog) >= 8 {
						workspaceControlInput(c, "local-models-search-"+row.Vendor, searchPtr).Label("Search " + row.Name + " models").
							Placeholder("筛选模型…").FillWidth().Disabled(v.busy)
					}
					q := strings.ToLower(strings.TrimSpace(*searchPtr))
					filteredCatalog := catalog
					if q != "" {
						filteredCatalog = make([]string, 0, len(catalog))
						for _, id := range catalog {
							if strings.Contains(strings.ToLower(id), q) {
								filteredCatalog = append(filteredCatalog, id)
							}
						}
					}
					inputs := make([]modelmenu.Input, 0, len(filteredCatalog))
					for _, id := range filteredCatalog {
						inputs = append(inputs, modelmenu.Input{ID: id, Name: id})
					}
					groups := modelmenu.Classify(inputs, false)
					activeGroup := v.modelGroupFilter[row.Vendor]
					if activeGroup != "" && groups.Active() {
						found := false
						for _, b := range groups.Buckets {
							if b.Label == activeGroup {
								found = true
								break
							}
						}
						if !found {
							activeGroup = ""
							v.modelGroupFilter[row.Vendor] = ""
						}
					} else if !groups.Active() {
						activeGroup = ""
					}
					buildModelGroupFilterBar(c, "local-group-filter-"+row.Vendor, row.Name+" model series", activeGroup, groups, func(next string) {
						v.modelGroupFilter[row.Vendor] = next
					})
					renderChip := func(modelID string) {
						checked := selectedSet[modelID]
						pill := ui.ButtonBase(c.Key("model-chip-"+modelID)).
							Label("Toggle "+row.Name+" model "+modelID).Role(ui.RoleCheckBox).Checked(checked).
							Height(28).Padding(0, 10).Gap(5).Radius(theme.RadiusCtrl).
							AlignItems(ui.Center).Justify(ui.Center).Disabled(v.busy).
							OnClick(func() { p.toggleLocalEngineModel(row.Vendor, revision, row.Saved.Models, modelID) })
						if checked {
							pill.Background(workspacePalette(c).selection).TextColor(t.Accent)
						} else if pill.Hovered() || pill.FocusVisible() {
							pill.Background(workspacePalette(c).hover).TextColor(t.Text)
						} else {
							pill.Background(workspacePalette(c).subtle).TextColor(t.Text)
						}
						pill.Children(func() {
							if checked {
								ui.Icon(c, workspaceIcon("check")).Size(12, 12).Shrink(0)
							}
							ui.Text(c, modelID).FontSize(workspaceFontCaption).FontWeight(500).LineHeight(1.3).SingleLine()
						})
					}
					if groups.Active() && activeGroup == "" && q == "" {
						byGroup := make(map[string][]string, len(groups.Buckets))
						for _, id := range filteredCatalog {
							lbl := groups.LabelFor(id, id)
							byGroup[lbl] = append(byGroup[lbl], id)
						}
						ui.Column(c.Key("model-chips-grouped")).FillWidth().Gap(6).Children(func() {
							for _, bucket := range groups.Buckets {
								ids := byGroup[bucket.Label]
								if len(ids) == 0 {
									continue
								}
								ui.Row(c.Key("series-" + bucket.Label)).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
									ui.Text(c, bucket.Label).FontSize(workspaceFontCaption).FontWeight(600).TextColor(t.TextMuted).Width(52).Padding(4, 0, 0, 0).SingleLine().Shrink(0)
									ui.Row(c.Key("chips")).Grow(1).MinWidth(0).Wrap().Gap(6).Children(func() {
										for _, id := range ids {
											renderChip(id)
										}
									})
								})
							}
						})
					} else {
						ui.Row(c.Key("model-chips")).FillWidth().Wrap().Gap(6).Children(func() {
							for _, id := range filteredCatalog {
								if activeGroup != "" && groups.Active() && groups.LabelFor(id, id) != activeGroup {
									continue
								}
								renderChip(id)
							}
						})
					}
				}
				customExpanded := v.customVendor == row.Vendor || strings.TrimSpace(*draftPtr) != ""
				if !customExpanded {
					toggle := ui.ButtonBase(c.Key("custom-model-toggle-"+row.Vendor)).
						Label("Add custom model for "+row.Name).Height(28).Padding(0, 10).Radius(theme.RadiusCtrl).
						AlignItems(ui.Center).Justify(ui.Center).AlignSelf(ui.Start).Disabled(v.busy).
						Background(workspacePalette(c).subtle).TextColor(t.TextMuted).
						OnClick(func() { v.customVendor = row.Vendor })
					if toggle.Hovered() || toggle.FocusVisible() {
						toggle.Background(workspacePalette(c).hover).TextColor(t.Text)
					}
					toggle.Children(func() {
						ui.Text(c, "+ 自定义").FontSize(workspaceFontCaption).FontWeight(500).LineHeight(1.3).SingleLine()
					})
				} else {
					ui.Row(c.Key("custom-model-add")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
						workspaceControlInput(c, "local-models-"+row.Vendor, draftPtr).Label(row.Name + " models").
							Placeholder(localEngineModelPlaceholder(row.Vendor)).Grow(1).MinWidth(0).Disabled(v.busy)
						workspaceControlButton(c, "local-models-save-"+row.Vendor, "添加模型", "secondary", v.busy || strings.TrimSpace(*draftPtr) == "").
							Label("Save " + row.Name + " models").
							OnClick(func() { p.addLocalEngineCustomModels(row.Vendor, revision, row.Saved.Models) })
						workspaceControlButton(c, "local-models-cancel-"+row.Vendor, "取消", "ghost", v.busy).
							Label("Cancel custom model for " + row.Name).
							OnClick(func() { v.customVendor = ""; *draftPtr = "" })
					})
				}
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

// buildLocalAccountSources lays out all supported local AI tools directly
// inside the Add Connection chooser, reusing the same confirmation sheet.
func (p *NativePage) buildLocalAccountSources(c *ui.Context, query string) bool {
	v := &p.connections.local
	t := c.Theme()
	view := p.api().LocalEngines().Snapshot()
	detecting := view.Detecting || !view.Detected && v.busy
	type entry struct {
		row        product.LocalEngineRow
		detail     string
		pending    bool
		installing bool
	}
	entries := make([]entry, 0, len(view.Rows))
	for _, row := range view.Rows {
		installing := view.InstallingVendor == row.Vendor
		pending := (row.Detecting || (detecting && !row.Detected)) && row.Saved == nil && !installing
		detail := row.Candidate.Version
		command := row.Candidate.Command
		if row.Saved != nil {
			detail, command = row.Saved.Version, row.Saved.Command
		}
		if command != "" {
			detail = strings.TrimPrefix(detail+" · "+localPathSummary(command), " · ")
		}
		if installing {
			detail = "正在通过 " + view.InstallingMethod + " 安装…"
		} else if !pending {
			switch {
			case row.State == product.LocalEngineUnavailable && row.Detected:
				detail = "未检测到"
			case row.State == product.LocalEngineAvailable && row.RequiresProfile && row.Candidate.ConfigDirectory == "":
				detail = "需在终端登录"
			case row.State == product.LocalEngineFailed && row.Problem != "":
				detail = row.Problem
			}
		} else {
			detail = ""
		}
		haystack := strings.ToLower(row.Name + " " + row.Vendor + " " + localAIToolsTitle + " " + detail)
		if query != "" && !strings.Contains(haystack, query) {
			continue
		}
		entries = append(entries, entry{row: row, detail: detail, pending: pending, installing: installing})
	}
	if len(entries) == 0 {
		return false
	}
	ui.Column(c.Key("local-accounts")).Label("Local agent accounts").FillWidth().Padding(theme.Space2, 0, 0, 0).Gap(4).Children(func() {
		ui.Text(c, localAIToolsTitle).Role(ui.RoleHeading).Level(2).Padding(0, 8).FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.5).TextColor(t.TextMuted)
		for _, item := range entries {
			row, detail, pending, installing := item.row, item.detail, item.pending, item.installing
			canInstall := row.State == product.LocalEngineUnavailable && row.Detected && row.Supported && row.NPMPackage != "" && len(view.Installers) > 0
			ui.Row(c.Key("account-"+row.Vendor)).Label("Local account "+row.Name).FillWidth().MinHeight(48).Padding(4, 8).Gap(8).AlignItems(ui.Center).Children(func() {
				brandAvatar(c, row.Brand, row.Name, 28)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, row.Name).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).SingleLine()
					if detail != "" {
						hint := ""
						if row.State == product.LocalEngineUnavailable && row.NPMPackage != "" {
							hint = "未找到 " + row.Binary + "（支持通过 mise / npm 安装 " + row.NPMPackage + "）"
						}
						ui.Text(c, detail).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine().Tooltip(hint)
					}
				})
				switch {
				case installing:
					ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
						p.workspaceLoadingIcon(c.Key("installing"), 14, t.TextMuted).Label("正在安装 " + row.Name)
					})
				case pending:
					ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
						p.workspaceLoadingIcon(c.Key("detecting"), 14, t.TextMuted).Label("正在检测 " + row.Name)
					})
				case row.State == product.LocalEngineAvailable:
					if !row.RequiresProfile || row.Candidate.ConfigDirectory != "" {
						workspaceControlButton(c, "use", "接入", "secondary", v.busy).Label("Use local " + row.Name + " account").
							OnClick(func() { v.confirm, v.revision, v.problem = row.Vendor, view.Revision, "" })
					}
				case canInstall:
					btn := workspaceControlButton(c, "install-"+row.Vendor, "安装", "secondary", v.busy).Label("Install " + row.Name).
						Expanded(v.installMenuVendor == row.Vendor).
						OnClick(func() {
							if v.installMenuVendor == row.Vendor {
								v.installMenuVendor = ""
							} else {
								v.installMenuVendor = row.Vendor
							}
						})
					p.buildLocalInstallMenu(c, btn, row, view.Installers)
				case row.State == product.LocalEngineEnabled:
					connectionStatusText(c, "已启用", true)
				case row.State == product.LocalEngineRestart:
					connectionStatusText(c, "重启后生效", false)
				case row.State == product.LocalEngineFailed:
					connectionStatusText(c, "无法启用", false)
				case row.State == product.LocalEngineStartup:
					connectionStatusText(c, "由启动参数配置", true)
				case row.State == product.LocalEngineSoon:
					connectionStatusText(c, "即将支持", false)
				}
			})
		}
		if v.problem != "" {
			ui.Text(c, v.problem).Role(ui.RoleStatus).Padding(0, 8).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger).Wrap()
		}
	})
	return true
}

func (p *NativePage) buildLocalInstallMenu(c *ui.Context, anchor ui.Element, row product.LocalEngineRow, installers []string) {
	v := &p.connections.local
	open := v.installMenuVendor == row.Vendor
	if !open {
		return
	}
	t := c.Theme()
	kit.Popover(c.Key("install-menu-"+row.Vendor), anchor, &open, kit.PopoverProps{
		Label: "Install " + row.Name + " options",
		Width: 320,
		Configure: func(panel ui.Element) {
			panel.AttachTo(anchor, ui.AnchorTopRight, ui.AnchorBottomRight).Margin(4, 0, 0, 0).Padding(theme.Space2)
		},
	}, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			for _, method := range installers {
				_, _, display, ok := hub.LocalInstallCommand(row.NPMPackage, method)
				if !ok {
					continue
				}
				title := "用 " + method + " 安装"
				item := ui.ButtonBase(c.Key("install-method-"+method)).Label("Install "+row.Name+" with "+method).
					FillWidth().MinWidth(0).Padding(6, 8).Radius(8).AlignItems(ui.Start).Justify(ui.Start).Disabled(v.busy).
					OnClick(func() { p.installLocalEngine(row.Vendor, method) })
				if item.Hovered() || item.FocusVisible() {
					item.Background(workspacePalette(c).hover)
				}
				item.Children(func() {
					ui.Column(c).FillWidth().MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal).TextColor(t.Text).SingleLine()
						ui.Text(c, display).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
					})
				})
			}
		})
	})
	if !open && v.installMenuVendor == row.Vendor {
		v.installMenuVendor = ""
	}
}

func (p *NativePage) localEngineConfirmationRow() product.LocalEngineRow {
	for _, candidate := range p.api().LocalEngines().Snapshot().Rows {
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
	kit.Divider(c, false)
	kit.DialogFooter(c, func() {
		workspaceControlButton(c, "local-confirm-cancel", "取消", "ghost", v.busy).Height(36).Label("Cancel local engine").OnClick(p.cancelLocalEngineConfirmation)
		workspaceControlButton(c, "local-confirm", "接入 "+row.Name, "primary", v.busy || !row.Candidate.Usable()).Height(36).Label("Confirm local engine").OnClick(p.enableLocalEngine)
	}).Shrink(0)
}
