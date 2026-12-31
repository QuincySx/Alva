//go:build desktop

package hubdesktop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/platform/system/process"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// shellSandboxSupported reports whether the host OS can enforce an OS shell sandbox.
// Overridden only in white-box desktop tests.
var shellSandboxSupported = func() bool {
	return process.SandboxEffective(&process.SandboxPolicy{WorkspaceDir: "/"})
}

func (p *NativePage) chooseSettingsPath(target *string, label string, directory bool) {
	if p.window == nil || p.settingsForm.saving {
		return
	}
	epoch, pane := p.settingsForm.epoch, p.pane
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: p.window, Directory: directory, Title: "选择" + label})
		p.dispatch(func() {
			if p.settingsForm.epoch != epoch || p.pane != pane {
				return
			}
			if err != nil {
				p.settingsForm.problem = err.Error()
				return
			}
			if len(paths) > 0 {
				*target = paths[0]
			}
		})
	}()
}

func (p *NativePage) openSettingsPane(pane string) {
	if p.paneBusy {
		return
	}
	p.setPane(pane)
}

// openSettings opens the plugins and tools overview for the selected task.
func (p *NativePage) openSettings()    { p.openSettingsPane("settings-plugins") }
func (p *NativePage) openMCPSettings() { p.openSettingsPane("settings") }
func (p *NativePage) openTools() {
	p.openSettingsPane("tools")
	if p.pane == "tools" && p.selected != "" {
		p.shellJobs = nil
		p.shellJobAction("", "", false) // Owned background jobs of the selected task.
	}
}
func (p *NativePage) openCommands()        { p.openSettingsPane("commands") }
func (p *NativePage) openBrowserSettings() { p.openSettingsPane("browser-settings") }
func (p *NativePage) openMediaSettings()   { p.openSettingsPane("media-settings") }
func (p *NativePage) openAEP()             { p.openSettingsPane("plugins") }
func (p *NativePage) settingsItemsOn(kind string) (on, total int) {
	for _, item := range p.settingsForm.view.Items {
		if item.Kind == kind {
			total++
			if item.Enabled {
				on++
			}
		}
	}
	return on, total
}

