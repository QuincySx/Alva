//go:build desktop

package hubdesktop

import (
	"strings"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceSettingsNavWidth   float32 = theme.SizeNavigation
	workspaceSettingsNavCompact float32 = theme.SizeNavigation - theme.Space8
	workspaceSettingsCompactAt  float32 = 1000
	workspaceSettingsMax        float32 = 960
	workspaceSettingsFormWidth  float32 = 720
)

type workspaceMediaLocation struct {
	branch, mode, source, selection string
	cursor, highWater, request      uint64
	back                            []uint64
}

type workspaceReturnState struct {
	pane, selected  string
	miniappID       string
	generation      uint64
	media           workspaceMediaLocation
	restoreMedia    bool
	restoreMiniapp  bool
	firstConnection bool
}

func workspaceSettingsPane(name string) bool {
	switch name {
	case "preferences", "developer", "connections", "gateway", "remote", "settings-scope",
		"settings-plugins", "settings-rules", "settings-data", "settings-security",
		"settings", "plugins", "tools", "commands", "media-settings", "browser-settings", "memory-settings", "ui-plugins",
		"addon-rtk", "addon-cua", "addon-translate":
		return true
	}
	return false
}

func (p *NativePage) workspaceSettingsCategory() string {
	switch p.pane {
	case "preferences":
		return "general"
	case "connections":
		return "models"
	case "developer":
		return "developer"
	case "gateway":
		return "gateway"
	case "remote":
		return "remote"
	case "settings-scope":
		return p.settingsScope.destination
	case "settings-plugins", "settings", "plugins", "tools", "commands", "media-settings", "browser-settings", "memory-settings", "ui-plugins", "addon-rtk", "addon-cua", "addon-translate":
		return "plugins"
	case "settings-rules":
		return "rules"
	case "settings-data":
		return "data"
	case "settings-security":
		return "security"
	}
	return ""
}

func (p *NativePage) openApplicationSettings() {
	if p.api().Preferences() != nil {
		p.openPreferences()
		return
	}
	p.openWorkspaceSettingsCategory("plugins")
}

func (p *NativePage) openWorkspaceSettingsCategory(category string) {
	p.settingsFind.clearSelection()
	switch category {
	case "general":
		p.openPreferences()
	case "models":
		if p.api().Connections() != nil {
			p.openConnections()
		}
	case "developer":
		p.openDeveloper()
	case "gateway":
		p.setPane("gateway")
	case "remote":
		p.setPane("remote")
	case "rules":
		if p.pane != "settings-rules" {
			p.resetRules()
		}
		p.setPane("settings-rules")
	case "plugins", "data", "security":
		p.setPane("settings-" + category)
		if category == "data" {
			p.detectWorkspaceGit(false)
			p.measureStorage(false)
		}
	}
}

func (p *NativePage) isWorkspaceSettings() bool {
	return workspaceSettingsPane(p.pane)
}

// Settings categories share a single origin; switching categories never creates
// another return step or reconstructs an Inspector page from its first cursor.
func (p *NativePage) workspacePaneDestination(name string) string {
	if name != "connections" {
		p.workspaceReturn.firstConnection = false
	}
	if name != p.pane && (workspaceSettingsPane(name) || p.isWorkspaceSettings()) {
		p.composer.closePopovers()
	}
	if workspaceSettingsPane(name) {
		if !p.isWorkspaceSettings() {
			p.composer.closePopovers()
			p.workspaceReturn = workspaceReturnState{pane: p.pane, selected: p.selected, generation: p.generation}
			if p.pane == miniappStagePane {
				p.workspaceReturn.miniappID = p.miniapp.activePluginID
			}
			if p.pane == "media" {
				v := &p.media
				p.workspaceReturn.media = workspaceMediaLocation{branch: v.Branch, mode: v.Mode, source: v.SourceURI, selection: v.SelectionID,
					cursor: v.Cursor, highWater: v.Page.HighWater, request: v.Request, back: append([]uint64(nil), v.Back...)}
			}
		}
		return name
	}
	if !p.isWorkspaceSettings() {
		return name
	}
	origin := p.workspaceReturn
	p.workspaceReturn = workspaceReturnState{}
	if name != "" || origin.selected != p.selected || origin.generation != p.generation {
		return name
	}
	if origin.pane == miniappStagePane {
		if origin.miniappID == "" {
			return ""
		}
		origin.restoreMiniapp = true
		p.workspaceReturn = origin
	}
	if origin.pane == "media" {
		v := origin.media
		p.media = MediaPane{Branch: v.branch, Mode: v.mode, SourceURI: v.source, SelectionID: v.selection,
			Cursor: v.cursor, Back: v.back, Request: v.request + 1, Page: storage.ArtifactIndexPage{HighWater: v.highWater}}
		origin.restoreMedia = true
		p.workspaceReturn = origin
	}
	return origin.pane
}

