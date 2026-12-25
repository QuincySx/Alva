//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/gateway"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type countingPresentationBackend struct {
	mu                sync.Mutex
	calls             atomic.Int64
	modelPrefCalls    atomic.Int64
	delay             time.Duration
	failPrefsErr      error
	prefs             hub.Preferences
	conns             []hub.ModelConnection
	targets           []hub.Target
	route             product.NewTaskRoute
	runtimeCount      int
	anyActive         bool
	beforePrefsRead   func()
	beforeRuntimeCall func()
}

func (b *countingPresentationBackend) touch() {
	b.calls.Add(1)
	b.mu.Lock()
	d := b.delay
	b.mu.Unlock()
	if d > 0 {
		time.Sleep(d)
	}
}

type countingOps struct {
	desktopapi.Operations
	b *countingPresentationBackend
}

func (o countingOps) AvailableTargets() []hub.Target {
	o.b.touch()
	o.b.mu.Lock()
	defer o.b.mu.Unlock()
	return append([]hub.Target(nil), o.b.targets...)
}

func (o countingOps) NewTaskRoute() product.NewTaskRoute {
	o.b.touch()
	o.b.mu.Lock()
	defer o.b.mu.Unlock()
	return o.b.route
}

func (o countingOps) FirstAvailableTarget(engineID string) (hub.Target, bool) {
	o.b.touch()
	o.b.mu.Lock()
	defer o.b.mu.Unlock()
	return firstTargetFromSlice(o.b.targets, engineID)
}

func (o countingOps) RuntimeCount() int {
	o.b.mu.Lock()
	hook := o.b.beforeRuntimeCall
	o.b.mu.Unlock()
	if hook != nil {
		hook()
	}
	o.b.touch()
	o.b.mu.Lock()
	defer o.b.mu.Unlock()
	return o.b.runtimeCount
}

func (o countingOps) HasWorktrees() bool {
	o.b.touch()
	return false
}

func (o countingOps) DraftAttachments(string) []product.DraftAttachment {
	o.b.touch()
	return nil
}

func (o countingOps) DraftWorkspaceReferences(string) []product.DraftWorkspaceReference {
	o.b.touch()
	return nil
}

func (o countingOps) ContextCompactionPending(string) bool {
	o.b.touch()
	return false
}

func (o countingOps) ContextCompactionSupported(hub.Detail) bool {
	o.b.touch()
	return false
}

func (o countingOps) ValidateTarget(target hub.Target) error {
	o.b.touch()
	o.b.mu.Lock()
	defer o.b.mu.Unlock()
	return product.ValidateConfiguredTarget(target, o.b.targets)
}

type countingPrefs struct {
	b *countingPresentationBackend
}

func (p countingPrefs) Read(ctx context.Context) (hub.Preferences, error) {
	p.b.mu.Lock()
	hook := p.b.beforePrefsRead
	p.b.mu.Unlock()
	if hook != nil {
		hook()
	}
	p.b.touch()
	if err := ctx.Err(); err != nil {
		return hub.Preferences{}, err
	}
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	if p.b.failPrefsErr != nil {
		return hub.Preferences{}, p.b.failPrefsErr
	}
	return p.b.prefs, nil
}

func (p countingPrefs) Snapshot() hub.Preferences {
	p.b.touch()
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	return p.b.prefs
}

func (p countingPrefs) Update(_ context.Context, update hub.PreferenceUpdate) (hub.Preferences, error) {
	p.b.touch()
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	if update.Theme != nil {
		p.b.prefs.Theme = *update.Theme
	}
	if update.FontSize != nil {
		p.b.prefs.FontSize = *update.FontSize
	}
	p.b.prefs.Revision++
	return p.b.prefs, nil
}

type countingConns struct {
	desktopapi.ConnectionsPort
	b *countingPresentationBackend
}

func (c countingConns) Read(ctx context.Context) ([]hub.ModelConnection, error) {
	c.b.touch()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	return cloneModelConnections(c.b.conns), nil
}