func (p *NativePage) buildPluginsCategory(c *ui.Context) {
	p.ensureSettingsForm(nil)
	f := &p.settingsForm
	p.settingsScopedTitle(c, "插件与工具", "")
	p.buildSettingsStatus(c)
	if !f.loaded {
		return
	}
	settingsScroll(c, "plugins-settings-scroll", "Plugins and tools settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			count := func(kind string) string {
				on, total := p.settingsItemsOn(kind)
				if total == 0 {
					return "未配置"
				}
				return fmt.Sprintf("%d 个，%d 个已启用", total, on)
			}
			hooksOn, hooks := p.settingsItemsOn(hub.CapabilityHook)
			diagOn, diags := p.settingsItemsOn(hub.CapabilityDiagnostic)
			toolsOn := 0
			for _, kind := range []string{hub.CapabilityPlanning, hub.CapabilityNotebook, hub.CapabilityInteraction, hub.CapabilityUtility, hub.CapabilityShell, hub.CapabilityWeb} {
				on, _ := p.settingsItemsOn(kind)
				toolsOn += on
			}
			state := func(kind string) string {
				if on, _ := p.settingsItemsOn(kind); on > 0 {
					return "已启用"
				}
				return "未启用"
			}
			type entry struct {
				key, title, icon, summary string
				kitIcon                   kiticon.Name
				open                      func()
			}
			section := func(key, title string, items []entry) {
				settingsGroup(c, key, title, "", func() {
					ui.Column(c.Key("items")).FillWidth().Gap(2).Children(func() {
						for _, item := range items {
							control := kit.ListRow(c, item.title, kit.ListRowProps{
								Key: "settings-open-" + item.key, OnClick: item.open, Disabled: p.paneBusy,
								Leading: func() {
									if item.kitIcon != "" {
										kit.Icon(c, item.kitIcon, kit.IconProps{Small: true, Tone: kit.ToneSecondary}).Shrink(0)
									} else {
										ui.Icon(c, workspaceIcon(item.icon)).Size(workspaceIconSmall, workspaceIconSmall).Shrink(0).TextColor(c.Theme().TextMuted)
									}
								},
								Trailing: func() {
									kit.Text(c, item.summary, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "status"}).Shrink(0)
									ui.Icon(c, workspaceIcon("chevron-right")).Size(workspaceIconSmall, workspaceIconSmall).Shrink(0).TextColor(c.Theme().TextMuted)
								},
							}).Role(ui.RoleButton).Label("Open " + item.title).Description(item.summary).MinHeight(38)
							p.locateSetting("plugins-"+item.key, control)
						}
					})
				})
			}
			section("extensions", "扩展与集成", []entry{
				{key: "mcp", title: "MCP 服务器", icon: "plug", summary: count(hub.CapabilityMCP), open: p.openMCPSettings},
				{key: "ui-plugins", title: "界面插件", icon: "sparkles", summary: p.uiPluginsSummary(), open: func() { p.setPane("ui-plugins") }},
				{key: "aep", title: "扩展插件", icon: "puzzle", summary: count(hub.CapabilityAEP), open: p.openAEP},
			})
			section("utilities", "内置工具", []entry{
				{key: "tools", title: "工具", icon: "sliders-horizontal", summary: fmt.Sprintf("%d 项已启用", toolsOn), open: p.openTools},
				{key: "commands", title: "Hooks 与诊断", icon: "terminal", summary: fmt.Sprintf("Hooks %d/%d，诊断 %d/%d", hooksOn, hooks, diagOn, diags), open: p.openCommands},
				{key: "browser", title: "浏览器工具", icon: "globe", summary: state(hub.CapabilityBrowser), open: p.openBrowserSettings},
				{key: "media", title: "媒体工具", kitIcon: kiticon.Image, summary: mediaSettingsSummary(f.view.Capabilities), open: p.openMediaSettings},
				{key: "addon-rtk", title: "RTK 输出压缩", kitIcon: kiticon.Terminal, summary: p.addonRTKSummary(), open: p.openRTKAddonSettings},
				{key: "addon-cua", title: "桌面操控（Cua Driver）", kitIcon: kiticon.Window, summary: p.addonCuaSummary(), open: p.openCuaAddonSettings},
				{key: "addon-translate", title: "通道辅助（翻译与提示词）", icon: "globe", summary: p.addonTranslateSummary(), open: p.openTranslateAddonSettings},
			})
			settingsGroup(c, "settings-capabilities", "Agent 能力", "", func() {
				p.settingsSwitchRow(c, hub.CapabilitySubagents, "", "原生子 Agent", "最多 8 个（并行 2 个），派生仍需审批")
				p.settingsSwitchRow(c, hub.CapabilityMemory, "", "持久记忆", "同项目会话共享，写入仍需审批")
				if p.api().Memory() != nil {
					workspaceControlAction(c, "settings-open-memory", "管理项目记忆", "database", "secondary", false, p.openProjectMemory).AlignSelf(ui.Start)
				}
			})
		})
	})
}

func initToolsEditor(p *NativePage) {
	c := p.settingsForm.view.Capabilities
	e := newSettingsEditor("tools", 0)
	*e.str("shell") = c.Tools.Shell.Executable
	e.setEnv("shell.env", c.Tools.Shell.Env)
	*e.flag("shell.sandbox.enabled") = c.Tools.Shell.Sandbox.Enabled
	*e.flag("shell.sandbox.allow_network") = c.Tools.Shell.Sandbox.AllowNetwork
	*e.flag("web.read") = c.Tools.Web.ReadURLs
	*e.str("web.search") = c.Tools.Web.SearchEndpoint
	e.setList("web.origins", c.Tools.Web.AllowedPrivateOrigins)
	e.setNumber("web.timeout", c.Tools.Web.TimeoutMS)
	e.secondary = len(c.Tools.Web.AllowedPrivateOrigins) > 0 || c.Tools.Web.TimeoutMS != 0
	p.settingsForm.editor = e
}

func (p *NativePage) saveTools() {
	f := &p.settingsForm
	e := f.editor
	var problems product.FieldErrors
	desired := f.view.Capabilities.Clone()
	desired.Tools.Shell.Executable = strings.TrimSpace(*e.str("shell"))
	desired.Tools.Shell.Env = e.environment("shell.env", "tools.shell.env", &problems)
	desired.Tools.Shell.Sandbox.Enabled = *e.flag("shell.sandbox.enabled")
	desired.Tools.Shell.Sandbox.AllowNetwork = desired.Tools.Shell.Sandbox.Enabled && *e.flag("shell.sandbox.allow_network")
	desired.Tools.Web.ReadURLs = *e.flag("web.read")
	desired.Tools.Web.SearchEndpoint = strings.TrimSpace(*e.str("web.search"))
	desired.Tools.Web.AllowedPrivateOrigins = e.values("web.origins")
	desired.Tools.Web.TimeoutMS = e.number("web.timeout", "tools.web.timeout", &problems)
	if len(problems) > 0 {
		f.showFieldErrors(problems)
		return
	}
	p.saveSettingsSection(product.SectionTools, desired, true)
}

