//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"github.com/QuincySx/Alva/apps/debug"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/viewstate"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"io"
	"runtime"
	"sort"
	"sync"
	"time"
)

// All fields are confined to the MyGo UI thread, just like NativePage, except
// openWindowsMu/openWindows which allow safe off-thread window invalidation.

type nativeWindows struct {
	profileDirectory string // launcher-owned local profile, independent of the Hub description
	layouts          *viewstate.Store
	client           *desktopapi.Client
	share            workspaceShare
	bind             func(*NativePage) error
	service          *product.HubService
	output           io.Writer
	pages            map[*NativePage]struct{}
	openWindowsMu    sync.Mutex
	openWindows      map[*mygo.Window]struct{}
	resourceOrigins  map[*NativePage]*NativePage
	resourceKeys     map[*NativePage]string
	resourceReturns  map[*NativePage]string
	diagnostics      *debug.Server
	nextWindow       uint64
	diagnosticNext   uint64
	attention        *navigationAttentionReads
	notch            *notchHUD
	// restored is set once the first window has had its launch location.
	restored bool
	// restartingHost suppresses post-restart RPCs during deliberate host drain.
	restartingHost bool
}

// AppKit handles menu key equivalents before the MyGo view receives them.
func (m *nativeWindows) installCloseMenu() {
	if runtime.GOOS != "darwin" {
		return
	}
	closeItem := &mygo.MenuItem{Label: "关闭", Accelerator: "Cmd+W", Click: func(_ *mygo.MenuItem, win *mygo.Window) {
		if win == nil {
			return
		}
		for page := range m.pages {
			if page.window == win {
				page.closeFocusedResourceOrWindow()
				return
			}
		}
		win.Close()
	}}
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{{Role: mygo.RoleAppMenu}, {Role: mygo.RoleFileMenu, Submenu: []*mygo.MenuItem{closeItem}}, {Role: mygo.RoleEditMenu}, {Role: mygo.RoleViewMenu}, {Role: mygo.RoleWindowMenu}}))
}

func (p *NativePage) closeFocusedResourceOrWindow() {
	if p.remote != nil {
		p.leaveTerminalWorkspace()
		if p.window != nil {
			p.window.Invalidate()
		}
		return
	}
	if g := p.currentGroup(); g != nil {
		// The native menu can send another Cmd+W while the dialog owns
		// focus and the split terminal has released its input writer.
		if g.confirm != nil {
			return
		}
		if r := g.active; r != nil && (g.side == 0 || p.termDeck.focused == r || r.view != nil && r.view.input != nil) {
			p.requestTerminalClose(g, r)
			if p.window != nil {
				p.window.Invalidate()
			}
			return
		}
	}
	r := &p.resources
	if !p.isWorkspaceSettings() {
		for _, g := range p.dockReaders {
			if (g.resources.panelFocus || !r.shellFocus && g.resources.panelPointer) && g.workspaceActiveResource() != nil {
				g.closeWorkspaceResource(g.workspaceActiveResource().ID)
				if p.window != nil {
					p.window.Invalidate()
				}
				return
			}
		}
	}
	if !p.isWorkspaceSettings() && p.workspaceResourcesVisible() && (r.panelFocus || !r.shellFocus && r.panelPointer) {
		if tab := p.workspaceActiveResource(); tab != nil {
			p.closeWorkspaceResource(tab.ID)
			if p.window != nil {
				p.window.Invalidate()
			}
			return
		}
	}
	if runtime.GOOS == "darwin" && p.window != nil {
		p.window.Close()
	}
}

// A managed host protects admitted turns independently of terminal restore.
// Local clients have no such independent owner.
func (m *nativeWindows) independentHost() bool {
	return m.client != nil && m.client.Path() == link.Unix
}