func (c countingConns) Snapshot() []hub.ModelConnection {
	c.b.touch()
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	return cloneModelConnections(c.b.conns)
}

func (c countingConns) SnapshotAfter(gen uint64) ([]hub.ModelConnection, uint64) {
	c.b.touch()
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	return cloneModelConnections(c.b.conns), gen + 1
}

func (c countingConns) ModelPreference(hub.Target) hub.ModelPreference {
	c.b.modelPrefCalls.Add(1)
	c.b.touch()
	return hub.ModelPreference{}
}

func (c countingConns) LastTest(string) (hub.ConnectionTest, uint64, bool) {
	c.b.touch()
	return hub.ConnectionTest{}, 0, false
}

type countingLocalEngines struct {
	desktopapi.LocalEnginesPort
	b *countingPresentationBackend
}

func (l countingLocalEngines) Snapshot() product.LocalEnginesView {
	l.b.touch()
	return product.LocalEnginesView{}
}

func (l countingLocalEngines) Targets() []hub.Target {
	l.b.touch()
	return nil
}

func (l countingLocalEngines) EngineName(id string) string {
	l.b.touch()
	return hub.LocalEngineName(id)
}

type countingWorkspaceFeatures struct {
	desktopapi.WorkspaceFeaturesPort
	b *countingPresentationBackend
}

func (w countingWorkspaceFeatures) Snapshot() product.WorkspaceFeaturesView {
	w.b.touch()
	return product.WorkspaceFeaturesView{}
}

type countingChanges struct {
	desktopapi.ChangesPort
	b *countingPresentationBackend
}

func (c countingChanges) Recording() bool {
	c.b.touch()
	return false
}

type countingAutomations struct {
	desktopapi.AutomationsPort
	b *countingPresentationBackend
}

func (a countingAutomations) HasError() bool {
	a.b.touch()
	return false
}

type countingGateway struct {
	desktopapi.GatewayPort
	b *countingPresentationBackend
}

func (g countingGateway) Snapshot() gateway.LocalSnapshot {
	g.b.touch()
	return gateway.LocalSnapshot{}
}

type countingTurns struct {
	desktopapi.TurnsPort
	b *countingPresentationBackend
}

func (t countingTurns) Engine(id string) (engine.Description, bool) {
	t.b.touch()
	return engine.Description{ID: id}, true
}

func (t countingTurns) AnyActive() bool {
	t.b.touch()
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return t.b.anyActive
}

func waitForPresentationCondition(t *testing.T, tester *ui.Tester, page *NativePage, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for presentation state")
}

