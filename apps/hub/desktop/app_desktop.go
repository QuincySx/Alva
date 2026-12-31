//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"github.com/QuincySx/Alva/apps/debug"
	"github.com/QuincySx/Alva/apps/gateway"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"io"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/apps/ui/modules"
	"github.com/QuincySx/Alva/extension/interaction"
	"github.com/QuincySx/Alva/integration/engine"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

type NativePage struct {
	syntaxKey codeStyleCache
	syntax    *editor.Theme
	sessionViewState
	termDeck                 terminalDeck
	remote                   *terminalWorkspace
	remoteTasks              sync.WaitGroup
	returningFromTerminal    bool
	layout                   workspaceLayoutState
	layoutPersistence        workspaceLayoutPersistence
	navigation               workspaceNavigationState
	attention                workspaceAttentionState
	workspaces               workspaceDeveloperState
	workspacesHistoryList    ui.ListState
	settingsScope            workspaceSettingsScopeState
	projectMemory            *workspaceMemoryPane
	workspaceAutomationIndex workspaceAutomationIndexState
	runtimeStatus            workspaceRuntimeState
	diagnosticLog            *slog.Logger
	diagnosticFrame          func()
	diagnosticChanged        func()
	Service                  *product.HubService // embedded applications only
	client                   *desktopapi.Client
	hosting                  desktopHostingMode
	presentation             presentationState
	developer                developerPane
	preferences              preferencesPane
	connections              modelConnectionsPane
	goal                     workspaceGoalState
	search                   workspaceSearchState
	sessionOps               sessionOpsState
	thread                   workspaceThreadState
	pendingAround            uint64
	companions               workspaceCompanionState
	resources                workspaceResourcesState
	resourcePanels           workspacePanelDirectory
	voice                    workspaceVoiceState
	composer                 workspaceComposerState
	durableDrafts            workspaceDraftsState
	engineInteractions       workspaceEngineInteractionsState
	picker                   workspacePickerState
	composerSelections       map[string][]product.ComposerPreparation
	planModes                map[string]bool
	planLoaded               map[string]bool
	permissionPolicies       map[string]hub.PermissionPolicy
	pendingPermissions       map[string]pendingPermissionChoice
	homePermissionScope      string
	permissionDefault        permissionDefaultState
	security                 workspaceSecurityState
	pendingFirstSend         string
	pendingFirstPrompt       string
	pendingFirstSelections   []product.ComposerPreparation
	pendingFirstReferences   []product.DraftReferenceSelection
	pendingFirstFiles        []product.ComposerFileSelection
	pendingFirstDraft        workspaceDraftSubmission
	composerFiles            map[string][]product.ComposerFileSelection
	composerFileRecords      map[string]hub.ComposerFile
	composerPictures         composerPictureState
	mediaPreview             *composerMediaPreview
	draftPreviews            draftPreviewState
	composerFilePending      map[string][]workspaceComposerPendingFile
	workspaceFiles           map[string][]workspaceSelectedFile
	workspaceReferences      map[string][]product.DraftReferenceSelection
	referenceOwner           *workspaceReferenceOwner
	workspaceReturn          workspaceReturnState
	router                   workspaceRouter
	settingsFind             workspaceSettingsFind
	stopRequests             map[string]string
	stopRetry                map[string]bool
	model                    *view.Model
	chat                     *view.NativeView
	transcript               *product.TranscriptWindow
	transcriptRows           []view.Message
	transcriptBlocks         map[string]product.Block
	transcriptTools          map[string]transcriptTool
	transcriptSkipped        map[string]bool
	rawMarkdownRows          map[string]bool // Turn IDs whose savepoint was skipped
	turnScrubber             workspaceTurnScrubberState
	process                  workspaceProcessState
	toolBlocks               workspaceToolBlocks
	interactionCards         workspaceInteractionCards
	middlePluginRegistry
	uiPluginSettings               uiPluginSettings
	previewPlugins                 []RightPreviewPlugin
	transcriptMarkdown             *markdown.Options // the Message Stream's, shared with sub-agent conversations
	trace                          workspaceTraceState
	subagents                      workspaceSubagentsState
	splitChat                      workspaceSplitChatState
	workerNotes                    map[workerAddress]*workerNote
	notchHUD                       *notchHUD
	remoteSettings                 workspaceRemoteState
	addons                         workspaceAddonsState
	translate                      workspaceTranslateState
	modes                          workspaceModesState
	miniapp                        workspaceMiniappStageState
	sessions                       []hub.Session
	sessionQuery                   string
	sessionLoadedQuery             string
	sessionPage                    hub.SessionPage
	sessionCursor                  hub.SessionCursor
	sessionBack                    []hub.SessionCursor
	sessionLoading                 bool
	detail                         hub.Detail
	selected                       string
	drafts                         map[string]string
	title, workspace, problem      string
	busy, polling                  bool
	generation                     uint64
	window                         *mygo.Window
	openWindow                     func(string) error
	openResourceWindow             func(string, hub.WorkspaceTab) error
	resourceWindows                *nativeWindows
	dockParent                     *NativePage
	dockSide                       string
	dockReaders                    map[string]*NativePage
	dockCancel                     context.CancelFunc
	resourceWindowNumber           uint64
	returnResourceWindow           func()
	ctx                            context.Context
	list                           ui.ListState
	targets                        []hub.Target
	approvalSubmitting             map[string]bool
	approvalEpoch                  uint64
	gatewayCredentials             string
	gatewayGeneration              uint64
	gatewayStatus                  gateway.LocalSnapshot
	gatewayBusy                    bool
	questionSubmitting             map[string]bool
	questionEpoch                  uint64
	webReader                      workspaceBrowserState
	player                         localPlayback
	audioVoice                     func([]float32) audioVoice
	audioOutputError               func() error
	playerBusy, playerStopping     bool
	playerCancel                   context.CancelFunc
	playerToken                    uint64
	playerFrames                   int
	playerPosition, playerDuration int64
	playerSeek                     string
	settingsForm                   settingsFormState
	mcpNotice                      mcpApprovalNotice
	rules                          rulesPageState
	paneBusy                       bool
	inspectQuery                   string
	inspectExportChildren          bool
	inspectExportBusy              bool
	inspectURI                     string
	inspectCursor                  uint64
	inspectList                    ui.ListState
	updatesMu                      sync.Mutex
	updates                        []func()
	team                           hub.TeamDetail
	teamLead, teamWorker           string
	teamAdding                     bool
	workerName                     string
	workerQueueDrafts              map[workerAddress]workerQueueForm
	workerTarget                   int
	taskPage                       hub.WorkerTaskPage
	taskCursor                     uint64
	taskBack                       []uint64
	teamList                       ui.ListState
	workerList                     ui.ListState
	worktreeList                   ui.ListState
	turnChanges                    workspaceTurnChangesState
	git                            workspaceGitState
	features                       workspaceFeaturesPane
	data                           workspaceDataState
	shellJobList                   ui.ListState
	location                       workspaceLocationState
	workerQueueForm
}