func (p *NativePage) buildWorkspaceSettingsCategory(c *ui.Context) {
	if p.pane == "memory-settings" {
		p.buildProjectMemory(c)
		return
	}
	category := p.workspaceSettingsCategory()
	switch category {
	case "plugins":
		// Plugins and tools are application settings; a selected task is only
		// the approval context and may keep its own override.
		p.buildPluginsCategory(c)
		return
	case "data":
		p.buildDataSettings(c)
		return
	case "security":
		p.buildSecuritySettings(c)
		return
	case "rules":
		// Skills belong to a saved project; a selected task only adds its
		// own switches below them.
		p.buildRulesSettings(c)
		return
	}
	ui.Text(c, workspaceScopeLabel(category)).FontSize(workspaceFontHeading).FontWeight(600).LineHeight(1.5)
	ready := p.workspaceNavigationDetailReady() && !p.chat.Busy
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		label := "尚未选择任务"
		if ready {
			label = "当前任务 · " + p.workspaceTitle()
		} else if p.selected != "" {
			label = "当前任务正在读取…"
		}
		ui.Text(c, label).FontSize(workspaceFontBody).LineHeight(1.5).Grow(1).MinWidth(0).SingleLine()
		workspaceControlButton(c, "settings-choose-session", "选择任务", "secondary", p.busy || p.paneBusy).
			Label("Choose settings session").OnClick(func() { p.openWorkspaceSessionChooser(category) })
	})
}

func (p *NativePage) buildDataSettings(c *ui.Context) {
	settingsPageTitle(c, "数据与存储", "")
	settingsScroll(c, "data-settings-scroll", "Data settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			p.buildDataDirectoryGroup(c)
			p.buildStorageUsageGroup(c)
			// Git access and savepoints live here because both keep their data
			// on disk under this directory (managed worktrees, savepoints).
			p.buildWorkspaceFeatures(c)
			p.buildConversationExportGroup(c)
		})
	})
}

// An explicit return reads only its prior metadata page. If a read from before
// Settings is still settling, keep the location until that owner releases it.
func (p *NativePage) restoreWorkspacePane() {
	origin := p.workspaceReturn
	if origin.restoreMiniapp {
		if p.pane != miniappStagePane || p.selected != origin.selected || p.generation != origin.generation {
			p.workspaceReturn = workspaceReturnState{}
			return
		}
		if p.busy || p.paneBusy {
			return
		}
		p.workspaceReturn = workspaceReturnState{}
		if origin.miniappID != "" {
			p.openMiniapp(origin.miniappID)
		} else {
			p.setPane("")
		}
		return
	}
	if !origin.restoreMedia {
		return
	}
	if p.pane != "media" || p.selected != origin.selected || p.generation != origin.generation {
		p.workspaceReturn = workspaceReturnState{}
		return
	}
	if p.paneBusy {
		return
	}
	p.workspaceReturn = workspaceReturnState{}
	p.loadMedia(origin.media.cursor, origin.media.highWater)
}

type workspaceSettingsFind struct {
	open, focus, restoreFocus bool
	query, selected           string
	target                    string // one-shot focus/scroll request, also across async page loads
}

func (f *workspaceSettingsFind) clearSelection() {
	f.selected, f.target = "", ""
}

func (f *workspaceSettingsFind) start() {
	f.open, f.focus = true, true
}