func TestHostedBuildExecutesZeroSynchronousRPCs(t *testing.T) {
	target := hub.Target{
		EngineID:      "alva",
		ProviderID:    "openai_responses",
		AccountSource: "connection:c1",
		BillingRoute:  "connection:c1",
		ModelID:       "gpt-async",
	}
	backend := &countingPresentationBackend{
		delay: 15 * time.Millisecond,
		prefs: hub.Preferences{
			Revision:       3,
			Theme:          "dark",
			Density:        "comfortable",
			FontSize:       16,
			ReadingSpacing: "",
			ReadingWidth:   "wide",
			ReducedMotion:  true,
		},
		conns: []hub.ModelConnection{
			{
				ID:       "c1",
				Revision: 2,
				Name:     "OpenAI Async",
				Protocol: "openai_responses",
				Endpoint: "https://api.openai.com/v1/responses",
				Enabled:  true,
				Models:   []hub.ConnectionModel{{ID: "gpt-async", Name: "GPT Async", Enabled: true}},
			},
		},
		targets:      []hub.Target{target},
		route:        product.NewTaskRoute{Target: target, Source: product.NewTaskRouteAutomatic},
		runtimeCount: 2,
	}
	client := &desktopapi.Client{
		Operations:        countingOps{b: backend},
		Preferences:       countingPrefs{b: backend},
		Connections:       countingConns{b: backend},
		LocalEngines:      countingLocalEngines{b: backend},
		WorkspaceFeatures: countingWorkspaceFeatures{b: backend},
		Changes:           countingChanges{b: backend},
		Automations:       countingAutomations{b: backend},
		Gateway:           countingGateway{b: backend},
		Turns:             countingTurns{b: backend},
	}

	page := newClientPage(nil, client)
	if page.hostingMode() != desktopHostingHosted || !page.isHosted() {
		t.Fatalf("hostingMode = %v, want desktopHostingHosted", page.hostingMode())
	}
	if calls := backend.calls.Load(); calls != 0 {
		t.Fatalf("newClientPage made %d synchronous RPCs, want 0", calls)
	}

	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); page.Build(c) }, 1240, 850)
	// Build multiple ordinary frames (welcome, preferences, connections): zero RPCs.
	tester.Frame()
	tester.Frame()
	page.pane = "preferences"
	tester.Frame()
	page.pane = "connections"
	tester.Frame()
	page.pane = ""
	tester.Frame()
	if calls := backend.calls.Load(); calls != 0 {
		t.Fatalf("ordinary Build() frames made %d synchronous RPCs, want 0", calls)
	}

	// Trigger async refresh via poll() and wait for snapshot commit.
	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.presentationSnapshot().loaded
	})

	if got := page.readingPreferences(); got.Theme != "dark" || got.FontSize != 16 || !got.ReducedMotion {
		t.Fatalf("refreshed preferences = %+v, want dark/16/reducedMotion", got)
	}
	if len(page.connections.entries) != 1 || page.connections.entries[0].Name != "OpenAI Async" {
		t.Fatalf("refreshed connections = %+v, want OpenAI Async", page.connections.entries)
	}
	if len(page.targets) != 1 || page.targets[0].ModelID != "gpt-async" {
		t.Fatalf("refreshed targets = %+v, want gpt-async", page.targets)
	}

	// Subsequent Build() passes after snapshot load still make ZERO RPCs.
	beforeBuild := backend.calls.Load()
	tester.Frame()
	page.pane = "preferences"
	tester.Frame()
	page.pane = "connections"
	tester.Frame()
	page.pane = ""
	tester.Frame()
	if afterBuild := backend.calls.Load(); afterBuild != beforeBuild {
		t.Fatalf("Build() after refresh made %d RPCs, want 0", afterBuild-beforeBuild)
	}
}