func (p *NativePage) buildTools(c *ui.Context) {
	p.ensureSettingsForm(initToolsEditor)
	f := &p.settingsForm
	p.settingsScopedTitle(c, "工具", "可选工具从下一轮对话开始可用；每次调用仍按权限设置询问。")
	p.buildSettingsStatus(c)
	if !f.loaded || f.editor == nil {
		return
	}
	e := f.editor
	settingsScroll(c, "tools-settings-scroll", "Tool settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			settingsGroup(c, "tools-builtin", "内置工具", "", func() {
				p.settingsSwitchRow(c, hub.CapabilityPlanning, "", "任务与笔记", "让 Alva 维护任务清单和计划笔记。")
				p.settingsSwitchRow(c, hub.CapabilityNotebook, "", "Notebook 单元格", "读取和编辑 .ipynb 单元格。")
				p.settingsSwitchRow(c, hub.CapabilityInteraction, "", "向你提问", "需要澄清时在对话里提问。")
				p.settingsSwitchRow(c, hub.CapabilityUtility, "", "实用工具", "偏好记录、工具搜索与等待。")
			})
			settingsGroup(c, "tools-shell", "Shell", "留空可执行文件将使用系统默认 Shell，每次执行按权限设置询问。", func() {
				p.settingsSwitchRow(c, hub.CapabilityShell, "", "启用 Shell", "")
				sandboxEnabled := e.flag("shell.sandbox.enabled")
				sandboxAllowNetwork := e.flag("shell.sandbox.allow_network")
				sandboxSupported := shellSandboxSupported()
				ui.Row(c.Key("check-tools-shell-sandbox-enabled")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Row(c.Key("label")).AlignItems(ui.Center).Gap(8).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, "OS 沙箱").FontSize(workspaceFontBody).LineHeight(1.5).MinWidth(0)
						if !sandboxSupported {
							kit.Badge(c, "当前系统暂不支持", kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "tools-shell-sandbox-unsupported"}).AlignSelf(ui.Center)
						}
					})
					workspaceControlSwitch(c, "tools-shell-sandbox-enabled", sandboxEnabled, f.saving || (!sandboxSupported && !*sandboxEnabled)).
						Label("Toggle tools.shell.sandbox.enabled").
						Tooltip("限制 Shell 仅可写入工作区与临时目录，禁止读取常见凭据目录").
						OnChange(func() {
							if !*sandboxEnabled {
								*sandboxAllowNetwork = false
							}
						})
				})
				if *sandboxEnabled {
					ui.Row(c.Key("check-tools-shell-sandbox-allow-network")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
						ui.Text(c, "允许沙箱联网").FontSize(workspaceFontBody).LineHeight(1.5).Grow(1).MinWidth(0)
						workspaceControlSwitch(c, "tools-shell-sandbox-allow-network", sandboxAllowNetwork, f.saving).
							Label("Toggle tools.shell.sandbox.allow_network")
					})
				}
				p.settingsPathField(c, "tools-shell-executable", "Shell 可执行文件", "tools.shell.executable", "留空使用系统默认（"+hub.DefaultShellExecutable()+"）", e.str("shell"), false)
				p.settingsEnvField(c, "tools-shell-env", "环境变量", "tools.shell.env", "名称", e.env("shell.env"))
			})
			settingsGroup(c, "tools-web", "网页", "读取网页和调用搜索端点会访问网络。", func() {
				p.settingsSwitchRow(c, hub.CapabilityWeb, "", "启用网页工具", "")
				p.settingsCheckRow(c, "tools-web-read", "读取网页", e.flag("web.read"))
				p.settingsTextField(c, "tools-web-search", "搜索端点", "tools.web.search", "https://search.example.com/api", e.str("web.search"))
				p.settingsDisclosure(c, "web", "内网来源与超时", func() {
					p.settingsListField(c, "tools-web-origins", "允许访问的内网来源", "tools.web.origins", "http://192.168.1.10:8080", e.list("web.origins"))
					p.settingsTextField(c, "tools-web-timeout", "超时（毫秒）", "tools.web.timeout", "留空使用默认值，最多 60000", e.str("web.timeout"))
				})
			})

			if p.selected != "" {
				p.buildShellJobs(c)
			}
		})
	})
	p.settingsSaveBar(c, "tools", p.saveTools, func() {
		p.resetSettingsSection(product.SectionTools, "恢复工具默认配置并清空自定义 Shell 与网页配置？")
	})
}

