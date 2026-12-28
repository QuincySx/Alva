//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench"
)

// Only handles and geometry cross the hc boundary. Hub remains authoritative
// for conversation content, routes, worktree membership and resource views.
type workspaceRecord struct {
	Version                  int
	Selected, Directory, Tab string
	Scope                    hub.WorktreeScope
	GUI                      []string
	Groups                   map[string]groupRecord
	Remote                   endpointRecord
}

// Keep the v1 disk discriminator: a different or missing value must never
// reconnect a terminal using another protocol, even when its ID matches.
const coreEndpoint = 1

type endpointRecord struct {
	Host, ID, Identity string
	Backend            int
}
type groupRecord struct {
	Panes     []string
	Stacked   bool
	PaneWidth float32
	Side      int
	Width     float32
	Active    string
	Tabs      []tabRecord
}
type tabRecord struct{ Identity, Directory, Vendor, Binding, SessionID string }
type recoveryState struct {
	directory string
	remote    endpointRecord
	loading   bool
	next      time.Time
	saved     []byte
	pending   chan bool
}

func launchBinding(cfg workbench.CLILaunch) string {
	cfg.SessionID = ""
	cfg.Resume = false
	b, _ := json.Marshal(cfg)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (p *NativePage) resolveLaunch(t tabRecord) (workbench.CLILaunch, bool) {
	cfg := workbench.CLILaunch{Vendor: t.Vendor}
	if t.Vendor != "" && cfg.Title() == "" {
		return cfg, false
	}
	if (t.Vendor == "" || t.Vendor == "codex" || t.Vendor == "antigravity-cli") && launchBinding(cfg) == t.Binding {
		return cfg, true
	}
	if p.api().LocalEngines() != nil {
		for _, target := range p.api().LocalEngines().Targets() {
			if target.EngineID == t.Vendor {
				if candidate, ok := p.modelTerminalCLI(target); ok && launchBinding(candidate) == t.Binding {
					return candidate, true
				}
			}
		}
	}
	return cfg, false
}
func (p *NativePage) workspaceRecord() workspaceRecord {
	d := &p.termDeck
	s := workspaceRecord{Version: 1, Directory: p.workspace, Selected: p.selected, Scope: p.workspaces.scope, Tab: p.workspaces.tabID, Groups: map[string]groupRecord{}, Remote: d.recovery.remote}
	if r := p.remote; r != nil && r.location == 1 && r.client != nil {
		s.Remote = endpointRecord{Host: r.config().Host, Backend: coreEndpoint}
		if r.view != nil {
			s.Remote.ID, s.Remote.Identity = r.view.target.ID, r.view.target.Identity
		}
	}
	for _, g := range d.gui {
		s.GUI = append(s.GUI, g.ID)
	}
	for key, g := range d.dirs {
		item := groupRecord{Side: g.side, Width: g.width, Stacked: g.stacked, PaneWidth: g.paneWidth}
		for _, pane := range g.panes {
			item.Panes = append(item.Panes, pane.local.Terminal().Identity)
		}
		for _, r := range g.tabs {
			id := r.local.Terminal().Identity
			if r == g.active {
				item.Active = id
			}
			stamp := r.binding
			if stamp == "" {
				stamp = launchBinding(r.launchConfig)
			}
			item.Tabs = append(item.Tabs, tabRecord{id, r.launchDir, r.launchConfig.Vendor, stamp, r.launchConfig.SessionID})
		}
		if len(item.Tabs) > 0 {
			s.Groups[key] = item
		}
	}
	return s
}

const workspaceLimit = 1 << 20
const workspaceFile = "workspace-v1.json"

func (d *terminalDeck) storeWorkspace(b []byte) bool {
	if len(b) == 0 || len(b) > workspaceLimit {
		return false
	}
	dir := d.recovery.directory
	f, err := os.CreateTemp(dir, ".workspace-*")
	if err != nil {
		return false
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if e := f.Close(); err != nil || e != nil {
		return false
	}
	if os.Rename(f.Name(), filepath.Join(dir, workspaceFile)) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = d.core.Workspace(ctx, b)
	return true
}
func (d *terminalDeck) readWorkspace(ctx context.Context) workspaceRecord {
	var s workspaceRecord
	root, e := os.OpenRoot(d.recovery.directory)
	if e != nil {
		return s
	}
	defer root.Close()
	f, e := root.Open(workspaceFile)
	if e != nil {
		return s
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, workspaceLimit+1))
	if e != nil || len(b) > workspaceLimit {
		return s
	}
	if json.Unmarshal(b, &s) != nil || s.Version != 1 {
		return workspaceRecord{}
	}
	// A failed or interrupted RPC must never roll back the local checkpoint.
	if raw, err := d.core.Workspace(ctx, nil); err == nil {
		var mirrored workspaceRecord
		if json.Unmarshal(raw, &mirrored) == nil {
			canonical, _ := json.Marshal(mirrored)
			if bytes.Equal(canonical, b) {
				return mirrored
			}
		}
	}
	return s
}
func (p *NativePage) checkpointWorkbench() {
	d := &p.termDeck
	r := &d.recovery
	if r.directory == "" || r.loading || p.location.restoring || p.workspaces.loading || time.Now().Before(r.next) {
		return
	}
	r.next = time.Now().Add(time.Second)
	if r.pending != nil {
		select {
		case ok := <-r.pending:
			r.pending = nil
			if !ok {
				r.saved = nil
			}
		default:
			return
		}
	}
	b := p.checkpointBytes()
	if len(b) == 0 || bytes.Equal(b, r.saved) {
		return
	}
	ch := make(chan bool, 1)
	r.pending, r.saved = ch, b
	go func() { ch <- d.storeWorkspace(b) }()
}
func (p *NativePage) checkpointBytes() []byte {
	s := workspaceRecord{Version: 1}
	if !p.readingPreferences().SkipWorkspaceRestore {
		s = p.workspaceRecord()
	}
	b, _ := json.Marshal(s)
	return b
}
func (p *NativePage) finishRecovery() {
	d := &p.termDeck
	r := &d.recovery
	if r.directory == "" {
		return
	}
	if r.loading || p.location.restoring {
		return
	}
	if r.pending != nil {
		select {
		case ok := <-r.pending:
			if !ok {
				r.saved = nil
			}
			r.pending = nil
		case <-time.After(1500 * time.Millisecond):
			// The writer still owns its checkpoint. Never race it with another rename.
			return
		}
	}
	prefs := p.readingPreferences()
	if !prefs.SkipWorkspaceRestore {
		var shells []string
		for _, g := range d.dirs {
			for _, r := range g.tabs {
				// CLI tabs also return to a shell. herdr-core only reports its directory when it owns the foreground.
				if r.view != nil && r.view.ctx.Err() == nil {
					shells = append(shells, r.local.Terminal().Identity)
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		dirs := d.core.ShellDirectories(ctx, shells)
		cancel()
		for _, g := range d.dirs {
			for _, r := range g.tabs {
				if path := dirs[r.local.Terminal().Identity]; filepath.IsAbs(path) {
					r.launchDir = path
				}
			}
		}
	}
	b := p.checkpointBytes()
	if len(b) == 0 || (!bytes.Equal(r.saved, b) && !d.storeWorkspace(b)) {
		return
	}

	if retainInBackground(prefs) {
		var live []string
		for _, g := range d.dirs {
			for _, t := range g.tabs {
				if t.view != nil && t.view.ctx.Err() == nil {
					live = append(live, t.local.Terminal().Identity)
				}
			}
		}
		d.core.Park(live...)
	}
}
func (p *NativePage) restoreWorkbench() {
	d := &p.termDeck
	dir := p.api().DataDirectory()
	if dir == "" || d.core.Bind(dir) != nil {
		if !p.readingPreferences().SkipWorkspaceRestore {
			p.restoreWorkspaceLocation()
		}
		return
	}
	d.recovery.directory = filepath.Join(dir, "desktop-core")
	prefs := p.readingPreferences()
	if !retainInBackground(prefs) && d.core.HasStaleUnparked() {
		p.remoteTasks.Go(func() {
			sweepCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = d.core.SweepStaleUnparked(sweepCtx)
		})
	}
	if prefs.SkipWorkspaceRestore {
		return
	}
	d.recovery.loading = true
	generation, pane, serial := p.generation, p.pane, d.serial
	ctx := p.ctx
	p.remoteTasks.Go(func() {
		s := d.readWorkspace(ctx)
		var gui []hub.Session
		if p.api().Conversations() != nil {
			seen := map[string]bool{}
			if s.Selected != "" && s.Scope.RepositoryID == "" {
				if _, err := p.api().Conversations().Detail(ctx, s.Selected); err != nil {
					s.Selected = ""
				}
			}
			for _, id := range s.GUI {
				if seen[id] || id == "" {
					continue
				}
				seen[id] = true
				if ctx.Err() != nil {
					return
				}
				if detail, e := p.api().Conversations().Detail(ctx, id); e == nil {
					gui = append(gui, detail.Session)
				}
			}
		}
		p.dispatch(func() {
			d.recovery.loading = false
			if p.generation != generation || p.pane != pane || p.remote != nil || d.serial != serial || p.busy || p.selected != "" {
				return
			}
			if s.Version != 1 {
				p.restoreWorkspaceLocation()
				return
			}
			d.gui = gui
			if s.Remote.Backend == coreEndpoint {
				d.recovery.remote = s.Remote
			}
			p.restoreGroups(s)
			after := func() { p.restoreSelection(s) }
			switch {
			case s.Scope.Validate() == nil:
				p.openWorkspaceDeveloperAfter(s.Scope, s.Tab, false, after)
			case s.Selected != "":
				p.navigateWorkspaceConversationAfter(s.Selected, after)
			default:
				if s.Directory != "" {
					p.startWorkspaceTaskInProject(s.Directory)
				}
				after()
			}
		})
	})
}
func (p *NativePage) restoreGroups(s workspaceRecord) {
	seen := map[string]bool{}
	for key, group := range s.Groups {
		for _, t := range group.Tabs {
			if seen[t.Identity] {
				continue
			}
			seen[t.Identity] = true
			cfg, ok := p.resolveLaunch(t)
			if t.Vendor != "" && cfg.Title() == "" {
				continue
			}
			if workbench.ValidSessionID(t.SessionID) {
				cfg.SessionID = t.SessionID
			}
			client, e := p.termDeck.core.Restore(t.Directory, cfg, t.Identity)
			if e != nil {
				p.problem = e.Error()
				continue
			}
			r := p.mountTerminal(key, t.Directory, cfg, client)
			r.binding, r.unavailable = t.Binding, !ok
			if !ok {
				r.problem = "原 CLI 配置已更改，请从快捷菜单重新打开"
			}
		}
	}
	p.restoreSelection(s)
}
func (p *NativePage) restoreSelection(s workspaceRecord) {
	for key, group := range s.Groups {
		g := p.termDeck.dirs[key]
		if g == nil {
			continue
		}
		g.side = max(-1, min(group.Side, 1))
		g.width = max(0, group.Width)
		g.panes = nil
		g.stacked = group.Stacked
		g.paneWidth = max(0, group.PaneWidth)
		if len(group.Panes) <= 4 {
			for _, id := range group.Panes {
				for _, tab := range g.tabs {
					if id == tab.local.Terminal().Identity && !slices.Contains(g.panes, tab) {
						g.panes = append(g.panes, tab)
						break
					}
				}
			}
		}
		if len(g.panes) < 2 {
			g.panes = nil
		}
		g.selectTab(nil)
		for _, r := range g.tabs {
			if group.Active == r.local.Terminal().Identity {
				g.selectTab(r)
				break
			}
		}
	}
}
func (p *NativePage) requestTerminalClose(g *terminalGroup, r *terminalWorkspace) {
	if r.view == nil || r.view.ctx.Err() != nil {
		p.closeManaged(g, r)
		return
	}
	g.selectTab(r)
	g.confirm = r
}
func (p *NativePage) replaceTerminal(g *terminalGroup, r *terminalWorkspace, cfg workbench.CLILaunch) {
	i := slices.Index(g.tabs, r)
	if i < 0 || r.unavailable {
		return
	}
	before := len(g.tabs)
	p.launchTerminalIn(r.launchDir, cfg)
	if len(g.tabs) == before {
		r.problem = p.problem
		return
	}
	if g.active != r {
		if j := slices.Index(g.panes, r); j >= 0 {
			g.panes[j] = g.active
		}
		next := g.active
		p.closeManaged(g, r)
		g.tabs = slices.Insert(g.tabs[:len(g.tabs)-1], i, next)
	}
}
