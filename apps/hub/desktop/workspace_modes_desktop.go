//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/platform/system/caffeinate"
	"github.com/egoist/mygo/ui"
)

// workspaceModesState holds the desktop state for open ModeProfile switching,
// custom mode creation, unified Inbox projection, per-session image filtering,
// persistent MEMORY.md editing, real caffeinate assertions, board lanes, and
// Rex-style status strip indicators.
type workspaceModesState struct {
	service              *product.ModeService
	memory               *product.ScopedMemoryIndex
	inbox                *product.InboxStateMachine
	images               *product.ImageContextFilter
	caffeinateMgr        *caffeinate.Controller
	dataDir              string
	showAllHistory       bool
	kanbanOpen           bool
	creatorOpen          bool
	creatorTemplate      string
	creatorName          string
	creatorID            string
	creatorSidebar       string
	creatorPacks         map[string]bool
	creatorProblem       string
	memoryOpen           bool
	memoryLoaded         bool
	memoryWorkspace      string
	memoryDrafts         map[memoryDraftKey]memoryDraft
	memoryLoadError      string
	memoryScope          product.MemoryScope
	memoryTitle          string
	memorySummary        string
	memoryProblem        string
	caffeinateActive     bool
	activePortCount      int
	portsLastScan        time.Time
	portsScanning        bool
	remoteDevices        int
	remoteDesktopOn      bool
	boardDraftTitle      string
	boardCreating        bool
	boardProblem         string
	boardColumnOverrides map[string]string
	boardOverridesLoaded bool
	boardPRs             hub.PullRequestSnapshot
	boardPRLoaded        bool
	boardPRLoading       bool
	boardPRLastLoad      time.Time
	sessionImages        map[string][]string
	simpleList           ui.ListState
}

func (p *NativePage) modesDir() string {
	var dir string
	if p.Service != nil {
		dir = p.Service.DataDirectory
	} else if p.resourceWindows != nil {
		dir = p.resourceWindows.profileDirectory
	}
	if dir != "" {
		return filepath.Join(dir, "modes")
	}
	return ""
}

type memoryDraftKey struct {
	workspace string
	scope     product.MemoryScope
}
type memoryDraft struct{ title, summary string }

func (m *workspaceModesState) selectMemoryScope(workspace string, scope product.MemoryScope) {
	if m.memoryDrafts == nil {
		m.memoryDrafts = make(map[memoryDraftKey]memoryDraft)
	}
	prev := memoryDraftKey{m.memoryWorkspace, m.memoryScope}
	if m.memoryTitle != "" || m.memorySummary != "" {
		m.memoryDrafts[prev] = memoryDraft{m.memoryTitle, m.memorySummary}
	} else {
		delete(m.memoryDrafts, prev)
	}
	next := m.memoryDrafts[memoryDraftKey{workspace, scope}]
	m.memoryTitle, m.memorySummary = next.title, next.summary
	m.memoryScope, m.memoryWorkspace = scope, workspace
	m.memoryProblem = ""
}

func (p *NativePage) canManageWorkspaceMemory() bool {
	return p.pane != "companions" && p.pane != "bot" && p.pane != "automation-index" && p.pane != "automations"
}

func (p *NativePage) memoryContext() (string, bool) {
	if !p.canManageWorkspaceMemory() {
		return "", false
	}
	if p.selected == "" {
		return p.workspace, true
	}
	if p.detail.Session.ID == p.selected {
		return p.detail.Session.Workspace, true
	}
	for _, session := range p.sessions {
		if session.ID == p.selected {
			return session.Workspace, true
		}
	}
	return "", false
}

func (p *NativePage) loadWorkspaceMemory(m *workspaceModesState, force bool) {
	workspace, ready := p.memoryContext()
	if !ready {
		m.memory = nil
		m.memoryLoaded = false
		m.memoryLoadError = ""
		if !p.canManageWorkspaceMemory() {
			m.memoryOpen = false
		}
		return
	}
	if !force && m.memoryLoaded && m.memoryWorkspace == workspace {
		return
	}
	if m.memoryWorkspace != workspace || m.memoryScope == "" {
		scope := product.MemoryScopeProject
		if workspace == "" {
			scope = product.MemoryScopeUser
		}
		m.selectMemoryScope(workspace, scope)
	}
	m.memoryLoaded = true
	m.memoryLoadError = ""
	idx, err := product.OpenWorkspaceMemoryIndex(m.dataDir, workspace)
	m.memory = idx
	if err != nil {
		m.memoryLoadError = "无法读取记忆 · " + err.Error()
	}
}

func (p *NativePage) toggleWorkspaceMemory() {
	m := p.ensureModes()
	m.memoryOpen = !m.memoryOpen
	if m.memoryOpen {
		p.loadWorkspaceMemory(m, true)
	}
}

func (m *workspaceModesState) memoryCount() int {
	if m.memory == nil {
		return 0
	}
	return len(m.memory.List(""))
}

func (p *NativePage) ensureModes() *workspaceModesState {
	dir := p.modesDir()
	if p.modes.service == nil || p.modes.dataDir != dir {
		svc, err := product.NewModeService(dir)
		if err == nil {
			p.modes.service = svc
			p.modes.dataDir = dir
		}
		p.modes.memoryLoaded = false
		p.modes.boardOverridesLoaded = false
	}
	p.loadWorkspaceMemory(&p.modes, false)
	if p.modes.inbox == nil {
		p.modes.inbox = product.NewInboxStateMachine()
	}
	if p.modes.images == nil {
		p.modes.images = product.NewImageContextFilter()
	}
	if p.modes.caffeinateMgr == nil {
		p.modes.caffeinateMgr = caffeinate.NewController()
	}
	if p.modes.creatorPacks == nil {
		p.modes.creatorPacks = map[string]bool{
			hub.CapabilityPackWeb:           true,
			hub.CapabilityPackFilesReadOnly: true,
			hub.CapabilityPackInteraction:   true,
		}
	}
	if p.modes.boardColumnOverrides == nil {
		p.modes.boardColumnOverrides = make(map[string]string)
	}
	if !p.modes.boardOverridesLoaded {
		p.modes.boardOverridesLoaded = true
		p.loadBoardColumnOverridesLocked(dir)
	}
	if p.modes.sessionImages == nil {
		p.modes.sessionImages = make(map[string][]string)
	}
	return &p.modes
}

func (p *NativePage) loadBoardColumnOverridesLocked(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(dir, "board-lanes.json"))
	if err != nil {
		return
	}
	var saved map[string]string
	if err := json.Unmarshal(raw, &saved); err != nil {
		return
	}
	for id, col := range saved {
		if isValidBoardColumnID(col) && strings.TrimSpace(id) != "" {
			p.modes.boardColumnOverrides[id] = col
		}
	}
}