func initCommandsEditor(p *NativePage) { p.settingsForm.editor = nil }

func commandEditor(kind string, index int, command hub.NativeCommand, id, extra string) *settingsEditor {
	e := newSettingsEditor(kind, index)
	*e.str("id") = id
	*e.str("command") = command.Command
	e.setList("args", command.Args)
	e.setEnv("env", command.Env)
	e.setNumber("timeout", command.TimeoutMS)
	e.secondary = len(command.Env) > 0 || command.TimeoutMS != 0
	*e.str("extra") = extra
	return e
}

var hookEvents = []string{"PreToolUse", "PostToolUse", "PostToolUseFailure", "SessionStart", "SessionEnd", "Stop", "UserPromptSubmit", "Notification"}

func (p *NativePage) editCommand(kind string, index int) {
	f := &p.settingsForm
	c := f.view.Capabilities
	f.errors, f.notice = nil, ""
	switch {
	case kind == hub.CapabilityHook && index >= 0:
		hook := c.Commands.Hooks[index]
		f.editor = commandEditor(kind, index, hook.NativeCommand, hook.ID, hook.Matcher)
		*f.editor.str("event") = hook.Event
	case kind == hub.CapabilityHook:
		f.editor = commandEditor(kind, -1, hub.NativeCommand{}, "", "")
		*f.editor.str("event") = hookEvents[0]
	case index >= 0:
		profile := c.Commands.Diagnostics[index]
		f.editor = commandEditor(kind, index, profile.NativeCommand, profile.ID, profile.Description)
	default:
		f.editor = commandEditor(kind, -1, hub.NativeCommand{}, "", "")
	}
}

func (p *NativePage) saveCommand() {
	f := &p.settingsForm
	e := f.editor
	var problems product.FieldErrors
	desired := f.view.Capabilities.Clone()
	id := strings.TrimSpace(*e.str("id"))
	command := hub.NativeCommand{Command: strings.TrimSpace(*e.str("command")), Args: e.values("args")}
	field := e.kind + "." + id
	command.Env = e.environment("env", field+".env", &problems)
	command.TimeoutMS = e.number("timeout", field+".timeout", &problems)
	if len(problems) > 0 {
		f.showFieldErrors(problems)
		return
	}
	if e.kind == hub.CapabilityHook {
		hook := hub.HookSpec{ID: id, Event: *e.str("event"), Matcher: strings.TrimSpace(*e.str("extra")), NativeCommand: command}
		if e.index >= 0 {
			desired.Commands.Hooks[e.index] = hook
		} else {
			desired.Commands.Hooks = append(desired.Commands.Hooks, hook)
		}
	} else {
		profile := hub.DiagnosticSpec{ID: id, Description: strings.TrimSpace(*e.str("extra")), NativeCommand: command}
		if e.index >= 0 {
			desired.Commands.Diagnostics[e.index] = profile
		} else {
			desired.Commands.Diagnostics = append(desired.Commands.Diagnostics, profile)
		}
	}
	p.saveSettingsSection(product.SectionCommands, desired, false)
}

func (p *NativePage) deleteCommand(kind string, index int, label string) {
	f := &p.settingsForm
	f.confirm = &settingsConfirm{open: true, key: "delete-" + kind + "-" + strconv.Itoa(index), message: "删除“" + label + "”？", action: "删除", danger: true, run: func() {
		desired := f.view.Capabilities.Clone()
		if kind == hub.CapabilityHook {
			desired.Commands.Hooks = append(desired.Commands.Hooks[:index:index], desired.Commands.Hooks[index+1:]...)
		} else {
			desired.Commands.Diagnostics = append(desired.Commands.Diagnostics[:index:index], desired.Commands.Diagnostics[index+1:]...)
		}
		p.saveSettingsSection(product.SectionCommands, desired, false)
	}}
}