func (m *nativeWindows) activeCloseProblem(p *NativePage) string {
	switch {
	case p.playerStopping:
		return "正在停止播放，请稍后再关闭窗口。"
	case p.playerBusy:
		return "请先暂停本地播放，再关闭窗口。"
	case p.companions.running:
		return "伙伴任务仍在运行，请先停止任务或等待完成。"
	case p.busy || p.goal.saving || p.composer.modelPicker.saving || p.companions.busy || p.gatewayBusy || p.inspectExportBusy:
		return "操作尚未完成，请稍后再关闭窗口。"
	case len(m.pages) == 1 && !m.background() && m.hostTransportUnhealthy():
		return "无法确认后台任务状态，请等待连接恢复或重试后再关闭窗口。"
	case len(m.pages) == 1 && !m.independentHost() && m.anyActive() && !m.background():
		if p.modelStopping() && !p.stopRetry[p.selected] {
			return "正在停止任务，请稍后再关闭窗口。"
		}
		return "还有任务在运行。请先停止任务或等待完成，再关闭最后一个窗口。"
	}
	return ""
}

func (m *nativeWindows) open(sessionID string) error {
	if len(m.pages) >= 8 {
		return errors.New("at most eight Hub windows; close another observer before opening one")
	}
	p := newClientPage(m.service, m.client)
	if m.bind != nil {
		if err := m.bind(p); err != nil {
			for _, v := range p.middlePluginRegistry.plugins {
				if v.Close != nil {
					v.Close()
				}
			}
			p.closeWorkspaceResources()
			return err
		}
	}
	p.attention.reads = m.attention
	p.notchHUD = m.notch
	if m.diagnostics != nil && !m.diagnostics.Closed() {
		p.diagnosticLog = m.diagnostics.Logger()
	}
	m.nextWindow++
	p.resourceWindowNumber, p.resourceWindows = m.nextWindow, m
	p.openWindow = m.open
	p.openResourceWindow = func(id string, tab hub.WorkspaceTab) error { return m.openResourceFrom(p, id, tab) }
	ctx, detach := context.WithCancel(context.Background())
	p.ctx = ctx
	options := workspaceWindowOptions(runtime.GOOS)
	devStatePath, devState, hasDevState := applyDevWindowOptions(&options)
	if devStatePath != "" {
		options.Hidden = true
	}
	options.Content = ui.View(p.Build)
	p.window = mygo.NewWindow(options)
	m.trackWindow(p.window)
	attachDevWindowState(devStatePath, p)
	p.html.open = newMyGoHTMLPreviewOpener(p.window)
	m.pages[p] = struct{}{}
	hideMedia := func() {
		p.releaseTerminalInput()
		if v := p.draftPreviews.open; v != nil && v.media.key.kind != workspaceFileMediaNone {
			p.draftPreviews.close()
		}
		p.inlineMedia.stop()
		p.resources.fileMedia.reset()
		for _, g := range p.dockReaders {
			g.resources.fileMedia.reset()
		}
	}
	p.window.OnHide(hideMedia)
	p.window.OnBlur(p.releaseTerminalInput)
	p.window.OnFocus(func() {
		if p.currentGroup() != nil {
			p.window.Invalidate()
		}
	})
	p.window.OnShow(p.syncWorkspaceFileMedia)
	p.window.OnMinimize(hideMedia)
	p.window.OnRestore(p.syncWorkspaceFileMedia)
	p.window.OnClosed(func() {
		if !m.restartingHost {
			p.finishRecovery()
		}
		p.leaveTerminalWorkspace()
		p.closeManagedTabs()
		p.remoteTasks.Wait()
		if !p.termDeck.recovery.loading {
			_ = p.termDeck.core.StopIdle()
		}
		p.releaseDockReaders()
		for _, v := range p.middlePluginRegistry.plugins {
			if v.Close != nil {
				v.Close()
			}
		}
		p.draftPreviews.clear()
		p.referenceOwner.close()
		p.closeWorkspaceResources()
		p.closeMiniapp()
		p.resources.fileMedia.close()
		p.webReader.reads.Wait()
		target := m.forgetPage(p)
		p.gatewayCredentials = ""
		detach()
		if target != nil && target.window != nil {
			target.window.Focus()
			mygo.App.Focus()
		}
	})
	// Refresh the warning after Stop, without clearing an unrelated error.
	var closeNotice string
	refresh := func() {
		p.poll()
		p.checkpointWorkbench()
		if closeNotice != "" {
			if p.problem == closeNotice {
				closeNotice = m.activeCloseProblem(p)
				p.problem = closeNotice
			} else {
				closeNotice = ""
			}
		}
	}
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		observePage(ctx, p.window.Update, refresh, ticker.C)
	}()
	p.window.OnClose(func(event *mygo.CloseEvent) {
		p.acknowledgeNavigationAttention(p.window.IsFocused() && p.window.IsVisible())
		if p.guardWorkspaceDraftClose(event) {
			p.window.Invalidate()
			return
		}
		if p.guardWorkspaceVoiceClose(event) {
			p.window.Invalidate()
			return
		}
		if p.prepareWorkspaceResourcesClose() {
			event.PreventDefault()
			p.window.Invalidate()
			return
		}
		if p.guardConnectionsClose(event) {
			p.window.Invalidate()
			return
		}
		if p.guardPreferencesClose(event) {
			p.window.Invalidate()
			return
		}
		if p.guardWorkspaceLayoutClose(event) {
			p.window.Invalidate()
			return
		}
		if reason := m.activeCloseProblem(p); reason != "" {
			if p.diagnosticChanged != nil {
				p.diagnosticChanged()
			}
			event.PreventDefault()
			closeNotice, p.problem = reason, reason
			p.window.Invalidate()
		}
		if len(m.pages) == 1 && m.api().Developer() != nil && m.api().Developer().Snapshot().State == "running" {
			event.PreventDefault()
			p.openDeveloper()
			p.developer.problem = "模型测试仍在运行。请停止测试或等待完成，再关闭最后一个窗口。"
			p.window.Invalidate()
		}
	})
	if m.diagnostics != nil && !m.diagnostics.Closed() {
		m.diagnosticNext++
		id := fmt.Sprintf("hub-window-%d", m.diagnosticNext)
		owner, methods, err := p.Diagnostic(ctx, p.window.Update, p.window.CapturePage, func() *debug.Bounds {
			width, height := p.window.ContentSize()
			return &debug.Bounds{Width: float64(width), Height: float64(height)}
		})
		if err == nil {
			p.diagnosticFrame, p.diagnosticChanged = owner.TrackRendering(p.window.Invalidate)
			var unregister func()
			unregister, err = m.diagnostics.Register(id, "AlvaHubWindow", methods, owner)
			if err == nil {
				p.window.OnClosed(unregister)
				m.diagnostics.Logger().Info("native diagnostic view registered", "view", id)
			}
		}
		if err != nil {
			p.problem = "Native diagnostic view registration failed"
			p.window.Invalidate()
		}
	}
	p.loadWorkspaceDraft()
	p.refreshSessions()
	p.refreshWorkspaceProjects()
	p.refreshWorkspaceDeveloperRepositories()
	if sessionID != "" {
		p.navigateWorkspaceConversation(sessionID)
	} else if !m.restored {
		// Only the application's first window returns to the last shown
		// session; later windows open on a new task.
		p.restoreWorkbench()
	}
	if hasDevState && devState.Pane != "" {
		p.setPane(devState.Pane)
	}
	m.restored = true
	if devStatePath == "" {
		p.window.Focus()
		mygo.App.Focus()
	} else {
		p.window.ShowInactive()
	}
	if m.output != nil {
		fmt.Fprintf(m.output, "native_qa: window created visible=%v bounds=%+v observers=%d\n", p.window.IsVisible(), p.window.Bounds(), len(m.pages))
	}
	return nil
}