func (p *NativePage) boardColumnOverride(sessionID string) string {
	m := p.ensureModes()
	return m.boardColumnOverrides[strings.TrimSpace(sessionID)]
}

func (p *NativePage) setBoardColumnOverride(sessionID, colID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || !isValidBoardColumnID(colID) {
		return
	}
	m := p.ensureModes()
	m.boardColumnOverrides[sessionID] = colID
	if dir := strings.TrimSpace(p.modesDir()); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err == nil {
			if raw, err := json.MarshalIndent(m.boardColumnOverrides, "", "  "); err == nil {
				_ = os.WriteFile(filepath.Join(dir, "board-lanes.json"), raw, 0o600)
			}
		}
	}
}

// trackSessionImages registers ordered image attachment IDs (oldest -> newest)
// on a session for ImageContextFilter status strip controls.
func (p *NativePage) trackSessionImages(sessionID string, ids ...string) {
	m := p.ensureModes()
	existing := m.sessionImages[sessionID]
	seen := make(map[string]bool, len(existing))
	for _, id := range existing {
		seen[id] = true
	}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		existing = append(existing, id)
	}
	m.sessionImages[sessionID] = existing
}

func isImageFilePath(path string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(path))) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".heic":
		return true
	default:
		return false
	}
}

func (p *NativePage) trackedSessionImageIDs(sessionID string) []string {
	m := p.ensureModes()
	seen := make(map[string]bool)
	var out []string
	appendID := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range m.sessionImages[sessionID] {
		appendID(id)
	}
	for _, sel := range p.composerFiles[sessionID] {
		if rec, ok := p.composerFileRecords[sel.ID]; ok {
			if strings.HasPrefix(strings.ToLower(rec.MediaType), "image/") || isImageFilePath(rec.Name) {
				appendID(sel.ID)
			}
		}
	}
	for _, wf := range p.workspaceFiles[sessionID] {
		if isImageFilePath(wf.path) {
			appendID("file:" + wf.path)
		}
	}
	if sessionID != "" && sessionID == p.selected {
		for _, entry := range p.media.Page.Entries {
			if strings.HasPrefix(strings.ToLower(entry.Info.MediaType), "image/") {
				appendID("media:" + entry.Info.ID)
			}
		}
	}
	return out
}

func (p *NativePage) toggleWorkspaceCaffeinate() {
	m := p.ensureModes()
	if m.caffeinateActive {
		m.caffeinateMgr.Release("desktop-status-bar")
		active, _ := m.caffeinateMgr.Active()
		m.caffeinateActive = active
		return
	}
	if err := m.caffeinateMgr.Acquire("desktop-status-bar", caffeinate.ModeSystemIdle); err == nil {
		m.caffeinateActive = true
	}
}

func (p *NativePage) maybeRefreshListeningPorts() {
	if p.window == nil || p.ctx == nil || p.ctx.Err() != nil {
		return
	}
	m := p.ensureModes()
	if m.portsScanning || time.Since(m.portsLastScan) < 15*time.Second {
		return
	}
	m.portsScanning = true
	m.portsLastScan = time.Now()
	ctx := p.ctx
	go func() {
		ports := scanLocalListeningPorts(ctx)
		p.dispatch(func() {
			p.modes.portsScanning = false
			p.modes.activePortCount = len(ports)
		})
	}()
}

// bindSessionToActiveMode locks a newly created session to the active mode ID
// so future turns preserve Prompt Prefix Cache stability.
func (p *NativePage) bindSessionToActiveMode(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	m := p.ensureModes()
	if m.service == nil {
		return
	}
	if !m.service.HasExplicitSessionMode(sessionID) {
		_ = m.service.BindSession(sessionID, m.service.ActiveMode().ID)
	}
}

func (p *NativePage) activeMode() hub.ModeProfile {
	m := p.ensureModes()
	if m.service == nil {
		return hub.BuiltinModeProfiles()[0]
	}
	return m.service.ActiveMode()
}

func (p *NativePage) switchWorkspaceMode(modeID string) {
	m := p.ensureModes()
	if m.service == nil {
		return
	}
	profile, err := m.service.SetActiveMode(modeID)
	if err != nil {
		return
	}
	// Close transient mode-specific views cleanly without stopping any running session.
	if !profile.UI.ShowKanbanToggle {
		m.kanbanOpen = false
		if p.pane == "board" {
			p.setPane("")
		}
	}
	switch profile.ID {
	case hub.ModeIDTeam:
		if p.api().Teams() != nil || p.api().Companions() != nil {
			p.openWorkspaceBotUnified()
			if !p.companions.loaded {
				p.reloadWorkspaceCompanions()
			}
		}
	case hub.ModeIDAutomation:
		if p.api().Automations() != nil {
			p.openWorkspaceAutomations()
		}
	default:
		if p.pane == "bot" || p.pane == "companions" || p.pane == "automation-index" || p.pane == "automations" {
			p.setPane("")
		}
	}
}

