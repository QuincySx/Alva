//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const miniappStagePane = "miniapp"

type miniappStageState uint8

const (
	miniappIdle miniappStageState = iota
	miniappStarting
	miniappLive
	miniappSuspended
	miniappFailed
)

type miniappLiveStats struct {
	opened int
	closed int
}

// workspaceMiniappStageState owns the center main-stage L2 miniapp WebView,
// host escape-hatch header state, companion chat toggle, and sidebar group state.
type workspaceMiniappStageState struct {
	host *product.MiniappHost
	open miniappOpener // injectable test seam; nil uses newMyGoMiniappOpener(p.window)

	sidebarCollapsed  bool
	activePluginID    string
	activeTitle       string
	activeIcon        string
	activeWorkspace   string
	activeStateDirs   []string
	companionChatMode string // "open" | "collapsed" | "hidden"
	companionOpen     bool

	state              miniappStageState
	problem            string
	approvalRequired   bool
	livePill           product.MiniappLivePillSpec
	theme              string // "light" | "dark"
	session            *product.MiniappSession
	livePage           miniappWebPage
	pendingToasts      []string
	lastToast          string
	onToast            func(string)
	toolInvoker        func(ctx context.Context, name string, args json.RawMessage) (any, error)
	epoch              uint64
	cancel             context.CancelFunc
	closeDone          <-chan struct{}
	startDone          <-chan struct{}
	stats              miniappLiveStats
}

func (p *NativePage) ensureMiniappHost() *product.MiniappHost {
	if p.miniapp.host == nil {
		p.miniapp.host = product.NewMiniappHost()
	}
	return p.miniapp.host
}

func (p *NativePage) miniappOpenerFunc() miniappOpener {
	if p.miniapp.open != nil {
		return p.miniapp.open
	}
	if p.window != nil {
		return newMyGoMiniappOpener(p.window)
	}
	return nil
}

func (p *NativePage) observeMiniappPlugins() {
	if p.pluginsPort() == nil {
		return
	}
	v := &p.uiPluginSettings
	if !v.packagesLoaded && !v.packagesLoading {
		p.refreshInstalledPlugins()
	}
}