// Resource popouts reuse this application and its original data owners. An
// already open resource window receives focus rather than another duplicate.
func (m *nativeWindows) openResourceFrom(origin *NativePage, sessionID string, tab hub.WorkspaceTab) error {
	key := sessionID + "\x00" + tab.ID
	if origin != nil && (origin.resources.popout != "" || m.pendingResourceKey(origin) != "") {
		origin = m.resourceReturnTarget(origin)
	}
	if m.resourceOrigins == nil {
		m.resourceOrigins = make(map[*NativePage]*NativePage)
	}
	before := make(map[*NativePage]bool, len(m.pages))
	for page := range m.pages {
		if m.ownsResource(page, sessionID, tab.ID) || m.pendingResourceKey(page) == key {
			if origin != nil && origin != page {
				m.resourceOrigins[page] = origin
			}
			if page.selected == sessionID {
				page.activateWorkspaceResource(tab.ID)
			} else {
				m.showDetachedSession(page, sessionID, tab.ID)
			}
			if page.window != nil {
				page.window.Focus()
			}
			return nil
		}
		before[page] = true
	}
	if err := m.open(""); err != nil {
		return err
	}
	for page := range m.pages {
		if !before[page] {
			m.prepareResourceWindow(page, origin, sessionID, tab)
			break
		}
	}
	return nil
}