// buildWorkspaceTeamSidebar renders the dedicated Multi-Bot & Group Chat
// sidebar when in Team mode (hiding coding repos/worktrees and automations).
func (p *NativePage) buildWorkspaceTeamSidebar(c *ui.Context) {
	t := c.Theme()
	workspaceAction(c, "team-bot-home", "Alva Bot", "bot", p.pane == "bot" || (p.pane == "companions" && p.companions.selected == "")).
		Height(workspaceNavigationRowHeight).Padding(0, 8).Label("Alva Bot").Disabled(p.busy).OnClick(p.openWorkspaceBotUnified)
	p.buildWorkspaceInboxStrip(c)

	ui.Scroll(c.Key("team-sidebar-scroll")).Grow(1).MinHeight(0).FillWidth().Gap(2).Children(func() {
		ui.Row(c).FillWidth().Height(24).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "项目群").FontSize(workspaceFontCaption).FontWeight(500).TextColor(navigationSecondary(c)).Grow(1)
			addG := ui.ButtonBase(c.Key("team-add-group")).Label("新建项目群").Tooltip("新建项目群").
				Size(20, 20).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
				OnClick(p.openNewWorkspaceCompanionGroup)
			if addG.Hovered() {
				addG.Background(workspaceToolbarHoverFill(c))
			}
			addG.Children(func() { ui.Icon(c, workspaceIcon("plus")).Size(12, 12).TextColor(navigationSecondary(c)) })
		})
		if len(p.companions.groups) == 0 {
			ui.Text(c, "暂无项目群").FontSize(12).TextColor(t.TextMuted).Padding(2, 8)
		}
		for _, g := range p.companions.groups {
			g := g
			sel := p.pane == "companions" && p.companions.kind == "group" && p.companions.selected == g.ID
			workspaceAction(c, "team-grp-"+g.ID, g.Name, "users-round", sel).
				Height(workspaceNavigationRowHeight).Padding(0, 8).Label("Open team group " + g.Name).
				OnClick(func() {
					p.setPane("companions")
					p.selectWorkspaceCompanionGroup(g)
				})
		}

		ui.Row(c).FillWidth().Height(24).Margin(6, 0, 0, 0).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "角色 Bot").FontSize(workspaceFontCaption).FontWeight(500).TextColor(navigationSecondary(c)).Grow(1)
			addR := ui.ButtonBase(c.Key("team-add-role")).Label("新建角色 Bot").Tooltip("新建角色 Bot").
				Size(20, 20).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
				OnClick(p.openNewWorkspaceCompanion)
			if addR.Hovered() {
				addR.Background(workspaceToolbarHoverFill(c))
			}
			addR.Children(func() { ui.Icon(c, workspaceIcon("plus")).Size(12, 12).TextColor(navigationSecondary(c)) })
		})
		if len(p.companions.profiles) == 0 {
			ui.Text(c, "暂无角色 Bot").FontSize(12).TextColor(t.TextMuted).Padding(2, 8)
		}
		for _, prof := range p.companions.profiles {
			prof := prof
			sel := p.pane == "companions" && p.companions.kind == "profile" && p.companions.selected == prof.ID
			workspaceAction(c, "team-bot-"+prof.ID, prof.Name, "bot", sel).
				Height(workspaceNavigationRowHeight).Padding(0, 8).Label("Open role bot " + prof.Name).
				OnClick(func() {
					p.setPane("companions")
					p.selectWorkspaceCompanion(prof)
				})
		}
	})
}

// buildWorkspaceAutomationSidebar renders the dedicated Unattended Watch &
// Scheduled Tasks sidebar when in Automation mode (hiding repos & Bots).
func (p *NativePage) buildWorkspaceAutomationSidebar(c *ui.Context) {
	m := p.ensureModes()
	t := c.Theme()
	workspaceAction(c, "watch-automations-home", "自动化", "calendar", p.pane == "automation-index" || p.pane == "automations").
		Height(workspaceNavigationRowHeight).Padding(0, 8).Label("Automations").
		Disabled(p.busy || p.paneBusy || p.api().Automations() == nil).OnClick(p.openWorkspaceAutomations)
	p.buildWorkspaceInboxStrip(c)

	ui.Scroll(c.Key("watch-sidebar-scroll")).Grow(1).MinHeight(0).FillWidth().Gap(2).Children(func() {
		ui.Text(c, "值守状态").FontSize(workspaceFontCaption).FontWeight(500).TextColor(navigationSecondary(c)).Padding(4, 8, 2, 8)
		cafLabel := "防休眠 · 关"
		if m.caffeinateActive {
			cafLabel = "防休眠 · 开"
		}
		workspaceAction(c, "watch-caffeinate", cafLabel, "sparkles", m.caffeinateActive).
			Height(workspaceNavigationRowHeight).Padding(0, 8).Label("Watch caffeinate toggle").
			OnClick(p.toggleWorkspaceCaffeinate)
		remLabel := fmt.Sprintf("远程设备 · %d", m.remoteDevices)
		workspaceAction(c, "watch-remote", remLabel, "globe", false).
			Height(workspaceNavigationRowHeight).Padding(0, 8).Label("Watch remote settings").
			OnClick(func() { p.openWorkspaceSettingsCategory("remote") })

		ui.Text(c, "定时任务").FontSize(workspaceFontCaption).FontWeight(500).TextColor(navigationSecondary(c)).Padding(8, 8, 2, 8)
		if len(p.workspaceAutomationIndex.items) == 0 {
			ui.Text(c, "暂无定时任务").FontSize(12).TextColor(t.TextMuted).Padding(2, 8)
		}
		for _, item := range p.workspaceAutomationIndex.items {
			item := item
			row := ui.ButtonBase(c.Key("watch-auto-"+item.ID)).Label("Automation item "+item.Title).
				FillWidth().MinWidth(0).Height(workspaceNavigationRowHeight).Padding(0, 8).Radius(8).
				AlignItems(ui.Center).OnClick(p.openWorkspaceAutomations)
			if row.Hovered() {
				row.Background(workspaceToolbarHoverFill(c))
			}
			row.Children(func() {
				ui.Row(c).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
					dot := t.TextMuted.Alpha(0.5)
					if item.Enabled {
						dot = t.Success
					}
					ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
					ui.Text(c, item.Title).FontSize(workspaceFontBody).TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
				})
			})
		}
	})
}

func (p *NativePage) workspaceInboxProjection() product.InboxProjection {
	m := p.ensureModes()
	signals := make([]product.InboxSignal, 0, len(p.sessions))
	for _, sess := range p.sessions {
		att := p.sessionAttention(sess)
		var ts time.Time
		switch {
		case sess.UpdatedAt >= 1_000_000_000_000:
			ts = time.UnixMilli(sess.UpdatedAt).UTC()
		case sess.UpdatedAt > 0:
			ts = time.Unix(sess.UpdatedAt, 0).UTC()
		default:
			ts = time.Unix(1, 0).UTC()
		}
		signals = append(signals, product.InboxSignal{
			SessionID:       sess.ID,
			Title:           sess.Title,
			ModeID:          m.service.SessionModeID(sess.ID),
			WaitingForUser:  att.Approval || att.Question,
			Running:         att.Running,
			HasUnreadResult: att.Unread,
			Pinned:          sess.Pinned,
			LastActivityAt:  ts,
		})
	}
	return m.inbox.Project(signals, time.Now().UTC())
}