func TestHostedPresentationPreservesLastKnownGoodOnTransientErrorAndHostLoss(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "alva-pres-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	sock := filepath.Join(root, "hub.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}

	target := hub.Target{
		EngineID:      "alva",
		ProviderID:    "openai_responses",
		AccountSource: "connection:c1",
		BillingRoute:  "connection:c1",
		ModelID:       "gpt-lkg",
	}
	backend := &countingPresentationBackend{
		prefs: hub.Preferences{
			Revision:       4,
			Theme:          "dark",
			Density:        "comfortable",
			FontSize:       16,
			ReadingSpacing: "",
			ReadingWidth:   "wide",
			ReducedMotion:  true,
		},
		conns: []hub.ModelConnection{
			{
				ID:       "c1",
				Revision: 1,
				Name:     "LKG Provider",
				Protocol: "openai_responses",
				Endpoint: "https://api.openai.com/v1/responses",
				Enabled:  true,
				Models:   []hub.ConnectionModel{{ID: "gpt-lkg", Name: "GPT LKG", Enabled: true}},
			},
		},
		targets: []hub.Target{target},
		route:   product.NewTaskRoute{Target: target, Source: product.NewTaskRouteAutomatic},
	}

	serveCtx, serveCancel := context.WithCancel(t.Context())
	defer serveCancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- desktopapi.Serve(serveCtx, ln, func(context.Context, []byte) (*desktopapi.Owner, error) {
			return &desktopapi.Owner{
				Client: &desktopapi.Client{
					Operations:        countingOps{b: backend},
					Preferences:       countingPrefs{b: backend},
					Connections:       countingConns{b: backend},
					LocalEngines:      countingLocalEngines{b: backend},
					WorkspaceFeatures: countingWorkspaceFeatures{b: backend},
					Changes:           countingChanges{b: backend},
					Automations:       countingAutomations{b: backend},
					Gateway:           countingGateway{b: backend},
					Turns:             countingTurns{b: backend},
				},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { return nil },
			}, nil
		})
	}()

	connectCtx, connectCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer connectCancel()
	lease, err := desktopapi.Connect(connectCtx, sock, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = lease.Close(context.Background())
	}()

	page := newClientPage(nil, lease.Client)
	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); page.Build(c) }, 1240, 850)

	// 1. Prime initial snapshot asynchronously via poll().
	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.presentationSnapshot().loaded
	})
	if tester.HasText("与本地 Hub 的连接已断开") {
		t.Fatal("healthy hosted UI should not show disconnected status")
	}

	// Verify Build() makes zero IPC calls over the real Unix socket.
	beforeBuild := backend.calls.Load()
	tester.Frame()
	if got := backend.calls.Load() - beforeBuild; got != 0 {
		t.Fatalf("real Unix socket Build() made %d RPCs, want 0", got)
	}

	// 2. Transient read error preserves last-known-good state and surfaces status.
	backend.mu.Lock()
	backend.failPrefsErr = errors.New("temporary storage busy")
	backend.mu.Unlock()

	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.hostDisconnectedError() != nil
	})
	tester.Frame()
	if !tester.HasText("与本地 Hub 的连接已断开") {
		t.Fatal("expected disconnected status banner on transient refresh failure")
	}
	if got := page.readingPreferences(); got.Theme != "dark" || got.FontSize != 16 || !got.ReducedMotion {
		t.Fatalf("last-known-good preferences lost on transient error: %+v", got)
	}
	if len(page.connections.entries) != 1 || page.connections.entries[0].Name != "LKG Provider" {
		t.Fatalf("last-known-good connections lost on transient error: %+v", page.connections.entries)
	}
	if len(page.targets) != 1 || page.targets[0].ModelID != "gpt-lkg" {
		t.Fatalf("last-known-good targets lost on transient error: %+v", page.targets)
	}

	// 3. Clearing transient error and retrying clears banner and loads updated preferences.
	backend.mu.Lock()
	backend.failPrefsErr = nil
	backend.prefs.FontSize = 18
	backend.prefs.Revision = 5
	backend.mu.Unlock()

	if err := tester.Click("Retry Hub connection"); err != nil {
		t.Fatalf("Click Retry Hub connection failed: %v", err)
	}
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.hostDisconnectedError() == nil && page.readingPreferences().FontSize == 18
	})
	tester.Frame()
	if tester.HasText("与本地 Hub 的连接已断开") {
		t.Fatal("disconnected banner should clear after successful retry")
	}

	// 4. Abrupt host shutdown surfaces non-fatal disconnected banner and retains last-known-good state.
	serveCancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve returned %v, want nil", err)
	}
	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.hostDisconnectedError() != nil
	})
	tester.Frame()
	if !tester.HasText("与本地 Hub 的连接已断开") {
		t.Fatal("expected disconnected banner after host loss")
	}
	if got := page.readingPreferences(); got.Theme != "dark" || got.FontSize != 18 {
		t.Fatalf("last-known-good preferences lost after host shutdown: %+v", got)
	}
	if len(page.connections.entries) != 1 || page.connections.entries[0].Name != "LKG Provider" {
		t.Fatalf("last-known-good connections lost after host shutdown: %+v", page.connections.entries)
	}
}

func TestEmbeddedPagePreservesLiveOptionalServiceReads(t *testing.T) {
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{
		OpenStores:    bootstrap.LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "private"),
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	service := app.Service
	page := NewNativePage(service)
	if page.hostingMode() != desktopHostingEmbedded || page.isHosted() {
		t.Fatalf("hostingMode = %v, want desktopHostingEmbedded", page.hostingMode())
	}

	dark := "dark"
	if _, err := service.Preferences.Update(t.Context(), hub.PreferenceUpdate{
		ExpectedRevision: service.Preferences.Snapshot().Revision,
		Theme:            &dark,
	}); err != nil {
		t.Fatal(err)
	}
	if got := page.readingPreferences().Theme; got != "dark" {
		t.Fatalf("embedded readingPreferences().Theme = %q, want dark immediately", got)
	}
}