// A reservation is valid only during owner navigation. Failure/cancellation
// releases it before any later deduplication or workbench-return decision.
func (m *nativeWindows) pendingResourceKey(page *NativePage) string {
	if !page.workspaces.loading {
		delete(m.resourceKeys, page)
		return ""
	}
	return m.resourceKeys[page]
}

func (m *nativeWindows) prepareResourceWindow(page, origin *NativePage, sessionID string, tab hub.WorkspaceTab) {
	key := sessionID + "\x00" + tab.ID
	if m.resourceKeys == nil {
		m.resourceKeys = make(map[*NativePage]string)
	}
	if m.resourceOrigins == nil {
		m.resourceOrigins = make(map[*NativePage]*NativePage)
	}
	m.resourceKeys[page], m.resourceOrigins[page] = key, origin
	if origin != nil && origin.dockParent != nil {
		m.resourceOrigins[page] = origin.dockParent
	}
	page.returnResourceWindow = func() {
		if m.prepareResourceReturn(page) {
			page.window.Close()
		} else {
			page.window.Invalidate()
		}
	}
	page.navigateWorkspaceConversationAfter(sessionID, func() {
		delete(m.resourceKeys, page)
		page.resources.popout = key
		if origin != nil {
			if err := m.transferResource(origin, page, sessionID, tab.ID); err != nil {
				page.problem = err.Error()
				page.resources.popout = ""
				return
			}
		} else {
			m.addDetachedTab(page, sessionID, tab)
		}
		page.resources.openRequested = false
	})
}

// Resolve only live workbench windows. Returning a resource never navigates
// another observer away from its current session or unsaved settings form.
func (m *nativeWindows) resourceReturnTarget(popup *NativePage) *NativePage {
	if origin := m.resourceOrigins[popup]; origin != nil && origin != popup {
		if _, alive := m.pages[origin]; alive && origin.resources.popout == "" && m.pendingResourceKey(origin) == "" {
			return origin
		}
	}
	var fallback *NativePage
	for page := range m.pages {
		if page == popup || page.resources.popout != "" || m.pendingResourceKey(page) != "" {
			continue
		}
		if page.selected == popup.selected {
			return page
		}
		if fallback == nil {
			fallback = page
		}
	}
	return fallback
}

func (m *nativeWindows) prepareResourceReturn(popup *NativePage) bool {
	if _, alive := m.pages[popup]; !alive || popup.resources.popout == "" {
		return false
	}
	if m.resourceReturnTarget(popup) == nil {
		// Its workbench was closed. Keep the final observer in this window
		// instead of closing the application or creating a duplicate client.
		m.restoreDetachedTabs(popup)
		popup.resources.popout = ""
		popup.returnResourceWindow = nil
		delete(m.resourceOrigins, popup)
		delete(m.resourceReturns, popup)
		delete(m.resourceKeys, popup)
		if state := popup.workspaceResourceSession(); state != nil && state.detached {
			// Reopen the durable workbench, including the other tabs in this session.
			popup.reloadWorkspaceResources()
		} else if state := popup.workspaceResourceSession(); state != nil && state.view.Focused {
			state.view.Focused = false
			popup.changedWorkspaceResources()
		}
		return false
	}
	if m.resourceReturns == nil {
		m.resourceReturns = make(map[*NativePage]string)
	}
	m.resourceReturns[popup] = popup.resources.popout
	return true
}