// buildWorkspaceModeBar renders the Rex-inspired crisp segmented mode switcher
// at the top of the sidebar (Cmd+1..Cmd+4 shortcuts + instant-apply switching +
// 10-second "+" custom mode creator).
func (p *NativePage) buildWorkspaceModeBar(c *ui.Context) {
	m := p.ensureModes()
	if m.service == nil {
		return
	}
	modes := m.service.List(false)
	active := m.service.ActiveMode()
	t := c.Theme()

	// Keyboard shortcuts Cmd+1 .. Cmd+4 for instant mode switching.
	keys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4}
	for i := 0; i < len(modes) && i < len(keys); i++ {
		id := modes[i].ID
		c.OnWindowShortcut(ui.Cmd, keys[i], func() {
			p.switchWorkspaceMode(id)
		})
	}

	barBg := t.Text.Alpha(0.045)
	activeStroke := t.Border.Alpha(0.75)
	hoverBg := t.Text.Alpha(0.055)
	if t.Dark {
		barBg = t.Text.Alpha(0.06)
		activeStroke = ui.RGBA(255, 255, 255, 0.08)
		hoverBg = t.Text.Alpha(0.08)
	}
	ui.Row(c.Key("workspace-mode-bar")).Label("Workspace mode switcher").FillWidth().MinWidth(0).
		Padding(2, 2).Gap(2).Radius(8).Background(barBg).AlignItems(ui.Center).Children(func() {
		for idx, mode := range modes {
			mode := mode
			selected := mode.ID == active.ID
			tip := mode.Name
			if idx < len(keys) {
				tip = fmt.Sprintf("%s  ⌘%d", mode.Name, idx+1)
			}
			btn := ui.ButtonBase(c.Key("mode-seg:"+mode.ID)).Label("Switch to "+mode.Name).
				Tooltip(tip).Grow(1).MinWidth(0).Height(22).Padding(0, 4).Radius(6).
				AlignItems(ui.Center).Justify(ui.Center).Selected(selected).
				OnClick(func() { p.switchWorkspaceMode(mode.ID) })
			if selected {
				btn.Background(t.Surface)
				if !t.Dark {
					btn.Shadow(0, 1, 3, 0, ui.RGBA(15, 23, 42, .09))
				}
				btn.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Stroke(r, activeStroke, 6, 1)
				})
			} else if btn.Hovered() || btn.FocusVisible() {
				btn.Background(hoverBg)
			}
			btn.Children(func() {
				fg := navigationSecondary(c)
				weight := 400
				if selected {
					fg = t.Accent
					weight = 600
				} else if btn.Hovered() || btn.FocusVisible() {
					fg = t.Text
				}
				ui.Text(c, mode.DisplayShortName()).FontSize(11).FontWeight(weight).TextColor(fg).SingleLine()
			})
		}
		if active.UI.ShowKanbanToggle {
			boardOn := p.pane == "board"
			boardBtn := ui.ButtonBase(c.Key("workspace-board-toggle")).Label("Workspace board").Tooltip("工作区板").
				Size(22, 22).Shrink(0).Radius(6).AlignItems(ui.Center).Justify(ui.Center).Selected(boardOn).
				OnClick(func() {
					if p.pane == "board" {
						m.kanbanOpen = false
						p.setPane("")
					} else {
						m.kanbanOpen = true
						p.setPane("board")
					}
				})
			if boardOn {
				boardBtn.Background(t.Surface).DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Stroke(r, activeStroke, 6, 1)
				})
			} else if boardBtn.Hovered() || boardBtn.FocusVisible() {
				boardBtn.Background(hoverBg)
			}
			boardBtn.Children(func() {
				fg := navigationSecondary(c)
				if boardOn {
					fg = t.Accent
				} else if boardBtn.Hovered() || boardBtn.FocusVisible() {
					fg = t.Text
				}
				ui.Icon(c, workspaceIcon("panels-top-left")).Size(12, 12).TextColor(fg)
			})
		}
		addBtn := ui.ButtonBase(c.Key("mode-seg-add")).Label("新建自定义模式").Tooltip("新建自定义模式").
			Size(22, 22).Shrink(0).Radius(6).AlignItems(ui.Center).Justify(ui.Center).
			OnClick(func() {
				m.creatorOpen = !m.creatorOpen
				if m.creatorOpen {
					m.creatorTemplate = active.ID
					m.creatorSidebar = active.UI.Sidebar
					m.creatorProblem = ""
				}
			})
		if m.creatorOpen {
			addBtn.Background(t.Surface).DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Stroke(r, activeStroke, 6, 1)
			})
		} else if addBtn.Hovered() || addBtn.FocusVisible() {
			addBtn.Background(hoverBg)
		}
		addBtn.Children(func() {
			fg := navigationSecondary(c)
			if m.creatorOpen || addBtn.Hovered() || addBtn.FocusVisible() {
				fg = t.Text
			}
			ui.Icon(c, workspaceIcon("plus")).Size(11, 11).TextColor(fg)
		})
	})

	if m.creatorOpen {
		p.buildWorkspaceModeCreator(c)
	}
}

// buildWorkspaceInboxStrip renders the compact "待你处理 (Needs You)" sidebar
// strip above recent sessions strictly when NeedsYouCount > 0. Zero height is
// consumed when the inbox is empty so normal density budgets stay untouched.
func (p *NativePage) buildWorkspaceInboxStrip(c *ui.Context) {
	m := p.ensureModes()
	proj := p.workspaceInboxProjection()
	if proj.NeedsYouCount == 0 || len(proj.Inbox) == 0 {
		return
	}
	t := c.Theme()
	const maxVisible = 4
	items := proj.Inbox
	overflow := 0
	if len(items) > maxVisible {
		overflow = len(items) - maxVisible
		items = items[:maxVisible]
	}

	ui.Column(c.Key("workspace-inbox-strip")).Label("Needs You inbox").FillWidth().MinWidth(0).
		Margin(2, 0, 4, 0).Padding(6, 6).Gap(3).Radius(8).
		Background(t.Warning.Alpha(0.08)).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(r, t.Warning.Alpha(0.28), 8, 1)
		}).Children(func() {
		ui.Row(c).FillWidth().Padding(0, 2).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(t.Warning)
			ui.Text(c, "待你处理").FontSize(11).FontWeight(600).TextColor(t.Warning).Grow(1).SingleLine()
			ui.Box(c).Padding(1, 5).Radius(6).Background(t.Warning.Alpha(0.18)).Children(func() {
				ui.Text(c, fmt.Sprintf("%d", proj.NeedsYouCount)).FontSize(10).FontWeight(600).TextColor(t.Warning).SingleLine()
			})
		})
		for _, entry := range items {
			entry := entry
			title := strings.TrimSpace(entry.Title)
			if title == "" {
				title = entry.SessionID
			}
			row := ui.Row(c.Key("inbox-row:" + entry.SessionID)).FillWidth().MinWidth(0).Height(26).
				Gap(2).Radius(6).AlignItems(ui.Center)
			if row.Hovered() {
				row.Background(workspaceToolbarHoverFill(c))
			}
			row.Children(func() {
				openBtn := ui.ButtonBase(c.Key("inbox-open:"+entry.SessionID)).Label("Open inbox task "+title).
					Grow(1).MinWidth(0).Height(26).Padding(0, 4).Gap(6).
					AlignItems(ui.Center).Radius(6).Background(ui.Transparent).OnClick(func() {
					// Read != Done: opening jumps to the conversation without dismissing inbox state.
					if p.selected != entry.SessionID {
						p.selectSession(entry.SessionID)
					}
					p.showConversation()
				})
				openBtn.Children(func() {
					dot := t.Warning.Alpha(0.75)
					if entry.Priority == product.InboxPriorityWaiting {
						dot = t.Warning
					}
					ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
					titleEl := ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
					if openBtn.Hovered() {
						w, _ := c.MeasureText(0, ui.Span{Text: title, Font: t.Font, Size: 12, Weight: 500})
						if w > titleEl.Bounds().W {
							openBtn.Tooltip(title)
						}
					}
					if entry.Priority == product.InboxPriorityWaiting {
						ui.Text(c, "等待").FontSize(10).FontWeight(500).TextColor(t.Warning).SingleLine().Shrink(0)
					}
				})
				doneBtn := ui.ButtonBase(c.Key("inbox-done:"+entry.SessionID)).Label("Mark inbox done "+entry.SessionID).
					Tooltip("标记已处理").Size(20, 20).Shrink(0).Radius(5).
					AlignItems(ui.Center).Justify(ui.Center).OnClick(func() {
					doneAt := time.Now().UTC()
					if entry.LastActivityAt.After(doneAt) {
						doneAt = entry.LastActivityAt
					}
					m.inbox.MarkDone(entry.SessionID, doneAt)
				})
				if doneBtn.Hovered() || doneBtn.FocusVisible() {
					doneBtn.Background(t.Success.Alpha(0.16))
				}
				doneBtn.Children(func() {
					fg := navigationSecondary(c)
					if doneBtn.Hovered() || doneBtn.FocusVisible() {
						fg = t.Success
					}
					ui.Icon(c, workspaceIcon("check")).Size(11, 11).TextColor(fg)
				})
			})
		}
		if overflow > 0 {
			ui.Text(c, fmt.Sprintf("+%d 项", overflow)).FontSize(10).TextColor(t.TextMuted).Padding(0, 4)
		}
	})
}