type sessionViewState struct {
	endTeamReview               string
	approvals                   []security.ApprovalRequest
	approvalReadProblem         string
	approvalsCurrent            bool
	pane, configDraft           string
	aepDraft                    string
	commandDraft                string
	toolsDraft                  string
	questions                   []interaction.Question
	questionReadProblem         string
	questionsCurrent            bool
	questionID, questionText    string
	questionSelected            map[int]bool
	browserDraft                string
	handoffs                    *handoffDialog
	automation                  automationPane
	media                       MediaPane
	decoderFFmpeg, decoderProbe string
	settings                    hub.Settings
	sessionModelOptions         workspaceSessionModelOptionsState
	wait                        waitPane
	inspectBranch               string
	inspectLoadedQuery          string
	inspectGroup                string
	inspectOptions              string
	inspectExportPath           string
	inspectPage                 product.InspectorPage
	inspectText                 agentcontext.TextPage
	inspectAfter                []uint64
	inspectPath                 []product.ChildHop
	inspectFrames               []InspectorFrame
	worktreePatch               product.WorktreePatchPage
	worktreeOffset              int
	worktreeConfirm             string
	worktreePatchID             string
	shellJobs                   []product.ShellJob
}

func NewNativePage(service *product.HubService) *NativePage {
	return newClientPage(service, nil)
}
func newClientPage(local *product.HubService, client *desktopapi.Client) *NativePage {
	service := client
	if service == nil {
		service = desktopapi.Local(local)
	}
	hosting := desktopHostingEmbedded
	if client != nil {
		hosting = desktopHostingHosted
	}
	model := view.NewModel(service.Demo)
	chat := view.NewNativeView(model)
	// The Hub row renderer sets the reading width for workspace and companion conversations.
	chat.MessageMaxWidth = math.MaxFloat32
	chat.LargePasteHint = "Pasted text exceeds 32 KiB. Use Attach file: raw bytes are stored and only an explicit reference is sent."
	markdownOptions := modules.NewRegistry().Options()
	chat.SetMarkdownOptions(markdownOptions)
	var initialTargets []hub.Target
	var initialSnap *presentationSnapshot
	if hosting == desktopHostingHosted {
		initialSnap = initialPresentationSnapshot(client)
		initialTargets = append([]hub.Target(nil), initialSnap.targets...)
	} else {
		initialTargets = service.AvailableTargets()
	}
	page := &NativePage{Service: local, client: client, hosting: hosting, model: model, chat: chat, title: "New conversation", drafts: make(map[string]string), ctx: context.Background(), targets: initialTargets, transcript: product.NewTranscriptWindow(0)}
	if initialSnap != nil {
		page.presentation.snapshot.Swap(initialSnap)
	}
	page.bindWorkspacePanels()
	page.referenceOwner = &workspaceReferenceOwner{service: service}
	page.trace.markdown = markdownOptions
	if err := theme.RegisterFonts(); err != nil {
		page.problem = err.Error()
	}
	chat.Send = page.send
	chat.Stop = page.stop
	page.bindMiddlePlugins()
	page.bindPreviewPlugins()
	page.observeUIPlugins()
	chat.RenderMessage = newWorkspaceTranscriptRenderer(page, page.transcriptMarkdown)
	page.observeGateway()
	return page
}
func Run(service *product.HubService) error {
	return runNative(service, nil, nil, nil)
}

// RunDiagnosed is opt-in own-window QA instrumentation, not a production default
// or a substitute for observing real native controls through accessibility.
func RunDiagnosed(service *product.HubService, diagnostics *debug.Server, output io.Writer) error {
	return runNative(service, diagnostics, output, nil)
}

// RunWithUIPlugins binds fresh plugin state for every native or detached window.
func RunWithUIPlugins(service *product.HubService, bind func(*NativePage) error) error {
	return runNative(service, nil, nil, bind)
}
func RunWorkspace(service *product.HubService, diagnostics *debug.Server, config relay.Config) error {
	return runNative(service, diagnostics, nil, nil, config)
}
func runNative(service *product.HubService, diagnostics *debug.Server, output io.Writer, bind func(*NativePage) error, config ...relay.Config) error {
	return runClient(service, nil, "", diagnostics, output, bind, config...)
}

