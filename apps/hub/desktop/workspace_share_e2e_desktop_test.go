//go:build desktop && e2e && darwin

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/pem"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare/hubadapter"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/platform/system/loopback"
	"github.com/chromedp/chromedp"
)

// Use the production WSS broker on loopback and trust only the test
// certificate in this disposable headless Chromium profile.
func browserRelay(t *testing.T) (relay.Config, context.Context) {
	t.Helper()
	certServer := httptest.NewTLSServer(nil)
	cert := certServer.Certificate()
	pair := certServer.TLS.Certificates[0]
	certServer.Close()
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	cfg := relay.Config{Server: "https://" + ln.Addr().String(), RegistrationFile: filepath.Join(root, "registration"), CAFile: filepath.Join(root, "server.crt")}
	code, e := loopback.NewToken()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(cfg.RegistrationFile, []byte(code), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(cfg.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	done := make(chan error, 1)
	go func() {
		done <- relay.ServePublic(ctx, tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}), cfg.Server, code)
	}()
	t.Cleanup(func() { cancel(); <-done })
	hash := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("ignore-certificate-errors-spki-list", base64.StdEncoding.EncodeToString(hash[:])))
	alloc, end := chromedp.NewExecAllocator(ctx, opts...)
	t.Cleanup(end)
	browser, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	return cfg, browser
}

func TestUnifiedNativeBackground(t *testing.T) {
	out := os.Getenv("ALVA_NATIVE_TABS_DIR")
	if out == "" {
		t.Skip("explicit native QA")
	}
	cfg, browser := browserRelay(t)
	t.Setenv("ALVA_DEV_WINDOW_STATE", filepath.Join(t.TempDir(), "window.json"))
	original, agent := nativeApprovalPage(t)
	s := original.Service
	prefs, e := product.NewPreferencesService(t.Context(), s.Store.(hub.PreferencesStore))
	if e != nil {
		t.Fatal(e)
	}
	s.Preferences = prefs
	defer prefs.Close(context.Background())
	yes := true
	if _, e = prefs.Update(t.Context(), hub.PreferenceUpdate{ExpectedRevision: prefs.Snapshot().Revision, KeepTerminals: &yes}); e != nil {
		t.Fatal(e)
	}
	var p *NativePage
	m := nativeWindows{service: s, pages: map[*NativePage]struct{}{}, bind: func(page *NativePage) error { p = page; return nil }}
	off := m.installLifetime()
	defer off()
	if e = m.open(""); e != nil {
		t.Fatal(e)
	}
	w := p.window
	w.SetIgnoreMouseEvents(true)
	defer func() {
		if !w.IsDestroyed() {
			w.Destroy()
		}
	}()
	onUI := func(f func()) {
		done := make(chan struct{})
		w.Update(func() { defer close(done); f() })
		select {
		case <-done:
		case <-time.After(6 * time.Second):
			t.Fatal("UI timeout")
		}
	}
	wait := func(f func() bool) {
		t.Helper()
		for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
			var ok bool
			onUI(func() { ok = f() })
			if ok {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("window state timeout")
	}
	wait(func() bool { return !p.termDeck.recovery.loading && !p.location.restoring })
	onUI(func() { p.selectSession(original.selected) })
	wait(func() bool { return p.detail.Session.ID == original.selected && !p.sessionLoading })
	if w.IsFocused() {
		t.Fatal("unexpected focus")
	}
	link := invite(t, p, cfg, true)
	run := func(a chromedp.Action[chromedp.Void]) {
		t.Helper()
		if _, e := chromedp.Run(browser, a); e != nil {
			t.Fatal(e)
		}
	}
	run(chromedp.EmulateViewport(390, 844))
	run(chromedp.Navigate(link))
	run(chromedp.WaitVisible("#pending button"))
	var shot []byte
	if shot, e = chromedp.Run(browser, chromedp.CaptureScreenshot()); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(out, "remote-approval.png"), shot, 0600); e != nil {
		t.Fatal(e)
	}
	closed := make(chan struct{})
	w.OnClosed(func() { close(closed) })
	w.Close()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("last window did not close")
	}
	if !s.Turns.AnyActive() || len(m.pages) != 0 {
		t.Fatal("owner lost")
	}
	t.Log("last native window closed with pending turn")
	run(chromedp.Reload())
	run(chromedp.WaitVisible("#pending button"))
	run(chromedp.Click("#pending button"))
	run(chromedp.WaitNotVisible("#pending"))
	select {
	case <-agent.decided:
	case <-time.After(4 * time.Second):
		t.Fatal("approval missing")
	}
	if agent.calls.Load() != 1 {
		t.Fatal("approval count", agent.calls.Load())
	}
	t.Log("WSS browser reconnected and approved exactly once while window closed")
}