// buildWorkspaceSimpleNavigation renders the ultra-clean sidebar session list
// used in Assistant (极简助理) mode: pinned + recent sessions only, hiding all
// developer projects, repositories, and worktrees.
func (p *NativePage) buildWorkspaceSimpleNavigation(c *ui.Context) {
	m := p.ensureModes()
	var rows []workspaceNavigationRow
	pinnedIDs := make(map[string]bool, len(p.sessionOps.pinned))
	if len(p.sessionOps.pinned) > 0 {
		rows = append(rows, workspaceNavigationRow{kind: "heading", key: "simple-pinned-heading", label: "置顶"})
		for _, session := range p.sessionOps.pinned {
			pinnedIDs[session.ID] = true
			rows = append(rows, workspaceNavigationRow{kind: "pinned", key: "simple-pinned:" + session.ID, label: p.sessionLabel(session), session: session})
		}
	}
	rows = append(rows, workspaceNavigationRow{kind: "heading", key: "simple-recent-heading", label: "最近"})
	if p.sessionLoading {
		rows = append(rows, workspaceNavigationRow{kind: "status", key: "simple-recent-loading", label: "正在加载任务…"})
	} else if len(p.sessions) == 0 {
		label := "还没有任务"
		if p.sessionLoadedQuery != "" {
			label = "没有匹配的任务"
		}
		rows = append(rows, workspaceNavigationRow{kind: "status", key: "simple-recent-empty", label: label})
	}
	for _, session := range p.sessions {
		if pinnedIDs[session.ID] {
			continue
		}
		rows = append(rows, workspaceNavigationRow{kind: "recent", key: "simple-recent:" + session.ID, label: p.sessionLabel(session), session: session})
	}
	if len(p.sessionBack) > 0 || p.sessionPage.HasMore {
		rows = append(rows, workspaceNavigationRow{kind: "recent-pager", key: "simple-recent-pager", label: "最近任务分页"})
	}

	selectedKey := ""
	if p.sidebarShowsChat() && p.selected != "" {
		for _, r := range rows {
			if (r.kind == "pinned" || r.kind == "recent") && r.session.ID == p.selected {
				selectedKey = r.key
				break
			}
		}
	}
	m.simpleList.Key = func(i int) any { return rows[i].key }
	m.simpleList.Label = func(i int) string { return rows[i].label }
	ui.List(c.Key("workspace-simple-session-list"), &m.simpleList, len(rows), func(i int) {
		r := rows[i]
		switch r.kind {
		case "heading":
			if !p.layout.sidebarCollapsed {
				ui.Text(c, r.label).FontSize(12).FontWeight(600).LineHeight(1.5).TextColor(c.Theme().TextMuted).Padding(0, 8).Margin(4, 0, 0)
			}
		case "status":
			if !p.layout.sidebarCollapsed {
				ui.Text(c, r.label).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(navigationSecondary(c)).Padding(4, 12)
			}
		case "pinned", "recent":
			p.buildWorkspaceNavigationSession(c, r.session, r.kind == "recent", r.key, 0, r.key == selectedKey)
		case "recent-pager":
			p.buildWorkspaceRecentPager(c)
		}
	}).Grow(1).MinHeight(0).Gap(4)
}