// RunClient receives a local profile from the launcher. Never let a server
// description choose where the GUI writes its preferences.
func RunClient(client *desktopapi.Client, profileDirectory string, diagnostics *debug.Server, config relay.Config) error {
	return runClient(nil, client, profileDirectory, diagnostics, nil, nil, config)
}
func runClient(local *product.HubService, client *desktopapi.Client, profileDirectory string, diagnostics *debug.Server, output io.Writer, bind func(*NativePage) error, config ...relay.Config) error {
	service := client
	if service == nil {
		service = desktopapi.Local(local)
	}
	if client != nil {
		primePresentationSnapshot(context.Background(), client)
		defer clearPresentationSeed(client)
		defer watchPresentation(client)()
	}
	var attention *navigationAttentionReads
	if baseline, err := service.Conversations.NavigationAttentionBaseline(context.Background()); err == nil {
		attention = &navigationAttentionReads{baseline: baseline}
	}
	windows := &nativeWindows{bind: bind, service: local, client: client, output: output, pages: make(map[*NativePage]struct{}), diagnostics: diagnostics, attention: attention}
	if client != nil {
		windows.profileDirectory = profileDirectory
		windows.layouts = desktopPanelLayouts(profileDirectory)
		client.SetLostHandler(func(error) {
			windows.invalidateAll()
		})
		defer client.SetLostHandler(nil)
	}
	if len(config) > 0 && config[0].Server != "" {
		windows.share.config = config[0]
	} else {
		dir := profileDirectory
		if dir == "" && local != nil {
			dir = local.DataDirectory
		}
		if saved := loadRemoteRelayConfig(dir); saved.Mode == "relay" {
			windows.share.config = saved.toRelayConfig()
		}
	}
	defer windows.share.close()
	if output != nil {
		fmt.Fprintln(output, "native_qa: register WhenReady; no task/session auto-start")
		time.AfterFunc(3*time.Second, func() { fmt.Fprintf(output, "native_qa: ready watchdog App.IsReady=%v\n", mygo.App.IsReady()) })
	}
	// Notifications belong to the application, not to a window: one observer
	// announces finished replies and pending approvals/questions while no
	// window is in the foreground, and a click selects that session.
	observerCtx, stopObserver := context.WithCancel(context.Background())
	var receiptsDone chan struct{}
	if attention != nil {
		receiptsDone = make(chan struct{})
		go func() {
			defer close(receiptsDone)
			attention.writeReceipts(observerCtx, service.Conversations)
		}()
	}
	defer func() {
		stopObserver()
		if receiptsDone != nil {
			<-receiptsDone
		}
	}()
	notchDir := profileDirectory
	if notchDir == "" && local != nil {
		notchDir = local.DataDirectory
	}
	windows.notch = newNotchHUD(service, notchDir, func(sessionID string) {
		windows.openAttention(attentionID(sessionID))
	})
	defer windows.notch.Close()
	defer windows.installLifetime()()
	mygo.App.OnNotificationClick(windows.openAttention)
	mygo.App.WhenReady(func() {
		windows.installCloseMenu()
		windows.notch.Start()
		observer := clientAttentionObserver(service)
		observer.onNotch = windows.notch.UpdateSnapshot
		go observer.run(observerCtx, 2*time.Second)
		if output != nil {
			fmt.Fprintln(output, "native_qa: App ready; creating actual self-drawn window")
		}
		if err := windows.open(""); err != nil && output != nil {
			fmt.Fprintln(output, "native_qa: window creation failed")
		}
	})
	return mygo.App.Run()
}
func (p *NativePage) dispatch(fn func()) {
	apply := func() {
		if p.diagnosticChanged != nil {
			p.diagnosticChanged()
		}
		fn()
	}
	if p.window != nil {
		p.window.Update(apply)
	} else if p.ctx.Err() == nil {
		p.updatesMu.Lock()
		p.updates = append(p.updates, apply)
		p.updatesMu.Unlock()
	}
}

// Callbacks can enqueue further work. Leave it for the next frame.
func (p *NativePage) drainUpdates() {
	p.updatesMu.Lock()
	batch := p.updates
	p.updates = nil
	p.updatesMu.Unlock()
	for _, apply := range batch {
		apply()
	}
}