func (p *NativePage) installedMiniapps() []hub.InstalledPlugin {
	pkgs := p.uiPluginSettings.packages
	if len(pkgs) == 0 {
		return nil
	}
	var out []hub.InstalledPlugin
	for _, item := range pkgs {
		if item.Enabled && item.Manifest.Miniapp != nil {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ti := strings.TrimSpace(out[i].Manifest.Miniapp.Title)
		tj := strings.TrimSpace(out[j].Manifest.Miniapp.Title)
		if ti != tj {
			return ti < tj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (p *NativePage) installedMiniappByID(id string) (hub.InstalledPlugin, bool) {
	for _, item := range p.uiPluginSettings.packages {
		if item.ID == id && item.Manifest.Miniapp != nil {
			return item, true
		}
	}
	return hub.InstalledPlugin{}, false
}

func safeWorkspaceIconName(name, fallback string) string {
	name = strings.TrimSpace(name)
	if name != "" {
		if _, ok := workspaceIcons()[name]; ok {
			return name
		}
	}
	return fallback
}

func (p *NativePage) miniappWorkspaceRoot() string {
	if dir := strings.TrimSpace(p.workspacePluginRoot()); dir != "" {
		return dir
	}
	if p.selected != "" && p.detail.Session.ID == p.selected {
		if dir := strings.TrimSpace(p.detail.Session.Workspace); dir != "" && !p.workspacePrivate(dir) {
			return dir
		}
	}
	if dir := strings.TrimSpace(p.workspace); dir != "" && !p.workspacePrivate(dir) {
		return dir
	}
	if dir := strings.TrimSpace(p.workspaces.scope.Path); dir != "" && !p.workspacePrivate(dir) {
		return dir
	}
	return ""
}

func resolveMiniappStateDirNoSymlink(workspace, relDir string) string {
	if strings.TrimSpace(workspace) == "" || !hub.ValidMiniappWorkspaceDir(relDir) {
		return ""
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return ""
	}
	defer root.Close()
	parts := strings.Split(relDir, "/")
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		st, err := root.Lstat(cur)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return ""
		}
	}
	return filepath.Join(workspace, filepath.FromSlash(relDir))
}

func (p *NativePage) miniappPrimaryStateDir() string {
	if p.miniapp.state != miniappLive || len(p.miniapp.activeStateDirs) == 0 {
		return ""
	}
	ws := strings.TrimSpace(p.miniapp.activeWorkspace)
	if ws == "" || p.workspacePrivate(ws) {
		return ""
	}
	return resolveMiniappStateDirNoSymlink(ws, p.miniapp.activeStateDirs[0])
}

func (p *NativePage) shouldPreserveMiniappForSession(id string) bool {
	if id == "" || p.miniapp.activePluginID == "" {
		return false
	}
	if p.selected == "" {
		return true
	}
	activeWS := strings.TrimSpace(p.miniapp.activeWorkspace)
	if activeWS == "" {
		return false
	}
	for _, sess := range p.sessions {
		if sess.ID == id {
			return strings.TrimSpace(sess.Workspace) == activeWS
		}
	}
	// Newly created or forked sessions may not be in p.sessions yet; keep the
	// running miniapp alive until its detail confirms workspace ownership.
	return true
}

func (p *NativePage) miniappTitle() string {
	if strings.TrimSpace(p.miniapp.activeTitle) != "" {
		return p.miniapp.activeTitle
	}
	if strings.TrimSpace(p.miniapp.activePluginID) != "" {
		return p.miniapp.activePluginID
	}
	return "应用"
}

func (p *NativePage) openMiniapp(pluginID string) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" || p.busy || p.paneBusy {
		return
	}
	m := &p.miniapp
	switchingPlugin := m.activePluginID != pluginID

	if item, ok := p.installedMiniappByID(pluginID); ok && item.Manifest.Miniapp != nil {
		m.activeTitle = item.Manifest.Miniapp.Title
		m.activeIcon = safeWorkspaceIconName(item.Manifest.Miniapp.Icon, "puzzle")
		m.activeStateDirs = item.Manifest.EffectiveMiniappStateDirs()
		mode := item.Manifest.Miniapp.CompanionChat
		if mode == "" {
			mode = "open"
		}
		if switchingPlugin || m.companionChatMode != mode {
			m.companionChatMode = mode
			m.companionOpen = mode == "open"
		}
	} else {
		m.activeTitle = pluginID
		m.activeIcon = "puzzle"
		m.activeStateDirs = nil
		if switchingPlugin || m.companionChatMode == "" {
			m.companionChatMode = "open"
			m.companionOpen = true
		}
	}

	prevRoute := p.currentRoute()
	m.activePluginID = pluginID
	m.livePill = product.MiniappLivePillSpec{}
	if p.pane != miniappStagePane {
		p.setPane(miniappStagePane)
	} else if switchingPlugin {
		p.recordRouteTransition(prevRoute, p.currentRoute())
	}
	p.startMiniappSession(pluginID)
}

func (p *NativePage) reloadMiniapp() {
	if p.miniapp.activePluginID == "" {
		return
	}
	p.miniapp.livePill = product.MiniappLivePillSpec{}
	p.startMiniappSession(p.miniapp.activePluginID)
}

func (p *NativePage) exitMiniapp() {
	if p.pane == miniappStagePane {
		p.setPane("")
		return
	}
	p.closeMiniappSession()
}