// buildWorkspaceModeCreator renders the 10-second 3-step custom mode composer
// (Template + Name + Coarse Capability Packs) saving a real declarative mode.json.
func (p *NativePage) buildWorkspaceModeCreator(c *ui.Context) {
	m := p.ensureModes()
	t := c.Theme()
	ui.Column(c.Key("mode-creator-card")).Label("Create custom mode").FillWidth().MinWidth(0).
		Margin(4, 0, 4, 0).Padding(8, 8).Gap(6).Radius(10).Background(t.Surface).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(r, t.Border, 10, 1)
		}).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "新建自定义模式").FontSize(12).FontWeight(600).TextColor(t.Text).Grow(1)
			closeBtn := ui.ButtonBase(c.Key("mode-creator-close")).Label("关闭新建模式").Size(20, 20).Radius(6).
				AlignItems(ui.Center).Justify(ui.Center).OnClick(func() { m.creatorOpen = false })
			closeFg := t.TextMuted
			if closeBtn.Pressed() {
				closeBtn.Background(workspaceToolbarPressFill(c))
				closeFg = t.Text
			} else if closeBtn.Hovered() || closeBtn.FocusVisible() {
				closeBtn.Background(workspaceToolbarHoverFill(c))
				closeFg = t.Text
			}
			closeBtn.Children(func() { ui.Icon(c, workspaceIcon("x")).Size(12, 12).TextColor(closeFg) })
		})
		ui.TextInput(c.Key("mode-creator-name"), &m.creatorName).Label("模式名称").Placeholder("例如：只读代码审阅").FillWidth()
		// Coarse capability pack toggles (instant state, 1 click per pack).
		packs := []struct{ id, label string }{
			{hub.CapabilityPackWeb, "联网"},
			{hub.CapabilityPackFilesReadOnly, "只读文件"},
			{hub.CapabilityPackCoding, "编程写入"},
			{hub.CapabilityPackMemory, "记忆"},
			{hub.CapabilityPackBrowser, "浏览器"},
		}
		ui.Row(c.Key("mode-creator-packs")).FillWidth().Gap(4).Wrap().Children(func() {
			for _, pk := range packs {
				pk := pk
				on := m.creatorPacks[pk.id]
				chip := ui.ButtonBase(c.Key("mode-pack:"+pk.id)).Label("能力包 "+pk.label).
					Padding(2, 7).Radius(6).Selected(on).OnClick(func() {
					m.creatorPacks[pk.id] = !m.creatorPacks[pk.id]
				})
				if on {
					chip.Background(workspacePalette(c).selection).DrawOver(func(painter *ui.Painter, r ui.Rect) {
						painter.Stroke(r, t.Accent.Alpha(0.5), 6, 1)
					})
				} else {
					chip.Background(t.SurfaceHover)
				}
				chip.Children(func() {
					fg := t.TextMuted
					if on {
						fg = t.Accent
					}
					ui.Text(c, pk.label).FontSize(11).TextColor(fg).SingleLine()
				})
			}
		})
		if m.creatorProblem != "" {
			ui.Text(c, m.creatorProblem).FontSize(11).TextColor(t.Danger).Wrap()
		}
		ui.Row(c).FillWidth().Gap(6).Justify(ui.End).Children(func() {
			workspaceControlButton(c, "mode-creator-cancel", "取消", "ghost", false).OnClick(func() {
				m.creatorOpen = false
			})
			workspaceControlButton(c, "mode-creator-save", "创建", "primary", strings.TrimSpace(m.creatorName) == "").OnClick(func() {
				name := strings.TrimSpace(m.creatorName)
				if name == "" {
					m.creatorProblem = "请输入模式名称"
					return
				}
				slug := sanitizeModeSlug(name)
				profile, err := m.service.CloneFromTemplate(m.creatorTemplate, slug, name)
				if err != nil {
					m.creatorProblem = err.Error()
					return
				}
				var selectedPacks []string
				for pk, enabled := range m.creatorPacks {
					if enabled {
						selectedPacks = append(selectedPacks, pk)
					}
				}
				profile.AI.CapabilityPacks = selectedPacks
				if _, err := m.service.Save(profile); err != nil {
					m.creatorProblem = err.Error()
					return
				}
				_, _ = m.service.SetActiveMode(profile.ID)
				m.creatorName = ""
				m.creatorProblem = ""
				m.creatorOpen = false
			})
		})
	})
}

func sanitizeModeSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' {
			if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
				b.WriteByte('-')
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return fmt.Sprintf("custom-%d", time.Now().Unix()%100000)
	}
	return s
}

// buildWorkspaceStatusStrip renders the compact 24px Rex-inspired global status
// strip along the bottom of the main workspace column showing active mode,
// Needs You, running agents, caffeinate toggle, active ports, and connected
// remote devices without consuming sidebar task-list height.
func (p *NativePage) buildWorkspaceStatusStrip(c *ui.Context) {
	m := p.ensureModes()
	p.maybeRefreshListeningPorts()
	proj := p.workspaceInboxProjection()
	active := p.activeMode()
	t := c.Theme()
	// Sync live remote device count from active remote relay configuration.
	if p.remoteSettings.cfg.Mode == "relay" && p.remoteSettings.sessionID != "" && m.remoteDevices == 0 {
		m.remoteDevices = 1
	}

	ui.Column(c.Key("workspace-status-strip-wrap")).FillWidth().MinWidth(0).Shrink(0).Gap(0).Children(func() {
		if m.memoryOpen {
			p.buildWorkspaceMemoryDrawer(c)
		}
		ui.Row(c.Key("workspace-status-strip")).Label("Workspace status strip").FillWidth().MinWidth(0).
			Height(22).Padding(0, 14, 2, 14).Gap(6).AlignItems(ui.Center).
			Background(ui.Transparent).Children(func() {
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				if active.ID != hub.ModeIDCoding {
					ui.Box(c).Size(5, 5).Radius(3).Background(t.Accent)
				}
				ui.Text(c, active.Name).FontSize(11).FontWeight(400).TextColor(t.TextMuted.Alpha(0.75)).SingleLine()
			})
			if proj.NeedsYouCount > 0 {
				pill := ui.ButtonBase(c.Key("status-needs-you")).Label(fmt.Sprintf("%d 项待处理", proj.NeedsYouCount)).
					Height(20).Padding(0, 6).Radius(5).AlignItems(ui.Center).Background(t.Warning.Alpha(0.14)).
					OnClick(func() {
						if len(proj.Inbox) > 0 {
							topID := proj.Inbox[0].SessionID
							if p.selected != topID {
								p.selectSession(topID)
							}
							p.showConversation()
							return
						}
						p.openWorkspaceSearch()
					})
				if pill.Hovered() || pill.FocusVisible() {
					pill.Background(t.Warning.Alpha(0.22))
				}
				pill.Children(func() {
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(5, 5).Radius(3).Background(t.Warning)
						ui.Text(c, fmt.Sprintf("待处理 %d", proj.NeedsYouCount)).FontSize(11).FontWeight(500).TextColor(t.Warning).SingleLine()
					})
				})
			} else if proj.RunningCount > 0 {
				ui.Text(c, fmt.Sprintf("运行 %d", proj.RunningCount)).FontSize(11).TextColor(t.Accent).SingleLine()
			}
			ui.Spacer(c)
			p.buildWorkspaceImageFilterPill(c)
			if p.canManageWorkspaceMemory() {
				memBtn := ui.ButtonBase(c.Key("status-memory")).Label("记忆管理").
					Tooltip("MEMORY.md").Height(20).Padding(0, 6).Radius(5).AlignItems(ui.Center).Selected(m.memoryOpen).
					OnClick(p.toggleWorkspaceMemory)
				memFg := t.TextMuted
				if m.memoryOpen {
					memBtn.Background(t.Accent.Alpha(0.14))
					memFg = t.Accent
				} else if memBtn.Pressed() {
					memBtn.Background(workspaceToolbarPressFill(c))
					memFg = t.Text
				} else if memBtn.Hovered() || memBtn.FocusVisible() {
					memBtn.Background(workspaceToolbarHoverFill(c))
					memFg = t.Text
				}
				memBtn.Children(func() {
					memEntries := m.memoryCount()
					label := "记忆"
					if memEntries > 0 {
						label = fmt.Sprintf("记忆 %d", memEntries)
					}
					ui.Text(c, label).FontSize(11).TextColor(memFg).SingleLine()
				})
			}
			// Caffeinate toggle (instant-apply real OS assertion; hidden in minimal assistant mode).
			if active.ID != hub.ModeIDAssistant {
				caf := ui.ButtonBase(c.Key("status-caffeinate")).Label("防休眠开关").
					Tooltip("防系统休眠").Height(20).Padding(0, 5).Radius(5).AlignItems(ui.Center).
					OnClick(p.toggleWorkspaceCaffeinate)
				cafFg := t.TextMuted
				if m.caffeinateActive {
					caf.Background(t.Accent.Alpha(0.14))
					cafFg = t.Accent
				} else if caf.Pressed() {
					caf.Background(workspaceToolbarPressFill(c))
					cafFg = t.Text
				} else if caf.Hovered() || caf.FocusVisible() {
					caf.Background(workspaceToolbarHoverFill(c))
					cafFg = t.Text
				}
				caf.Children(func() {
					ui.Icon(c, workspaceIcon("sparkles")).Size(12, 12).TextColor(cafFg)
				})
			}
			// Active ports summary (coding/developer modes only).
			if active.UI.Sidebar != hub.ModeSidebarSimple && m.activePortCount > 0 {
				ui.Text(c, fmt.Sprintf(":%d", m.activePortCount)).FontSize(11).TextColor(t.TextMuted).SingleLine()
			}
			// Remote devices & desktop indicator.
			devBtn := ui.ButtonBase(c.Key("status-remote-devices")).Label("状态与设备").
				Tooltip("远程设备").Height(20).Padding(0, 5).Radius(5).AlignItems(ui.Center).
				OnClick(func() { p.openWorkspaceSettingsCategory("remote") })
			devFg := t.TextMuted
			if devBtn.Pressed() {
				devBtn.Background(workspaceToolbarPressFill(c))
				devFg = t.Text
			} else if devBtn.Hovered() || devBtn.FocusVisible() {
				devBtn.Background(workspaceToolbarHoverFill(c))
				devFg = t.Text
			}
			devBtn.Children(func() {
				dotColor := t.TextMuted.Alpha(0.55)
				if m.remoteDevices > 0 || m.remoteDesktopOn {
					dotColor = t.Success
				}
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(dotColor)
					ui.Text(c, fmt.Sprintf("%d", m.remoteDevices)).FontSize(11).TextColor(devFg).SingleLine()
				})
			})
		})
	})
}