// Drop both sides of the relation when a window really closes. A long-lived
// popout must not retain a closed workbench's messages, drafts or view caches.
func (m *nativeWindows) forgetPage(page *NativePage) *NativePage {
	var target *NativePage
	if key := m.resourceReturns[page]; key != "" && key == page.resources.popout {
		target = m.resourceReturnTarget(page)
	}
	m.restoreDetachedTabs(page)
	m.untrackWindow(page.window)
	delete(m.pages, page)
	delete(m.resourceOrigins, page)
	delete(m.resourceKeys, page)
	delete(m.resourceReturns, page)
	for popup, origin := range m.resourceOrigins {
		if origin == page {
			delete(m.resourceOrigins, popup)
		}
	}
	return target
}

// openAttention handles a clicked notification: it selects that session in
// the focused window (or any window; or opens one) and brings it forward. A
// session that no longer exists or was deleted is ignored: the product read
// answers NotFound, so the click never opens an error page.
func (m *nativeWindows) openAttention(id string) {
	session, ok := attentionSession(id)
	if !ok {
		return
	}
	var target *NativePage
	for p := range m.pages {
		if target == nil || p.window != nil && p.window.IsFocused() {
			target = p
		}
	}
	if target == nil {
		if err := m.open(session); err != nil && m.output != nil {
			fmt.Fprintln(m.output, "native_qa: notification could not open a window")
		}
		return
	}
	go func() {
		if _, err := m.api().Conversations().Detail(context.Background(), session); err != nil {
			return // deleted or gone: ignore the click
		}
		target.window.Update(func() {
			target.navigateWorkspaceConversation(session)
			target.window.Show()
			target.window.Focus()
			mygo.App.Focus()
		})
	}()
}

func (m *nativeWindows) destinations(source *NativePage) []*NativePage {
	var out []*NativePage
	for page := range m.pages {
		if page != source && page.resources.popout != "" {
			out = append(out, page)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].resourceWindowNumber < out[j].resourceWindowNumber })
	return out
}

func (m *nativeWindows) ownsResource(page *NativePage, session, id string) bool {
	s := page.resources.sessions[session]
	if page.resources.popout == "" || s == nil || !s.detached {
		return false
	}
	for _, t := range s.view.Tabs {
		if t.ID == id {
			return true
		}
	}
	return false
}

func (m *nativeWindows) showDetachedSession(page *NativePage, session, id string) {
	key := session + "\x00" + id
	show := func() {
		page.resources.popout = key
		page.resources.suppressed = false
		page.activateWorkspaceResource(id)
		if page.window != nil {
			page.window.Focus()
			page.window.Invalidate()
		}
	}
	if page.selected == session {
		show()
		return
	}
	page.navigateWorkspaceConversationAfter(session, show)
}

func (p *NativePage) buildOtherDetachedTabs(c *ui.Context) {
	var sessions []string
	for id, s := range p.resources.sessions {
		if id != p.selected && s.detached {
			sessions = append(sessions, id)
		}
	}
	sort.Strings(sessions)
	for _, id := range sessions {
		for _, tab := range p.resources.sessions[id].view.Tabs {
			kit.Button(c, tab.Title, kit.ButtonProps{Kind: kit.Ghost, Key: id + "-" + tab.ID, OnClick: func() { p.resourceWindows.showDetachedSession(p, id, tab.ID) }}).Label("Select resource " + tab.Title)
		}
	}
}

