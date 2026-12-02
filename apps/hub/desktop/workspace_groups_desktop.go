// INPUT: Session-owned workspace view, registered resource panel builders and native keyboard focus.
// OUTPUT: Independent left, top and bottom tab groups around the conversation with atomic location saves.
// POS: [L7 Hub UI] Each visible group owns its readers while the workbench owns the session revision.
//go:build desktop

package hubdesktop

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
	"time"
)

var resourceDocks = [...]struct{ side, label string }{{"", "右侧"}, {"left", "左侧"}, {"top", "上方"}, {"bottom", "下方"}}

func (s *workspaceResourceSession) group(side string) *workspaceResourceSession {
	if side == "" {
		return s
	}
	if s.groups == nil {
		s.groups = make(map[string]*workspaceResourceSession)
	}
	if s.groups[side] == nil {
		s.groups[side] = &workspaceResourceSession{view: hub.WorkspaceView{SessionID: s.view.SessionID}, loaded: true, scroll: make(map[string]*ui.ScrollState)}
	}
	return s.groups[side]
}

func (s *workspaceResourceSession) restoreGroups() {
	right := s.view.Tabs[:0]
	for _, tab := range s.view.Tabs {
		if tab.Dock == "" {
			right = append(right, tab)
			continue
		}
		g := s.group(tab.Dock)
		if g.view.Active == "" || tab.DockActive {
			g.view.Active = tab.ID
		}
		tab.Dock, tab.DockActive = "", false
		g.view.Tabs = append(g.view.Tabs, tab)
		g.scroll[tab.ID] = &ui.ScrollState{X: tab.ScrollX, Y: tab.ScrollY}
	}
	s.view.Tabs = right
	active := s.view.Active
	s.view.Active = ""
	for _, tab := range right {
		if s.view.Active == "" || tab.ID == active {
			s.view.Active = tab.ID
		}
	}
}

// Join all groups only at the store boundary. Window-local view state stays
// separate, and readers never race one another for the same CAS revision.
func (s *workspaceResourceSession) durableView() hub.WorkspaceView {
	v := hub.CloneWorkspaceView(s.view)
	v.Tabs = append(v.Tabs, s.parked...)
	for _, pos := range resourceDocks {
		if g := s.groups[pos.side]; g != nil {
			for _, tab := range g.view.Tabs {
				tab.Dock, tab.DockActive = pos.side, tab.ID == g.view.Active
				v.Tabs = append(v.Tabs, tab)
			}
		}
	}
	if v.Active == "" && len(v.Tabs) > 0 {
		v.Active = v.Tabs[0].ID
	}
	return hub.CloneWorkspaceView(v)
}

func (p *NativePage) workspaceOpenTabCount(s *workspaceResourceSession) int {
	if p.dockParent != nil {
		s = p.dockParent.workspaceResourceSession()
	}
	count := len(s.view.Tabs) + len(s.parked)
	for _, g := range s.groups {
		count += len(g.view.Tabs)
	}
	return count
}

func (p *NativePage) releaseDockReaders() {
	for _, g := range p.dockReaders {
		g.observeWorkspaceResources()
		g.closeWorkspaceResources()
		g.dockCancel()
		g.resources.fileMedia.close()
		for _, plugin := range g.middlePluginRegistry.plugins {
			if plugin.Close != nil {
				plugin.Close()
			}
		}
		g.referenceOwner.close()
		g.webReader.reads.Wait()
	}
	p.dockReaders = nil
}

func (p *NativePage) dockReader(side string) *NativePage {
	if side == "" {
		return p
	}
	s := p.workspaceResourceSession()
	if s == nil || !s.loaded {
		return nil
	}
	if p.dockReaders == nil {
		p.dockReaders = make(map[string]*NativePage)
	}
	g := p.dockReaders[side]
	if g == nil {
		g = NewNativePage(p.Service)
		g.ctx, g.dockCancel = context.WithCancel(p.ctx)
		g.dockParent, g.dockSide = p, side
		if p.resourceWindows != nil && p.resourceWindows.bind != nil {
			if err := p.resourceWindows.bind(g); err != nil {
				g.dockCancel()
				p.resources.problem = err.Error()
				return nil
			}
		}
		g.window, g.html.open = p.window, p.html.open
		g.resourceWindows = p.resourceWindows
		if m := p.resourceWindows; m != nil {
			g.openResourceWindow = func(session string, tab hub.WorkspaceTab) error { return m.openResourceFrom(g, session, tab) }
		}
		p.dockReaders[side] = g
	}
	g.selected, g.detail, g.generation = p.selected, p.detail, p.generation
	state := s.group(side)
	if g.workspaceResourceSession() != state {
		g.resources.session = p.selected
		g.resources.sessions = map[string]*workspaceResourceSession{p.selected: state}
		g.loadWorkspaceResource()
	}
	g.observeUIPlugins()
	return g
}

func (p *NativePage) buildGroupMenu(m *ui.Menu, key string, tab hub.WorkspaceTab) {
	for _, pos := range resourceDocks {
		if pos.side != p.dockSide && m.Item("移到聊天区"+pos.label).ID(key+"dock-"+pos.side).Chosen() {
			p.moveResourceToGroup(tab.ID, pos.side)
		}
	}
}

func (p *NativePage) moveResourceToGroup(id, side string) {
	root := p
	if p.dockParent != nil {
		root = p.dockParent
	}
	home := root.workspaceResourceSession()
	if home == nil || p.dockSide == side || home.problem != "" {
		return
	}
	dest := root.dockReader(side)
	if dest == nil {
		return
	}
	p.observeWorkspaceResources()
	src := p.workspaceResourceSession()
	dst := dest.workspaceResourceSession()
	for _, tab := range src.view.Tabs {
		if tab.ID == id {
			home.batching = true
			p.closeWorkspaceResource(id)
			if p == root && len(src.view.Tabs) == 0 && !p.hasPinnedPanel() {
				src.view.Collapsed = true
			}
			dst.view.Tabs = append(dst.view.Tabs, tab)
			dst.scroll[id] = &ui.ScrollState{X: tab.ScrollX, Y: tab.ScrollY}
			dst.view.Collapsed = false
			dest.resources.suppressed = false
			dest.activateWorkspaceResource(id)
			dest.resources.focusTab = id
			home.batching = false
			home.changed++
			root.saveWorkspaceResources(home)
			return
		}
	}
}

func (p *NativePage) buildDock(c *ui.Context, side string, horizontal bool) {
	s := p.workspaceResourceSession()
	if s == nil || s.groups[side] == nil || len(s.groups[side].view.Tabs) == 0 || p.resources.suppressed {
		return
	}
	g := p.dockReader(side)
	if g == nil {
		return
	}
	g.drainUpdates()
	width, height := c.Size()
	box := ui.Column(c.Key("dock-" + side)).Label("Resource group " + side).MinWidth(0).MinHeight(0).Shrink(0)
	if horizontal {
		box.FillWidth().Height(min(272, max(96, height/5)))
	} else {
		box.FillHeight().Width(min(348, width/5))
	}
	box.Children(func() { g.buildWorkspaceResources(c, false) })
}

func (p *NativePage) pollDockReaders() {
	for _, g := range p.dockReaders {
		g.observeWorkspaceResources()
		if g.workspaceActiveResource() != nil && !p.isWorkspaceSettings() && !p.resources.suppressed {
			g.tickWorkspacePanels()
			g.pollWorkspaceFile(time.Now())
		} else {
			g.resources.fileMedia.reset()
		}
	}
}