func TestUnifiedCodexRelay(t *testing.T) {
	out := os.Getenv("ALVA_UNIFIED_QA")
	if out == "" || os.Getenv("ALVA_QUICK_CODEX_LIVE") != "1" {
		t.Skip("explicit single live Codex request")
	}
	cfg, browser := browserRelay(t)
	exe, e := exec.LookPath("codex")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	app, e := bootstrap.Open(ctx, bootstrap.Config{DataDirectory: filepath.Join(t.TempDir(), "app"), OpenStores: bootstrap.LocalStores, OpenMemory: bootstrap.LocalMemory, OpenBindings: bootstrap.LocalBindings, LocalEngines: true, WorkspaceFeatures: true})
	if e != nil {
		t.Fatal(e)
	}
	defer app.Close(context.Background())
	engines := app.Service.LocalEngines
	if _, e = engines.ProbeExecutable(ctx, "codex", exe); e != nil {
		t.Fatal(e)
	}
	if e = engines.Enable(ctx, engines.Snapshot().Revision, "codex"); e != nil {
		t.Fatal(e)
	}
	p := NewNativePage(app.Service)
	p.ctx = ctx
	p.workspace = t.TempDir()
	ui := workspaceShellTester(p, 1320, 820)
	connectionClick(t, ui, "Quick open tab")
	connectionClick(t, ui, "Codex · GUI")
	waitNativePage(t, ui, p, func() bool { return p.selected != "" && p.detail.Session.ID == p.selected })
	if p.workspaceComposerTarget().EngineID != "codex" {
		t.Fatal("wrong engine")
	}
	link := invite(t, p, cfg, true)
	defer p.resourceWindows.share.close()
	run := func(a chromedp.Action[chromedp.Void]) {
		t.Helper()
		if _, err := chromedp.Run(browser, a); err != nil {
			t.Fatal(err)
		}
	}
	run(chromedp.EmulateViewport(390, 844))
	run(chromedp.Navigate(link))
	run(chromedp.WaitVisible("#prompt"))
	run(chromedp.SendKeys("#prompt", "Do not use tools. Reply only with the word formed by joining ALVA, a hyphen, and READY."))
	run(chromedp.Click("#send"))
	if _, e = chromedp.Run(browser, chromedp.Poll[bool]("document.querySelector('#access').textContent.includes('运行中')")); e != nil {
		t.Fatal(e)
	}
	run(chromedp.Reload())
	if _, e = chromedp.Run(browser, chromedp.Poll[bool]("document.querySelector('#conversation').textContent.includes('ALVA-READY')", chromedp.WithPollingTimeout(55*time.Second))); e != nil {
		t.Fatal(e)
	}
	for app.Runtime.HasActive() && ctx.Err() == nil {
		time.Sleep(80 * time.Millisecond)
	}
	history, e := app.Service.Conversations.HistoryBefore(ctx, p.selected, 0, 64)
	if e != nil {
		t.Fatal(e)
	}
	count := 0
	for _, row := range history {
		if row.Input != "" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("unexpected user turns", count)
	}
	shot, e := chromedp.Run(browser, chromedp.CaptureScreenshot())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(out, "codex-remote.png"), shot, 0600); e != nil {
		t.Fatal(e)
	}
	t.Log("WSS remote submit, reload during execution, ALVA-READY, one user turn")
}

// Exercise the embedded owner's real invitation lifecycle even for pages
// constructed without a native window manager.
func invite(t *testing.T, p *NativePage, cfg relay.Config, write bool) string {
	t.Helper()
	if p.resourceWindows == nil {
		p.resourceWindows = &nativeWindows{service: p.Service}
	}
	s := &p.resourceWindows.share
	s.config = cfg
	s.start(p, write)
	t.Cleanup(s.close)
	for until := time.Now().Add(12 * time.Second); time.Now().Before(until); {
		if link := s.slot.Current().Link; link != "" {
			return link
		}
		s.mu.Lock()
		failed := s.failed
		s.mu.Unlock()
		if failed {
			t.Fatal("embedded invitation failed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("embedded invitation timed out")
	return ""
}

func TestWorkspaceBackgroundApproval(t *testing.T) {
	out := os.Getenv("ALVA_NATIVE_TABS_DIR")
	if out == "" {
		t.Skip("explicit browser QA")
	}
	cfg, browser := browserRelay(t)
	p, agent := nativeApprovalPage(t)
	s := p.Service
	other, e := s.Create(t.Context(), "focused", p.detail.Session.Workspace)
	if e != nil {
		t.Fatal(e)
	}
	m := guishare.Manager{Owner: t.Context(), Service: hubadapter.Wrap(s), Config: cfg}
	defer m.Close()
	inv, e := m.OpenWorkspace(t.Context(), []string{other.ID, p.selected}, nil, true)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Create(t.Context(), "unshared", p.detail.Session.Workspace); e != nil {
		t.Fatal(e)
	}
	run := func(a chromedp.Action[chromedp.Void]) {
		t.Helper()
		if _, err := chromedp.Run(browser, a); err != nil {
			t.Fatal(err)
		}
	}
	run(chromedp.EmulateViewport(390, 844))
	run(chromedp.Navigate(inv.Link))
	poll := func(expression string) {
		t.Helper()
		if _, err := chromedp.Run(browser, chromedp.Poll[bool](expression)); err != nil {
			t.Fatal(expression, err)
		}
	}
	poll(`!document.querySelector("#attention").hidden && document.querySelector("#attention").textContent.includes("待确认") && document.querySelector("#tabs").options.length===2 && document.querySelector("#tabs").options[1].text.includes("待确认") && !document.querySelector("#tabs").disabled && !document.querySelector("#pending button") && !document.querySelector("#conversation").textContent`)
	shot, e := chromedp.Run(browser, chromedp.CaptureScreenshot())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(out, "pending-tab.png"), shot, 0600); e != nil {
		t.Fatal(e)
	}
	run(chromedp.Click("#attention"))
	run(chromedp.WaitVisible("#pending button"))
	run(chromedp.Click("#pending button"))
	run(chromedp.WaitNotVisible("#pending"))
	select {
	case <-agent.decided:
	case <-time.After(5 * time.Second):
		t.Fatal("approval missing")
	}
	poll(`document.querySelector("#tabs").options[1].text==="对话 2"`)
	if agent.calls.Load() != 1 {
		t.Fatal("approval count", agent.calls.Load())
	}
	t.Log("2 granted slots, 1 new session excluded, one decision after selection")
}
