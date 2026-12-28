//go:build desktop

package hubdesktop

import (
	"context"

	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuincySx/Alva/apps/gateway"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// desktopHostingMode distinguishes an embedded in-process HubService from a
// window attached to a managed/remote desktopapi.Client.
type desktopHostingMode uint8

const (
	desktopHostingEmbedded desktopHostingMode = iota
	desktopHostingHosted
)

var (
	presentationRefreshTimeout = 4 * time.Second
)

type cachedConnectionTest struct {
	test     hub.ConnectionTest
	revision uint64
}

// presentationSnapshot is an immutable client-side snapshot of read-only Hub
// presentation state rendered during NativePage.Build(). Hosted windows read
// strictly from this snapshot on the UI thread and refresh it asynchronously.
type presentationSnapshot struct {
	loaded              bool
	preferences         hub.Preferences
	connections         []hub.ModelConnection
	connectionsGen      uint64
	targets             []hub.Target
	newTaskRoute        product.NewTaskRoute
	firstTargets        map[string]hub.Target
	runtimeCount        int
	hasWorktrees        bool
	changesRecording    bool
	automationsError    bool
	localEngines        product.LocalEnginesView
	localTargets        []hub.Target
	workspaceFeatures   product.WorkspaceFeaturesView
	gateway             gateway.LocalSnapshot
	engines             map[string]engine.Description
	anyActive           bool
	modelPrefs          map[string]hub.ModelPreference
	lastTests           map[string]cachedConnectionTest
	selectedID          string
	draftAttachments    []product.DraftAttachment
	draftReferences     []product.DraftWorkspaceReference
	compactionPending   bool
	compactionSupported bool
}

type presentationState struct {
	snapshot        atomic.Pointer[presentationSnapshot]
	mutationEpoch   atomic.Uint64
	nextCheck       time.Time
	seen            uint64
	query           desktopapi.PresentationQuery
	refreshing      bool
	pending         bool
	afterRefresh    []func()
	disconnectedErr error
}

type presentationSeedEntry struct {
	snapshot *presentationSnapshot
	epoch    uint64
	changes  uint64
}

var (
	presentationSeedsMu sync.RWMutex
	presentationSeeds   = map[*desktopapi.Client]presentationSeedEntry{}
)

func seedPresentation(client *desktopapi.Client, snap *presentationSnapshot) {
	if client == nil || snap == nil {
		return
	}
	presentationSeedsMu.Lock()
	entry := presentationSeeds[client]
	entry.snapshot = snap
	presentationSeeds[client] = entry
	presentationSeedsMu.Unlock()
}

func seedPresentationMutation(client *desktopapi.Client, snap *presentationSnapshot) {
	if client == nil || snap == nil {
		return
	}
	presentationSeedsMu.Lock()
	entry := presentationSeeds[client]
	entry.snapshot = snap
	entry.epoch++
	entry.changes++
	presentationSeeds[client] = entry
	presentationSeedsMu.Unlock()
}

func seedPresentationRefresh(client *desktopapi.Client, expectedEpoch uint64, snap *presentationSnapshot) bool {
	if client == nil || snap == nil {
		return false
	}
	presentationSeedsMu.Lock()
	defer presentationSeedsMu.Unlock()
	entry := presentationSeeds[client]
	if entry.epoch != expectedEpoch {
		return false
	}
	entry.snapshot = snap
	presentationSeeds[client] = entry
	return true
}

func presentationSeedEpoch(client *desktopapi.Client) uint64 {
	if client == nil {
		return 0
	}
	presentationSeedsMu.RLock()
	epoch := presentationSeeds[client].epoch
	presentationSeedsMu.RUnlock()
	return epoch
}

func seededPresentation(client *desktopapi.Client) *presentationSnapshot {
	if client == nil {
		return nil
	}
	presentationSeedsMu.RLock()
	snap := presentationSeeds[client].snapshot
	presentationSeedsMu.RUnlock()
	return snap
}

func clearPresentationSeed(client *desktopapi.Client) {
	if client == nil {
		return
	}
	presentationSeedsMu.Lock()
	delete(presentationSeeds, client)
	presentationSeedsMu.Unlock()
}

// isRemoteClient reports whether c talks across IPC (or a non-HubService test
// stub) rather than wrapping an in-process *product.HubService via desktopapi.Local.
func isRemoteClient(c *desktopapi.Client) bool {
	if c == nil {
		return false
	}
	if c.Path() == link.Unix {
		return true
	}
	_, inProcess := c.Operations.(*product.HubService)
	return !inProcess
}

func cloneModelConnections(entries []hub.ModelConnection) []hub.ModelConnection {
	if entries == nil {
		return nil
	}
	out := make([]hub.ModelConnection, len(entries))
	for i, entry := range entries {
		out[i] = entry.Clone()
	}
	return out
}

func initialPresentationSnapshot(client *desktopapi.Client) *presentationSnapshot {
	if seeded := seededPresentation(client); seeded != nil {
		return seeded
	}
	snap := &presentationSnapshot{
		preferences: hub.DefaultPreferences(),
	}
	if client != nil {
		snap.targets = slices.Clone(client.CurrentDescription().Targets)
		snap.newTaskRoute = deriveNewTaskRoute(client.CurrentDescription(), snap.preferences, snap.targets)
	}
	return snap
}

func deriveNewTaskRoute(desc desktopapi.Description, prefs hub.Preferences, targets []hub.Target) product.NewTaskRoute {
	if !hub.IsUnconfiguredTarget(desc.DefaultTarget) {
		return product.NewTaskRoute{Target: desc.DefaultTarget, Source: product.NewTaskRouteLaunch}
	}
	if saved := prefs.DefaultModel; !saved.IsZero() && (desc.LaunchEngine == "" || saved.EngineID == desc.LaunchEngine) {
		candidate := saved.Target()
		for _, route := range targets {
			if product.ValidateConfiguredTarget(candidate, []hub.Target{route}) == nil {
				return product.NewTaskRoute{Target: route, Source: product.NewTaskRouteDefault}
			}
		}
		return product.NewTaskRoute{Target: candidate, Source: product.NewTaskRouteDefault, Unavailable: true}
	}
	if target, ok := firstTargetFromSlice(targets, desc.LaunchEngine); ok {
		return product.NewTaskRoute{Target: target, Source: product.NewTaskRouteAutomatic}
	}
	return product.NewTaskRoute{Target: hub.UnconfiguredTarget(), Source: product.NewTaskRouteNone}
}

func firstTargetFromSlice(targets []hub.Target, engineID string) (hub.Target, bool) {
	for _, target := range targets {
		if target.Validate() != nil || hub.IsUnconfiguredTarget(target) || engineID != "" && target.EngineID != engineID {
			continue
		}
		return target, true
	}
	return hub.Target{}, false
}

func (p *NativePage) hostingMode() desktopHostingMode {
	if p.hosting == desktopHostingHosted || p.client != nil {
		return desktopHostingHosted
	}
	return desktopHostingEmbedded
}

func (p *NativePage) isHosted() bool {
	return p.hostingMode() == desktopHostingHosted
}

func (p *NativePage) presentationSnapshot() *presentationSnapshot {
	if snap := p.presentation.snapshot.Load(); snap != nil {
		return snap
	}
	init := initialPresentationSnapshot(p.client)
	if p.presentation.snapshot.CompareAndSwap(nil, init) {
		return init
	}
	return p.presentation.snapshot.Load()
}

func (p *NativePage) hostDisconnectedError() error {
	if !p.isHosted() {
		return nil
	}
	if p.presentation.disconnectedErr != nil {
		return p.presentation.disconnectedErr
	}
	if p.client != nil {
		return p.client.TransportError()
	}
	return nil
}

// acceptPresentationPreferences publishes a newly committed Preferences value
// immediately into the immutable presentation snapshot without an extra RPC.
func (p *NativePage) acceptPresentationPreferences(value hub.Preferences) {
	if !p.isHosted() {
		return
	}
	p.presentation.mutationEpoch.Add(1)
	prev := p.presentationSnapshot()
	next := *prev
	next.preferences = value
	if p.client != nil {
		next.newTaskRoute = deriveNewTaskRoute(p.client.CurrentDescription(), next.preferences, next.targets)
	}
	p.presentation.snapshot.Swap(&next)
	seedPresentationMutation(p.client, &next)
}

// acceptPresentationConnections publishes a newly read connections slice
// immediately into the immutable presentation snapshot.
func (p *NativePage) acceptPresentationConnections(entries []hub.ModelConnection) {
	if !p.isHosted() {
		return
	}
	p.presentation.mutationEpoch.Add(1)
	prev := p.presentationSnapshot()
	next := *prev
	next.connections = cloneModelConnections(entries)
	next.connectionsGen++
	p.presentation.snapshot.Swap(&next)
	seedPresentationMutation(p.client, &next)
}

// One invalidation stream per desktop lease, shared across windows.
func watchPresentation(c *desktopapi.Client) func() {
	if c.Presentation == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		changed := func() {
			presentationSeedsMu.Lock()
			e := presentationSeeds[c]
			e.changes++
			presentationSeeds[c] = e
			presentationSeedsMu.Unlock()
		}
		for ctx.Err() == nil {
			_ = c.Presentation.Watch(ctx, changed)
			if ctx.Err() != nil {
				return
			}
			changed()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (p *NativePage) pollPresentation() {
	if !p.isHosted() || p.client == nil {
		return
	}
	// In-process test adapters and partial services may lack the batch port.
	if p.client.Presentation == nil {
		p.refreshPresentation()
		return
	}
	presentationSeedsMu.RLock()
	changes := presentationSeeds[p.client].changes
	presentationSeedsMu.RUnlock()
	state := &p.presentation
	q := desktopapi.PresentationQuery{Session: p.selected, Branch: p.detail.Session.ActiveBranchID, References: len(p.workspaceReferences[p.selected]) > 0}
	now := time.Now()
	if state.query == q && state.seen == changes && now.Before(state.nextCheck) {
		return
	}
	state.query, state.seen, state.nextCheck = q, changes, now.Add(5*time.Second)
	p.refreshPresentation()
}

// refreshPresentation schedules one coalesced asynchronous refresh of the
// immutable client presentation snapshot. Transient errors preserve the
// last-known-good snapshot and surface disconnected status without quitting.
func (p *NativePage) refreshPresentation() { p.requestPresentation(false) }
func (p *NativePage) retryPresentation()   { p.requestPresentation(true) }
func (p *NativePage) requestPresentation(retry bool) {
	if !p.isHosted() || p.client == nil || p.ctx.Err() != nil {
		return
	}
	if p.presentation.refreshing {
		p.presentation.pending = true
		return
	}
	p.presentation.refreshing = true
	// Only complete writes that preceded this read. A write during the
	// request will schedule a fresh read and must wait for that snapshot.
	after := p.presentation.afterRefresh
	p.presentation.afterRefresh = nil
	startEpoch := p.presentation.mutationEpoch.Load()
	startSeedEpoch := presentationSeedEpoch(p.client)
	prev := p.presentationSnapshot()
	client := p.client
	raw := p.rawAPI()
	selectedID := p.selected
	detail := p.detail
	hasRefs := len(p.workspaceReferences[selectedID]) > 0
	ctx := p.ctx
	go func() {
		var err error
		var next *presentationSnapshot
		if retry && client.Reconnect != nil {
			err = client.Reconnect(ctx)
		}
		if err == nil {
			next, err = fetchPresentationSnapshot(ctx, raw, client, prev, selectedID, detail, hasRefs)
		}
		p.dispatch(func() {
			p.presentation.refreshing = false
			if err != nil {
				// Keep the last-known-good snapshot intact; never zero out UI state.
				p.presentation.disconnectedErr = err
			} else if p.presentation.mutationEpoch.Load() != startEpoch || presentationSeedEpoch(client) != startSeedEpoch {
				// A newer committed write landed while this refresh was in flight:
				// discard stale data and schedule a fresh refresh.
				p.presentation.pending = true
				p.presentation.afterRefresh = append(after, p.presentation.afterRefresh...)
				after = nil
			} else {
				p.presentation.disconnectedErr = nil
				p.presentation.snapshot.Swap(next)
				p.targets = slices.Clone(next.targets)
				seedPresentationRefresh(client, startSeedEpoch, next)
				p.observeUIPlugins()
				p.observePreferences()
				p.observeConnections()
				p.observeGateway()
			}
			for _, finish := range after {
				finish()
			}
			if p.presentation.pending && p.ctx.Err() == nil {
				p.presentation.pending = false
				p.refreshPresentation()
			}
		})
	}()
}

func primePresentationSnapshot(ctx context.Context, client *desktopapi.Client) {
	if client == nil {
		return
	}
	primeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	startSeedEpoch := presentationSeedEpoch(client)
	base := initialPresentationSnapshot(client)
	ready := make(chan *presentationSnapshot, 1)
	go func() {
		next, err := fetchPresentationSnapshot(primeCtx, portsFor(nil, client), client, base, "", hub.Detail{}, false)
		if err != nil {
			next = nil
		}
		ready <- next
	}()
	select {
	case next := <-ready:
		if next != nil && primeCtx.Err() == nil {
			seedPresentationRefresh(client, startSeedEpoch, next)
		}
	case <-primeCtx.Done():
	}
}

func fetchPresentationSnapshot(
	ctx context.Context,
	_ servicePorts,
	client *desktopapi.Client,
	prev *presentationSnapshot,
	selectedID string,
	detail hub.Detail,
	hasRefs bool,
) (*presentationSnapshot, error) {
	if prev == nil {
		prev = initialPresentationSnapshot(client)
	}
	timeout := presentationRefreshTimeout
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	branch, _ := product.ActiveBranch(detail)
	query := desktopapi.PresentationQuery{Session: selectedID, Branch: branch.ID, Engine: branch.Target.EngineID, References: hasRefs}
	source := client.Presentation
	if source == nil {
		source = desktopapi.PresentationSource(client)
	}
	data, err := source.Read(callCtx, query)
	if err != nil {
		return prev, err
	}
	if err = callCtx.Err(); err != nil {
		return prev, err
	}
	next := *prev
	next.preferences = data.Preferences

	next.targets = data.Targets
	next.newTaskRoute = data.NewTaskRoute
	next.firstTargets = data.FirstTargets
	next.runtimeCount = data.RuntimeCount
	next.hasWorktrees = data.HasWorktrees
	next.changesRecording = data.ChangesRecording
	next.automationsError = data.AutomationsError
	next.localEngines = data.LocalEngines
	next.localTargets = data.LocalTargets
	next.workspaceFeatures = data.WorkspaceFeatures
	next.gateway = data.Gateway
	next.engines = data.Engines
	next.anyActive = data.AnyActive
	next.modelPrefs = data.ModelPrefs
	next.selectedID = data.SelectedID
	next.draftAttachments = data.DraftAttachments
	next.draftReferences = data.DraftReferences
	next.compactionPending = data.CompactionPending
	next.compactionSupported = data.CompactionSupported

	next.connections = cloneModelConnections(data.Connections)
	next.connectionsGen++
	next.lastTests = make(map[string]cachedConnectionTest, len(data.LastTests))
	for k, t := range data.LastTests {
		next.lastTests[k] = cachedConnectionTest{test: t.Test, revision: t.Revision}
	}
	next.loaded = true
	return &next, nil
}

func (p *NativePage) buildHostDisconnectedStatus(c *ui.Context) {
	err := p.hostDisconnectedError()
	if !p.isHosted() || err == nil {
		return
	}
	ui.Row(c.Key("host-disconnected-status")).Label("Hub connection status").FillWidth().
		Padding(theme.Space2, theme.Space4).Gap(theme.Space2).AlignItems(ui.Center).
		Background(workspacePalette(c).dangerBg).Children(func() {
		status := ui.Text(c, "与本地 Hub 的连接已断开").Role(ui.RoleStatus).
			TextColor(c.Theme().Danger).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).
			Grow(1).MinWidth(0).Wrap()
		kit.Tooltip(c, status, err.Error())
		workspaceRetry(c, "host-reconnect-retry", "重试", p.presentation.refreshing, p.retryPresentation).
			Label("Retry Hub connection")
	})
}

// Cached port adapters keep NativePage.Build() and hosted window lifecycle
// checks free of synchronous remote IPC while forwarding all mutating and
// async context-bearing calls straight to the underlying desktopapi client.

type cachedOperations struct {
	desktopapi.Operations
	snapshot *presentationSnapshot
}

func (c cachedOperations) AvailableTargets() []hub.Target {
	return slices.Clone(c.snapshot.targets)
}

func (c cachedOperations) ValidateTarget(target hub.Target) error {
	return product.ValidateConfiguredTarget(target, c.snapshot.targets)
}

func (c cachedOperations) NewTaskRoute() product.NewTaskRoute {
	return c.snapshot.newTaskRoute
}

func (c cachedOperations) FirstAvailableTarget(engineID string) (hub.Target, bool) {
	if target, ok := c.snapshot.firstTargets[engineID]; ok {
		return target, true
	}
	return firstTargetFromSlice(c.snapshot.targets, engineID)
}

func (c cachedOperations) RuntimeCount() int {
	return c.snapshot.runtimeCount
}

func (c cachedOperations) HasWorktrees() bool {
	return c.snapshot.hasWorktrees
}

func (c cachedOperations) DraftAttachments(id string) []product.DraftAttachment {
	if id == c.snapshot.selectedID {
		return slices.Clone(c.snapshot.draftAttachments)
	}
	return nil
}

func (c cachedOperations) DraftWorkspaceReferences(id string) []product.DraftWorkspaceReference {
	if id == c.snapshot.selectedID {
		return slices.Clone(c.snapshot.draftReferences)
	}
	return nil
}

func (c cachedOperations) ContextCompactionPending(id string) bool {
	if id == c.snapshot.selectedID {
		return c.snapshot.compactionPending
	}
	return false
}

func (c cachedOperations) ContextCompactionSupported(detail hub.Detail) bool {
	if detail.Session.ID != "" && detail.Session.ID == c.snapshot.selectedID {
		return c.snapshot.compactionSupported
	}
	return false
}

type cachedPreferencesPort struct {
	desktopapi.PreferencesPort
	snapshot *presentationSnapshot
}

func (c cachedPreferencesPort) Snapshot() hub.Preferences {
	return c.snapshot.preferences
}

type cachedConnectionsPort struct {
	desktopapi.ConnectionsPort
	snapshot *presentationSnapshot
}

func (c cachedConnectionsPort) Snapshot() []hub.ModelConnection {
	return cloneModelConnections(c.snapshot.connections)
}

func (c cachedConnectionsPort) SnapshotAfter(generation uint64) ([]hub.ModelConnection, uint64) {
	if generation != 0 && generation == c.snapshot.connectionsGen {
		return nil, generation
	}
	return cloneModelConnections(c.snapshot.connections), c.snapshot.connectionsGen
}

func (c cachedConnectionsPort) ModelPreference(target hub.Target) hub.ModelPreference {
	return c.snapshot.modelPrefs[hub.RouteKey(target)]
}

func (c cachedConnectionsPort) LastTest(id string) (hub.ConnectionTest, uint64, bool) {
	item, ok := c.snapshot.lastTests[id]
	return item.test, item.revision, ok
}

type cachedLocalEnginesPort struct {
	desktopapi.LocalEnginesPort
	snapshot *presentationSnapshot
}

func (c cachedLocalEnginesPort) Snapshot() product.LocalEnginesView {
	return c.snapshot.localEngines
}

func (c cachedLocalEnginesPort) Targets() []hub.Target {
	return slices.Clone(c.snapshot.localTargets)
}

func (c cachedLocalEnginesPort) EngineName(id string) string {
	return hub.LocalEngineName(id)
}

type cachedWorkspaceFeaturesPort struct {
	desktopapi.WorkspaceFeaturesPort
	snapshot *presentationSnapshot
}

func (c cachedWorkspaceFeaturesPort) Snapshot() product.WorkspaceFeaturesView {
	return c.snapshot.workspaceFeatures
}

type cachedChangesPort struct {
	desktopapi.ChangesPort
	snapshot *presentationSnapshot
}

func (c cachedChangesPort) Recording() bool {
	return c.snapshot.changesRecording
}

type cachedAutomationsPort struct {
	desktopapi.AutomationsPort
	snapshot *presentationSnapshot
}

func (c cachedAutomationsPort) HasError() bool {
	return c.snapshot.automationsError
}

type cachedGatewayPort struct {
	desktopapi.GatewayPort
	snapshot *presentationSnapshot
}

func (c cachedGatewayPort) Snapshot() gateway.LocalSnapshot {
	return c.snapshot.gateway
}

type cachedTurnsPort struct {
	desktopapi.TurnsPort
	snapshot *presentationSnapshot
	remote   bool
}

func (c cachedTurnsPort) Engine(id string) (engine.Description, bool) {
	desc, ok := c.snapshot.engines[id]
	return desc, ok
}

func (c cachedTurnsPort) AnyActive() bool {
	if c.remote {
		return c.snapshot.anyActive
	}
	return c.TurnsPort.AnyActive()
}
