//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

// The Hub owns the GUI conversation. Terminal tabs own independent hc
// attachments. A nil selection shows the GUI without ending any terminal.
type terminalDeck struct {
	display           workspaceDisplay
	recovery          recoveryState
	core              workbench.Core
	guiOpen, termOpen bool
	launcherKey       string
	launcherMode      map[string]string // vendor -> "gui" | "cli"
	launcherModel     map[string]string // vendor -> modelID ("" = engine-default)
	visible           []*terminalWorkspace
	painted           []*terminalWorkspace
	focused           *terminalWorkspace
	dirs              map[string]*terminalGroup
	serial            int
	gui               []hub.Session
}
type terminalGroup struct {
	panes                 []*terminalWorkspace
	stacked               bool
	paneWidth             float32
	paneDivider           workspaceSplitterState
	confirm               *terminalWorkspace
	tabs                  []*terminalWorkspace
	active                *terminalWorkspace
	side                  int // -1 before chat, 1 after chat, 0 single
	width                 float32
	splitter              workspaceSplitterState
	dragging, dropPending bool
}

func (p *NativePage) currentGroup() *terminalGroup {
	if p.pane != "" || len(p.termDeck.dirs) == 0 {
		return nil
	}
	return p.termDeck.dirs[p.terminalScope()]
}
func (p *NativePage) terminalScope() string {
	if p.workspaces.scope.RepositoryID != "" {
		return p.workspaces.scope.Path
	}
	if p.selected != "" && p.detail.Session.ID == p.selected {
		return p.detail.Session.Workspace
	}
	return p.workspace
}
func (p *NativePage) showDeckChat() {
	if g := p.currentGroup(); g != nil && g.side == 0 {
		g.selectTab(nil)
	}
}
func (g *terminalGroup) selectTab(r *terminalWorkspace) {
	if g.active != nil && g.active.view != nil {
		g.active.display.open = false
		g.active.view.release()
	}
	g.confirm = nil
	g.active = r
	if r != nil {
		r.takeFocus = true
	}
}
func (p *NativePage) closeManaged(g *terminalGroup, r *terminalWorkspace) {
	i := slices.Index(g.tabs, r)
	if i < 0 {
		return
	}
	var neighbor *terminalWorkspace
	if j := slices.Index(g.panes, r); j >= 0 && len(g.panes) > 1 {
		neighbor = g.panes[(j+1)%len(g.panes)]
	}
	if g.confirm == r {
		g.confirm = nil
	}
	g.removePane(r)
	g.tabs = slices.Delete(g.tabs, i, i+1)
	r.disconnect()
	if g.active != nil && g.active != r {
		g.active.takeFocus = true
	}
	if g.active == r {
		g.active = nil
		if neighbor != nil {
			g.selectTab(neighbor)
		} else if len(g.tabs) > 0 {
			g.selectTab(g.tabs[min(i, len(g.tabs)-1)])
		} else {
			g.side = 0
		}
	}
}
func (p *NativePage) closeManagedTabs() {
	for _, g := range p.termDeck.dirs {
		for _, r := range g.tabs {
			r.disconnect()
		}
	}
	p.termDeck.dirs = nil
	p.termDeck.visible = nil
	p.termDeck.painted = nil
}
func (p *NativePage) launchTerminal(cfg workbench.CLILaunch) {
	if p.pane != "" || p.busy || p.workspaceComposerLoading() && !p.workspaceDeveloperEmpty() {
		return
	}
	dir, err := p.terminalDirectory()
	if err != nil {
		p.problem = err.Error()
		return
	}
	p.launchTerminalIn(dir, cfg)
}
func (p *NativePage) launchTerminalIn(dir string, cfg workbench.CLILaunch) {
	if p.pane != "" {
		return
	}
	client, err := p.termDeck.core.Open(dir, cfg)
	if err != nil {
		p.problem = err.Error()
		return
	}
	p.problem = ""
	p.composer.closePopovers()
	p.finishWorkspaceVoiceForNavigation()
	p.mountTerminal(p.terminalScope(), dir, cfg, client)
}
func (p *NativePage) mountTerminal(key, dir string, cfg workbench.CLILaunch, client *workbench.Local) *terminalWorkspace {
	client.SetVisible(false)
	d := &p.termDeck
	if d.dirs == nil {
		d.dirs = map[string]*terminalGroup{}
	}
	g := d.dirs[key]
	if g == nil {
		g = &terminalGroup{}
		d.dirs[key] = g
	}
	d.serial++
	r := &terminalWorkspace{managed: true, launchConfig: cfg, local: client, client: client, launchDir: dir, tabKey: fmt.Sprintf("hc-%d", d.serial)}
	g.tabs = append(g.tabs, r)
	g.selectTab(r)
	r.watch(p, client.Terminal())
	return r
}
func (p *NativePage) quickGUI(target hub.Target) {
	p.showDeckChat()
	if p.workspaces.scope.RepositoryID != "" {
		p.newConversationWithTarget(target)
		return
	}
	dir := p.terminalScope()
	title := "Alva Agent"
	if target.EngineID != "" {
		title = hub.LocalEngineShortName(target.EngineID)
	}
	p.busy = true
	go func() {
		session, err := p.api().CreateWithRoute(p.ctx, title, dir, target)
		p.dispatch(func() {
			p.busy = false
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.termDeck.gui = append(p.termDeck.gui, session)
			p.selectSession(session.ID)
			p.refreshWorkspaceNavigation()
		})
	}()
}
func (p *NativePage) applyQuickTarget(target hub.Target) {
	if target.EngineID == "" || p.selected != "" {
		return
	}
	if err := p.api().ValidateTarget(target); err != nil {
		p.problem = err.Error()
		return
	}
	p.composer.target = target
	p.markWorkspaceDraftEdited()
}
func (p *NativePage) quickGUIWithModel(base hub.Target, modelID string) {
	if modelID == "" || modelID == "engine-default" || base.EngineID == "" || base.EngineID == "alva" {
		p.quickGUI(base)
		return
	}
	target := base
	target.ModelID = modelID
	// If this discovered model isn't registered on the saved local engine yet,
	// save it seamlessly before creating the route so ValidateTarget admits it.
	if local := p.api().LocalEngines(); local != nil && hub.IsLocalEngineTarget(base) {
		snap := local.Snapshot()
		for _, row := range snap.Rows {
			if row.Vendor == base.EngineID && row.State == product.LocalEngineEnabled && row.Saved != nil {
				if !slices.Contains(row.Saved.Models, modelID) {
					next := append(slices.Clone(row.Saved.Models), modelID)
					rev := snap.Revision
					p.busy = true
					go func() {
						err := local.SaveModels(p.ctx, rev, base.EngineID, next)
						p.dispatch(func() {
							p.busy = false
							if err != nil {
								p.problem = err.Error()
								return
							}
							p.quickGUI(target)
						})
					}()
					return
				}
				break
			}
		}
	}
	p.quickGUI(target)
}