func (p *NativePage) startMiniappSession(pluginID string) {
	m := &p.miniapp
	// Detach any prior miniapp WebView & session before acquiring/opening the replacement.
	prevCloseDone := p.detachMiniappWebViewLocked(true)

	// Enforce strict 1-live-WebView-per-window handoff BEFORE opening L2 WebView:
	// stop any active middle-pane HTML block and right-panel HTML preview first.
	var middleCloseDone <-chan struct{}
	if p.html != nil {
		middleCloseDone = p.html.stopWithDone()
	}
	rightCloseDone := deactivatePluginHTMLForPage(p)

	if p.Service == nil || p.Service.Plugins == nil {
		m.state = miniappFailed
		m.approvalRequired = false
		m.problem = "远程托管模式暂不支持本地小程序容器，请在本机工作台打开。"
		return
	}
	open := p.miniappOpenerFunc()
	if open == nil {
		m.state = miniappFailed
		m.approvalRequired = false
		m.problem = "当前窗口不支持运行小程序"
		return
	}

	workspace := p.miniappWorkspaceRoot()
	m.activeWorkspace = workspace
	themeName := miniappNormalizedTheme(m.theme)
	host := p.ensureMiniappHost()

	parent := context.Background()
	if p.ctx != nil {
		parent = p.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	m.epoch++
	epoch := m.epoch
	m.cancel = cancel
	startedDone := make(chan struct{})
	m.startDone = startedDone
	m.state = miniappStarting
	m.problem = ""
	m.approvalRequired = false

	pluginsSvc := p.Service.Plugins
	callbacks := p.miniappCallbacks(pluginID)

	go func() {
		closeStarted := true
		defer func() {
			if closeStarted {
				close(startedDone)
			}
		}()

		// Wait for all prior WebViews in this window to finish closing first (maxAlive <= 1).
		for _, barrier := range []<-chan struct{}{prevCloseDone, middleCloseDone, rightCloseDone} {
			if barrier == nil {
				continue
			}
			select {
			case <-barrier:
			case <-ctx.Done():
				return
			}
		}

		lease, err := pluginsSvc.AcquireMiniapp(ctx, pluginID, workspace)
		if err != nil {
			cancel()
			p.dispatch(func() {
				if p.miniapp.epoch != epoch {
					return
				}
				p.miniapp.cancel = nil
				p.miniapp.state = miniappFailed
				p.miniapp.approvalRequired = errors.Is(err, hub.ErrPluginApprovalRequired)
				p.miniapp.problem = miniappAcquireErrorText(err, workspace)
			})
			return
		}

		if ctx.Err() != nil {
			lease.Release()
			return
		}

		sess, err := host.Mount(product.MiniappSessionConfig{
			Plugin:       lease.Plugin,
			WorkspaceDir: workspace,
			Theme:        themeName,
			Callbacks:    callbacks,
			OnClose:      lease.Release,
		})
		if err != nil {
			lease.Release()
			cancel()
			p.dispatch(func() {
				if p.miniapp.epoch != epoch {
					return
				}
				p.miniapp.cancel = nil
				p.miniapp.state = miniappFailed
				p.miniapp.approvalRequired = false
				p.miniapp.problem = err.Error()
			})
			return
		}

		if ctx.Err() != nil {
			host.Unmount(pluginID)
			sess.Close()
			return
		}

		page, err := open(host, sess)
		if err != nil {
			host.Unmount(pluginID)
			sess.Close()
			cancel()
			p.dispatch(func() {
				if p.miniapp.epoch != epoch {
					return
				}
				p.miniapp.cancel = nil
				p.miniapp.state = miniappFailed
				p.miniapp.approvalRequired = false
				p.miniapp.problem = err.Error()
			})
			return
		}

		if ctx.Err() != nil {
			page.close()
			host.Unmount(pluginID)
			sess.Close()
			p.dispatch(func() { p.miniapp.stats.closed++ })
			return
		}

		closeStarted = false
		p.dispatch(func() {
			if p.miniapp.epoch != epoch || p.pane != miniappStagePane || p.miniapp.activePluginID != pluginID {
				go func() {
					defer close(startedDone)
					page.close()
					host.Unmount(pluginID)
					sess.Close()
					p.dispatch(func() { p.miniapp.stats.closed++ })
				}()
				return
			}
			p.miniapp.cancel = nil
			p.miniapp.session = sess
			p.miniapp.livePage = page
			p.miniapp.state = miniappLive
			p.miniapp.problem = ""
			p.miniapp.approvalRequired = false
			if lease.Plugin.Manifest.Miniapp != nil {
				p.miniapp.activeTitle = lease.Plugin.Manifest.Miniapp.Title
				p.miniapp.activeIcon = safeWorkspaceIconName(lease.Plugin.Manifest.Miniapp.Icon, "puzzle")
				p.miniapp.activeStateDirs = lease.Plugin.Manifest.EffectiveMiniappStateDirs()
			}
			p.miniapp.stats.opened++
			// Sync theme if it flipped while opening.
			curTheme := miniappNormalizedTheme(p.miniapp.theme)
			if curTheme != sess.Theme() {
				sess.SetTheme(curTheme)
				p.applyMiniappLiveThemeAsync(page, curTheme)
			}
			close(startedDone)
		})
	}()
}

func miniappAcquireErrorText(err error, workspace string) string {
	switch {
	case errors.Is(err, hub.ErrPluginApprovalRequired):
		if strings.TrimSpace(workspace) == "" {
			return "需要选择项目目录并完成插件授权后才能运行此应用"
		}
		return "当前工作区尚未授权运行此应用，请在插件设置中确认授权"
	case errors.Is(err, hub.ErrPluginNotEnabled):
		return "该应用已停用"
	case errors.Is(err, hub.ErrPluginDigestMismatch):
		return "应用完整性校验失败，请重新安装"
	case errors.Is(err, hub.ErrPluginNotFound):
		return "未找到该应用"
	default:
		return err.Error()
	}
}

// deactivateMiniappWebViewWithDone stops any live miniapp WebView so another
// WebView in this window (L1 middle block or right-panel HTML preview) can open
// under the strict 1-live-WebView budget.
func (p *NativePage) deactivateMiniappWebViewWithDone() <-chan struct{} {
	if p == nil {
		return nil
	}
	return p.detachMiniappWebViewLocked(false)
}

func (p *NativePage) detachMiniappWebViewLocked(releaseSession bool) <-chan struct{} {
	m := &p.miniapp
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.epoch++
	page := m.livePage
	sess := m.session
	host := m.host
	m.livePage = nil
	if releaseSession {
		m.session = nil
		m.state = miniappIdle
		m.problem = ""
		m.approvalRequired = false
		m.livePill = product.MiniappLivePillSpec{}
	} else {
		if m.state == miniappLive || m.state == miniappStarting {
			m.state = miniappSuspended
		}
		// Keep lease/session cleaned up when WebView is suspended so no orphaned
		// generation lease blocks upgrades while the WebView is inactive.
		m.session = nil
	}
	if page == nil && sess == nil {
		return joinHTMLBarriers(m.closeDone, m.startDone)
	}
	prevClose := m.closeDone
	prevStart := m.startDone
	done := make(chan struct{})
	m.closeDone = done
	go func() {
		defer close(done)
		if prevClose != nil {
			<-prevClose
		}
		if prevStart != nil {
			<-prevStart
		}
		if page != nil {
			page.close()
			p.dispatch(func() { p.miniapp.stats.closed++ })
		}
		if host != nil && sess != nil {
			host.Unmount(sess.PluginID())
		}
		if sess != nil {
			sess.Close()
		}
	}()
	return done
}

// closeMiniappSession tears down the active miniapp WebView, unmounts its
// MiniappSession, and releases its PluginMiniappLease when switching away.
func (p *NativePage) closeMiniappSession() {
	if p == nil {
		return
	}
	_ = p.detachMiniappWebViewLocked(true)
	p.miniapp.activePluginID = ""
}

// closeMiniapp releases every miniapp resource on window teardown.
func (p *NativePage) closeMiniapp() {
	if p == nil {
		return
	}
	p.closeMiniappSession()
	if p.miniapp.host != nil {
		p.miniapp.host.Close()
	}
}

func (p *NativePage) syncMiniappTheme(dark bool) {
	next := "light"
	if dark {
		next = "dark"
	}
	if p.miniapp.theme == next {
		return
	}
	p.miniapp.theme = next
	if p.miniapp.session != nil {
		p.miniapp.session.SetTheme(next)
	}
	if p.miniapp.state == miniappLive && p.miniapp.livePage != nil {
		p.applyMiniappLiveThemeAsync(p.miniapp.livePage, next)
	}
}

func (p *NativePage) applyMiniappLiveThemeAsync(page miniappWebPage, themeName string) {
	if page == nil {
		return
	}
	parent := context.Background()
	if p.ctx != nil {
		parent = p.ctx
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		_ = page.setTheme(ctx, themeName)
	}()
}

func (p *NativePage) flushMiniappToasts(c *ui.Context) {
	if len(p.miniapp.pendingToasts) == 0 {
		return
	}
	batch := p.miniapp.pendingToasts
	p.miniapp.pendingToasts = nil
	for _, msg := range batch {
		c.Toast(msg)
	}
}

func (p *NativePage) runOnUIContext(ctx context.Context, fn func() error) error {
	done := make(chan error, 1)
	p.dispatch(func() {
		done <- fn()
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *NativePage) miniappCallbacks(pluginID string) product.MiniappHostCallbacks {
	return product.MiniappHostCallbacks{
		Catalog: func(ctx context.Context, kind string) ([]product.MiniappCatalogItem, error) {
			return p.miniappCatalog(ctx, kind)
		},
		InvokeTool: func(ctx context.Context, name string, args json.RawMessage) (any, error) {
			if p.miniapp.toolInvoker != nil {
				return p.miniapp.toolInvoker(ctx, name, args)
			}
			return nil, errors.New("tool invoker not configured")
		},
		StageDraft: func(ctx context.Context, req product.MiniappDraftRequest) error {
			return p.runOnUIContext(ctx, func() error {
				formatted := strings.TrimSpace(req.Text)
				if formatted == "" {
					return errors.New("empty draft")
				}
				if ref := strings.TrimSpace(req.ContextRef); ref != "" {
					formatted = fmt.Sprintf("[%s]\n%s", ref, formatted)
				}
				next, ok := mergeWorkspaceDraftText(p.model.Draft, formatted)
				if !ok {
					return errors.New("草稿过长，请先缩短内容")
				}
				p.model.Draft = next
				p.markWorkspaceDraftEdited()
				if p.miniapp.companionOpen {
					p.composer.editor.Focus()
				}
				return nil
			})
		},
		ShowToast: func(ctx context.Context, message string) error {
			return p.runOnUIContext(ctx, func() error {
				p.miniapp.lastToast = message
				p.miniapp.pendingToasts = append(p.miniapp.pendingToasts, message)
				if p.miniapp.onToast != nil {
					p.miniapp.onToast(message)
				}
				return nil
			})
		},
		SetLivePill: func(ctx context.Context, spec product.MiniappLivePillSpec) error {
			return p.runOnUIContext(ctx, func() error {
				if p.miniapp.activePluginID != pluginID {
					return nil
				}
				p.miniapp.livePill = spec
				return nil
			})
		},
	}
}

type miniappCatalogSnapshot struct {
	api         servicePorts
	activeWS    string
	dataDir     string
	pluginsPort desktopapi.PluginsPort
}

func isPrivateWorkspacePath(path, dataDir string) bool {
	return path == "" || (dataDir != "" && filepath.Dir(filepath.Clean(path)) == filepath.Join(dataDir, "workspaces"))
}

// miniappCatalog returns sanitized, read-only host resource summaries with ZERO
// API keys, tokens, signing secrets, or unrelated host paths.
func (p *NativePage) miniappCatalog(ctx context.Context, kind string) ([]product.MiniappCatalogItem, error) {
	var snap miniappCatalogSnapshot
	if err := p.runOnUIContext(ctx, func() error {
		snap = miniappCatalogSnapshot{
			api:         p.rawAPI(),
			activeWS:    p.miniappWorkspaceRoot(),
			dataDir:     p.api().DataDirectory(),
			pluginsPort: p.pluginsPort(),
		}
		return nil
	}); err != nil {
		return nil, err
	}
	api := snap.api
	switch kind {
	case "models":
		var items []product.MiniappCatalogItem
		seen := make(map[string]bool)
		if conns := api.Connections(); conns != nil {
			for _, conn := range conns.Snapshot() {
				status := "disabled"
				if conn.Enabled {
					status = "enabled"
				}
				caps := make([]string, 0, len(conn.Models)+1)
				if conn.Protocol != "" {
					caps = append(caps, conn.Protocol)
				}
				for _, m := range conn.Models {
					if m.ID != "" {
						caps = append(caps, m.ID)
					}
				}
				items = append(items, product.MiniappCatalogItem{
					ID:           conn.ID,
					Name:         conn.Name,
					Kind:         "models",
					Status:       status,
					Capabilities: caps,
				})
				seen[conn.ID] = true
			}
		}
		if api.Operations != nil {
			for _, target := range api.Targets() {
				id := hub.RouteKey(target)
				if seen[id] {
					continue
				}
				name := target.ModelID
				if name == "" {
					name = id
				}
				items = append(items, product.MiniappCatalogItem{
					ID:           id,
					Name:         name,
					Kind:         "models",
					Status:       "available",
					Capabilities: append([]string(nil), target.RequiredCapabilities...),
				})
				seen[id] = true
			}
		}
		return items, nil

	case "agents":
		var items []product.MiniappCatalogItem
		if engines := api.LocalEngines(); engines != nil {
			snap := engines.Snapshot()
			for _, row := range snap.Rows {
				status := row.State
				if status == "" {
					if row.Detected {
						status = "detected"
					} else {
						status = "unavailable"
					}
				}
				items = append(items, product.MiniappCatalogItem{
					ID:           row.Vendor,
					Name:         row.Name,
					Kind:         "agents",
					Status:       status,
					Capabilities: append([]string(nil), row.DiscoveredModels...),
				})
			}
		}
		if comps := api.Companions(); comps != nil {
			if profiles, err := comps.List(ctx, hub.LocalCompanionOwner); err == nil {
				for _, prof := range profiles {
					if prof.Deleted {
						continue
					}
					status := "disabled"
					if prof.Enabled {
						status = "enabled"
					}
					items = append(items, product.MiniappCatalogItem{
						ID:     prof.ID,
						Name:   prof.Name,
						Kind:   "agents",
						Status: status,
					})
				}
			}
		}
		return items, nil

	case "workspaces":
		var items []product.MiniappCatalogItem
		activeWS := snap.activeWS
		seen := make(map[string]bool)
		if activeWS != "" && !isPrivateWorkspacePath(activeWS, snap.dataDir) {
			name := filepath.Base(filepath.Clean(activeWS))
			seen[name] = true
			items = append(items, product.MiniappCatalogItem{
				ID:     name,
				Name:   name,
				Kind:   "workspaces",
				Status: "active",
			})
		}
		if api.Operations != nil {
			if page, err := api.BrowseWorkspaces(ctx, "", hub.WorkspaceCursor{}, 32); err == nil {
				for _, ws := range page.Items {
					if isPrivateWorkspacePath(ws.Path, snap.dataDir) {
						continue
					}
					name := strings.TrimSpace(ws.Name)
					if name == "" {
						name = filepath.Base(filepath.Clean(ws.Path))
					}
					if seen[name] {
						continue
					}
					seen[name] = true
					status := "saved"
					if ws.Path == activeWS {
						status = "active"
					}
					items = append(items, product.MiniappCatalogItem{
						ID:     name,
						Name:   name,
						Kind:   "workspaces",
						Status: status,
					})
				}
			}
		}
		return items, nil

	case "connectors":
		var items []product.MiniappCatalogItem
		if conns := api.Connectors(); conns != nil {
			for _, conn := range conns.List() {
				status := "disabled"
				switch {
				case conn.Revoked:
					status = "revoked"
				case conn.Enabled:
					status = "enabled"
				}
				var caps []string
				if conn.Platform != "" {
					caps = append(caps, conn.Platform)
				}
				items = append(items, product.MiniappCatalogItem{
					ID:           conn.ID,
					Name:         conn.Name,
					Kind:         "connectors",
					Status:       status,
					Capabilities: caps,
				})
			}
		}
		return items, nil

	case "plugins":
		var items []product.MiniappCatalogItem
		if port := snap.pluginsPort; port != nil {
			if list, err := port.List(ctx); err == nil {
				for _, pl := range list {
					status := "disabled"
					if pl.Enabled {
						status = "enabled"
					}
					items = append(items, product.MiniappCatalogItem{
						ID:           pl.ID,
						Name:         pl.Name,
						Kind:         "plugins",
						Status:       status,
						Capabilities: append([]string(nil), pl.Manifest.Capabilities...),
					})
				}
			}
		}
		return items, nil

	case "machines":
		return []product.MiniappCatalogItem{{
			ID:     "local",
			Name:   "本机",
			Kind:   "machines",
			Status: "online",
		}}, nil

	default:
		return []product.MiniappCatalogItem{}, nil
	}
}

// buildWorkspaceMiniappSidebarGroup renders the lightweight collapsible「应用」
// group in the left sidebar strictly when >= 1 enabled miniapps exist.
// Zero widgets and zero height are rendered when 0 miniapps are installed.
func (p *NativePage) buildWorkspaceMiniappSidebarGroup(c *ui.Context) {
	items := p.installedMiniapps()
	if len(items) == 0 {
		return
	}
	t := c.Theme()
	m := &p.miniapp
	ui.Column(c.Key("workspace-miniapp-sidebar")).Label("Miniapp sidebar group").FillWidth().MinWidth(0).Gap(2).Padding(0, 0, 4, 0).Children(func() {
		toggleIcon := "chevron-down"
		if m.sidebarCollapsed {
			toggleIcon = "chevron-right"
		}
		header := ui.ButtonBase(c.Key("miniapp-group-toggle")).Label("应用").Tooltip("展开或收起应用列表").
			FillWidth().Height(24).Padding(0, 8).Gap(4).Radius(6).AlignItems(ui.Center).
			OnClick(func() { m.sidebarCollapsed = !m.sidebarCollapsed })
		if header.Hovered() || header.FocusVisible() {
			header.Background(workspacePalette(c).hover)
		}
		header.Children(func() {
			ui.Icon(c, workspaceIcon(toggleIcon)).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
			ui.Text(c, "应用").FontSize(12).FontWeight(600).LineHeight(1.5).TextColor(t.TextMuted).Grow(1).SingleLine()
		})
		if m.sidebarCollapsed {
			return
		}
		for _, item := range items {
			item := item
			title := strings.TrimSpace(item.Manifest.Miniapp.Title)
			if title == "" {
				title = item.Name
			}
			iconName := safeWorkspaceIconName(item.Manifest.Miniapp.Icon, "puzzle")
			selected := p.pane == miniappStagePane && m.activePluginID == item.ID
			workspaceAction(c, "miniapp-item-"+item.ID, title, iconName, selected).
				Height(workspaceNavigationRowHeight).Padding(0, 8).
				Label(title).Tooltip(title).
				Disabled(p.busy || p.paneBusy).
				OnClick(func() { p.openMiniapp(item.ID) })
		}
		ui.Box(c.Key("miniapp-divider")).FillWidth().Height(1).Margin(4, 6, 2, 6).Background(t.Border.Alpha(.6))
	})
}

func (p *NativePage) buildWorkspaceMiniappStage(c *ui.Context) {
	t := c.Theme()
	m := &p.miniapp

	ui.Column(c.Key("workspace-miniapp-stage")).Label("Miniapp main stage").Grow(1).FillWidth().MinHeight(0).Children(func() {
		// Host Native Escape-Hatch Top Bar (strictly OUTSIDE WebView).
		p.buildMiniappEscapeHatchBar(c)

		// Center WebView + optional right-side Native Companion Chat.
		ui.Row(c.Key("workspace-miniapp-split")).Grow(1).FillWidth().MinHeight(0).MinWidth(0).Children(func() {
			ui.Column(c.Key("workspace-miniapp-webview-area")).Grow(1).Basis(0).MinWidth(0).FillHeight().Children(func() {
				p.buildMiniappWebViewSurface(c)
			})
			if m.companionOpen && m.companionChatMode != "hidden" {
				viewport, _ := c.Size()
				chatWidth := float32(340)
				if viewport > 0 && viewport < 980 {
					chatWidth = max(260, viewport*0.34)
				}
				ui.Box(c.Key("miniapp-companion-divider")).Width(1).FillHeight().Background(t.Border).Shrink(0)
				ui.Column(c.Key("workspace-miniapp-companion")).Label("Miniapp companion chat").
					Width(chatWidth).Shrink(0).FillHeight().MinHeight(0).Children(func() {
					p.buildMiniappCompanionChat(c)
				})
			}
		})
	})
}

func (p *NativePage) buildMiniappEscapeHatchBar(c *ui.Context) {
	t := c.Theme()
	m := &p.miniapp
	title := p.miniappTitle()
	iconName := safeWorkspaceIconName(m.activeIcon, "puzzle")

	ui.Row(c.Key("miniapp-escape-hatch")).Label("Miniapp escape hatch bar").
		FillWidth().Height(40).Padding(0, 12).Gap(8).AlignItems(ui.Center).Shrink(0).
		Background(t.Surface).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, t.Border, 0)
		}).Children(func() {
		ui.Icon(c, workspaceIcon(iconName)).Size(workspaceIconSize, workspaceIconSize).TextColor(t.Accent).Shrink(0)
		ui.Text(c, title).Label("Miniapp title " + title).FontSize(workspaceFontBody).FontWeight(600).
			TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1)

		if m.livePill.Active && strings.TrimSpace(m.livePill.Label) != "" {
			p.buildMiniappLivePill(c, m.livePill)
		}

		ui.Spacer(c)

		p.buildMiniappHeaderAction(c, "miniapp-reload", "重载", "refresh-cw", "重载应用", false, m.activePluginID == "", p.reloadMiniapp)

		stateDir := p.miniappPrimaryStateDir()
		dirTip := "查看目录"
		if stateDir != "" {
			dirTip = stateDir
		}
		p.buildMiniappHeaderAction(c, "miniapp-open-dir", "查看目录", "folder", dirTip, false, stateDir == "", func() {
			if err := p.dataShowItem(stateDir); err != nil {
				p.miniapp.pendingToasts = append(p.miniapp.pendingToasts, err.Error())
			}
		})

		if m.companionChatMode != "hidden" {
			p.buildMiniappHeaderAction(c, "miniapp-companion-toggle", "伴随对话", "message-square", "伴随对话", m.companionOpen, false, func() {
				m.companionOpen = !m.companionOpen
			})
		}

		p.buildMiniappHeaderAction(c, "miniapp-exit", "退出", "x", "退出应用", false, false, p.exitMiniapp)
	})
}