func TestHostedPresentationConcurrentAPIReadWriteRaceFree(t *testing.T) {
	backend := &countingPresentationBackend{
		prefs: hub.Preferences{Revision: 1, Theme: "light", FontSize: 14},
	}
	client := &desktopapi.Client{
		Operations:        countingOps{b: backend},
		Preferences:       countingPrefs{b: backend},
		Connections:       countingConns{b: backend},
		WorkspaceFeatures: countingWorkspaceFeatures{b: backend},
		Turns:             countingTurns{b: backend},
	}
	page := newClientPage(nil, client)
	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); page.Build(c) }, 1240, 850)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = page.api().Preferences().Snapshot()
					_ = page.api().Connections().Snapshot()
					_ = page.api().WorkspaceFeatures().Snapshot()
					_ = page.api().Turns().AnyActive()
				}
			}
		}()
	}

	for rev := uint64(2); rev <= 25; rev++ {
		page.acceptPresentationPreferences(hub.Preferences{Revision: rev, Theme: "dark", FontSize: 16})
		page.acceptPresentationConnections([]hub.ModelConnection{{ID: "c1", Revision: rev, Name: "Conn"}})
		page.refreshPresentation()
		tester.Frame()
	}
	close(stop)
	wg.Wait()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing
	})
}

func TestHostedPresentationStaleRefreshDoesNotOverwriteNewerWrite(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var firstRead atomic.Bool
	backend := &countingPresentationBackend{
		prefs: hub.Preferences{Revision: 10, Theme: "light", FontSize: 14},
	}
	backend.beforePrefsRead = func() {
		if firstRead.CompareAndSwap(false, true) {
			entered <- struct{}{}
			<-release
		}
	}
	client := &desktopapi.Client{
		Operations:  countingOps{b: backend},
		Preferences: countingPrefs{b: backend},
		Connections: countingConns{b: backend},
		Turns:       countingTurns{b: backend},
	}
	page := newClientPage(nil, client)
	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); page.Build(c) }, 1240, 850)

	// Start Refresh A while backend still holds rev 10 (FontSize: 14).
	page.refreshPresentation()
	<-entered

	// Commit newer rev 11 (FontSize: 18) locally and on backend before Refresh A finishes.
	backend.mu.Lock()
	backend.prefs = hub.Preferences{Revision: 11, Theme: "dark", FontSize: 18}
	backend.mu.Unlock()
	page.acceptPresentationPreferences(hub.Preferences{Revision: 11, Theme: "dark", FontSize: 18})

	// Release Refresh A; verify stale rev 10 never overwrites rev 11 and follow-up refresh settles on rev 11.
	close(release)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if got := page.readingPreferences(); got.Revision < 11 || got.FontSize != 18 {
			t.Fatalf("stale refresh overwrote newer committed write: %+v", got)
		}
		if !page.presentation.refreshing && page.presentationSnapshot().loaded {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := page.readingPreferences(); got.Revision != 11 || got.FontSize != 18 || got.Theme != "dark" {
		t.Fatalf("final preferences = %+v, want rev 11 dark/18", got)
	}
}