func (f *workspaceSettingsFind) close() {
	*f = workspaceSettingsFind{restoreFocus: true}
}

type settingsControlTarget struct{ category, id, title, terms string }

var settingsControls = [...]settingsControlTarget{
	{"general", "general-theme", "颜色主题", "外观 dark light theme"},
	{"general", "general-code-theme", "代码主题", "语法高亮 代码 配色 diff syntax code theme"},
	{"general", "general-terminal-theme", "终端主题", "外观 终端 配色 terminal theme"},
	{"general", "general-motion", "减弱动效", "动画 motion"},
	{"general", "general-restore", "启动时恢复工作台", "启动 窗口 restore workspace"},
	{"general", "general-keep", "关窗后保持工作台运行", "关闭 窗口 后台 终端 keep running"},
	{"general", "general-size", "聊天字号", "字体大小 font"},
	{"general", "general-reading", "阅读间距", "spacing"},
	{"general", "general-width", "对话宽度", "阅读列宽 width"},
	{"data", "data-git", "检测 Git 安装", "工作树 worktree git access"},
	{"data", "data-savepoint", "改动保存点", "Git 保存点 快照 checkpoint"},
	{"data", "data-directory", "显示数据目录", "文件夹 Finder"},
	{"data", "data-usage", "重新统计存储用量", "存储空间 磁盘 usage"},
	{"data", "data-export", "选择要导出的会话", "会话导出 export"},
	{"models", "models-add-connection", "添加模型连接", "供应商 API Key provider"},
	{"plugins", "plugins-mcp", "MCP 服务器", "工具"},
	{"plugins", "plugins-ui-plugins", "界面插件", "渲染 预览"},
	{"plugins", "plugins-aep", "扩展插件", "AEP"},
	{"plugins", "plugins-tools", "工具", "shell web"},
	{"plugins", "plugins-commands", "Hooks 与诊断", "hooks"},
	{"plugins", "plugins-browser", "浏览器工具", "browser"},
	{"plugins", "plugins-media", "媒体工具", "媒体托底 托底模型 备用模型 图片识别 音频转写 视频理解 视觉输入 语音识别 media fallback image audio video"},
	{"rules", "rules-add-skill", "添加 Skill", "项目技能 skills"},
	{"security", "security-permission", "新任务的默认权限", "审批 授权 默认策略"},
	{"developer", "developer-test", "接入测试", "test"},
	{"developer", "developer-evaluate", "模型评估", "evaluation"},
	{"developer", "developer-tools", "工具评估", "evaluation"},
	{"developer", "developer-agent", "Agent 评估", "evaluation"},
	{"gateway", "gateway-listener", "本机模型 API", "监听 启停 本地服务"},
}

func (p *NativePage) matchingSettingsControls() []settingsControlTarget {
	terms := strings.Fields(strings.ToLower(p.settingsFind.query))
	if len(terms) == 0 {
		return nil
	}
	var hits []settingsControlTarget
	for _, target := range settingsControls {
		if !p.hasSettingsControl(target) {
			continue
		}
		if settingsTermsMatch(strings.ToLower(target.title+" "+target.terms+" "+target.category), terms) {
			hits = append(hits, target)
		}
	}
	return hits
}
func (p *NativePage) hasSettingsControl(t settingsControlTarget) bool {
	switch t.id {
	case "data-savepoint", "data-git":
		return p.api().WorkspaceFeatures() != nil
	case "data-directory", "data-usage":
		return p.api().DataDirectory() != ""
	case "data-export":
		return true
	case "gateway-listener":
		return p.api().Gateway() != nil && !p.gatewayStatus.Closed
	case "models-add-connection":
		return p.api().Connections() != nil
	}
	return t.category != "general" || p.api().Preferences() != nil
}

func (p *NativePage) jumpToSettingsControl(target settingsControlTarget) {
	if target.category != "general" || p.pane != "preferences" {
		p.openWorkspaceSettingsCategory(target.category)
	}
	p.settingsFind.selected, p.settingsFind.target = target.id, target.id
}
func (p *NativePage) locateSetting(id string, control ui.Element) {
	if id == p.settingsFind.selected {
		control.Current(ui.CurrentLocation)
	}
	if id != p.settingsFind.target {
		return
	}
	control.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter})
	if !control.IsDisabled() {
		control.Focus()
	}
	p.settingsFind.target = ""
}