func (p *NativePage) launcherVendorCatalog(vendor string) (models []string, discovering bool) {
	seen := map[string]bool{}
	add := func(ids []string) {
		for _, id := range ids {
			if id != "" && id != "engine-default" && !seen[id] {
				seen[id] = true
				models = append(models, id)
			}
		}
	}
	if local := p.api().LocalEngines(); local != nil {
		snap := local.Snapshot()
		for _, row := range snap.Rows {
			if row.Vendor == vendor {
				discovering = row.DiscoveringModels
				add(row.DiscoveredModels)
				if row.Saved != nil {
					add(row.Saved.Models)
				}
				break
			}
		}
	}
	add(hub.SuggestedLocalModels(vendor))
	return models, discovering
}

func (p *NativePage) quickButton(c *ui.Context, terminal bool) {
	d := &p.termDeck
	open, other := &d.guiOpen, &d.termOpen
	if terminal {
		open, other = other, open
	}
	anchor := workspaceIconAction(c, "quick-open", "Quick open tab", "plus").Tooltip("新建对话或打开终端").
		Expanded(*open).Shrink(0).Disabled(p.busy || p.workspaces.loading).
		OnClick(func() {
			*other = false
			*open = !*open
			if !*open {
				d.launcherKey = ""
			}
		})
	if !*open {
		return
	}
	routes := p.quickRoutes()
	var selectedRoute *quickRoute
	if d.launcherKey != "" {
		for i := range routes {
			if routes[i].key == d.launcherKey {
				selectedRoute = &routes[i]
				break
			}
		}
		if selectedRoute == nil {
			d.launcherKey = ""
		}
	}
	width, height := c.Size()
	panelWidth := float32(248)
	if selectedRoute != nil {
		panelWidth = 516
	}
	available := max(0, height-anchor.Bounds().Y-anchor.Bounds().H-14)
	kit.Popover(c.Key("launch-menu"), anchor, open, kit.PopoverProps{Label: "Quick launcher", Width: panelWidth, Configure: func(panel ui.Element) {
		if anchor.Bounds().X+panelWidth+6 > width {
			panel.AttachTo(anchor, ui.AnchorBottomRight, ui.AnchorTopRight)
		} else {
			panel.AttachTo(anchor, ui.AnchorBottomLeft, ui.AnchorTopLeft)
		}
		panel.MaxWidthPercent(95).MaxHeight(available).Margin(5, 0, 0, 0)
	}}, func() {
		action := func(key, title, icon string, run func()) ui.Element {
			item := workspaceAction(c, key, title, icon, false).Role(ui.RoleMenuItem).FocusRing(false).
				Height(30).Shrink(0).OnClick(func() {
				*open = false
				d.launcherKey = ""
				if !p.busy && !p.workspaces.loading {
					run()
				}
			})
			if item.FocusVisible() {
				item.Background(workspacePalette(c).selection)
				if c.Preferences().HighContrast {
					item.FocusRing(true)
				}
			}
			return item
		}
		section := func(title string) {
			ui.Text(c, title).FontSize(workspaceFontCaption).FontWeight(500).TextColor(c.Theme().TextMuted).Padding(10, 8, 3, 8).Shrink(0)
		}
		routeVendor := func(r quickRoute) string {
			if r.target.EngineID != "" {
				return r.target.EngineID
			}
			return r.cli.Vendor
		}
		routeRow := func(prefix string, route quickRoute, title, iconName, tip string, defaultMode string, run func()) {
			vendor := routeVendor(route)
			active := selectedRoute != nil && selectedRoute.key == route.key
			ui.Row(c.Key(prefix+"-row-"+route.key)).FillWidth().AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
				btn := workspaceAction(c, prefix+"-"+route.key, title, iconName, active).Role(ui.RoleMenuItem).FocusRing(false).
					Height(30).Grow(1).MinWidth(0).Tooltip(tip).OnClick(func() {
					*open = false
					d.launcherKey = ""
					if !p.busy && !p.workspaces.loading {
						run()
					}
				})
				if btn.FocusVisible() {
					btn.Background(workspacePalette(c).selection)
				}
				if vendor != "" && vendor != "alva" {
					chevron := workspaceIconAction(c, prefix+"-cfg-"+route.key, "Configure "+route.title+" launch", "chevron-right").
						Size(26, 26).Shrink(0).Tooltip("选择模型与 GUI / TUI 模式").OnClick(func() {
						if d.launcherKey == route.key {
							d.launcherKey = ""
							return
						}
						d.launcherKey = route.key
						if d.launcherMode == nil {
							d.launcherMode = map[string]string{}
						}
						if d.launcherMode[vendor] == "" {
							d.launcherMode[vendor] = defaultMode
						}
						p.refreshLocalEngineModels(vendor, false)
					})
					if active {
						chevron.TextColor(c.Theme().Accent)
					}
				}
			})
		}

		ui.Row(c.Key("launch-split")).FillWidth().AlignItems(ui.Start).MaxHeight(max(0, available-12)).Gap(0).Children(func() {
			ui.Scroll(c).Label("Quick launcher actions").Column().Width(236).Shrink(0).FocusGroup(ui.Vertical).
				MaxHeight(max(0, available-16)).Children(func() {
				var guiRoutes, acpRoutes, cliRoutes []quickRoute
				for _, v := range routes {
					if v.target.EngineID != "" {
						if isACPEngineID(v.target.EngineID) {
							acpRoutes = append(acpRoutes, v)
						} else {
							guiRoutes = append(guiRoutes, v)
						}
					}
					if localTerminalSupported && v.terminal {
						cliRoutes = append(cliRoutes, v)
					}
				}

				section("Agent GUI")
				action("new-chat", "新建 Alva 对话", "message-square", func() { p.quickGUI(hub.Target{}) }).AutoFocus()
				for _, v := range guiRoutes {
					route := v
					vendor := routeVendor(route)
					routeRow("chat", route, route.title+" 对话", "message-square", "GUI 通道 · 点击直接启动", "gui", func() {
						p.quickGUIWithModel(route.target, d.launcherModel[vendor])
					})
				}

				if len(acpRoutes) > 0 {
					section("Agent ACP")
					for _, v := range acpRoutes {
						route := v
						vendor := routeVendor(route)
						routeRow("acp", route, route.title+" 对话", "plug", "ACP 协议通道（结构化 GUI）· 点击直接启动", "gui", func() {
							p.quickGUIWithModel(route.target, d.launcherModel[vendor])
						})
					}
				}

				if localTerminalSupported {
					section("Agent CLI（终端）")
					action("shell", "新建本机终端", "terminal", func() { p.launchTerminal(workbench.CLILaunch{}) })
					for _, v := range cliRoutes {
						route := v
						vendor := routeVendor(route)
						routeRow("cli", route, route.title+" 终端", "terminal", "CLI 终端 TUI 通道 · 点击直接启动", "cli", func() {
							cliCfg := route.cli
							cliCfg.Model = d.launcherModel[vendor]
							p.launchTerminal(cliCfg)
						})
					}
				}

				section("已有终端")
				action("existing-local", localTerminalListLabel, "plug", func() { p.openTerminalConnection(false) })
				action("existing-ssh", remoteTerminalListLabel, "globe", func() { p.openTerminalConnection(true) })
				if p.api().Connections() != nil {
					ui.Box(c).FillWidth().Height(1).Shrink(0).Margin(5, 0).Background(c.Theme().Border)
					action("cli-settings", "管理模型与连接…", "settings", p.openConnections)
				}
			})

			if selectedRoute != nil {
				route := *selectedRoute
				vendor := routeVendor(route)
				canGUI := route.target.EngineID != ""
				canCLI := localTerminalSupported && route.terminal
				mode := d.launcherMode[vendor]
				if mode == "" || (mode == "gui" && !canGUI) || (mode == "cli" && !canCLI) {
					if canGUI {
						mode = "gui"
					} else {
						mode = "cli"
					}
				}
				models, discovering := p.launcherVendorCatalog(vendor)
				chosenModel := d.launcherModel[vendor]

				ui.Box(c).Width(1).FillHeight().Shrink(0).Margin(4, 6).Background(c.Theme().Border)
				ui.Column(c.Key("launch-detail-"+vendor)).Label("Quick launch options").Grow(1).MinWidth(0).Gap(8).Padding(6, 6).MaxHeight(max(0, available-16)).Children(func() {
					ui.Row(c.Key("ld-head")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						kit.Text(c, route.title, kit.TextProps{Strong: true, SingleLine: true}).Grow(1).MinWidth(0)
						if discovering {
							p.workspaceLoadingIcon(c.Key("ld-loading"), 13, c.Theme().TextMuted)
						} else if p.api().LocalEngines() != nil {
							workspaceIconAction(c, "ld-refresh-"+vendor, "Refresh launch models", "refresh-cw").
								Size(24, 24).Tooltip("刷新模型列表").OnClick(func() {
								p.refreshLocalEngineModels(vendor, true)
							})
						}
					})

					// Mode selector: GUI vs TUI (or channel badge when only one mode applies).
					if canGUI && canCLI {
						ui.Row(c.Key("ld-modes")).FillWidth().Gap(6).Children(func() {
							modeBtn := func(id, lbl, ic string) {
								active := mode == id
								b := workspaceAction(c, "ld-mode-"+id, lbl, ic, active).Height(28).Grow(1).OnClick(func() {
									if d.launcherMode == nil {
										d.launcherMode = map[string]string{}
									}
									d.launcherMode[vendor] = id
								})
								if active {
									b.Background(workspacePalette(c).selection)
								}
							}
							modeBtn("gui", "GUI 对话", "message-square")
							modeBtn("cli", "TUI 终端", "terminal")
						})
					} else if isACPEngineID(vendor) {
						kit.Badge(c, "ACP 协议（结构化 GUI）", kit.BadgeProps{Tone: kit.BadgeInfo, Key: "ld-acp-badge"})
					} else if canCLI {
						kit.Badge(c, "CLI 终端（TUI）", kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "ld-cli-badge"})
					}

					// Direct model list (default + discovered/suggested; zero chat box).
					ui.Scroll(c.Key("ld-models")).Label("Launch model list").Column().FillWidth().Gap(2).MaxHeight(min(220, max(100, available-140))).Children(func() {
						pickModelRow := func(modelID, display string) {
							selected := chosenModel == modelID
							row := ui.ButtonBase(c.Key("ld-m-"+display)).Label("Pick launch model "+display).
								FillWidth().Height(28).Padding(0, 8).Radius(6).AlignItems(ui.Center).Gap(6).
								OnClick(func() {
									if d.launcherModel == nil {
										d.launcherModel = map[string]string{}
									}
									d.launcherModel[vendor] = modelID
								})
							if selected {
								row.Background(workspacePalette(c).selection).TextColor(c.Theme().Accent)
							} else if row.Hovered() {
								row.Background(workspacePalette(c).hover).TextColor(c.Theme().Text)
							} else {
								row.TextColor(c.Theme().Text)
							}
							row.Children(func() {
								ui.Text(c, display).FontSize(workspaceFontBody).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
								if selected {
									ui.Icon(c, workspaceIcon("check")).Size(13, 13).Shrink(0)
								}
							})
						}
						pickModelRow("", "引擎默认")
						for _, m := range models {
							pickModelRow(m, m)
						}
					})

					launchLabel := "直接启动 GUI"
					if mode == "cli" {
						launchLabel = "直接启动 TUI 终端"
					} else if isACPEngineID(vendor) {
						launchLabel = "直接启动 ACP"
					}
					kit.Button(c, launchLabel, kit.ButtonProps{
						Key:  "ld-start-" + vendor,
						Kind: kit.Primary,
						OnClick: func() {
							*open = false
							d.launcherKey = ""
							if p.busy || p.workspaces.loading {
								return
							}
							if mode == "cli" && canCLI {
								cliCfg := route.cli
								cliCfg.Model = chosenModel
								p.launchTerminal(cliCfg)
								return
							}
							if canGUI {
								p.quickGUIWithModel(route.target, chosenModel)
							}
						},
					}).FillWidth().Label("Launch " + route.title)
				})
			}
		})
	})
}