func TestHostedPresentationMidRefreshTransportErrorDoesNotPublishZeroedSnapshot(t *testing.T) {
	prevTimeout := presentationRefreshTimeout
	presentationRefreshTimeout = 10 * time.Second
	t.Cleanup(func() { presentationRefreshTimeout = prevTimeout })

	root, err := os.MkdirTemp("/tmp", "alva-pres-b3-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	sock := filepath.Join(root, "hub.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}

	var stallRuntime atomic.Bool
	runtimeStalled := make(chan struct{}, 1)
	releaseStall := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(releaseStall) }) }
	t.Cleanup(unblock)

	backend := &countingPresentationBackend{
		prefs:        hub.Preferences{Revision: 2, Theme: "dark", FontSize: 16},
		runtimeCount: 5,
		beforeRuntimeCall: func() {
			if stallRuntime.Load() {
				select {
				case runtimeStalled <- struct{}{}:
				default:
				}
				<-releaseStall
			}
		},
	}

	serveCtx, serveCancel := context.WithCancel(t.Context())
	defer serveCancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- desktopapi.Serve(serveCtx, ln, func(context.Context, []byte) (*desktopapi.Owner, error) {
			return &desktopapi.Owner{
				Client: &desktopapi.Client{
					Operations:  countingOps{b: backend},
					Preferences: countingPrefs{b: backend},
					Connections: countingConns{b: backend},
					Turns:       countingTurns{b: backend},
				},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { return nil },
			}, nil
		})
	}()

	connectCtx, connectCancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer connectCancel()
	lease, err := desktopapi.Connect(connectCtx, sock, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	lease.Client.SetLostHandler(func(error) {
		// Immediately issue a healthy RPC to clear Client.TransportError() to nil
		// while errSeq remains incremented (reproducing Codex B3).
		_, _ = lease.Client.Preferences.Read(connectCtx)
	})
	defer func() {
		unblock()
		_, _ = lease.Close(context.Background())
		<-serveDone
	}()

	prev, err := fetchPresentationSnapshot(connectCtx, portsFor(nil, lease.Client), lease.Client, nil, "", hub.Detail{}, false)
	if err != nil || prev.runtimeCount != 5 {
		t.Fatalf("initial fetch = (%+v, %v), want runtimeCount=5", prev, err)
	}

	// RuntimeCount stalls past defaultNoContextTimeout (5s) -> returns 0 and
	// invokes lost handler, which immediately clears TransportError() via a
	// healthy Preferences.Read. fetchPresentationSnapshot must still detect the
	// errSeq bump and refuse to publish runtimeCount=0.
	stallRuntime.Store(true)
	refreshDone := make(chan struct {
		snap *presentationSnapshot
		err  error
	}, 1)
	go func() {
		snap, ferr := fetchPresentationSnapshot(connectCtx, portsFor(nil, lease.Client), lease.Client, prev, "", hub.Detail{}, false)
		refreshDone <- struct {
			snap *presentationSnapshot
			err  error
		}{snap: snap, err: ferr}
	}()
	<-runtimeStalled

	res := <-refreshDone
	unblock()
	stallRuntime.Store(false)
	if res.err == nil {
		t.Fatal("expected error when RuntimeCount stalled mid-refresh even after TransportError cleared")
	}
	if res.snap.runtimeCount != 5 {
		t.Fatalf("mid-refresh failure corrupted snapshot runtimeCount=%d, want 5", res.snap.runtimeCount)
	}
}