func (p *NativePage) buildSettingsFindHeader(c *ui.Context) {
	find := &p.settingsFind
	ui.Text(c, "设置").FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5).SingleLine()
	ui.Spacer(c).Grow(1)
	if find.open {
		kit.IconButton(c, icon.Close, "关闭设置搜索", kit.IconButtonProps{Key: "close-find", OnClick: find.close})
		return
	}
	button := kit.IconButton(c, icon.Search, "搜索设置", kit.IconButtonProps{Key: "open-find", OnClick: find.start}).KeyShortcuts(ui.Cmd, ui.KeyF)
	if find.restoreFocus {
		button.Focus()
		find.restoreFocus = false
	}
}

func (p *NativePage) buildSettingsFind(c *ui.Context) {
	find := &p.settingsFind
	if !find.open {
		return
	}
	// The native traffic lights can leave less than 60 px in the toolbar.
	// Keep the query above the results, outside their scroll viewport.
	ui.Row(c.Key("settings-find-row")).FillWidth().Shrink(0).Padding(theme.Space2, theme.Space2, 0, theme.Space2).Children(func() {
		input := kit.Input(c, &find.query, kit.InputProps{
			Key: "settings-find", Label: "搜索设置分类", Placeholder: "搜索设置", Leading: icon.Search,
			OnClear: func() { find.clearSelection(); find.focus = true },
		}).Grow(1).MinWidth(0).OnShortcut(0, ui.KeyEscape, find.close).OnChange(find.clearSelection).OnSubmit(p.openFirstSettingsMatch)
		if find.focus {
			input.Focus()
			find.focus = false
		}
	})
}

type settingsCategory struct{ key, title, icon, label, terms string }

var settingsGroups = [...]struct {
	title string
	items []settingsCategory
}{
	{"核心设置", []settingsCategory{
		{"general", "通用", "sliders-horizontal", "General settings", "外观 主题 字号 阅读间距 减弱动效 theme font motion"},
		{"models", "模型与连接", "plug", "Models and connections", "供应商 模型 API Key 密钥 本机账号 Codex Claude Pi Agy"},
		{"security", "权限与安全", "shield", "Permissions and security", "审批 授权 执行策略 approval"},
	}},
	{"能力与数据", []settingsCategory{
		{"rules", "规则与 Skills", "book-open", "Rules and Skills", "指令 技能 项目规则"},
		{"plugins", "插件与工具", "puzzle", "Plugins and tools", "工具 界面插件 MCP 中间件 渲染 预览"},
		{"data", "数据与存储", "database", "Data and storage", "Git 保存点 工作树 数据目录 用量 导出 会话 export worktree"},
	}},
	{"高级", []settingsCategory{
		{"remote", "远程与手机访问", "cloud", "Remote and mobile access", "远程 手机 扫码 中继 relay share mobile"},
		{"gateway", "本机 API", "globe", "Gateway settings", "Gateway 网关 本机 API 服务地址"},
		{"developer", "开发者", "code-xml", "Developer options", "测试 评估 审计 eval"},
	}},
}

func (p *NativePage) settingsCategoryDisabled(key string) bool {
	return key == "general" && p.api().Preferences() == nil || key == "models" && p.api().Connections() == nil
}

func (p *NativePage) settingsCategoryMatches(group string, item settingsCategory, query []string) bool {
	if len(query) == 0 {
		return true
	}
	haystack := strings.ToLower(strings.Join([]string{group, item.title, item.label, item.terms}, " "))
	return !p.settingsCategoryDisabled(item.key) && settingsTermsMatch(haystack, query)
}