func (p *NativePage) buildMiniappLivePill(c *ui.Context, spec product.MiniappLivePillSpec) {
	pl := theme.Of(c)
	bg := theme.UI(pl.Subtle)
	fg := theme.UI(pl.Secondary)
	switch spec.Tone {
	case "accent":
		bg = theme.UI(pl.AccentSoft)
		fg = c.Theme().Accent
	case "success":
		bg = theme.UI(pl.SuccessBg)
		fg = c.Theme().Success
	case "warning":
		bg = theme.UI(pl.WarningBg)
		fg = c.Theme().Warning
	case "danger":
		bg = theme.UI(pl.DangerBg)
		fg = c.Theme().Danger
	}
	text := spec.Label
	if spec.Progress > 0 {
		text = fmt.Sprintf("%s %d%%", spec.Label, spec.Progress)
	}
	ui.Row(c.Key("miniapp-live-pill")).Label("Miniapp live pill").
		Height(22).Padding(0, 8).Gap(4).Radius(theme.RadiusPill).Background(bg).
		AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(fg).Shrink(0)
		ui.Text(c, text).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(fg).SingleLine()
	})
}

func (p *NativePage) buildMiniappHeaderAction(c *ui.Context, key, label, iconName, tooltip string, selected, disabled bool, onClick func()) {
	t := c.Theme()
	btn := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(tooltip).
		Height(26).Padding(0, 8).Gap(5).Radius(6).AlignItems(ui.Center).
		Selected(selected).Disabled(disabled).OnClick(onClick)
	fg := navigationSecondary(c)
	switch {
	case selected:
		btn.Background(workspacePalette(c).selection)
		fg = t.Accent
	case btn.Pressed():
		btn.Background(workspaceToolbarPressFill(c))
		fg = t.Text
	case btn.Hovered() || btn.FocusVisible():
		btn.Background(workspaceToolbarHoverFill(c))
		fg = t.Text
	}
	btn.Children(func() {
		ui.Icon(c, workspaceIcon(iconName)).Size(13, 13).TextColor(fg).Shrink(0)
		ui.Text(c, label).FontSize(workspaceFontCaption).FontWeight(500).TextColor(fg).SingleLine()
	})
}