func TestHostedWindowQuitAndRestartGuardCachedAndFailClosed(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "alva-pres-b4-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	sock := filepath.Join(root, "hub.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}

	backend := &countingPresentationBackend{
		prefs:     hub.Preferences{Revision: 1, KeepTerminals: false, SkipWorkspaceRestore: false},
		anyActive: false,
	}
	serveCtx, serveCancel := context.WithCancel(t.Context())
	defer serveCancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- desktopapi.Serve(serveCtx, ln, func(context.Context, []byte) (*desktopapi.Owner, error) {
			return &desktopapi.Owner{
				Client: &desktopapi.Client{
					Operations:  countingOps{b: backend},
					Preferences: countingPrefs{b: backend},
					Connections: countingConns{b: backend},
					Turns:       countingTurns{b: backend},
				},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { return nil },
			}, nil
		})
	}()

	connectCtx, connectCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer connectCancel()
	lease, err := desktopapi.Connect(connectCtx, sock, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		clearPresentationSeed(lease.Client)
		_, _ = lease.Close(context.Background())
	})

	page := newClientPage(nil, lease.Client)
	m := &nativeWindows{client: lease.Client, pages: map[*NativePage]struct{}{page: {}}}
	page.resourceWindows = m
	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); page.Build(c) }, 1240, 850)

	// 1. Prime healthy snapshot with no active turns -> lifecycle checks make ZERO RPCs.
	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.presentationSnapshot().loaded
	})
	before := backend.calls.Load()
	if m.background() || m.shouldGuardQuit() || m.activeCloseProblem(page) != "" {
		t.Fatal("healthy idle hosted state should not guard quit/close")
	}
	if got := backend.calls.Load() - before; got != 0 {
		t.Fatalf("nativeWindows lifecycle checks made %d synchronous RPCs, want 0", got)
	}

	// 2. Active turn reflected via async snapshot -> guards quit, close, and restart with ZERO RPCs.
	backend.mu.Lock()
	backend.anyActive = true
	backend.mu.Unlock()
	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.presentationSnapshot().anyActive
	})
	var restartCalls atomic.Int32
	page.features.restartHost = func(context.Context) error {
		restartCalls.Add(1)
		return nil
	}
	before = backend.calls.Load()
	if !m.shouldGuardQuit() || m.activeCloseProblem(page) == "" {
		t.Fatal("expected quit/close guard when cached snapshot reports active Turn")
	}
	page.restartWorkspaceHost()
	if restartCalls.Load() != 0 || page.features.problem == "" {
		t.Fatal("expected restartWorkspaceHost refusal when cached snapshot reports active Turn")
	}
	if got := backend.calls.Load() - before; got != 0 {
		t.Fatalf("active-turn guard checks made %d synchronous RPCs, want 0", got)
	}

	// 3. Clear active turn, then kill the host -> transport error must FAIL CLOSED on quit/close/restart.
	backend.mu.Lock()
	backend.anyActive = false
	backend.mu.Unlock()
	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && !page.presentationSnapshot().anyActive
	})
	serveCancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve error = %v, want nil", err)
	}
	page.poll()
	waitForPresentationCondition(t, tester, page, func() bool {
		return !page.presentation.refreshing && page.hostDisconnectedError() != nil
	})
	page.features.problem = ""
	if !m.shouldGuardQuit() {
		t.Fatal("shouldGuardQuit must fail CLOSED on hosted transport error when not retaining")
	}
	if reason := m.activeCloseProblem(page); reason == "" {
		t.Fatal("activeCloseProblem must fail CLOSED on hosted transport error when not retaining")
	}
	page.restartWorkspaceHost()
	if restartCalls.Load() != 0 || page.features.problem == "" {
		t.Fatal("restartWorkspaceHost must fail CLOSED on hosted transport error")
	}
}

func TestHostedPresentationRefreshStopsOnCallCtxDeadline(t *testing.T) {
	prevTimeout := presentationRefreshTimeout
	presentationRefreshTimeout = 60 * time.Millisecond
	t.Cleanup(func() { presentationRefreshTimeout = prevTimeout })

	targets := make([]hub.Target, 25)
	for i := range targets {
		targets[i] = hub.Target{
			EngineID:      "alva",
			ProviderID:    "openai_responses",
			AccountSource: "connection:c1",
			BillingRoute:  "connection:c1",
			ModelID:       fmt.Sprintf("m-%d", i),
		}
	}
	backend := &countingPresentationBackend{
		delay:   20 * time.Millisecond,
		prefs:   hub.Preferences{Revision: 1, Theme: "dark"},
		targets: targets,
	}
	client := &desktopapi.Client{
		Operations:  countingOps{b: backend},
		Preferences: countingPrefs{b: backend},
		Connections: countingConns{b: backend},
		Turns:       countingTurns{b: backend},
	}
	prev := &presentationSnapshot{loaded: true, preferences: hub.Preferences{Revision: 1, Theme: "light", FontSize: 15}}

	start := time.Now()
	got, err := fetchPresentationSnapshot(t.Context(), portsFor(nil, client), client, prev, "", hub.Detail{}, false)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("fetchPresentationSnapshot error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 600*time.Millisecond {
		t.Fatalf("fetchPresentationSnapshot ignored deadline and ran for %v", elapsed)
	}
	if got != prev || got.preferences.FontSize != 15 {
		t.Fatalf("timed-out refresh did not preserve prev snapshot: %+v", got)
	}
	if n := backend.modelPrefCalls.Load(); n >= int64(len(targets)) {
		t.Fatalf("expected deadline to stop ModelPreference loop early, got %d/%d calls", n, len(targets))
	}
}