func (p *NativePage) buildCommands(c *ui.Context) {
	p.ensureSettingsForm(initCommandsEditor)
	f := &p.settingsForm
	title, help := "Hooks 与诊断", "Hooks 在选定事件自动运行；诊断由 Alva 按需调用。命令以你的完整权限运行，保存不会启动它们。"
	if e := f.editor; e != nil {
		title = settingsEditorTitle("诊断命令", e.index)
		if e.kind == hub.CapabilityHook {
			title = settingsEditorTitle("Hook", e.index)
		}
		help += "改动后需要重新启用并批准。"
	}
	p.settingsScopedTitle(c, title, help)
	p.buildSettingsStatus(c)
	if !f.loaded {
		return
	}
	if e := f.editor; e != nil {
		settingsEditorLayout(c, "command-editor-scroll", "Command editor", func() { p.buildCommandEditor(c, e) }, func() {
			workspaceControlButton(c, "command-cancel", "取消", "secondary", f.saving).Label("Cancel command edit").OnClick(func() { f.editor, f.errors = nil, nil })
			p.workspaceControlAction(c, "command-save", "保存", "", "primary", f.saving, p.saveCommand).Label("Save command")
		})
		return
	}
	settingsScroll(c, "command-settings-scroll", "Hooks and diagnostics settings").TrackScroll(&f.listScroll).Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			settingsGroup(c, "commands-hooks", "Hooks", "最多 32 个；超时默认 10 秒，最长 60 秒。", func() {
				if len(f.view.Capabilities.Commands.Hooks) == 0 {
					ui.Text(c, "还没有 Hook。").FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
				}
				for i, hook := range f.view.Capabilities.Commands.Hooks {
					index, hook := i, hook
					if i > 0 {
						ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border.Alpha(.45))
					}
					p.settingsSwitchRowWithActions(c, hub.CapabilityHook, hook.ID, hook.ID+" · "+hook.Event, hook.Command, "", func() {
						workspaceControlIconButton(c, "hook-edit-"+hook.ID, "编辑", "pencil", "ghost", f.saving).Label("Edit hook " + hook.ID).OnClick(func() { p.editCommand(hub.CapabilityHook, index) })
						workspaceControlIconButton(c, "hook-delete-"+hook.ID, "删除", "trash-2", "danger", f.saving).Label("Delete hook " + hook.ID).OnClick(func() { p.deleteCommand(hub.CapabilityHook, index, hook.ID) })
					})
				}
				workspaceControlIconButton(c, "hook-add", "添加 Hook", "plus", "secondary", f.saving || len(f.view.Capabilities.Commands.Hooks) >= 32).Label("Add hook").AlignSelf(ui.Start).OnClick(func() { p.editCommand(hub.CapabilityHook, -1) })
			})
			settingsGroup(c, "commands-diagnostics", "诊断", "最多 16 个；超时默认 30 秒，最长 300 秒。", func() {
				if len(f.view.Capabilities.Commands.Diagnostics) == 0 {
					ui.Text(c, "还没有诊断命令。").FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
				}
				for i, profile := range f.view.Capabilities.Commands.Diagnostics {
					index, profile := i, profile
					if i > 0 {
						ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border.Alpha(.45))
					}
					p.settingsSwitchRowWithActions(c, hub.CapabilityDiagnostic, profile.ID, profile.ID, profile.Description, "", func() {
						workspaceControlIconButton(c, "diagnostic-edit-"+profile.ID, "编辑", "pencil", "ghost", f.saving).Label("Edit diagnostic " + profile.ID).OnClick(func() { p.editCommand(hub.CapabilityDiagnostic, index) })
						workspaceControlIconButton(c, "diagnostic-delete-"+profile.ID, "删除", "trash-2", "danger", f.saving).Label("Delete diagnostic " + profile.ID).OnClick(func() { p.deleteCommand(hub.CapabilityDiagnostic, index, profile.ID) })
					})
				}
				workspaceControlIconButton(c, "diagnostic-add", "添加诊断", "plus", "secondary", f.saving || len(f.view.Capabilities.Commands.Diagnostics) >= 16).Label("Add diagnostic").AlignSelf(ui.Start).OnClick(func() { p.editCommand(hub.CapabilityDiagnostic, -1) })
			})

			if len(f.view.Capabilities.Commands.Hooks) > 0 || len(f.view.Capabilities.Commands.Diagnostics) > 0 {
				ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
					workspaceControlButton(c, "commands-reset", "恢复默认", "ghost", f.saving).Label("Reset commands to defaults").OnClick(func() {
						p.resetSettingsSection(product.SectionCommands, "停用全部 Hooks 和诊断？配置会保留。")
					})
				})
			}
		})
	})
}