func imageFilterSessionKey(sessionID string) string {
	if s := strings.TrimSpace(sessionID); s != "" {
		return s
	}
	return "__draft__"
}

// buildWorkspaceImageFilterPill renders the 1-click historical image filter
// control in the status strip whenever the active session tracks >1 image
// (or already has filtered images), toggling between KeepLatest(1) and RestoreAll.
func (p *NativePage) buildWorkspaceImageFilterPill(c *ui.Context) {
	m := p.ensureModes()
	sid := p.selected
	allIDs := p.trackedSessionImageIDs(sid)
	if len(allIDs) == 0 {
		return
	}
	filterKey := imageFilterSessionKey(sid)
	activeIDs := m.images.FilterIDs(filterKey, allIDs)
	total := len(allIDs)
	excluded := total - len(activeIDs)
	if total <= 1 && excluded == 0 {
		return
	}
	t := c.Theme()
	filtered := excluded > 0
	label := fmt.Sprintf("图片 %d", total)
	tip := "仅保留最新 1 张图以节省视觉 Token"
	if filtered {
		label = fmt.Sprintf("图片 %d/%d", len(activeIDs), total)
		tip = "恢复全部历史图片"
	}
	btn := ui.ButtonBase(c.Key("status-image-filter")).Label("图片上下文过滤").Tooltip(tip).
		Height(20).Padding(0, 6).Radius(5).AlignItems(ui.Center).Selected(filtered).OnClick(func() {
		if filtered {
			m.images.RestoreAll(filterKey)
		} else {
			m.images.KeepLatest(filterKey, allIDs, 1)
		}
	})
	fg := t.TextMuted
	if filtered {
		btn.Background(t.Accent.Alpha(0.14))
		fg = t.Accent
	} else if btn.Pressed() {
		btn.Background(workspaceToolbarPressFill(c))
		fg = t.Text
	} else if btn.Hovered() || btn.FocusVisible() {
		btn.Background(workspaceToolbarHoverFill(c))
		fg = t.Text
	}
	btn.Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, workspaceIcon("eye")).Size(11, 11).TextColor(fg)
			ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
		})
	})
}