const (
	localTerminalListLabel  = "查看本机已有终端…"
	remoteTerminalListLabel = "连接远程终端（SSH）…"
)

// An explicit destination overrides the last SSH destination. Both entries
// open the form only. Listing terminals always requires a separate action.
func (p *NativePage) openTerminalConnection(ssh bool) {
	p.openTerminalWorkspace()
	if ssh {
		p.remote.location = 1
	} else {
		p.remote.location = 0
	}
}

func localTabTitle(name string) string {
	if name == "终端" || strings.HasPrefix(name, "终端 ") {
		return "本机" + name
	}
	return "本机 · " + name
}

func (g *terminalGroup) tabLabels() map[*terminalWorkspace]string {
	counts := map[string]int{}
	for _, r := range g.tabs {
		counts[r.local.Terminal().Title]++
	}
	labels := make(map[*terminalWorkspace]string, len(g.tabs))
	for _, r := range g.tabs {
		name := r.local.Terminal().Title
		if counts[name] > 1 {
			name += " " + strings.TrimPrefix(r.tabKey, "hc-")
		}
		labels[r] = name
	}
	return labels
}

func (p *NativePage) managedTabs(c *ui.Context, g *terminalGroup, split bool, available float32) {
	pal := terminalColors(p.readingPreferences().TerminalTheme)
	const gap, menu = 2, workspaceIconControlSize + 2
	backToChat := !split && g.active != nil
	var size float32
	if backToChat {
		size = 116
	}
	labels := g.tabLabels()
	for _, r := range g.tabs {
		tw, _ := c.MeasureText(0, ui.Span{Text: localTabTitle(labels[r]), Font: c.Theme().Font, Size: workspaceFontBody})
		size += min(tw, 188) + 70
	}
	desired := size
	if available > 0 && size > available {
		desired = workspaceIconControlSize
	}
	strip := tabStrip(c, ui.Row(c.Key("local-tabs")).Label("Terminal tabs")).Width(desired).Shrink(1).MinWidth(workspaceIconControlSize).Clip()
	width := tabStripWidth(c, strip)
	overflow := width+0.5 < size || desired < size
	strip.Children(func() {
		ui.Row(c).Height(tabHeight).AlignItems(ui.Center).Gap(gap).Children(func() {
			room := width
			if backToChat {
				var back ui.Element
				if overflow {
					back = workspaceIconAction(c, "back-compact", "返回 Alva 对话", "message-square")
					room -= menu
				} else {
					back = workspaceControlIconButton(c, "back-gui", "Alva Agent", "message-square", "ghost")
				}
				back.Label("Show GUI conversation").OnClick(func() { g.selectTab(nil) }).Drag(terminalDrop{g.active, true})
				g.dragging = g.dragging || back.Dragging()
			}
			var tabs []*terminalWorkspace
			if !overflow {
				tabs = slices.Clone(g.tabs)
			} else if g.active != nil && room >= 84+menu {
				tabs = []*terminalWorkspace{g.active}
			}
			for _, r := range tabs {
				name := localTabTitle(labels[r])
				active := g.active == r
				fill := ui.Transparent
				if active {
					fill = pal.paper
				}
				tab := ear(c, r.tabKey, fill).Label("Terminal ear " + r.tabKey)
				if overflow {
					tab.MaxWidth(room - menu)
				}
				tabHovered := tab.Hovered() || tab.FocusWithin()
				if !active && tabHovered {
					if c.Theme().Dark {
						tab.Background(c.Theme().SurfaceHover.Alpha(.6))
					} else {
						tab.Background(c.Theme().Surface.Alpha(.5))
					}
				}
				tab.Children(func() {
					color := c.Theme().TextMuted
					if active {
						color = pal.ink
					}
					button := ui.ButtonBase(c.Key("choose")).Drag(terminalDrop{r, false}).Label("Select "+r.tabKey).Tooltip("本机 · "+r.launchDir).Role(ui.RoleTab).AccessSelected(active).MinWidth(0).Shrink(1).Height(28).Padding(0, 5).Gap(7).AlignItems(ui.Center).OnClick(func() { g.selectTab(r) }).ContextMenu(func(m *ui.Menu) { p.splitMenu(c, m, g, r) })
					g.dragging = g.dragging || button.Dragging()
					button.Children(func() {
						ui.Icon(c, workspaceIcon("terminal")).Size(15, 15).Shrink(0).TextColor(color)
						ui.Text(c, name).SingleLine().MinWidth(0).Shrink(1).MaxWidth(188).TruncateMiddle().FontSize(workspaceFontBody).TextColor(color)
					})
					tip := "结束终端及运行中的程序"
					if r.view == nil || r.view.ctx.Err() != nil {
						tip = "关闭标签"
					}
					closeButton := workspaceIconAction(c, "close", "Close "+r.tabKey, "x").Size(24, 24).Shrink(0).Padding(4).Radius(6).Tooltip(tip).OnClick(func() { p.requestTerminalClose(g, r) })
					closeActive := closeButton.Hovered() || closeButton.FocusVisible() || closeButton.Pressed()
					closeColor := color
					if !active && !tabHovered && !closeActive {
						closeColor = color.Alpha(.45)
					}
					closeButton.TextColor(closeColor)
					if closeActive {
						if active {
							closeButton.Background(pal.paper.Mix(pal.ink, .14))
						} else {
							closeButton.Background(workspacePalette(c).hover)
						}
					}
				})
			}
			if overflow && len(tabs) < len(g.tabs) {
				if len(g.tabs) == 1 {
					r := g.tabs[0]
					workspaceIconAction(c, "terminal-only", "Select "+r.tabKey, "terminal").Tooltip(labels[r]).
						OnClick(func() { g.selectTab(r) }).ContextMenu(func(m *ui.Menu) { p.splitMenu(c, m, g, r) })
					return
				}
				glyph := "terminal"
				if len(tabs) > 0 {
					glyph = "chevron-down"
				}
				workspaceIconAction(c, "terminal-list", "Terminal list", glyph).Tooltip("切换终端").Menu(func(m *ui.Menu) {
					for _, r := range g.tabs {
						if m.Item(labels[r]).Chosen() {
							g.selectTab(r)
						}
					}
				})
			}
		})
	})
}
func (p *NativePage) splitMenu(c *ui.Context, m *ui.Menu, g *terminalGroup, r *terminalWorkspace) {
	if v := r.launchConfig.Vendor; v != "" {
		cliKey := translateChannelKeyForCLI(v)
		pol := p.translateChannelPolicy(cliKey)
		trLabel := "开启中⇄En 互译（CLI 独立）"
		if pol.Translate {
			trLabel = "关闭中⇄En 互译（CLI 独立）"
		}
		if m.Item(trLabel).Chosen() {
			p.setTranslateEnabledForKey(cliKey, !pol.Translate)
		}
		m.Separator()
	}
	if v := r.launchConfig.Vendor; v == "codex" || v == "claude" || v == "antigravity-cli" {
		if m.Item("绑定剪贴板中的会话 ID").Chosen() {
			id := strings.TrimSpace(c.Services().ReadClipboard())
			if workbench.ValidSessionID(id) {
				r.launchConfig.SessionID = id
				r.problem = ""
			} else {
				r.problem = "需要 UUID 格式的会话 ID"
			}
		}
		if r.launchConfig.SessionID != "" && m.Item("解除绑定 · "+r.launchConfig.SessionID).Chosen() {
			r.launchConfig.SessionID = ""
		}
	}
	for _, v := range []struct {
		label string
		stack bool
	}{{"向右拆分终端", false}, {"向下拆分终端", true}} {
		if m.Item(v.label).Disabled(len(g.panes) >= 4).Chosen() && slices.Contains(g.tabs, r) {
			g.selectTab(r)
			p.splitShell(g, v.stack)
		}
	}
	if m.Item("在终端中查找").Disabled(r.view == nil || r.view.screen == nil).Chosen() && slices.Contains(g.tabs, r) {
		g.selectTab(r)
		r.view.startSearch(p)
	}
	m.Separator()
	for _, choice := range []struct {
		label string
		side  int
	}{{"终端在左", -1}, {"终端在右", 1}, {"合并标签页", 0}} {
		if m.Item(choice.label).Chosen() && slices.Contains(g.tabs, r) {
			g.selectTab(r)
			g.panes = nil
			g.side = choice.side
		}
	}
}
func (p *NativePage) hasQuickGUI() bool {
	return p.selected != "" && slices.ContainsFunc(p.termDeck.gui, func(s hub.Session) bool { return s.ID == p.selected })
}
func (p *NativePage) quickGUITabs(c *ui.Context) bool {
	first, leading := true, false
	dir := p.terminalScope()
	tabStrip(c, ui.ScrollHorizontal(c.Key("quick-gui")).Label("GUI tabs")).Width(float32(130 * len(p.termDeck.gui))).Shrink(1).MinWidth(0).Children(func() {
		ui.Row(c).Height(tabHeight + tabTail(c)).Gap(2).Children(func() {
			for _, session := range slices.Clone(p.termDeck.gui) {
				if session.Workspace != dir && session.ID != p.selected {
					continue
				}
				if first {
					leading = session.ID == p.selected
					first = false
				}
				active := session.ID == p.selected
				fill, color := ui.Transparent, c.Theme().TextMuted
				if active {
					fill, color = c.Theme().Surface, c.Theme().Accent
				}
				tab := ear(c, session.ID, fill).MaxWidth(188).Shrink(0).Label("GUI ear " + session.ID)
				tabHovered := tab.Hovered() || tab.FocusWithin()
				if !active && tabHovered {
					if c.Theme().Dark {
						tab.Background(c.Theme().SurfaceHover.Alpha(.6))
					} else {
						tab.Background(c.Theme().Surface.Alpha(.5))
					}
				}
				tab.Children(func() {
					isACP := strings.Contains(strings.ToUpper(session.Title), "ACP")
					tabIcon, tabKind := "message-square", "GUI"
					if isACP {
						tabIcon, tabKind = "plug", "ACP"
					}
					ui.ButtonBase(c.Key("pick")).Label("GUI "+session.ID).Tooltip(session.Title+"\n本机 · "+tabKind+" · "+session.Workspace).Role(ui.RoleTab).AccessSelected(active).MinWidth(0).Shrink(1).Disabled(p.busy).Padding(0, 5).Height(28).AlignItems(ui.Center).Gap(6).OnClick(func() { p.selectSession(session.ID) }).Children(func() {
						ui.Icon(c, workspaceIcon(tabIcon)).Size(15, 15).TextColor(color)
						ui.Text(c, session.Title).MinWidth(0).Shrink(1).FontSize(workspaceFontBody).TextColor(color).SingleLine().TruncateMiddle()
					})
					closeButton := workspaceIconAction(c, "close", "Close GUI "+session.ID, "x").Size(24, 24).Shrink(0).Padding(4).Radius(6).Disabled(p.busy).Tooltip("关闭标签，保留会话").OnClick(func() {
						p.termDeck.gui = slices.DeleteFunc(p.termDeck.gui, func(s hub.Session) bool { return s.ID == session.ID })
						if p.selected != session.ID {
							return
						}
						for _, other := range p.termDeck.gui {
							if other.Workspace == dir {
								p.selectSession(other.ID)
								return
							}
						}
						p.startWorkspaceTaskInProject(dir)
					})
					closeActive := closeButton.Hovered() || closeButton.FocusVisible() || closeButton.Pressed()
					closeColor := c.Theme().TextMuted
					if !active && !tabHovered && !closeActive {
						closeColor = closeColor.Alpha(.45)
					} else if closeActive {
						closeColor = c.Theme().Text
						closeButton.Background(workspacePalette(c).hover)
					}
					closeButton.TextColor(closeColor)
				})
			}
		})
	})
	return leading
}
func (p *NativePage) buildManagedColumn(c *ui.Context, g *terminalGroup, split bool, viewport float32) {
	col := ui.Column(c.Key("hc-column")).Label("Terminal column").MinWidth(0).FillHeight().Gap(workspaceHeaderGap)
	if split && g.width > 0 {
		col.Width(min(g.width, viewport*.62)).Shrink(1)
	} else {
		col.Grow(1)
	}
	col.Children(func() {
		left, right := float32(0), float32(4)
		if p.layout.sidebarCollapsed && (!split || g.side < 0) {
			left = c.TitleBar().Left + workspaceIconControlSize + 12
		}
		if !p.workspaceResourcesVisible() && (!split || g.side > 0) {
			right = workspaceRightSafeInset(c) + workspaceIconControlSize
		}
		workspaceColumnToolbar(c, "term-header", "Terminal header", left, right, func() {
			p.managedTabs(c, g, split, 0)
			p.quickButton(c, true)
			ui.Spacer(c)
		})
		surface := terminalColors(p.readingPreferences().TerminalTheme).scoped(c, "hc-content").Label("Managed terminal").Grow(1).MinWidth(0).FillHeight().Gap(0).Radius(workspacePaneRadius)
		surface.Padding(10, 0, 14, 0).Children(func() {
			if g.active == nil {
				return
			}
			if !split || g.side > 0 {
				p.workspaceShortcuts(c, true, split)
			}
			p.terminalPanes(c, g)
			if !split && viewport >= 790 {
				g.dropTargets(c)
			}
		})
		if split {
			direction := float32(-1)
			if g.side < 0 {
				direction = 1
			}
			width := col.Bounds().W
			edge := workspaceSplitter(c, &g.splitter, workspaceSplitterSpec{key: "hc-divider", label: "Resize terminal pane", tooltip: "调整终端宽度", minimum: 250, maximum: viewport * .62, width: width, direction: direction, valid: func() bool { return g.active != nil }, resize: func(v float32) { g.width = max(250, min(v, viewport*.62)) }, reset: func() { g.width = 0 }})
			if g.side < 0 {
				edge.Right(-4)
			} else {
				edge.Left(-4)
			}
		}
	})
}