func (p *NativePage) buildCommandEditor(c *ui.Context, e *settingsEditor) {
	f := &p.settingsForm
	ui.Column(c.Key("commands-editor")).FillWidth().Gap(12).Children(func() {
		field := e.kind + "." + strings.TrimSpace(*e.str("id"))
		if e.index < 0 {
			p.settingsTextField(c, "command-id", "标识", field+".id", "例如 format-check", e.str("id"))
		}
		if e.kind == hub.CapabilityHook {
			kit.SettingRow(c, kit.SettingRowProps{Title: "触发事件", Key: "command-event"}, func() {
				workspaceControlValueSelect(c, "command-event", e.str("event"), hookEvents).Label("Hook event").Width(188).Disabled(f.saving)
			})
			p.settingsFieldError(c, field+".event")
			p.settingsTextField(c, "command-matcher", "匹配工具（可选）", field+".matcher", "例如 *_file，只允许首尾 *", e.str("extra"))
		} else {
			p.settingsTextField(c, "command-description", "说明", field+".description", "告诉 Alva 何时使用", e.str("extra"))
		}
		p.settingsPathField(c, "command-command", "命令", field+".command", "可执行文件的绝对路径", e.str("command"), false)
		p.settingsListField(c, "command-args", "参数", field+".args", "", e.list("args"))
		p.settingsDisclosure(c, "command", "环境变量与超时", func() {
			p.settingsEnvField(c, "command-env", "环境变量", field+".env", "名称", e.env("env"))
			p.settingsTextField(c, "command-timeout", "超时（毫秒）", field+".timeout", "留空使用默认值", e.str("timeout"))
		})
	})
}

func initBrowserEditor(p *NativePage) {
	b := p.settingsForm.view.Capabilities.Browser
	e := newSettingsEditor("browser", 0)
	*e.str("executable") = b.Executable
	e.setEnv("env", b.Env)
	*e.flag("headless") = b.Headless
	*e.str("proxy") = b.Proxy
	e.setNumber("startup", b.StartupTimeoutMS)
	e.setNumber("operation", b.OperationTimeoutMS)
	e.secondary = b.Proxy != "" || len(b.Env) > 0 || b.OperationTimeoutMS != 0 || b.StartupTimeoutMS != 0
	p.settingsForm.editor = e
}

func (p *NativePage) saveBrowser() {
	f := &p.settingsForm
	e := f.editor
	var problems product.FieldErrors
	desired := f.view.Capabilities.Clone()
	desired.Browser.Executable = strings.TrimSpace(*e.str("executable"))
	desired.Browser.Env = e.environment("env", "browser.env", &problems)
	desired.Browser.Headless = *e.flag("headless")
	desired.Browser.Proxy = strings.TrimSpace(*e.str("proxy"))
	desired.Browser.StartupTimeoutMS = e.number("startup", "browser.startup_timeout", &problems)
	desired.Browser.OperationTimeoutMS = e.number("operation", "browser.operation_timeout", &problems)
	if len(problems) > 0 {
		f.showFieldErrors(problems)
		return
	}
	p.saveSettingsSection(product.SectionBrowser, desired, true)
}