// buildWorkspaceMemoryDrawer renders the compact inline MEMORY.md inspector &
// editor above the status strip, backed by product.ScopedMemoryIndex with
// 4 KiB soft warning and 12 KiB hard expansion cap.
func (p *NativePage) buildWorkspaceMemoryDrawer(c *ui.Context) {
	m := p.ensureModes()
	t := c.Theme()
	scope := m.memoryScope
	if scope == "" {
		scope = product.MemoryScopeProject
	}
	var entries []product.MemoryEntry
	var usedBytes int
	if m.memory != nil {
		entries = m.memory.List(scope)
		usedBytes = m.memory.ScopeBytes(scope)
	}
	ui.Column(c.Key("workspace-memory-drawer")).Label("Memory drawer").FillWidth().MinWidth(0).
		Padding(10, 12).Gap(8).Background(t.Surface).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, t.Border.Alpha(0.65), 0, 1)
		}).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "MEMORY.md").FontSize(12).FontWeight(600).TextColor(t.Text).SingleLine()
			for _, sc := range []struct {
				id    product.MemoryScope
				label string
			}{{product.MemoryScopeProject, "项目记忆"}, {product.MemoryScopeUser, "个人记忆"}} {
				sc := sc
				on := scope == sc.id
				btn := ui.ButtonBase(c.Key("mem-scope-"+string(sc.id))).Label("Switch memory scope "+sc.label).
					Height(22).Padding(0, 8).Radius(6).Selected(on).OnClick(func() {
					m.selectMemoryScope(m.memoryWorkspace, sc.id)
				})
				if on {
					btn.Background(workspacePalette(c).selection)
				} else if btn.Hovered() || btn.FocusVisible() {
					btn.Background(workspaceToolbarHoverFill(c))
				}
				btn.Children(func() {
					fg := t.TextMuted
					if on {
						fg = t.Accent
					}
					ui.Text(c, sc.label).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
				})
			}
			if scope == product.MemoryScopeProject && m.memory != nil {
				name := "未关联项目"
				if m.memoryWorkspace != "" {
					name = p.workspaceLocation()
				}
				ui.Text(c, name).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
			} else {
				ui.Spacer(c)
			}
			budgetColor := t.TextMuted
			if usedBytes >= product.MemoryIndexSoftLimitBytes {
				budgetColor = t.Warning
			}
			ui.Text(c, fmt.Sprintf("%d / %d B", usedBytes, product.MemoryIndexSoftLimitBytes)).FontSize(11).TextColor(budgetColor).SingleLine()
			memClose := ui.ButtonBase(c.Key("mem-close")).Label("关闭记忆面板").Size(20, 20).Radius(5).
				AlignItems(ui.Center).Justify(ui.Center).OnClick(func() { m.memoryOpen = false })
			memCloseFg := t.TextMuted
			if memClose.Pressed() {
				memClose.Background(workspaceToolbarPressFill(c))
				memCloseFg = t.Text
			} else if memClose.Hovered() || memClose.FocusVisible() {
				memClose.Background(workspaceToolbarHoverFill(c))
				memCloseFg = t.Text
			}
			memClose.Children(func() { ui.Icon(c, workspaceIcon("x")).Size(12, 12).TextColor(memCloseFg) })
		})
		if m.memory == nil {
			if m.memoryLoadError != "" {
				ui.Text(c, m.memoryLoadError).FontSize(12).TextColor(t.Warning).Wrap()
			} else {
				ui.Text(c, "正在读取项目…").FontSize(12).TextColor(t.TextMuted)
			}
			return
		}
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c.Key("mem-title"), &m.memoryTitle).Label("记忆标题").Placeholder("标题（如：发布规范）").Width(160)
			ui.TextInput(c.Key("mem-summary"), &m.memorySummary).Label("记忆内容").Placeholder("简短事实条目").Grow(1).MinWidth(0)
			workspaceControlButton(c, "mem-add", "添加", "primary", strings.TrimSpace(m.memoryTitle) == "" || strings.TrimSpace(m.memorySummary) == "").OnClick(func() {
				title := strings.TrimSpace(m.memoryTitle)
				summary := strings.TrimSpace(m.memorySummary)
				if title == "" || summary == "" {
					return
				}
				id, err := hub.NewID("memory-")
				if err != nil {
					m.memoryProblem = err.Error()
					return
				}
				res, err := m.memory.Upsert(p.selected, product.MemoryEntry{
					ID:      id,
					Scope:   scope,
					Title:   title,
					Summary: summary,
				}, time.Now().UTC())
				if err != nil {
					m.memoryProblem = err.Error()
					return
				}
				m.memoryTitle = ""
				m.memorySummary = ""
				if res.SoftLimitWarn {
					m.memoryProblem = fmt.Sprintf("已达软上限（%d B），建议精简旧条目", res.TotalBytes)
				} else {
					m.memoryProblem = ""
				}
			})
		})
		if m.memoryProblem != "" {
			ui.Text(c, m.memoryProblem).FontSize(11).TextColor(t.Warning).Wrap()
		}
		if len(entries) == 0 {
			ui.Text(c, "暂无条目").FontSize(11).TextColor(t.TextMuted)
			return
		}
		ui.Scroll(c.Key("mem-list")).FillWidth().MaxHeight(110).Gap(4).Children(func() {
			for _, entry := range entries {
				entry := entry
				ui.Row(c.Key("mem-item-"+entry.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Padding(2, 4).Radius(5).Children(func() {
					ui.Text(c, entry.Title).FontSize(11).FontWeight(600).TextColor(t.Text).Shrink(0)
					ui.Text(c, entry.Summary).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
					ui.Text(c, entry.UpdatedDay).FontSize(10).TextColor(t.TextMuted).Shrink(0)
					delBtn := ui.ButtonBase(c.Key("mem-del-"+entry.ID)).Label("删除记忆 "+entry.Title).Size(18, 18).Radius(4).
						AlignItems(ui.Center).Justify(ui.Center).OnClick(func() {
						if err := m.memory.DeleteEntry(scope, entry.ID); err != nil {
							m.memoryProblem = err.Error()
						} else {
							m.memoryProblem = ""
						}
					})
					delFg := t.TextMuted
					if delBtn.Pressed() {
						delBtn.Background(workspaceToolbarPressFill(c))
						delFg = t.Text
					} else if delBtn.Hovered() || delBtn.FocusVisible() {
						delBtn.Background(workspaceToolbarHoverFill(c))
						delFg = t.Text
					}
					delBtn.Children(func() { ui.Icon(c, workspaceIcon("x")).Size(10, 10).TextColor(delFg) })
				})
			}
		})
	})
}

// workRhythmKind classifies one step in the compact 2px vertical Work Rhythm Bar.
type workRhythmKind uint8

const (
	workRhythmThink workRhythmKind = iota
	workRhythmRead
	workRhythmExec
	workRhythmEdit
)

type workRhythmStep struct {
	Kind   workRhythmKind
	Failed bool
}

// buildWorkRhythmBar renders a compact horizontal cluster of 2px semantic
// vertical bars (think=3px, read=6px, exec=10px, edit=14px; red only on true
// failure) inspired by Cindy's work rhythm bar in crisp Rex neutral tones.
func buildWorkRhythmBar(c *ui.Context, key string, steps []workRhythmStep) {
	if len(steps) == 0 {
		return
	}
	t := c.Theme()
	// Compress >40 steps preserving failure highlights.
	display := steps
	if len(display) > 40 {
		compressed := make([]workRhythmStep, 0, 40)
		bucket := (len(display) + 39) / 40
		for i := 0; i < len(display); i += bucket {
			end := i + bucket
			if end > len(display) {
				end = len(display)
			}
			merged := display[i]
			for j := i + 1; j < end; j++ {
				if display[j].Kind > merged.Kind {
					merged.Kind = display[j].Kind
				}
				if display[j].Failed {
					merged.Failed = true
				}
			}
			compressed = append(compressed, merged)
		}
		display = compressed
	}
	ui.Row(c.Key(key)).Label("Work rhythm").Height(16).Gap(2).AlignItems(ui.End).Children(func() {
		for idx, st := range display {
			var h float32
			var col ui.Color
			switch st.Kind {
			case workRhythmThink:
				h, col = 3, t.TextMuted.Alpha(0.45)
			case workRhythmRead:
				h, col = 6, t.TextMuted.Alpha(0.75)
			case workRhythmExec:
				h, col = 10, t.Text.Alpha(0.65)
			case workRhythmEdit:
				h, col = 14, t.Text
			}
			if st.Failed {
				col = t.Danger
			}
			ui.Box(c.Key(fmt.Sprintf("bar-%d", idx))).Size(2, h).Radius(1).Background(col).Shrink(0)
		}
	})
}

// Unused import guard for kit when referenced by sibling helpers.
var _ = kit.ToneSecondary
var _ = theme.Space1