type terminalDrop struct {
	tab  *terminalWorkspace
	chat bool
}

// Keep targets mounted for the release frame, when Dragging becomes false.
func (g *terminalGroup) dropTargets(c *ui.Context) {
	if !g.dragging && !g.dropPending {
		return
	}
	g.dropPending = g.dragging
	for _, side := range []int{-1, 1} {
		zone := ui.Box(c.Key(fmt.Sprint("split-drop-", side))).Absolute().Top(0).FillHeight().WidthPercent(50)
		if side < 0 {
			zone.Left(0)
		} else {
			zone.Right(0)
		}
		if _, ok := ui.DragOver[terminalDrop](zone); ok {
			zone.Background(c.Theme().Accent.Alpha(.12)).Border(2, c.Theme().Accent).Radius(10)
		}
		if d, ok := ui.Drop[terminalDrop](zone); ok && slices.Contains(g.tabs, d.tab) {
			g.selectTab(d.tab)
			g.side = side
			if d.chat {
				g.side = -side
			}
			g.dropPending = false
			c.Invalidate()
		}
	}
}

const tabHeight float32 = 30
const tabRadius float32 = 8

// Extend only the background below the centered 30px control area.
const tabTop = (workspaceHeaderHeight - tabHeight) / 2

func tabTail(c *ui.Context) float32 {
	_ = c
	return 0
}
func tabStrip(c *ui.Context, e ui.Element) ui.Element {
	return e.AlignSelf(ui.Center).Height(tabHeight)
}