func (p *NativePage) buildMiniappWebViewSurface(c *ui.Context) {
	t := c.Theme()
	m := &p.miniapp

	switch {
	case m.state == miniappLive && m.livePage != nil:
		ui.WebView(c.Key("miniapp-webview-"+m.activePluginID), m.livePage.view()).
			Label("Miniapp live " + p.miniappTitle()).
			Fill()

	case m.state == miniappStarting:
		ui.Column(c.Key("miniapp-starting")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
			p.workspaceLoadingIcon(c.Key("miniapp-spinner"), 18, t.Accent)
			ui.Text(c, "正在启动应用…").Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
		})

	case m.state == miniappSuspended:
		ui.Column(c.Key("miniapp-suspended")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "应用已暂停").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.TextMuted)
			workspaceControlButton(c, "miniapp-resume", "恢复运行", "primary", false).OnClick(p.reloadMiniapp)
		})

	case m.state == miniappFailed:
		ui.Column(c.Key("miniapp-failed")).Fill().Padding(24).AlignItems(ui.Center).Justify(ui.Center).Gap(12).Children(func() {
			ui.Icon(c, workspaceIcon("triangle-alert")).Size(20, 20).TextColor(t.Danger)
			ui.Text(c, m.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.Danger).Wrap().MaxWidth(440).TextAlign(ui.Center)
			ui.Row(c.Key("miniapp-failed-actions")).Gap(8).AlignItems(ui.Center).Children(func() {
				if m.approvalRequired {
					workspaceControlButton(c, "miniapp-open-settings", "插件设置", "primary", false).OnClick(func() {
						p.setPane("ui-plugins")
					})
				} else {
					workspaceControlButton(c, "miniapp-retry", "重试", "primary", false).OnClick(p.reloadMiniapp)
				}
				workspaceControlButton(c, "miniapp-error-exit", "退出", "secondary", false).OnClick(p.exitMiniapp)
			})
		})

	default:
		ui.Column(c.Key("miniapp-idle")).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			workspaceControlButton(c, "miniapp-start", "启动", "primary", m.activePluginID == "").OnClick(p.reloadMiniapp)
		})
	}
}

func (p *NativePage) buildMiniappCompanionChat(c *ui.Context) {
	t := c.Theme()
	ui.Row(c.Key("miniapp-companion-header")).FillWidth().Height(34).Padding(0, 10).Gap(6).AlignItems(ui.Center).Shrink(0).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, t.Border, 0)
		}).Children(func() {
		ui.Icon(c, workspaceIcon("message-square")).Size(13, 13).TextColor(t.TextMuted).Shrink(0)
		ui.Text(c, "伴随对话").FontSize(workspaceFontCaption).FontWeight(600).TextColor(t.Text).Grow(1).SingleLine()
		workspaceIconAction(c, "miniapp-companion-close", "收起伴随对话", "x").OnClick(func() {
			p.miniapp.companionOpen = false
		})
	})
	ui.Column(c.Key("miniapp-companion-body")).Grow(1).FillWidth().MinHeight(0).Padding(8, 10, 10, 10).Gap(8).Children(func() {
		if p.selected != "" {
			p.buildWorkspaceTranscript(c)
		} else {
			ui.Box(c.Key("miniapp-companion-spacer")).Grow(1)
		}
		p.buildWorkspaceComposer(c)
	})
}