func (m *nativeWindows) addDetachedTab(page *NativePage, session string, tab hub.WorkspaceTab) {
	if page.resources.sessions == nil {
		page.resources.sessions = make(map[string]*workspaceResourceSession)
	}
	s := page.resources.sessions[session]
	if s == nil || !s.detached {
		if s != nil && s.cancel != nil {
			s.cancel()
		}
		s = &workspaceResourceSession{view: hub.WorkspaceView{SessionID: session}, loaded: true, detached: true, scroll: make(map[string]*ui.ScrollState)}
		page.resources.sessions[session] = s
	}
	s.view.Tabs = append(s.view.Tabs, tab)
	s.scroll[tab.ID] = &ui.ScrollState{X: tab.ScrollX, Y: tab.ScrollY}
	s.view.Collapsed = false
	m.showDetachedSession(page, session, tab.ID)
}

func (m *nativeWindows) transferResource(from, to *NativePage, session, id string) error {
	_, alive := m.pages[to]
	s := from.workspaceResourceSession()
	if !alive || from == to || to.resources.popout == "" || to.workspaces.loading || to.busy || s == nil || !s.loaded || s.saving || s.problem != "" || s.view.SessionID != session {
		return errors.New("资料窗或标签已改变")
	}
	if dst := to.resources.sessions[session]; dst != nil && dst.detached && len(dst.view.Tabs) >= 12 {
		return errors.New("目标资料窗已满")
	}
	if to.selected != session {
		// Do not remove the source tab until owner navigation actually succeeds.
		oldKey := to.resources.popout
		to.navigateWorkspaceConversationAfter(session, func() {
			to.resources.popout = oldKey
			if err := m.transferResource(from, to, session, id); err != nil {
				to.problem = err.Error()
			}
		})
		return nil
	}
	from.observeWorkspaceResources()
	for _, tab := range s.view.Tabs {
		if tab.ID == id {
			if !s.detached {
				home := s
				parked := tab
				if from.dockParent != nil {
					home = from.dockParent.workspaceResourceSession()
					parked.Dock = from.dockSide
				}
				home.parked = append(home.parked, parked)
			}
			// Scope and identity travel together. Each window starts its own reader.
			m.addDetachedTab(to, session, tab)
			from.closeWorkspaceResource(id)
			if from.window != nil {
				from.window.Invalidate()
			}
			return nil
		}
	}
	return errors.New("资料标签已关闭")
}

// The workbench remains the single writer of its durable session view.
func (m *nativeWindows) updateParkedTabs(detached *workspaceResourceSession) {
	for p := range m.pages {
		s := p.resources.sessions[detached.view.SessionID]
		if s == nil || s.detached {
			continue
		}
		for i, old := range s.parked {
			for _, tab := range detached.view.Tabs {
				tab.Dock = old.Dock
				if tab.ID == old.ID && tab != old {
					s.parked[i] = tab
					s.changed++
					p.saveWorkspaceResources(s)
				}
			}
		}
	}
}

func (m *nativeWindows) restoreDetachedTabs(page *NativePage) {
	for session, local := range page.resources.sessions {
		if !local.detached {
			continue
		}
		for p := range m.pages {
			s := p.resources.sessions[session]
			if s == nil || s.detached {
				continue
			}
			kept := s.parked[:0]
			for _, parked := range s.parked {
				if !m.ownsResource(page, session, parked.ID) {
					kept = append(kept, parked)
					continue
				}
				dest := s.group(parked.Dock)
				parked.Dock = ""
				dest.view.Tabs = append(dest.view.Tabs, parked)
				dest.scroll[parked.ID] = &ui.ScrollState{X: parked.ScrollX, Y: parked.ScrollY}
				if dest.view.Active == "" || parked.ID == local.view.Active {
					dest.view.Active = parked.ID
				}
			}
			if len(kept) == len(s.parked) {
				continue
			}
			s.parked = kept
			s.changed++
			p.saveWorkspaceResources(s)
			if p.selected == session {
				p.loadWorkspaceResource()
				for _, g := range p.dockReaders {
					g.loadWorkspaceResource()
				}
				if p.window != nil {
					p.window.Invalidate()
				}
			}
		}
	}
}

