//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	chatview "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// sharedWebViewBudget tracks concurrent live WebViews across ALL three window
// WebView owners (middle HTML block, right-panel HTML preview, and main-stage
// L2 miniapp) to verify the strict maxAlive <= 1 invariant.
type sharedWebViewBudget struct {
	mu       sync.Mutex
	alive    int
	maxAlive int
	events   []string
	themes   []string
	opened   int
	closed   int
	failErr  error
}

func (b *sharedWebViewBudget) openL1(kind string) htmlPreviewOpener {
	return func(doc string) (htmlPreviewPage, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.failErr != nil {
			return nil, b.failErr
		}
		b.alive++
		b.opened++
		if b.alive > b.maxAlive {
			b.maxAlive = b.alive
		}
		id := b.opened
		b.events = append(b.events, fmt.Sprintf("open:%s:%d", kind, id))
		return &budgetHTMLPage{budget: b, kind: kind, id: id}, nil
	}
}

func (b *sharedWebViewBudget) openL2() miniappOpener {
	return func(host *product.MiniappHost, session *product.MiniappSession) (miniappWebPage, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.failErr != nil {
			return nil, b.failErr
		}
		b.alive++
		b.opened++
		if b.alive > b.maxAlive {
			b.maxAlive = b.alive
		}
		id := b.opened
		b.events = append(b.events, fmt.Sprintf("open:miniapp:%s:%d", session.PluginID(), id))
		return &budgetMiniappPage{budget: b, id: id, session: session}, nil
	}
}

type budgetHTMLPage struct {
	budget *sharedWebViewBudget
	kind   string
	id     int
	closed bool
}

func (p *budgetHTMLPage) view() ui.NativeWebView                         { return (*mygo.WebView)(nil) }
func (p *budgetHTMLPage) measure(context.Context) (float64, string, error) { return 240, "", nil }
func (p *budgetHTMLPage) patch(context.Context, string) bool              { return true }
func (p *budgetHTMLPage) snapshot() ([]byte, error)                       { return nil, nil }
func (p *budgetHTMLPage) close() {
	p.budget.mu.Lock()
	defer p.budget.mu.Unlock()
	if !p.closed {
		p.closed = true
		p.budget.alive--
		p.budget.closed++
		p.budget.events = append(p.budget.events, fmt.Sprintf("close:%s:%d", p.kind, p.id))
	}
}

type budgetMiniappPage struct {
	budget  *sharedWebViewBudget
	id      int
	session *product.MiniappSession
	closed  bool
}

func (p *budgetMiniappPage) view() ui.NativeWebView { return (*mygo.WebView)(nil) }
func (p *budgetMiniappPage) setTheme(_ context.Context, theme string) error {
	p.budget.mu.Lock()
	p.budget.themes = append(p.budget.themes, theme)
	p.budget.mu.Unlock()
	return nil
}
func (p *budgetMiniappPage) close() {
	p.budget.mu.Lock()
	defer p.budget.mu.Unlock()
	if !p.closed {
		p.closed = true
		p.budget.alive--
		p.budget.closed++
		p.budget.events = append(p.budget.events, fmt.Sprintf("close:miniapp:%s:%d", p.session.PluginID(), p.id))
	}
}