func (p *NativePage) buildBrowserSettings(c *ui.Context) {
	p.ensureSettingsForm(initBrowserEditor)
	f := &p.settingsForm
	p.settingsScopedTitle(c, "浏览器工具", "每轮使用全新的私有配置文件，不读取你浏览器里的登录状态，结束后清理。")
	p.buildSettingsStatus(c)
	if !f.loaded || f.editor == nil {
		return
	}
	e := f.editor
	settingsScroll(c, "browser-settings-scroll", "Browser tool settings").Children(func() {
		ui.Column(c).FillWidth().Gap(16).Children(func() {
			p.settingsSwitchRow(c, hub.CapabilityBrowser, "", "启用浏览器工具", "导航、点击和输入可能产生外部影响，仍需逐次审批。")
			p.settingsPathField(c, "browser-executable", "浏览器可执行文件", "browser.executable", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", e.str("executable"), false)
			p.settingsCheckRow(c, "browser-headless", "无头模式", e.flag("headless"))
			p.settingsDisclosure(c, "browser", "代理、超时与环境变量", func() {
				p.settingsTextField(c, "browser-proxy", "代理（可选）", "browser.proxy", "http://127.0.0.1:7890", e.str("proxy"))
				settingsFieldPair(c, "browser-timeouts", func() {
					p.settingsTextField(c, "browser-startup", "启动超时（毫秒）", "browser.startup_timeout", "留空使用默认值，最多 60000", e.str("startup"))
				}, func() {
					p.settingsTextField(c, "browser-operation", "操作超时（毫秒）", "browser.operation_timeout", "留空使用默认值，最多 60000", e.str("operation"))
				})
				p.settingsEnvField(c, "browser-env", "环境变量", "browser.env", "名称", e.env("env"))
			})
		})
	})
	p.settingsSaveBar(c, "browser", p.saveBrowser, func() {
		p.resetSettingsSection(product.SectionBrowser, "关闭浏览器工具并清空它的配置？")
	})
}

func initMediaEditor(p *NativePage) {
	d := p.settingsForm.view.Capabilities.MediaDecoder
	e := newSettingsEditor("media", 0)
	e.media = p.settingsForm.view.Capabilities.MediaFallback
	*e.str("ffmpeg"), *e.str("ffprobe") = d.FFmpeg, d.FFprobe
	p.settingsForm.editor = e
}

func (p *NativePage) saveMedia() {
	f := &p.settingsForm
	desired := f.view.Capabilities.Clone()
	desired.MediaFallback = f.editor.media
	desired.MediaDecoder.FFmpeg = strings.TrimSpace(*f.editor.str("ffmpeg"))
	desired.MediaDecoder.FFprobe = strings.TrimSpace(*f.editor.str("ffprobe"))
	p.saveSettingsSection(product.SectionMedia, desired, true)
}

func (p *NativePage) buildMediaSettings(c *ui.Context) {
	p.ensureSettingsForm(initMediaEditor)
	f := &p.settingsForm
	p.settingsScopedTitle(c, "媒体工具", "")
	p.buildSettingsStatus(c)
	if !f.loaded || f.editor == nil {
		return
	}
	e := f.editor
	settingsScroll(c, "media-settings-scroll", "Media tool settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			p.buildMediaReaders(c, &e.media)
			p.settingsSwitchRow(c, hub.CapabilityMedia, "", "图片工具", "读取 PNG、JPEG、GIF 并缩放到 512px 以内，不调用外部程序。只有声明支持图片的模型连接才会收到图片。")
			settingsGroup(c, "media-decoder", "视频与 WebP 解码", "使用你指定的 ffmpeg/ffprobe，以完整权限运行。", func() {
				p.settingsSwitchRow(c, hub.CapabilityDecoder, "", "启用外部解码器", "")
				p.settingsPathField(c, "media-ffmpeg", "ffmpeg 路径", "media.ffmpeg", "/opt/homebrew/bin/ffmpeg", e.str("ffmpeg"), false)
				p.settingsPathField(c, "media-ffprobe", "ffprobe 路径", "media.ffprobe", "/opt/homebrew/bin/ffprobe", e.str("ffprobe"), false)
			})
		})
	})
	p.settingsSaveBar(c, "media", p.saveMedia, func() {
		p.resetSettingsSection(product.SectionMedia, "关闭媒体托底和媒体工具，并清空解码器路径？")
	})
}

func initAEPEditor(p *NativePage) { p.settingsForm.editor = nil }

func (p *NativePage) editAEP(index int) {
	f := &p.settingsForm
	f.errors, f.notice = nil, ""
	e := newSettingsEditor(hub.CapabilityAEP, index)
	if index >= 0 {
		entry := f.view.Capabilities.AEP[index]
		*e.str("id"), *e.str("source"), *e.str("interpreter") = entry.ID, entry.SourceDirectory, entry.Interpreter
		e.setList("args", entry.InterpreterArgs)
		e.setEnv("env", entry.Env)
		e.secondary = entry.Interpreter != "" || len(entry.InterpreterArgs) > 0 || len(entry.Env) > 0
	} else if id, err := hub.NewID("aep-"); err == nil {
		*e.str("id") = id
	}
	f.editor = e
}

func (p *NativePage) saveAEPEntry() {
	f := &p.settingsForm
	e := f.editor
	var problems product.FieldErrors
	id := *e.str("id")
	entry := hub.AEPBundle{ID: id, SourceDirectory: strings.TrimSpace(*e.str("source")), Interpreter: strings.TrimSpace(*e.str("interpreter")), InterpreterArgs: e.values("args"), Env: e.environment("env", "aep."+id+".env", &problems)}
	if len(problems) > 0 {
		f.showFieldErrors(problems)
		return
	}
	desired := f.view.Capabilities.Clone()
	if e.index >= 0 {
		desired.AEP[e.index] = entry
	} else {
		desired.AEP = append(desired.AEP, entry)
	}
	p.saveSettingsSection(product.SectionAEP, desired, false)
}