func (p *NativePage) openFirstSettingsMatch() {
	if hits := p.matchingSettingsControls(); len(hits) > 0 {
		p.jumpToSettingsControl(hits[0])
		return
	}
	query := strings.Fields(strings.ToLower(p.settingsFind.query))
	if len(query) == 0 {
		return
	}
	for _, group := range settingsGroups {
		for _, item := range group.items {
			if p.settingsCategoryMatches(group.title, item, query) {
				p.openWorkspaceSettingsCategory(item.key)
				return
			}
		}
	}
}

func (p *NativePage) buildWorkspaceSettingsNavigation(c *ui.Context) {
	current := p.workspaceSettingsCategory()
	ui.Scroll(c.Key("settings-navigation")).Role(ui.RoleNavigation).Label("Settings categories").Fill().MinHeight(0).
		Children(func() {
			ui.Column(c).FillWidth().Padding(theme.Space4+theme.Space1, theme.Space2, theme.Space3, theme.Space2).Gap(theme.Space6).Children(func() {
				query := strings.Fields(strings.ToLower(p.settingsFind.query))
				hits := p.matchingSettingsControls()
				matches := len(hits)
				if len(hits) > 0 {
					ui.Column(c.Key("control-results")).FillWidth().Gap(theme.Space1).Children(func() {
						for _, hit := range hits {
							selected := hit.id == p.settingsFind.selected
							row := kit.ListRow(c, hit.title, kit.ListRowProps{
								Key: hit.id, Selected: selected,
								OnClick: func() { p.jumpToSettingsControl(hit) },
							}).Role(ui.RoleButton).Label("定位" + hit.title)
							if selected {
								row.Current(ui.CurrentLocation)
							}
						}
					})
				}
				for _, group := range settingsGroups {
					var shown []settingsCategory
					for _, item := range group.items {
						if p.settingsCategoryMatches(group.title, item, query) {
							shown = append(shown, item)
						}
					}
					if len(shown) == 0 {
						continue
					}
					matches += len(shown)
					ui.Column(c.Key(group.title)).FillWidth().MinWidth(0).Gap(theme.Space2).Children(func() {
						ui.Text(c, group.title).Role(ui.RoleHeading).Level(2).Padding(0, theme.Space2).
							FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal).TextColor(c.Theme().TextMuted)
						ui.Column(c.Key("categories")).FillWidth().Gap(theme.Space1).Children(func() {
							for _, item := range shown {
								disabled := p.settingsCategoryDisabled(item.key)
								selected := current == item.key
								row := workspaceAction(c, "settings-"+item.key, item.title, item.icon, selected).
									Height(theme.ControlHeight).Label(item.label).Disabled(disabled).
									OnClick(func() { p.openWorkspaceSettingsCategory(item.key) })
								if selected {
									row.Current(ui.CurrentPage)
								}
								if disabled {
									row.Description("此安装未提供此项设置。")
								}
							}
						})
					})
				}
				if matches == 0 {
					kit.Text(c, "没有匹配的设置", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
				}
			})
		})
}