func buildTestMiniappBundle(t *testing.T, id, title, companionChat string) string {
	t.Helper()
	dir := t.TempDir()
	html := []byte("<!doctype html><html><head><link rel=\"stylesheet\" href=\"/alva-tokens.css\"></head><body><h1>" + title + "</h1></body></html>")
	if err := os.MkdirAll(filepath.Join(dir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app", "index.html"), html, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(html)
	manifest := hub.PluginManifest{
		SchemaVersion:  hub.PluginManifestSchemaVersion,
		ID:             id,
		Name:           title,
		Version:        "1.0.0",
		MinAlvaVersion: "0.1.0",
		Description:    title,
		Capabilities:   []string{"stage:miniapp"},
		Files: map[string]string{
			"app/index.html": hex.EncodeToString(sum[:]),
		},
		Miniapp: &hub.PluginMiniappSpec{
			Entry:         "app/index.html",
			Title:         title,
			Icon:          "sparkles",
			StateDirs:     []string{".alva/apps/" + id},
			CompanionChat: companionChat,
		},
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alva-plugin.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func setupMiniappDesktopFixture(t *testing.T) (*NativePage, hub.Session, *product.PluginsService, *sharedWebViewBudget) {
	t.Helper()
	p, session := artideckPageFixture(t)
	pluginStore, ok := p.Service.Store.(hub.PluginStore)
	if !ok {
		t.Fatal("fixture store does not implement hub.PluginStore")
	}
	pluginsSvc, err := product.NewPluginsService(pluginStore, t.TempDir())
	if err != nil {
		t.Fatalf("NewPluginsService: %v", err)
	}
	t.Cleanup(func() {
		p.closeMiniapp()
		p.html.close()
		_ = pluginsSvc.Close(context.Background())
	})
	p.Service.Plugins = pluginsSvc
	budget := &sharedWebViewBudget{}
	p.html.open = budget.openL1("middle")
	p.miniapp.open = budget.openL2()
	return p, session, pluginsSvc, budget
}

func installMiniappForTest(t *testing.T, svc *product.PluginsService, id, title, companionChat string, enable, approve bool, workspace string) hub.InstalledPlugin {
	t.Helper()
	bundle := buildTestMiniappBundle(t, id, title, companionChat)
	receipt, err := svc.InspectInstall(context.Background(), bundle)
	if err != nil {
		t.Fatalf("InspectInstall(%s): %v", id, err)
	}
	installed, err := svc.CommitInstall(context.Background(), hub.PluginCommitRequest{
		StagingToken:     receipt.StagingToken,
		Enable:           enable,
		Approve:          approve,
		ApproveWorkspace: workspace,
	})
	if err != nil {
		t.Fatalf("CommitInstall(%s): %v", id, err)
	}
	return installed
}

func settleTester(t *testing.T, view *ui.Tester, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("tester did not settle; texts=%v", view.Texts())
}

func callMiniappBridgeRPC(t *testing.T, sess *product.MiniappSession, endpoint string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "alva-app://"+sess.PluginID()+"/_alva/"+endpoint, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(product.MiniappBridgeTokenHeader, sess.BridgeToken())
	rec := httptest.NewRecorder()
	sess.ServeHTTP(rec, req)
	return rec
}

func TestWorkspaceMiniappSidebarVisibilityReloadAndExitReleasesLease(t *testing.T) {
	p, session, pluginsSvc, budget := setupMiniappDesktopFixture(t)
	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}, 1280, 800)

	// 1. With 0 installed miniapps, sidebar hides the「应用」group completely.
	settleTester(t, view, func() bool { return p.uiPluginSettings.packagesLoaded })
	if view.HasText("应用") {
		t.Fatalf("sidebar must hide 应用 group when 0 miniapps exist; texts=%v", view.Texts())
	}

	// 2. Install an approved enabled miniapp and refresh; sidebar renders「应用」+ item.
	installMiniappForTest(t, pluginsSvc, "anim-studio", "动画工作室", "open", true, true, session.Workspace)
	p.refreshInstalledPlugins()
	settleTester(t, view, func() bool { return view.HasText("应用") && view.HasText("动画工作室") })

	// 3. Click miniapp in sidebar -> activates main stage + host escape-hatch bar outside WebView.
	connectionClick(t, view, "动画工作室")
	settleTester(t, view, func() bool { return p.pane == miniappStagePane && p.miniapp.state == miniappLive })
	view.Frame()
	if _, ok := view.Find("Miniapp live 动画工作室"); !ok {
		t.Fatalf("expected live miniapp WebView in tree; texts=%v", view.Texts())
	}
	for _, want := range []string{"重载", "查看目录", "伴随对话", "退出"} {
		if !view.HasText(want) {
			t.Fatalf("missing host escape-hatch button %q; texts=%v", want, view.Texts())
		}
	}

	// 4. Click 重载 -> cleanly replaces session/WebView under maxAlive <= 1.
	connectionClick(t, view, "重载")
	settleTester(t, view, func() bool { return p.miniapp.state == miniappLive && p.miniapp.stats.opened == 2 })
	budget.mu.Lock()
	maxAlive := budget.maxAlive
	alive := budget.alive
	budget.mu.Unlock()
	if maxAlive != 1 || alive != 1 {
		t.Fatalf("reload violated 1-live-WebView budget: maxAlive=%d alive=%d events=%v", maxAlive, alive, budget.events)
	}

	// 5. Click 退出 -> returns cleanly to native chat stage and releases lease so Uninstall drains immediately.
	connectionClick(t, view, "退出")
	settleTester(t, view, func() bool {
		budget.mu.Lock()
		a := budget.alive
		budget.mu.Unlock()
		return p.pane == "" && p.miniapp.state == miniappIdle && a == 0
	})

	uninstallCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := pluginsSvc.Uninstall(uninstallCtx, "anim-studio"); err != nil {
		t.Fatalf("Uninstall after exit failed (possible leaked lease): %v", err)
	}
}

func TestWorkspaceMiniappOneLiveWebViewHandoffAcrossAllThreeOwners(t *testing.T) {
	p, session, pluginsSvc, budget := setupMiniappDesktopFixture(t)
	installMiniappForTest(t, pluginsSvc, "anim-studio", "动画工作室", "collapsed", true, true, session.Workspace)
	p.refreshInstalledPlugins()

	rightPreview := newPluginHTMLPreview(p, budget.openL1("right"))
	t.Cleanup(rightPreview.stop)

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}, 1280, 800)
	settleTester(t, view, func() bool { return p.uiPluginSettings.packagesLoaded })

	// 1. Start middle-pane HTML preview on the active session/branch.
	branchID := p.detail.Session.ActiveBranchID
	p.html.activate(htmlBlockKey{session: p.selected, branch: branchID, row: "r1"}, htmlFixture)
	settleTester(t, view, func() bool { return p.html.state == htmlLive })

	// 2. Open Miniapp -> stops middle-pane HTML strictly before opening Miniapp WebView.
	p.openMiniapp("anim-studio")
	settleTester(t, view, func() bool { return p.miniapp.state == miniappLive && p.html.state == htmlIdle })

	// 3. Activate right-panel HTML preview -> stops Miniapp WebView strictly before opening right-panel HTML.
	rightPreview.setMode(true, `<!doctype html><html><body>Right HTML</body></html>`)
	settleTester(t, view, func() bool { return rightPreview.state == htmlLive && p.miniapp.state == miniappSuspended })

	// 4. Reload Miniapp -> stops right-panel HTML strictly before reopening Miniapp WebView.
	p.reloadMiniapp()
	settleTester(t, view, func() bool { return p.miniapp.state == miniappLive && rightPreview.state == htmlIdle })

	// 5. Re-activate middle-pane HTML -> stops Miniapp WebView strictly before opening middle HTML.
	p.html.activate(htmlBlockKey{session: p.selected, branch: branchID, row: "r2"}, htmlFixture)
	settleTester(t, view, func() bool { return p.html.state == htmlLive && p.miniapp.state == miniappSuspended })

	// Stop everything cleanly and verify maxAlive == 1 throughout.
	p.html.stop()
	p.closeMiniappSession()
	rightPreview.stop()
	settleTester(t, view, func() bool {
		budget.mu.Lock()
		a := budget.alive
		budget.mu.Unlock()
		return a == 0
	})

	budget.mu.Lock()
	maxAlive := budget.maxAlive
	events := append([]string(nil), budget.events...)
	budget.mu.Unlock()
	if maxAlive != 1 {
		t.Fatalf("3-owner WebView handoff violated maxAlive <= 1: maxAlive=%d events=%v", maxAlive, events)
	}
}