type measuredPresentation struct {
	desktopapi.PresentationPort
	reads atomic.Int32
}

func (p *measuredPresentation) Read(ctx context.Context, q desktopapi.PresentationQuery) (desktopapi.PresentationData, error) {
	p.reads.Add(1)
	return desktopapi.PresentationData{Preferences: hub.DefaultPreferences(), SelectedID: q.Session}, ctx.Err()
}
func TestPresentationIdleTicksAndInvalidation(t *testing.T) {
	batches := &measuredPresentation{}
	client := &desktopapi.Client{Operations: countingOps{b: &countingPresentationBackend{}}, Presentation: batches}
	defer clearPresentationSeed(client)
	page := newClientPage(nil, client)
	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); page.Build(c) }, 1240, 850)
	read := func() {
		page.pollPresentation()
		waitForPresentationCondition(t, tester, page, func() bool { return !page.presentation.refreshing && page.presentationSnapshot().loaded })
	}
	read()
	for range 19 {
		page.pollPresentation()
	}
	if page.presentation.refreshing || batches.reads.Load() != 1 {
		t.Fatal("idle ticks requested a new batch", batches.reads.Load())
	}
	page.presentation.nextCheck = time.Time{}
	read()
	page.selected = "different"
	read()
	if batches.reads.Load() != 3 {
		t.Fatal("reconciliation or selection refresh missing", batches.reads.Load())
	}
}

func TestPresentationRetryRecovery(t *testing.T) {
	source := &measuredPresentation{}
	failure := errors.New("spawn failed")
	var attempts atomic.Int32
	client := &desktopapi.Client{Operations: countingOps{b: &countingPresentationBackend{}}, Presentation: source, Reconnect: func(context.Context) error {
		if attempts.Add(1) == 1 {
			return failure
		}
		return nil
	}}
	defer clearPresentationSeed(client)
	page := newClientPage(nil, client)
	page.presentation.disconnectedErr = net.ErrClosed
	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); page.Build(c) }, 1240, 850)
	for i := 1; i <= 2; i++ {
		tester.Frame()
		if err := tester.Click("Retry Hub connection"); err != nil {
			t.Fatal(err)
		}
		waitForPresentationCondition(t, tester, page, func() bool { return !page.presentation.refreshing && attempts.Load() == int32(i) })
		if i == 1 && !errors.Is(page.hostDisconnectedError(), failure) {
			t.Fatal("lost spawn failure", page.hostDisconnectedError())
		}
	}
	if page.hostDisconnectedError() != nil || !page.presentationSnapshot().loaded {
		t.Fatal("did not recover")
	}
}

type recoveringPresentation struct {
	measuredPresentation
	watching chan struct{}
	attempts atomic.Int32
}

func (p *recoveringPresentation) Watch(ctx context.Context, changed func()) error {
	if p.attempts.Add(1) == 1 {
		return net.ErrClosed
	}
	changed()
	close(p.watching)
	<-ctx.Done()
	return ctx.Err()
}

func TestPresentationWatchResubscribes(t *testing.T) {
	source := &recoveringPresentation{watching: make(chan struct{})}
	client := &desktopapi.Client{Presentation: source}
	defer clearPresentationSeed(client)
	defer watchPresentation(client)()
	select {
	case <-source.watching:
	case <-time.After(4 * time.Second):
		t.Fatal("watch did not restart")
	}
	presentationSeedsMu.RLock()
	changes := presentationSeeds[client].changes
	presentationSeedsMu.RUnlock()
	if changes < 2 {
		t.Fatal("missing invalidations", changes)
	}
}