func settingsTermsMatch(haystack string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

func (p *NativePage) buildWorkspaceSettings(c *ui.Context) {
	t := c.Theme()
	viewport, _ := c.Size()
	navWidth, padY, padX := workspaceSettingsNavWidth, float32(theme.Space6), float32(theme.Space6+theme.Space3)
	if viewport <= workspaceSettingsCompactAt {
		navWidth, padY, padX = workspaceSettingsNavCompact, theme.Space4, theme.Space4
	}
	// Focused elements and open popups handle Escape before a window
	// shortcut. A shell shortcut would also dismiss Settings under a Select.
	p.bindWorkspaceNavigationShortcuts(c)
	c.OnWindowShortcut(ui.Cmd, ui.KeyF, p.settingsFind.start)
	workspaceShell(c).Children(func() {
		ui.Column(c.Key("settings-navigation-column")).Label("Settings navigation column").Width(navWidth).Shrink(0).
			FillHeight().Gap(workspaceHeaderGap).Children(func() {
			workspaceColumnToolbar(c, "settings-navigation-header", "Settings navigation header", workspaceLeftSafeInset(c, workspaceWindowInset), workspaceWindowInset, func() {
				p.buildSettingsFindHeader(c)
			})
			workspaceNavigationSurface(c, "settings-navigation-surface", "Settings navigation").FillWidth().Children(func() {
				p.buildSettingsFind(c)
				p.buildWorkspaceSettingsNavigation(c)
			})
		})
		gap := float32(theme.Space4 + theme.Space1)
		maxWidth := workspaceSettingsMax
		if p.pane != "connections" && p.pane != "developer" {
			maxWidth = workspaceSettingsFormWidth
		}
		subpage := p.workspaceSettingsCategory() == "plugins" && p.pane != "settings-plugins" && p.pane != "memory-settings" && p.pane != "settings-scope"
		ui.Column(c.Key("settings-main-column")).Label("Settings main column").Grow(1).MinWidth(0).FillHeight().Gap(workspaceHeaderGap).Children(func() {
			mainLeft := workspaceWindowInset + navWidth + workspaceRegionGap
			workspaceColumnToolbar(c, "settings-header", "Settings header", workspaceLeftSafeInset(c, mainLeft), workspaceRightSafeInset(c), func() {
				kit.NavBackButton(c, kit.NavBackProps{
					Key:     "settings-back-workspace",
					Text:    "返回工作台",
					Label:   "Back to workspace",
					Tooltip: p.routeBackTooltip(),
					OnClick: func() { p.navigateBackRoute(c) },
				})
				if subpage {
					ui.Icon(c, workspaceIcon("chevron-right")).Size(workspaceIconSmall, workspaceIconSmall).TextColor(c.Theme().TextMuted)
					crumbs := []kit.NavCrumb{{
						Key:      "settings-category-back",
						Text:     "插件与工具",
						Label:    "Back to settings category",
						Disabled: p.paneBusy,
						OnClick:  func() { p.openWorkspaceSettingsCategory("plugins") },
					}}
					if leaf := workspaceSettingsSubpageTitle(p.pane); leaf != "" {
						crumbs = append(crumbs, kit.NavCrumb{Key: "settings-subpage-leaf", Text: leaf})
					}
					kit.NavBreadcrumbs(c, "settings-subpage-crumbs", crumbs)
				}
			})
			workspaceMainSurface(c, "settings-main", "Settings main surface").AlignItems(ui.Start).Children(func() {
				ui.Column(c).Label("Settings body").FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Children(func() {
					ui.Column(c.Key("settings-content")).Label("Settings content").FillWidth().MinWidth(0).MaxWidth(maxWidth).Grow(1).MinHeight(0).Padding(padY, padX).Gap(gap).Children(func() {
						if p.playerBusy {
							workspaceControlButton(c, "pause-playback", "暂停本地播放", "secondary", p.playerStopping).Label("Pause local video and wait for decoder cleanup").OnClick(p.stopPlayback)
						}
						if p.problem != "" {
							ui.Text(c, p.problem).Role(ui.RoleStatus).TextColor(t.Danger).FontSize(workspaceFontBody)
						}
						p.buildInteractionEntry(c)
						p.buildApprovals(c)
						p.buildQuestions(c)
						if p.pane == "developer" {
							p.buildDeveloper(c)
							return
						}
						if p.pane == "connections" {
							p.buildConnections(c)
							return
						}
						if p.pane == "preferences" {
							p.buildPreferences(c)
							return
						}
						if p.pane == "settings-scope" {
							p.buildWorkspaceScopeChooser(c)
							return
						}
						if p.pane == "gateway" {
							p.buildGateway(c)
							return
						}
						if p.pane == "remote" {
							p.buildRemoteSettings(c)
							return
						}
						if p.pane == "addon-rtk" {
							p.buildRTKAddonSettings(c)
							return
						}
						if p.pane == "addon-cua" {
							p.buildCuaDriverAddonSettings(c)
							return
						}
						if p.pane == "addon-translate" {
							p.buildTranslateAddonSettings(c)
							return
						}
						if p.pane == "settings-plugins" || p.pane == "settings-rules" || p.pane == "settings-data" || p.pane == "settings-security" || p.pane == "memory-settings" {
							p.buildWorkspaceSettingsCategory(c)
							return
						}
						p.buildWorkspacePane(c)
					})
				})
			})
		})
	})
}