func (p *NativePage) setPane(name string) {
	// Returning from a destination must restore the previous chat and
	// draft, even when Team is temporarily observing a private Bot.
	if name == "" && p.pane != "" && !p.isWorkspaceSettings() && p.modes.service != nil && !conversationMode(p.activeMode().ID) {
		p.switchWorkspaceMode(p.modes.chatID)
		return
	}
	p.termDeck.guiOpen, p.termDeck.termOpen = false, false
	p.leaveTerminalWorkspace()
	p.traceUI("open_pane")
	prevRoute := p.currentRoute()
	previousPane := p.pane
	if name != p.pane {
		p.closeWorkspacePicker()
	}
	name = p.workspacePaneDestination(name)
	if !workspaceSettingsPane(name) {
		p.settingsFind = workspaceSettingsFind{}
	}
	if previousPane != name && name != "" {
		p.cancelWorkspaceResourceOpen()
		p.finishWorkspaceVoiceForNavigation()
		p.observeWorkspaceResources()
		p.closeWorkspaceResources()
		p.resources.suppressed = true
	}
	if previousPane != name && (previousPane == "companions" || previousPane == workspaceBotPane) {
		p.botState().closeThread()
		p.companions.privatePanel.closeThread()
	}
	if p.pane == "connections" && name != "connections" {
		p.connections.revealAPIKey = false
	}
	if p.pane == "memory-settings" && name != "memory-settings" {
		p.projectMemory = nil
	}
	if p.pane == "team" && name != "team" {
		p.endTeamReview = ""
		p.worktreePatch = product.WorktreePatchPage{}
		p.worktreeOffset = 0
		p.worktreeConfirm = ""
		p.worktreePatchID = ""
	}
	if p.pane == "media" && name != "media" {
		p.stopPlayback()
		p.media = MediaPane{}
	}
	if previousPane == miniappStagePane && name != miniappStagePane {
		p.closeMiniappSession()
	}
	switch name {
	case "companions", "bot":
		p.activateWorkspaceMode(hub.ModeIDTeam)
	case "automations", "automation-index":
		p.activateWorkspaceMode(hub.ModeIDAutomation)
	}
	if name == miniappStagePane && p.miniapp.activePluginID == "" && !p.workspaceReturn.restoreMiniapp {
		name = ""
	}
	p.pane = name
	if name == "gateway" {
		p.observeGateway()
	}
	if name == "" {
		p.resources.suppressed = false
	}
	p.restoreWorkspacePane()
	if previousPane != "" && p.pane == "" && p.workspaceResourcesVisible() {
		p.loadWorkspaceResource()
	}
	p.recordRouteTransition(prevRoute, p.currentRoute())
}
func (p *NativePage) refreshSessions() {
	p.sessionBack = nil
	p.loadSessions(hub.SessionCursor{})
	p.loadPinnedSessions()
}
func (p *NativePage) loadSessions(cursor hub.SessionCursor) {
	if p.sessionLoading {
		return
	}
	p.sessionLoading = true
	query := p.sessionQuery
	modes := p.ensureModes().service
	go func() {
		page, err := p.api().Conversations().NavigationPage(p.ctx, query, cursor, 64)
		if err == nil {
			err = modes.RefreshBindings()
		}
		p.dispatch(func() {
			p.sessionLoading = false
			if p.sessionQuery != query {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.sessions = page.Sessions
			p.sessionLoadedQuery = query
			p.sessionPage = page
			p.sessionCursor = cursor
		})
	}()
}
func (p *NativePage) selectSession(id string) {
	p.selectSessionNavigation(id, nil)
}

func (p *NativePage) selectSessionNavigation(id string, change func()) {
	p.traceUI("select_session")
	if p.busy {
		return
	}
	p.termDeck.guiOpen, p.termDeck.termOpen = false, false
	p.leaveTerminalWorkspace()
	preserveMiniapp := p.pane == miniappStagePane && change == nil && p.shouldPreserveMiniappForSession(id)
	if p.pane == miniappStagePane && !preserveMiniapp {
		p.closeMiniappSession()
	}
	p.flushWorkspaceDraft()
	p.pendingFirstSend = ""
	p.pendingFirstPrompt = ""
	p.pendingFirstSelections = nil
	p.pendingFirstReferences = nil
	p.pendingFirstFiles = nil
	p.pendingFirstDraft = workspaceDraftSubmission{}
	p.composer.closePopovers()
	p.closeWorkspacePicker()
	p.finishWorkspaceVoiceForNavigation()
	p.stopPlayback()
	p.observeWorkspaceResources()
	p.drafts[p.selected] = p.model.Draft
	p.stashWorkspaceHomeTransient()
	prevRoute := p.currentRoute()
	p.modes.pendingSession = ""
	if change != nil {
		change()
	} else {
		if id != "" && !p.modes.bindingCompanion {
			p.followWorkspaceSessionMode(id)
		}
		if !p.workspaceDeveloperOwns(id) {
			p.leaveWorkspaceDeveloper()
		}
	}
	p.selected = id
	p.showDeckChat()
	if !p.modes.bindingCompanion {
		p.rememberWorkspaceLocation(id)
	}
	p.selectWorkspaceResources(id)
	p.model.Draft = p.drafts[id]
	if id == "" {
		p.restoreWorkspaceHomeTransient()
	}
	p.loadWorkspaceDraft()
	p.generation++
	p.resetTranscript()
	p.resetTrace()
	p.resetSubagents()
	p.workspaceThreadReset()
	p.thread.aroundSequence, p.pendingAround = p.pendingAround, 0
	p.sessionViewState = sessionViewState{}
	if preserveMiniapp {
		p.pane = miniappStagePane
		p.resources.suppressed = true
	}
	p.recordRouteTransition(prevRoute, p.currentRoute())
	p.model.Messages = nil
	p.model.ActiveRunID = ""
	p.model.Status = view.Idle
	p.chat.Busy = true
	p.problem = ""
	p.loadTail()
}
func (p *NativePage) loadTail() {
	if p.selected == "" || p.polling || p.busy {
		return
	}
	id, generation := p.selected, p.generation
	optionsEpoch := p.sessionModelOptions.epoch
	around := p.thread.aroundSequence
	p.chat.Busy = true
	p.polling = true
	go func() {
		detail, err := p.api().Workspace().Detail(p.ctx, id)
		var planSettings hub.Settings
		optionsErr := err
		if err == nil {
			planSettings, err = p.api().SessionSettings(p.ctx, id)
			optionsErr = err
		}
		var chunk product.TranscriptChunk
		if err == nil && around != 0 {
			chunk, err = p.api().Transcripts().Around(p.ctx, id, around)
		} else if err == nil {
			chunk, err = p.api().Transcripts().Tail(p.ctx, id)
		}
		p.dispatch(func() {
			p.polling = false
			if p.selected != id || p.generation != generation {
				p.loadTail()
				return
			}
			if err != nil {
				if optionsErr != nil {
					p.failWorkspaceSessionModelOptions(id, generation, optionsEpoch, optionsErr.Error())
				}
				p.pendingFirstSend = ""
				p.pendingFirstPrompt = ""
				p.problem = err.Error()
				return
			}
			p.detail = detail
			p.acceptWorkspaceNavigationDetail(id, generation)
			p.acceptWorkspaceSessionModelOptions(id, generation, detail.Session.ActiveBranchID, optionsEpoch, planSettings.SessionID, planSettings.SessionModelOptions)
			p.acceptWorkspacePlanSettings(id, detail.Session.ActiveBranchID, planSettings.PlanMode)
			p.acceptWorkspacePermissionSettings(id, detail.Session.ActiveBranchID, planSettings.PermissionPolicy)
			p.chat.Busy = false
			p.transcript.Reset(chunk)
			p.transcript.Trim(true)
			p.projectTranscript()
			p.applyDetail()
			if around != 0 {
				p.thread.aroundSequence = 0
				p.workspaceScrollToSequence(around)
			} else {
				p.chat.ScrollToEnd()
			}
			if p.pendingFirstSend == id {
				prompt := p.pendingFirstPrompt
				selections := p.pendingFirstSelections
				references := p.pendingFirstReferences
				files, draft := p.pendingFirstFiles, p.pendingFirstDraft
				p.pendingFirstSelections = nil
				p.pendingFirstReferences = nil
				p.pendingFirstFiles = nil
				p.pendingFirstDraft = workspaceDraftSubmission{}
				p.pendingFirstSend = ""
				p.pendingFirstPrompt = ""
				p.busy, p.chat.Busy = false, false
				p.sendPreparedFileSnapshot(prompt, selections, references, files, draft)
			}
		})
	}()
}
func (p *NativePage) applyDetail() {
	p.chat.Busy = p.busy || p.detail.Session.Status == engine.Waiting
	p.model.Messages = p.transcriptRows
	p.flushPendingWorkspacePermission()
	p.model.Error = p.problem
	wasStopping := p.modelStopping()
	if p.stopRequests[p.selected] != "" && !wasStopping {
		delete(p.stopRequests, p.selected)
		delete(p.stopRetry, p.selected)
	}
	p.model.Status = view.Status(p.detail.Session.Status)
	if p.detail.Session.Status == hub.NotStarted {
		p.model.Status = view.Idle // a session no Turn has run in yet
	}
	if p.detail.Session.Status == hub.Running {
		p.model.ActiveRunID = p.detail.Session.ID
		p.model.Status = view.Running
		if wasStopping {
			p.model.Status = view.Stopping
		}
	} else {
		p.model.ActiveRunID = ""
		delete(p.stopRequests, p.selected)
		delete(p.stopRetry, p.selected)
	}
	p.observeWorkspaceGitTurn()
	if p.detail.Session.Status == engine.Waiting {
		p.model.Notice = "Task waiting; execution has exited. Open Waiting tasks to review requests, save results and explicitly continue the same Turn."
	} else if p.transcript.MoreAfter() {
		p.model.Notice = "Newer committed messages are outside this window. Live text updates are paused; scroll to the bottom or choose Latest to reload them."
	} else {
		p.model.Notice = "Message window: scrolling up loads earlier committed messages. This UI cache is not model context."
	}
}
func (p *NativePage) poll() {
	p.pollPresentation()
	p.pollDockReaders()
	p.pollNavigationAttention()
	p.observeWorkspaceThread()
	p.pollEngineInteractions()
	p.observeWorkspaceDraft()
	p.observeMCPApprovalNotice()
	p.observePermissionDefault()
	p.observeWorkspaceVoice()
	p.observeWorkspaceResources()
	if p.workspaceResourcesVisible() && !p.isWorkspaceSettings() {
		p.tickWorkspacePanels()
		p.pollWorkspaceFile(time.Now())
	} else if media := &p.resources.fileMedia; media.load != nil || media.key.kind != workspaceFileMediaNone {
		// Release hidden players and reap outstanding decoder loads.
		p.syncWorkspaceFileMedia()
	}
	if p.pane == "companions" {
		p.pollWorkspaceCompanions()
	} else if p.pane == workspaceBotPane {
		p.pollBotOverview()
	}
	p.observePreferences()
	p.flushWorkspaceLayoutPreferences(false)
	p.observeConnections()
	if p.pane == "developer" || p.developer.snapshot.State == "running" {
		p.pollDeveloper()
	}
	if p.pane == "gateway" || p.gatewayStatus.Running || p.gatewayBusy {
		p.observeGateway()
	}
	p.pollRuntimeStatus()
	if p.selected == "" || p.polling || p.busy {
		return
	}
	id, generation, after := p.selected, p.generation, p.transcript.Last()
	optionsEpoch := p.sessionModelOptions.epoch
	approvalEpoch, questionEpoch := p.approvalEpoch, p.questionEpoch
	// A window whose newest end was trimmed stops following until reloaded.
	readText := !p.transcript.MoreAfter()
	readWait, waitEpoch := p.pane == "waits" && !p.paneBusy, p.wait.Epoch
	waitTarget, writeInputs := p.waitTarget(), p.wait.WriteInputs
	// A shown sub-agent conversation follows its child at this same cadence.
	follow, readChild := p.subagentFollow()
	p.polling = true
	go func() {
		detail, err := p.api().Workspace().Detail(p.ctx, id)
		var planSettings hub.Settings
		optionsErr := err
		if err == nil {
			planSettings, err = p.api().SessionSettings(p.ctx, id)
			optionsErr = err
		}
		var newer product.TranscriptChunk
		var approvals []security.ApprovalRequest
		var questions []interaction.Question
		var approvalErr, questionErr error
		var waiting product.WaitView
		var waitErr error
		var subagents product.LiveSubagents
		var subagentsErr error
		if err == nil && readText {
			newer, err = p.api().Transcripts().Newer(p.ctx, id, after)
		}
		if err == nil {
			approvals, approvalErr = p.api().PendingApprovals(p.ctx, id)
			questions, questionErr = p.api().PendingQuestions(p.ctx, id)
		}
		if err == nil && readWait {
			waiting, writeInputs, waitErr = p.readWaitReview(id, waitTarget, writeInputs)
		}
		if err == nil && p.api().Turns() != nil {
			// The owner's in-memory child view: no history or record read.
			subagents, subagentsErr = p.api().Turns().Subagents(p.ctx, id)
		}
		// After the live view, so a reply committed in between replaces its draft.
		var childNewer product.TranscriptChunk
		var childErr error
		if readChild {
			childNewer, childErr = p.api().SubagentTranscripts().Newer(p.ctx, follow.target, follow.after)
		}
		p.dispatch(func() {
			p.polling = false
			if readChild {
				defer p.acceptSubagentNewer(follow, childNewer, childErr)
			}
			if p.selected != id || p.generation != generation {
				p.loadTail()
				return
			}
			if err != nil {
				if optionsErr != nil {
					p.failWorkspaceSessionModelOptions(id, generation, optionsEpoch, optionsErr.Error())
				}
				p.approvals = nil
				p.questions = nil
				p.approvalsCurrent, p.questionsCurrent = false, false
				if readWait && p.pane == "waits" && p.wait.Epoch == waitEpoch {
					p.wait.Current = false
					p.wait.Problem = err.Error()
				}
				p.problem = err.Error()
				return
			}
			p.detail = detail
			p.acceptWorkspaceNavigationDetail(id, generation)
			p.acceptWorkspaceSessionModelOptions(id, generation, detail.Session.ActiveBranchID, optionsEpoch, planSettings.SessionID, planSettings.SessionModelOptions)
			p.acceptWorkspacePlanSettings(id, detail.Session.ActiveBranchID, planSettings.PlanMode)
			p.acceptWorkspacePermissionSettings(id, detail.Session.ActiveBranchID, planSettings.PermissionPolicy)
			if p.approvalEpoch == approvalEpoch {
				p.approvals = approvals
				p.approvalReadProblem = ""
				p.approvalsCurrent = approvalErr == nil
				if approvalErr != nil {
					p.approvals = nil
					p.approvalReadProblem = "Pending permissions could not be refreshed: " + approvalErr.Error()
				}
			}
			if p.questionEpoch == questionEpoch {
				p.questions = questions
				p.questionReadProblem = ""
				p.questionsCurrent = questionErr == nil
				if questionErr != nil {
					p.questions = nil
					p.questionReadProblem = "Pending questions could not be refreshed: " + questionErr.Error()
				}
			}
			if readWait && p.pane == "waits" && !p.paneBusy && p.wait.Epoch == waitEpoch {
				if waitErr != nil {
					p.wait.Current = false
					p.wait.Problem = waitErr.Error()
				} else {
					p.applyWaitView(waiting)
					p.wait.WriteInputs = writeInputs
				}
			}
			if readText {
				p.transcript.ApplyNewer(newer)
				p.transcript.Trim(p.chat.AtEnd())
				p.projectTranscript()
			} else {
				// Pending requests may change without newer history.
				p.projectInteractionsIfChanged()
			}
			p.acceptSubagents(id, subagents, subagentsErr)
			p.applyDetail()
			if p.pendingFirstSend == id {
				prompt, preparations, references := p.pendingFirstPrompt, p.pendingFirstSelections, p.pendingFirstReferences
				files, draft := p.pendingFirstFiles, p.pendingFirstDraft
				p.pendingFirstSend, p.pendingFirstPrompt = "", ""
				p.pendingFirstSelections, p.pendingFirstReferences, p.pendingFirstFiles = nil, nil, nil
				p.pendingFirstDraft = workspaceDraftSubmission{}
				p.busy, p.chat.Busy = false, false
				p.sendPreparedFileSnapshot(prompt, preparations, references, files, draft)
			}
		})
	}()
}
func (p *NativePage) send() {
	p.sendSnapshot(p.model.Draft)
}
func (p *NativePage) sendSnapshot(prompt string) {
	p.sendPreparedSnapshot(prompt, p.captureWorkspaceSelections(), p.captureWorkspaceReferences())
}
func (p *NativePage) sendPreparedSnapshot(prompt string, selections []product.ComposerPreparation, references []product.DraftReferenceSelection) {
	p.sendPreparedFileSnapshot(prompt, selections, references, p.captureWorkspaceComposerFiles(), workspaceDraftSubmission{})
}
func (p *NativePage) sendPreparedFileSnapshot(prompt string, selections []product.ComposerPreparation, references []product.DraftReferenceSelection, files []product.ComposerFileSelection, draft workspaceDraftSubmission) {
	p.traceUI("send")
	if !p.allowWorkspaceModeSend(p.selected) {
		return
	}
	if problem := p.workspaceSessionModelOptionsProblem(); problem != "" {
		p.problem = problem
		return
	}
	if p.voice.recorder != nil {
		p.voice.problem = "请先结束录音并确认文字，再发送。"
		return
	}
	frozen := *p.model
	frozen.Draft = prompt
	if p.selected == "" || p.busy || p.chat.Busy || p.detail.Session.Status == engine.Waiting || !frozen.CanSend() || p.workspacePendingFiles() {
		return
	}
	if problem := p.workspaceAttachmentProblem(); problem != "" {
		p.problem = problem
		return
	}
	if p.api().ComposerDrafts() != nil && !draft.valid {
		p.prepareWorkspaceDraftSubmission(func(captured workspaceDraftSubmission) {
			p.sendPreparedFileSnapshot(prompt, selections, references, files, captured)
		})
		return
	}
	// Observations captured before admission must not replace its newer state.
	p.generation++
	if worker, ok := p.selectedWorker(); ok {
		p.sendPreparedWorkerFileDraftRevision(worker, prompt, selections, references, files, draft)
		return
	}
	id := p.selected
	finishReferences := p.referenceOwner.begin()
	if finishReferences == nil {
		return
	}
	p.busy = true
	p.chat.Busy = true
	translateOn := p.translateEnabledForTarget(p.workspaceComposerTarget())
	assistContext := p.recentAssistContextTurns()
	go func() {
		enginePrompt := prompt
		var err error
		if translateOn {
			enginePrompt, _, err = p.processChannelInput(p.ctx, ChannelAssistPolicy{Translate: true}, prompt, assistContext)
		}
		if err == nil {
			if p.Service != nil && enginePrompt != prompt {
				_, err = p.Service.SubmitTranslatedComposerFileDraft(p.ctx, id, prompt, enginePrompt, selections, references, files)
			} else {
				_, err = p.api().SubmitComposerFileDraft(p.ctx, id, enginePrompt, selections, references, files)
			}
		}
		var draftErr error
		if err == nil && draft.valid {
			_, draftErr = p.api().ComposerDrafts().Consume(p.ctx, draft.scope, draft.revision)
			if draftErr == nil && draft.homeRevision != 0 {
				_, draftErr = p.api().ComposerDrafts().Consume(p.ctx, draft.homeScope, draft.homeRevision)
			}
		}
		finishReferences()
		p.dispatch(func() {
			p.busy = false
			p.chat.Busy = false
			clearDraft := false
			if err == nil && draft.valid {
				clearDraft = p.finishWorkspaceDraftSubmission(draft)
			}
			if p.selected != id {
				return
			}
			if err != nil {
				if len(files) != 0 {
					p.mediaPreview = nil
				}
				p.problem = err.Error()
				return
			}
			if !draft.valid && p.model.Draft == prompt {
				p.model.Draft = ""
				delete(p.drafts, id)
			}
			if !draft.valid || clearDraft {
				p.consumeWorkspaceSelections(id, selections)
				p.consumeWorkspaceReferences(id, references)
				p.consumeWorkspaceComposerFiles(id, files)
			}
			p.problem = ""
			if draftErr != nil {
				p.problem = "请求已接收，草稿保全回执失败；请勿重复发送：" + draftErr.Error()
			}
			p.model.ActiveRunID = id
			p.model.Status = view.Running
			p.chat.ScrollToEnd()
			p.poll()
			p.refreshSessions()
		})
	}()
}

// stop is an immediate command; rendered controls pass the identity they observed.
func (p *NativePage) stop() {
	id := p.selected
	executionID, _ := p.api().Workspace().Active(id)
	p.stopExecution(id, executionID)
}
func (p *NativePage) stopExecution(id, executionID string) {
	p.traceUI("stop")
	if id == "" || p.selected != id || executionID == "" || p.busy || p.modelStopping() && !p.stopRetry[id] {
		return
	}
	activeID, active := p.api().Workspace().Active(id)
	if !active || activeID != executionID {
		p.poll()
		return
	}
	if p.stopRequests == nil {
		p.stopRequests = make(map[string]string)
	}
	p.stopRequests[id] = executionID
	delete(p.stopRetry, id)
	p.generation++
	worker, isWorker := p.selectedWorker()
	lead, team := p.team.Team.LeadSessionID, p.team.Team.ID
	p.model.Status = view.Stopping
	go func() {
		var err error
		if isWorker {
			err = p.api().Teams().StopExecution(p.ctx, lead, team, worker.ID, executionID)
		} else {
			err = p.api().Workspace().Stop(p.ctx, id, executionID)
		}
		p.dispatch(func() {
			if p.stopRequests[id] != executionID {
				return
			}
			if err != nil {
				if p.stopRetry == nil {
					p.stopRetry = make(map[string]bool)
				}
				p.stopRetry[id] = true
			}
			if p.selected != id {
				return
			}
			if err != nil {
				p.problem = err.Error()
			}
			p.poll()
		})
	}()
}
func (p *NativePage) modelStopping() bool {
	if executionID := p.stopRequests[p.selected]; executionID != "" {
		activeID, active := p.api().Workspace().Active(p.selected)
		return !active || activeID == executionID
	}
	return p.model.Status == view.Stopping
}
func (p *NativePage) create() {
	p.traceUI("create_session")
	if p.busy {
		return
	}
	title, workspace := p.title, p.workspace
	if strings.TrimSpace(title) == "" {
		p.problem = "Enter a session title"
		return
	}
	binding := p.captureWorkspaceMode()
	p.busy = true
	go func() {
		session, err := p.api().Create(p.ctx, title, workspace)
		if err == nil {
			err = binding.bind(session.ID)
		}
		p.dispatch(func() {
			p.busy = false
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.refreshWorkspaceNavigation()
			p.selectSession(session.ID)
		})
	}()
}
func (p *NativePage) upload() {
	if p.selected == "" || p.busy || p.window == nil {
		return
	}
	id := p.selected
	finishReferences := p.referenceOwner.begin()
	if finishReferences == nil {
		return
	}
	p.busy = true
	p.chat.Busy = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: p.window, Title: "Attach original files — 20 MiB each, no automatic model delivery", Multiple: true})
		var references []product.DraftReferenceSelection
		if err == nil {
			for _, path := range paths {
				var attachment product.DraftAttachment
				if attachment, err = p.api().Upload(p.ctx, id, path); err != nil {
					break
				}
				references = append(references, attachment.DraftSelection())
				p.referenceOwner.retain(id, []product.DraftReferenceSelection{attachment.DraftSelection()})
			}
		}
		finishReferences()
		p.dispatch(func() {
			p.retainWorkspaceReferences(id, references)
			p.busy = false
			p.chat.Busy = false
			if err != nil {
				p.problem = err.Error()
			}
			p.poll()
		})
	}()
}