func (m *nativeWindows) releaseClosedTab(source *NativePage, session, id string) {
	for page := range m.pages {
		if page != source && m.ownsResource(page, session, id) {
			return
		}
	}
	for page := range m.pages {
		s := page.resources.sessions[session]
		if s == nil {
			continue
		}
		for i, t := range s.parked {
			if t.ID == id {
				s.parked = append(s.parked[:i], s.parked[i+1:]...)
				s.changed++
				page.saveWorkspaceResources(s)
				break
			}
		}
	}
}

// Terminal recovery is independent of scheduled or running Hub work.
func retainInBackground(prefs hub.Preferences) bool {
	return prefs.KeepTerminals && !prefs.SkipWorkspaceRestore
}

func (m *nativeWindows) background() bool {
	if m.api().Operations == nil || m.api().Preferences() == nil {
		return false
	}
	return retainInBackground(m.api().Preferences().Snapshot())
}

func (m *nativeWindows) trackWindow(w *mygo.Window) {
	if w == nil {
		return
	}
	m.openWindowsMu.Lock()
	if m.openWindows == nil {
		m.openWindows = make(map[*mygo.Window]struct{})
	}
	m.openWindows[w] = struct{}{}
	m.openWindowsMu.Unlock()
}

func (m *nativeWindows) untrackWindow(w *mygo.Window) {
	if w == nil {
		return
	}
	m.openWindowsMu.Lock()
	delete(m.openWindows, w)
	m.openWindowsMu.Unlock()
}

// invalidateAll safely requests redraw on every tracked open window from any
// goroutine (mygo.Window.Invalidate is goroutine-safe).
func (m *nativeWindows) invalidateAll() {
	m.openWindowsMu.Lock()
	list := make([]*mygo.Window, 0, len(m.openWindows))
	for w := range m.openWindows {
		list = append(list, w)
	}
	m.openWindowsMu.Unlock()
	for _, w := range list {
		w.Invalidate()
	}
}

func (m *nativeWindows) hostTransportUnhealthy() bool {
	if m.client == nil {
		return false
	}
	if m.client.TransportError() != nil {
		return true
	}
	for p := range m.pages {
		if p.hostDisconnectedError() != nil {
			return true
		}
	}
	return false
}

// shouldGuardQuit reports whether quitting the application would terminate the
// Hub backend and interrupt active Turns. When hosted transport health cannot
// be confirmed and the host is not retained in background, fail closed.
func (m *nativeWindows) shouldGuardQuit() bool {
	if m.restartingHost {
		return false
	}
	if m.hostTransportUnhealthy() && !m.background() {
		return true
	}
	if m.independentHost() || !m.anyActive() {
		return false
	}
	// Embedded mode owns the Hub in-process so Cmd+Q always stops it.
	return m.client == nil || !m.background()
}

func (m *nativeWindows) handleBeforeQuit() bool {
	if !m.shouldGuardQuit() {
		return false
	}
	if len(m.pages) == 0 && mygo.App.IsReady() {
		_ = m.open("")
	}
	problem := "任务仍在运行，请先停止任务或等待完成再退出应用。"
	if m.hostTransportUnhealthy() {
		problem = "无法确认后台任务状态，请等待连接恢复或重试后再退出应用。"
	}
	for p := range m.pages {
		p.problem = problem
		if p.window != nil {
			p.window.Invalidate()
		}
	}
	return true
}

// A window is an observer. The application retains the assembled Hub, its
// execution owners and Relay invitations until an explicit quit.
func (m *nativeWindows) installLifetime() func() {
	closed := mygo.App.OnWindowAllClosed(func() {
		m.restored = false
		if m.client != nil || !m.background() {
			mygo.App.Quit()
		}
	})
	activate := mygo.App.OnActivate(func(visible bool) {
		if !visible && len(m.pages) == 0 && m.nextWindow > 0 && m.background() {
			_ = m.open("")
		}
	})
	before := mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if m.handleBeforeQuit() {
			e.PreventDefault()
		}
	})
	return func() { before(); activate(); closed() }
}

func (m *nativeWindows) anyActive() bool {
	turns := m.api().Turns()
	return turns != nil && turns.AnyActive()
}