// Side panes and adjacent tab groups resize independently of the window.
// Refit complete tabs after layout without adding a scrollable viewport.
func tabStripWidth(c *ui.Context, strip ui.Element) float32 {
	width := strip.LayoutBounds().W
	strip.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
		if bounds.W != width {
			c.AnimationFrame()
		}
	})
	return width
}
func tabStyle(c *ui.Context, e ui.Element, fill ui.Color, inset float32) ui.Element {
	styled := e.Height(tabHeight).Radius(tabRadius).Padding(0, inset).AlignItems(ui.Center).Background(fill)
	if fill != ui.Transparent {
		stroke := c.Theme().Border.Alpha(.55)
		if c.Theme().Dark {
			stroke = ui.RGBA(255, 255, 255, .08)
		}
		styled.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
			painter.Stroke(bounds, stroke, tabRadius, 1)
		})
	}
	return styled
}
func ear(c *ui.Context, key string, fill ui.Color) ui.Element {
	return tabStyle(c, ui.Row(c.Key(key)), fill, 6)
}
func tabSurface(c *ui.Context, key, label string, leading bool) ui.Element {
	_ = leading
	return workspaceMainSurface(c, key, label)
}

type quickRoute struct {
	key, title string
	target     hub.Target
	cli        workbench.CLILaunch
	terminal   bool
}