// older loads earlier committed blocks above the visible rows, which stay put.
func (p *NativePage) older() {
	if p.selected == "" || p.polling || p.transcript.First() == 0 || !p.transcript.MoreBefore() {
		return
	}
	id, generation, before := p.selected, p.generation, p.transcript.First()
	p.polling = true
	go func() {
		chunk, err := p.api().Transcripts().Older(p.ctx, id, before)
		p.dispatch(func() {
			p.polling = false
			if p.selected != id || p.generation != generation {
				p.loadTail()
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.transcript.ApplyOlder(chunk)
			p.transcript.Trim(p.chat.AtEnd())
			p.projectTranscript()
			p.applyDetail()
		})
	}()
}
func (p *NativePage) switchBranch(target hub.Target) {
	p.changeWorkspaceBranch(func(id string) (hub.Branch, error) {
		return p.api().SwitchTarget(p.ctx, id, target, "Explicit native UI selection; retained previous branch")
	})
}
func (p *NativePage) selectSavedBranch(branchID string) {
	p.changeWorkspaceBranch(func(id string) (hub.Branch, error) {
		return p.api().SelectBranch(p.ctx, id, branchID, "Explicit retained history branch selection")
	})
}
func (p *NativePage) changeWorkspaceBranch(change func(string) (hub.Branch, error)) {
	if p.busy || p.selected == "" {
		return
	}
	id, generation := p.selected, p.generation
	p.composer.closePopovers()
	p.closeWorkspacePicker()
	p.busy = true
	p.problem = ""
	go func() {
		_, err := change(id)
		p.dispatch(func() {
			p.busy = false
			if p.selected != id || p.generation != generation {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.clearWorkspaceConversationOptions()
			p.loadTail()
		})
	}()
}
func (p *NativePage) setFallback(target *hub.Target) {
	if p.busy || p.selected == "" || p.inputBlocked() {
		return
	}
	id, generation := p.selected, p.generation
	var targets []hub.Target
	if target != nil {
		approved := *target
		approved.AutomaticAuthorized = true
		targets = []hub.Target{approved}
	}
	p.busy = true
	p.problem = ""
	go func() {
		err := p.api().SetFallback(p.ctx, id, targets)
		p.dispatch(func() {
			p.busy = false
			if p.selected != id || p.generation != generation {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.loadTail()
		})
	}()
}
func (p *NativePage) sessionStatus(session hub.Session) engine.Outcome {
	// The independently polled selected detail may be newer than this frozen
	// session page, including a late list query captured while a run was active.
	// Project only its status; keep the page's ordering, membership and cursors.
	if session.ID == p.selected && p.detail.Session.ID == session.ID && p.detail.Session.UpdatedAt >= session.UpdatedAt {
		return p.detail.Session.Status
	}
	return session.Status
}

func (p *NativePage) sessionLabel(session hub.Session) string {
	status := p.sessionStatus(session)
	if status == hub.NotStarted {
		return session.Title // no Turn has run yet: no outcome to show
	}
	return session.Title + " · " + string(status)
}

func (p *NativePage) Build(c *ui.Context) {
	p.termDeck.painted = p.termDeck.painted[:0]
	p.termDeck.focused = nil
	defer p.termDeck.syncVisible()
	p.resources.panelFocus, p.resources.shellFocus = false, false
	for _, g := range p.dockReaders {
		g.resources.panelFocus = false
	}
	c.OnShortcut(ui.Cmd, ui.KeyW, func() { p.closeFocusedResourceOrWindow() })
	p.attention.frame = navigationAttentionFrame{}
	if p.remote != nil {
		p.drainUpdates()
		if p.remote != nil {
			c.DisableAnimations()
			p.applyPreferences(c)
			p.buildTerminalWorkspace(c)
			return
		}
	}
	if p.returningFromTerminal {
		// Re-mount all panes in place, even if a background window only
		// paints once. Later sidebar toggles keep their normal animation.
		c.DisableAnimations()
		p.returningFromTerminal = false
	}
	if localTerminalSupported {
		c.OnShortcut(ui.Ctrl, ui.KeyBackquote, p.openLocalTerminal)
		if !p.isWorkspaceSettings() && p.modelTerminalLabel() != "" {
			c.OnShortcut(ui.Ctrl|ui.Shift, ui.KeyBackquote, p.openModelTerminal)
		}
	}
	p.workspaceDisplayKeys(c)
	c.OnShortcut(ui.Cmd, ui.KeyK, p.openWorkspaceSearch)
	if p.api().Preferences() != nil {
		c.OnShortcut(ui.Cmd, ui.KeyComma, func() {
			if !p.isWorkspaceSettings() {
				p.openPreferences()
			}
		})
	}
	if !p.isWorkspaceSettings() {
		c.OnShortcut(ui.Cmd, ui.KeyN, p.newWorkspaceModeItem)
	}
	defer p.buildTerminalCloseDialog(c)
	defer p.buildWorkspaceModelDefaults(c)
	defer p.buildWorkspaceSearch(c)
	defer p.buildWorkspaceDeveloperImport(c)
	defer p.buildTurnChanges(c)
	defer p.buildHandoffs(c)
	defer p.buildWorkspaceGitConfirm(c)
	defer p.buildSessionRenameDialog(c)
	defer p.buildSessionDeleteDialog(c)
	defer p.buildWorkspaceGoal(c)
	defer p.buildRuntimeStopDialog(c)
	if p.diagnosticFrame != nil {
		defer p.diagnosticFrame()
	}
	p.drainUpdates()
	p.draftPreviews.visible = false
	defer func() {
		if !p.draftPreviews.visible {
			p.draftPreviews.clear()
		}
	}()
	p.observeUIPlugins()
	p.observeMiniappPlugins()
	for _, v := range p.middlePluginRegistry.plugins {
		if v.Follow != nil && !p.disabled[v.ID] {
			v.Follow(p.selected)
		}
	}
	p.observeWorkspaceVoice()
	p.restoreWorkspacePane()
	p.observePreferences()
	p.observeConnections()
	if m := p.ensureModes(); m.restoreDestination && !p.busy && !p.paneBusy {
		m.restoreDestination = false
		if p.pane == "" && p.selected == "" && p.workspace == "" {
			p.switchWorkspaceMode(m.service.ActiveMode().ID)
		}
	}
	p.applyPreferences(c)
	p.syncMiniappTheme(c.Theme().Dark)
	p.flushMiniappToasts(c)
	p.buildWorkspaceBody(c)
}

func (p *NativePage) buildWorkspaceBody(c *ui.Context) {
	if p.layout.sidebarResize.dragging || p.resources.resize.dragging {
		// A drag follows the pointer directly; only open/close uses easing.
		c.DisableAnimations()
	}
	if p.isHosted() && p.hostDisconnectedError() != nil {
		ui.Column(c.Key("workspace-disconnected-frame")).FillWidth().FillHeight().Children(func() {
			p.buildHostDisconnectedStatus(c)
			ui.Column(c.Key("workspace-disconnected-content")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				p.buildWorkspaceBodyInner(c)
			})
		})
		return
	}
	p.buildWorkspaceBodyInner(c)
}

func (p *NativePage) buildWorkspaceBodyInner(c *ui.Context) {
	if p.isWorkspaceSettings() {
		p.buildWorkspaceSettings(c)
		return
	}
	p.bindWorkspaceNavigationShortcuts(c)
	p.bindWorkspaceModeShortcuts(c)
	shell := workspaceShell(c)
	p.resources.shellFocus = shell.FocusWithin()
	shell.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown {
			p.resources.panelPointer = false
			for _, group := range p.dockReaders {
				group.resources.panelPointer = false
			}
		}
	}).Children(func() {
		resourceWindow := p.workspaceResourcesFullWidth()
		p.buildWorkspaceSidebar(c)
		width, _ := c.Size()
		if !resourceWindow && width >= 1000 {
			p.buildDock(c, "left", false)
		}
		if !resourceWindow {
			g := p.currentGroup()
			if g != nil {
				g.dragging = false
			}
			active := g != nil && g.active != nil
			split := active && g.side != 0 && width >= 790
			if active && (!split || g.side < 0) {
				p.buildManagedColumn(c, g, split, width)
			}
			if !active || split {
				ui.Column(c.Key("workspace-main-column")).Label("Workspace main column").Grow(1).MinWidth(0).FillHeight().
					Gap(workspaceHeaderGap).Transition(workspacePaneTransition()).Children(func() {
					// A header menu can close a pane during this build. Keep the
					// conversation opener in one row until the next frame.
					leading := p.buildWorkspaceHeader(c, split && g.side < 0, split)
					if width < 1000 {
						p.buildDock(c, "left", true)
					}
					p.buildDock(c, "top", true)
					tabSurface(c, "workspace-main", "Workspace main surface", leading).Children(func() {
						p.buildWorkspaceMainContent(c)
						if g != nil && !split && width >= 790 {
							g.dropTargets(c)
						}
						p.buildWorkspaceStatusStrip(c)
					})
					p.buildDock(c, "bottom", true)
				})
			}
			if split && g.side > 0 {
				p.buildManagedColumn(c, g, true, width)
			}
		}
		p.buildWorkspaceResources(c, !resourceWindow)
		p.buildWorkspacePaneControls(c)
	})
}