func (p *NativePage) deleteAEP(index int, label string) {
	f := &p.settingsForm
	f.confirm = &settingsConfirm{open: true, key: "delete-aep-" + strconv.Itoa(index), message: "删除扩展插件“" + label + "”？源目录不会被删除。", action: "删除", danger: true, run: func() {
		desired := f.view.Capabilities.Clone()
		desired.AEP = append(desired.AEP[:index:index], desired.AEP[index+1:]...)
		p.saveSettingsSection(product.SectionAEP, desired, false)
	}}
}

func (p *NativePage) buildAEP(c *ui.Context) {
	p.ensureSettingsForm(initAEPEditor)
	f := &p.settingsForm
	title, help := "扩展插件", "JS/Python 插件以你的权限运行；WASM 插件在隔离实例中运行，不能访问文件、环境变量和网络。保存时只检查源目录并记录指纹，不会运行插件。"
	if e := f.editor; e != nil {
		title = settingsEditorTitle("扩展插件", e.index)
		help += "WASM 插件的解释器、参数和环境变量留空。"
	}
	p.settingsScopedTitle(c, title, help)
	p.buildSettingsStatus(c)
	if !f.loaded {
		return
	}
	if e := f.editor; e != nil {
		settingsEditorLayout(c, "aep-editor-scroll", "Extension editor", func() { p.buildAEPEditor(c, e) }, func() {
			workspaceControlButton(c, "aep-cancel", "取消", "secondary", f.saving).Label("Cancel AEP edit").OnClick(func() { f.editor, f.errors = nil, nil })
			p.workspaceControlAction(c, "aep-save", "检查并保存", "", "primary", f.saving, p.saveAEPEntry).Label("Inspect and save AEP")
		})
		return
	}
	settingsScroll(c, "aep-settings-scroll", "Extension settings").TrackScroll(&f.listScroll).Children(func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			workspaceControlIconButton(c, "aep-add", "添加插件", "plus", "primary", f.saving || len(f.view.Capabilities.AEP) >= 8).Label("Add AEP plugin").AlignSelf(ui.Start).OnClick(func() { p.editAEP(-1) })
			if len(f.view.Capabilities.AEP) == 0 {
				ui.Text(c, "还没有扩展插件。").FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
			}
			for i, entry := range f.view.Capabilities.AEP {
				index, entry := i, entry
				if i > 0 {
					ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border.Alpha(.45))
				}
				title := entry.Name
				if title == "" {
					title = entry.ID
				}
				detail := entry.SourceDirectory
				if entry.Version != "" {
					detail = "版本 " + entry.Version + " · " + detail
				}
				p.settingsSwitchRowWithActions(c, hub.CapabilityAEP, entry.ID, title, detail, "", func() {
					workspaceControlIconButton(c, "aep-edit-"+entry.ID, "编辑", "pencil", "ghost", f.saving).Label("Edit AEP " + entry.ID).OnClick(func() { p.editAEP(index) })
					workspaceControlIconButton(c, "aep-delete-"+entry.ID, "删除", "trash-2", "danger", f.saving).Label("Delete AEP " + entry.ID).OnClick(func() { p.deleteAEP(index, title) })
				})
			}

			if len(f.view.Capabilities.AEP) > 0 {
				ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
					workspaceControlButton(c, "aep-reset", "恢复默认", "ghost", f.saving).Label("Reset AEP to defaults").OnClick(func() {
						p.resetSettingsSection(product.SectionAEP, "停用全部扩展插件？配置会保留。")
					})
				})
			}
		})
	})
}

func (p *NativePage) buildAEPEditor(c *ui.Context, e *settingsEditor) {
	id := *e.str("id")
	ui.Column(c.Key("aep-editor")).FillWidth().Gap(12).Children(func() {
		p.settingsPathField(c, "aep-source", "源目录", "aep."+id+".source", "包含 manifest 的插件目录", e.str("source"), true)
		p.settingsDisclosure(c, "interpreter", "JS / Python 运行配置", func() {
			p.settingsPathField(c, "aep-interpreter", "解释器（JS/Python）", "aep."+id+".interpreter", "例如 /opt/homebrew/bin/node", e.str("interpreter"), false)
			p.settingsListField(c, "aep-args", "解释器参数", "aep."+id+".args", "", e.list("args"))
			p.settingsEnvField(c, "aep-env", "环境变量", "aep."+id+".env", "名称", e.env("env"))
		})
		p.settingsFieldError(c, "aep")
	})
}