func TestWorkspaceMiniappBridgeCallbacksThemeSyncAndCompanionModes(t *testing.T) {
	p, session, pluginsSvc, budget := setupMiniappDesktopFixture(t)

	// Configure a connector with secrets to prove Catalog NEVER leaks secrets.
	connSvc, err := product.NewConnectorService(filepath.Join(t.TempDir(), "connectors.json"))
	if err != nil {
		t.Fatalf("NewConnectorService: %v", err)
	}
	if _, err := connSvc.Save(hub.IMConnector{
		ID:            "feishu-main",
		Name:          "飞书通知",
		Platform:      "feishu",
		Enabled:       true,
		AppID:         "cli_a1b2c3",
		Secret:        "SUPER-SECRET-APP-TOKEN-DO-NOT-LEAK",
		SigningSecret: "SUPER-SECRET-SIGNING-KEY-DO-NOT-LEAK",
	}); err != nil {
		t.Fatalf("Save connector: %v", err)
	}
	p.Service.Connectors = connSvc

	installMiniappForTest(t, pluginsSvc, "anim-studio", "动画工作室", "open", true, true, session.Workspace)
	installMiniappForTest(t, pluginsSvc, "quiet-app", "极简画板", "hidden", true, true, session.Workspace)
	p.refreshInstalledPlugins()

	var toasted []string
	p.miniapp.onToast = func(msg string) { toasted = append(toasted, msg) }

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}, 1280, 800)
	settleTester(t, view, func() bool { return p.uiPluginSettings.packagesLoaded })

	p.openMiniapp("anim-studio")
	settleTester(t, view, func() bool { return p.miniapp.state == miniappLive && p.miniapp.session != nil })
	sess := p.miniapp.session

	// Companion chat defaults to open for companion_chat="open".
	if !p.miniapp.companionOpen || !view.HasText("伴随对话") {
		t.Fatalf("expected companion chat open by default; open=%v texts=%v", p.miniapp.companionOpen, view.Texts())
	}

	// Run bridge RPCs in a goroutine while pumping frames so runOnUIContext dispatches synchronously.
	runRPC := func(endpoint string, payload any) *httptest.ResponseRecorder {
		resCh := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			resCh <- callMiniappBridgeRPC(t, sess, endpoint, payload)
		}()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			view.Frame()
			select {
			case rec := <-resCh:
				view.Frame()
				return rec
			default:
				time.Sleep(5 * time.Millisecond)
			}
		}
		t.Fatalf("bridge RPC %s timed out", endpoint)
		return nil
	}

	// 1. stageDraft populates composer draft cleanly WITHOUT auto-sending.
	rec := runRPC("chat/stageDraft", map[string]any{
		"text":       "把第 3 镜转场改成淡入",
		"contextRef": "scene-3",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stageDraft status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(p.model.Draft, "[scene-3]") || !strings.Contains(p.model.Draft, "把第 3 镜转场改成淡入") {
		t.Fatalf("unexpected staged draft: %q", p.model.Draft)
	}
	if p.busy || p.model.Status != chatview.Idle || p.model.ActiveRunID != "" {
		t.Fatalf("stageDraft must NEVER auto-send: busy=%v status=%v activeRun=%q", p.busy, p.model.Status, p.model.ActiveRunID)
	}

	// 2. setLivePill updates host-owned live pill in escape-hatch header.
	rec = runRPC("ui/setLivePill", map[string]any{
		"active":   true,
		"label":    "渲染帧",
		"progress": 65,
		"tone":     "accent",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("setLivePill status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !view.HasText("渲染帧 65%") {
		t.Fatalf("host escape-hatch header did not render live pill; texts=%v", view.Texts())
	}

	// 3. toast fires native toast callback.
	rec = runRPC("ui/toast", map[string]any{"message": "时间轴已保存"})
	if rec.Code != http.StatusOK {
		t.Fatalf("toast status=%d body=%s", rec.Code, rec.Body.String())
	}
	if p.miniapp.lastToast != "时间轴已保存" || len(toasted) != 1 || toasted[0] != "时间轴已保存" {
		t.Fatalf("toast did not fire: last=%q toasted=%v", p.miniapp.lastToast, toasted)
	}

	// 4. host.catalog returns sanitized summaries with ZERO secrets.
	for _, kind := range []string{"models", "workspaces", "connectors", "plugins"} {
		rec = runRPC("host/catalog", map[string]any{"kind": kind})
		if rec.Code != http.StatusOK {
			t.Fatalf("catalog(%s) status=%d body=%s", kind, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if strings.Contains(body, "SUPER-SECRET") {
			t.Fatalf("catalog(%s) leaked secret: %s", kind, body)
		}
		if kind == "connectors" && !strings.Contains(body, "feishu-main") {
			t.Fatalf("catalog(connectors) missing connector summary: %s", body)
		}
		if kind == "plugins" && !strings.Contains(body, "anim-studio") {
			t.Fatalf("catalog(plugins) missing plugin summary: %s", body)
		}
	}

	// 5. Theme sync propagates dark/light flips to session and live WebView.
	p.syncMiniappTheme(true)
	if sess.Theme() != "dark" {
		t.Fatalf("session theme = %q, want dark", sess.Theme())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		budget.mu.Lock()
		gotDark := len(budget.themes) > 0 && budget.themes[len(budget.themes)-1] == "dark"
		budget.mu.Unlock()
		if gotDark {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	budget.mu.Lock()
	gotDark := len(budget.themes) > 0 && budget.themes[len(budget.themes)-1] == "dark"
	budget.mu.Unlock()
	if !gotDark {
		t.Fatalf("live WebView did not receive dark theme sync; themes=%v", budget.themes)
	}
	// Next light Build frame syncs back to light automatically.
	settleTester(t, view, func() bool {
		budget.mu.Lock()
		defer budget.mu.Unlock()
		return len(budget.themes) >= 2 && budget.themes[len(budget.themes)-1] == "light" && sess.Theme() == "light"
	})

	// 6. companion_chat="hidden" hides companion chat panel and toggle.
	p.openMiniapp("quiet-app")
	settleTester(t, view, func() bool { return p.miniapp.state == miniappLive && p.miniapp.activePluginID == "quiet-app" })
	view.Frame()
	if p.miniapp.companionOpen || view.HasText("伴随对话") {
		t.Fatalf("companion_chat=hidden must hide panel and toggle; open=%v texts=%v", p.miniapp.companionOpen, view.Texts())
	}
}

func TestWorkspaceMiniappUnapprovedAndHostedDegradation(t *testing.T) {
	p, _, pluginsSvc, budget := setupMiniappDesktopFixture(t)
	// Install WITHOUT approval for session.Workspace.
	installMiniappForTest(t, pluginsSvc, "unapproved-app", "未授权应用", "collapsed", true, false, "")
	p.refreshInstalledPlugins()

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}, 1280, 800)
	settleTester(t, view, func() bool { return p.uiPluginSettings.packagesLoaded && view.HasText("未授权应用") })

	// 1. Clicking unapproved miniapp shows clear host approval error and NEVER opens WebView.
	connectionClick(t, view, "未授权应用")
	settleTester(t, view, func() bool { return p.pane == miniappStagePane && p.miniapp.state == miniappFailed })
	view.Frame()
	if !p.miniapp.approvalRequired || !view.HasText("插件设置") || !strings.Contains(p.miniapp.problem, "授权") {
		t.Fatalf("expected clear approval-required host error; approvalReq=%v problem=%q texts=%v", p.miniapp.approvalRequired, p.miniapp.problem, view.Texts())
	}
	budget.mu.Lock()
	opened := budget.opened
	budget.mu.Unlock()
	if opened != 0 {
		t.Fatalf("unapproved miniapp must NEVER open WebView; opened=%d", opened)
	}

	// 2. Switching away via official top mode bar exits miniapp cleanly.
	p.switchWorkspaceMode(hub.ModeIDCoding)
	view.Frame()
	if p.pane == miniappStagePane {
		t.Fatalf("switching official mode did not exit miniapp stage")
	}

	// 3. Hosted/remote mode without local HubService degrades cleanly with clear status.
	p.client = desktopapi.Local(p.Service)
	p.Service = nil
	p.openMiniapp("unapproved-app")
	view.Frame()
	if p.miniapp.state != miniappFailed || !strings.Contains(p.miniapp.problem, "远程托管模式") {
		t.Fatalf("hosted degradation mismatch: state=%v problem=%q", p.miniapp.state, p.miniapp.problem)
	}
	budget.mu.Lock()
	openedAfterHosted := budget.opened
	budget.mu.Unlock()
	if openedAfterHosted != 0 {
		t.Fatalf("hosted degradation must not open WebView; opened=%d", openedAfterHosted)
	}
}

func TestWorkspaceMiniappApprovalSettingsAndHistoryReturn(t *testing.T) {
	p, session, pluginsSvc, budget := setupMiniappDesktopFixture(t)
	instA := installMiniappForTest(t, pluginsSvc, "anim-studio", "动画工作室", "open", true, false, "")
	installMiniappForTest(t, pluginsSvc, "quiet-app", "极简画板", "collapsed", true, true, session.Workspace)
	p.refreshInstalledPlugins()

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}, 1280, 800)
	settleTester(t, view, func() bool { return p.uiPluginSettings.packagesLoaded && view.HasText("动画工作室") })

	// 1. Open unapproved miniapp -> click "插件设置" -> lands on "ui-plugins" (never a dead blank miniapp screen).
	connectionClick(t, view, "动画工作室")
	settleTester(t, view, func() bool { return p.pane == miniappStagePane && p.miniapp.state == miniappFailed && p.miniapp.approvalRequired })
	view.Frame()
	connectionClick(t, view, "插件设置")
	view.Frame()
	if p.pane != "ui-plugins" {
		t.Fatalf("clicking 插件设置 navigated to pane=%q, want ui-plugins", p.pane)
	}

	// 2. Grant approval in Settings, then return via leaveSettingsRoute -> automatically reopens anim-studio live.
	if err := pluginsSvc.Approve(context.Background(), instA.ID, instA.BundleSHA256, session.Workspace); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	p.leaveSettingsRoute()
	settleTester(t, view, func() bool { return p.pane == miniappStagePane && p.miniapp.state == miniappLive && p.miniapp.activePluginID == "anim-studio" })

	// 3. Switch to quiet-app -> previous anim-studio must be unmounted from MiniappHost (no stale session).
	p.openMiniapp("quiet-app")
	settleTester(t, view, func() bool { return p.miniapp.state == miniappLive && p.miniapp.activePluginID == "quiet-app" })
	settleTester(t, view, func() bool {
		_, stillMounted := p.miniapp.host.Session("anim-studio")
		return !stillMounted
	})

	// 4. Browser Back returns to anim-studio live; Exit then Back reopens anim-studio live.
	p.navigateBackRoute(nil)
	settleTester(t, view, func() bool { return p.pane == miniappStagePane && p.miniapp.state == miniappLive && p.miniapp.activePluginID == "anim-studio" })

	p.exitMiniapp()
	settleTester(t, view, func() bool { return p.pane == "" && p.miniapp.state == miniappIdle })

	p.navigateBackRoute(nil)
	settleTester(t, view, func() bool { return p.pane == miniappStagePane && p.miniapp.state == miniappLive && p.miniapp.activePluginID == "anim-studio" })

	budget.mu.Lock()
	maxAlive := budget.maxAlive
	budget.mu.Unlock()
	if maxAlive != 1 {
		t.Fatalf("settings/history return violated maxAlive <= 1: maxAlive=%d", maxAlive)
	}
}

func TestWorkspaceMiniappCompanionChatSessionBindPreservesLiveMiniapp(t *testing.T) {
	p, session, pluginsSvc, budget := setupMiniappDesktopFixture(t)
	installMiniappForTest(t, pluginsSvc, "anim-studio", "动画工作室", "open", true, true, session.Workspace)
	p.refreshInstalledPlugins()

	// Start on empty home task bound to the approved project directory.
	p.selected = ""
	p.detail = hub.Detail{}
	p.workspace = session.Workspace

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}, 1280, 800)
	settleTester(t, view, func() bool { return p.uiPluginSettings.packagesLoaded })

	p.openMiniapp("anim-studio")
	settleTester(t, view, func() bool { return p.pane == miniappStagePane && p.miniapp.state == miniappLive })
	openedBefore := p.miniapp.stats.opened

	// 1. Companion Chat first-send binds newly created session via selectSession(id): miniapp MUST stay live!
	p.selectSession(session.ID)
	view.Frame()
	if p.pane != miniappStagePane || p.miniapp.state != miniappLive || p.miniapp.activePluginID != "anim-studio" || p.selected != session.ID {
		t.Fatalf("first-send selectSession killed miniapp: pane=%q state=%v plugin=%q selected=%q",
			p.pane, p.miniapp.state, p.miniapp.activePluginID, p.selected)
	}
	if p.miniapp.stats.opened != openedBefore {
		t.Fatalf("first-send needlessly restarted miniapp: opened=%d want %d", p.miniapp.stats.opened, openedBefore)
	}

	// 2. Switching to a session in a DIFFERENT workspace closes miniapp AND exits to pane="" (never dead miniapp screen).
	otherWS := t.TempDir()
	otherSess, err := p.Service.Create(context.Background(), "Other repo task", otherWS)
	if err != nil {
		t.Fatalf("Create other session: %v", err)
	}
	p.sessions = append(p.sessions, otherSess)
	p.selectSession(otherSess.ID)
	settleTester(t, view, func() bool {
		budget.mu.Lock()
		a := budget.alive
		budget.mu.Unlock()
		return p.pane == "" && p.miniapp.state == miniappIdle && a == 0
	})
}

func TestWorkspaceMiniappPrivateWorkspaceStateDirConfinementAndCatalogRace(t *testing.T) {
	p, session, pluginsSvc, _ := setupMiniappDesktopFixture(t)
	installMiniappForTest(t, pluginsSvc, "anim-studio", "动画工作室", "open", true, true, session.Workspace)
	p.refreshInstalledPlugins()

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.Build(c)
	}, 1280, 800)
	settleTester(t, view, func() bool { return p.uiPluginSettings.packagesLoaded })

	// 1. Private workspace (<DataDir>/workspaces/<id>) must NEVER be returned by miniappWorkspaceRoot or miniappPrimaryStateDir.
	privDir := filepath.Join(p.Service.DataDirectory, "workspaces", "private-task-1")
	if err := os.MkdirAll(privDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origWS := p.detail.Session.Workspace
	p.detail.Session.Workspace = privDir
	p.workspace = privDir
	if got := p.miniappWorkspaceRoot(); got != "" {
		t.Fatalf("miniappWorkspaceRoot leaked private workspace: %q", got)
	}
	p.detail.Session.Workspace = origWS
	p.workspace = origWS

	// 2. Open live miniapp: when declared state_dirs[0] does not exist, miniappPrimaryStateDir MUST return "" (not workspace root).
	p.openMiniapp("anim-studio")
	settleTester(t, view, func() bool { return p.miniapp.state == miniappLive && p.miniapp.session != nil })
	if got := p.miniappPrimaryStateDir(); got != "" {
		t.Fatalf("missing state dir must return empty (disable reveal), got %q", got)
	}

	// 3. Symlinked state dir pointing outside workspace MUST be rejected.
	outsideDir := t.TempDir()
	stateParent := filepath.Join(session.Workspace, ".alva", "apps")
	if err := os.MkdirAll(stateParent, 0o755); err != nil {
		t.Fatal(err)
	}
	stateLink := filepath.Join(stateParent, "anim-studio")
	if err := os.Symlink(outsideDir, stateLink); err != nil {
		t.Fatal(err)
	}
	if got := p.miniappPrimaryStateDir(); got != "" {
		t.Fatalf("symlink state dir must be rejected, got %q", got)
	}
	if err := os.Remove(stateLink); err != nil {
		t.Fatal(err)
	}

	// 4. Real declared state directory is accepted ONLY while miniapp is live.
	if err := os.MkdirAll(stateLink, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := p.miniappPrimaryStateDir(); got != stateLink {
		t.Fatalf("miniappPrimaryStateDir = %q, want %q", got, stateLink)
	}

	// 5. Concurrent Catalog RPCs alongside UI frames/mutations remain 100% race-free under -race.
	sess := p.miniapp.session
	done := make(chan error, 1)
	go func() {
		for _, kind := range []string{"models", "agents", "workspaces", "connectors", "plugins", "machines"} {
			rec := callMiniappBridgeRPC(t, sess, "host/catalog", map[string]any{"kind": kind})
			if rec.Code != http.StatusOK {
				done <- fmt.Errorf("catalog(%s) status=%d body=%s", kind, rec.Code, rec.Body.String())
				return
			}
			if strings.Contains(rec.Body.String(), "private-task-1") {
				done <- fmt.Errorf("catalog(%s) leaked private workspace: %s", kind, rec.Body.String())
				return
			}
		}
		done <- nil
	}()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		p.workspace = origWS
		view.Frame()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Fatal("concurrent catalog race test timed out")
}