func (p *NativePage) buildWorkspaceMainContent(c *ui.Context) {
	if p.pane == "mode-unavailable" {
		ui.Column(c).Fill().Center().Children(func() {
			ui.Text(c, p.activeMode().DisplayShortName()+"功能未启用").Role(ui.RoleStatus)
		})
		return
	}
	if p.playerBusy {
		workspaceControlButton(c, "pause-playback", "暂停本地播放", "secondary", p.playerStopping).Label("Pause local video and wait for decoder cleanup").OnClick(p.stopPlayback)
	}
	if p.pane == runtimeStatusPane {
		p.buildRuntimeStatus(c)
		return
	}
	if p.pane == miniappStagePane {
		p.buildWorkspaceMiniappStage(c)
		return
	}
	if p.pane == "bot" {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Padding(24).Gap(16).Children(func() { p.buildWorkspaceBot(c) })
		return
	}
	if p.pane == "companions" {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() { p.buildWorkspaceCompanions(c) })
		return
	}
	if p.buildWorkspaceSessionScope(c) || p.buildWorkspaceAutomationIndex(c) {
		return
	}
	if p.pane == "" && p.selected == "" {
		p.buildWorkspaceWelcome(c)
		return
	}
	body := ui.Column(c).Grow(1).MinHeight(0).FillWidth().Padding(24).Gap(16)
	if p.pane == "" && p.selected != "" {
		body.Padding(0, theme.Space6, workspaceConversationBottom, theme.Space6)
	}
	body.Children(func() {
		if p.problem != "" {
			ui.Text(c, p.problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger).FontSize(workspaceFontBody)
		}
		// The conversation hosts inline request cards even with resources open.
		pane := p.workspacePaneBuilder()
		if p.selected != "" && pane != nil {
			p.buildInteractionEntry(c)
		}
		if p.selected != "" && pane == nil {
			// The panels that show read failures are hidden here.
			p.buildInteractionReadProblems(c)
		}
		if p.selected != "" && pane != nil {
			p.buildApprovals(c)
			p.buildQuestions(c)
		}
		if p.pane == "board" {
			p.buildWorkspaceBoard(c)
			return
		}
		if p.selected == "" {
			p.buildWorkspaceWelcome(c)
			return
		}
		if p.buildWorkspacePane(c) {
			return
		}
		ui.Column(c).Grow(1).MinWidth(0).FillWidth().Gap(12).Children(func() {
			if p.subagentViewing() {
				p.buildSubagentView(c)
				return
			}
			p.buildWorkspaceTranscript(c)

			p.applyWorkspaceConversationColumn(ui.Column(c).Padding(0, 0, workspaceComposerBottom, 0)).Children(func() {

				p.buildWorkspaceComposer(c)
			})
		})
	})
}