func (p *NativePage) quickRoutes() []quickRoute {
	var rows []quickRoute
	targets := p.api().AvailableTargets()
	seen := map[string]bool{}
	add := func(t hub.Target, spec hub.EngineSpec) {
		id := t.EngineID
		if id == "" {
			id = spec.ID
		}
		title := strings.TrimSuffix(hub.LocalEngineShortName(id), " CLI")
		key := fmt.Sprintf("%d", len(rows))
		row := quickRoute{key: key, title: title, target: t}
		if spec.Interactive {
			if t.EngineID != "" {
				row.cli, row.terminal = p.modelTerminalCLI(t)
			} else if spec.Standalone {
				row.cli = workbench.CLILaunch{Vendor: id}
				row.terminal = true
			}
		}
		if t.EngineID != "" || row.terminal {
			rows = append(rows, row)
		}
	}
	for _, spec := range hub.BuiltinEngineSpecs() {
		found := false
		for _, t := range targets {
			if t.EngineID == spec.ID && hub.IsLocalEngineTarget(t) && !hub.IsUnconfiguredTarget(t) {
				if _, connected := hub.ConnectionAccountID(t.AccountSource); connected {
					continue
				}
				add(t, spec)
				found = true
				seen[t.EngineID+"|"+t.AccountSource] = true
				break
			}
		}
		if !found && spec.Standalone {
			add(hub.Target{}, spec)
		}
	}
	for _, t := range targets {
		key := t.EngineID + "|" + t.AccountSource
		if t.EngineID == "" || t.EngineID == "alva" || seen[key] || hub.IsUnconfiguredTarget(t) {
			continue
		}
		seen[key] = true
		add(t, hub.EngineSpec{})
	}
	return rows
}
