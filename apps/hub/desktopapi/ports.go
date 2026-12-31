// Package desktopapi defines the private, same-build desktop-to-Hub boundary.
// It contains no engine, repository, UI component or public relay endpoints.
package desktopapi

//go:generate go run ./internal/gen

import (
	"context"
	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/gateway"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
	"github.com/QuincySx/Alva/extension/compatibility"
	"github.com/QuincySx/Alva/extension/interaction"
	"github.com/QuincySx/Alva/extension/media"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/eval"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/system/document"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/memory"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"image"
)

type Description struct {
	DataDirectory, LaunchEngine string
	DefaultTarget               hub.Target
	Targets                     []hub.Target
	Demo                        bool
	Features                    map[string]bool
}
type Client struct {
	// Reconnect is installed by the launcher before publishing the client.
	Reconnect func(context.Context) error
	Description
	Operations
	Attention           AttentionPort
	Automations         AutomationsPort
	Changes             ChangesPort
	Companions          CompanionsPort
	ComposerDrafts      ComposerDraftsPort
	Connections         ConnectionsPort
	Connectors          ConnectorsPort
	ConversationTabs    ConversationTabsPort
	Conversations       ConversationsPort
	Developer           DeveloperPort
	DeveloperWorkspaces DeveloperWorkspacesPort
	Gateway             GatewayPort
	GitReview           GitReviewPort
	Goals               GoalsPort
	LocalEngines        LocalEnginesPort
	Memory              MemoryPort
	Plugins             PluginsPort
	Preferences         PreferencesPort
	PullRequests        PullRequestsPort
	Search              SearchPort
	Settings            SettingsPort
	SubagentTranscripts SubagentTranscriptsPort
	Teams               TeamsPort
	Traces              TracesPort
	Transcripts         TranscriptsPort
	Turns               TurnsPort
	WorkspaceFeatures   WorkspaceFeaturesPort
	WorkspaceViews      WorkspaceViewsPort
	Workspace           WorkspacePort
	Invitations         InvitationsPort
	Presentation        PresentationPort
}
type PresentationPort interface {
	Read(context.Context, PresentationQuery) (PresentationData, error)
	Watch(context.Context, func()) error
}
type InvitationsPort interface {
	OpenWorkspace(context.Context, []string, []string, bool) (guishare.Invitation, error)
	Open(context.Context, string, bool) (guishare.Invitation, error)
	Current(context.Context) (guishare.Invitation, error)
	Revoke(context.Context, string) error
}
type AttentionPort interface {
	Query(ctx context.Context, query hub.AttentionQuery) (hub.AttentionSnapshot, error)
	Snapshot(ctx context.Context) (hub.AttentionSnapshot, error)
}
type AutomationsPort interface {
	Create(ctx context.Context, session string, draft hub.AutomationDraft) (hub.Automation, error)
	Delete(ctx context.Context, session string, id string, revision uint64) error
	HasError() bool
	List(ctx context.Context, session string) ([]hub.Automation, error)
	Update(ctx context.Context, session string, id string, revision uint64, draft hub.AutomationDraft) (hub.Automation, error)
}
type ChangesPort interface {
	File(ctx context.Context, session string, turn string, revision uint64, path string, side string, offset int) (product.TurnChangeFilePage, error)
	Recording() bool
	Review(ctx context.Context, session string, turn string) (hub.TurnChanges, error)
}
type CompanionsPort interface {
	AddKnowledgeNote(ctx context.Context, owner string, groupID string, title string, content string, expectedGroupRev uint64) (hub.CompanionGroupKnowledgeItem, error)
	Archive(ctx context.Context, owner string) (hub.CompanionArchive, error)
	ArchiveKnowledge(ctx context.Context, owner string, groupID string, itemID string, expectedGroupRev uint64, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error)
	ConfirmKnowledge(ctx context.Context, owner string, groupID string, itemID string, expectedGroupRev uint64, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error)
	Conversation(ctx context.Context, owner string, id string, group string, scope uint64) (hub.CompanionConversation, error)
	Delete(ctx context.Context, owner string, id string, expected uint64) error
	DeleteGroup(ctx context.Context, owner string, id string, expected uint64) error
	DeleteKnowledge(ctx context.Context, owner string, groupID string, itemID string, expectedGroupRev uint64, expectedItemRev uint64) error
	EditKnowledge(ctx context.Context, owner string, groupID string, itemID string, title string, content string, expectedGroupRev uint64, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error)
	Groups(ctx context.Context, owner string) ([]hub.CompanionGroup, error)
	KnowledgePage(ctx context.Context, owner string, groupID string, query hub.CompanionGroupKnowledgeQuery) (hub.CompanionGroupKnowledgePage, error)
	List(ctx context.Context, owner string) ([]hub.CompanionProfile, error)
	MessagePage(ctx context.Context, owner string, id string, scope uint64, query hub.CompanionHistoryQuery) (hub.CompanionMessagePage, error)
	Messages(ctx context.Context, owner string, id string, scope uint64, limit int) ([]hub.CompanionMessage, error)
	PinKnowledgeFile(ctx context.Context, owner string, groupID string, title string, relPath string, reviewedSHA256 string, expectedGroupRev uint64) (hub.CompanionGroupKnowledgeItem, error)
	PreviewKnowledgeFile(ctx context.Context, owner string, groupID string, relPath string) (product.CompanionKnowledgeFilePreview, error)
	ProposeKnowledgeMessage(ctx context.Context, owner string, groupID string, scopeRevision uint64, messageID string, title string, expectedGroupRev uint64) (hub.CompanionGroupKnowledgeItem, error)
	RefreshKnowledgeFile(ctx context.Context, owner string, groupID string, itemID string, reviewedSHA256 string, expectedGroupRev uint64, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error)
	RoundPage(ctx context.Context, owner string, id string, scope uint64, query hub.CompanionHistoryQuery) (hub.CompanionRoundPage, error)
	Rounds(ctx context.Context, owner string, id string, scope uint64, limit int) ([]hub.CompanionRound, error)
}
type ComposerDraftsPort interface {
	Consume(ctx context.Context, scope hub.ComposerDraftScope, capturedRevision uint64) (bool, error)
	Read(ctx context.Context, scope hub.ComposerDraftScope) (hub.ComposerDraft, error)
	Save(ctx context.Context, next hub.ComposerDraft, expected uint64) (hub.ComposerDraft, error)
	Snapshot(scope hub.ComposerDraftScope) (hub.ComposerDraft, bool)
}
type ConnectionsPort interface {
	Create(ctx context.Context, request hub.ConnectionCreate) (hub.ModelConnection, error)
	Delete(ctx context.Context, id string, expected uint64) error
	FetchModels(ctx context.Context, draft hub.ConnectionUpdate) (product.ConnectionCatalog, error)
	LastTest(id string) (test hub.ConnectionTest, revision uint64, ok bool)
	ModelPreference(target hub.Target) hub.ModelPreference
	Read(ctx context.Context) ([]hub.ModelConnection, error)
	ReloadModelPreferences(ctx context.Context) error
	ResolveCreation(ctx context.Context, requestID string) (hub.ConnectionCreationReceipt, error)
	Save(ctx context.Context, u hub.ConnectionUpdate) (hub.ModelConnection, error)
	SaveModelPreference(ctx context.Context, target hub.Target, p hub.ModelPreference) (hub.ModelPreference, error)
	SetEnabled(ctx context.Context, id string, expected uint64, enabled bool) (hub.ModelConnection, error)
	Snapshot() []hub.ModelConnection
	SnapshotAfter(generation uint64) ([]hub.ModelConnection, uint64)
	TestConnection(ctx context.Context, draft hub.ConnectionUpdate) (product.ConnectionTest, error)
}
type ConnectorsPort interface {
	BindingsForTarget(targetKind string, targetID string) ([]hub.ResolvedConnectorBinding, error)
	Delete(id string) error
	Get(id string) (hub.IMConnector, error)
	List() []hub.IMConnector
	ResolveBinding(connectorID string, chatID string) (hub.ResolvedConnectorBinding, error)
	Save(connector hub.IMConnector) (hub.IMConnector, error)
	SetEnabled(id string, enabled bool) (hub.IMConnector, error)
}
type ConversationTabsPort interface {
	CreateFirstSession(ctx context.Context, captured hub.ComposerDraft, title string, scope hub.WorktreeScope, tabID string, expected uint64) (hub.ConversationTabAdmission, error)
	LookupSession(ctx context.Context, id string) (hub.WorktreeScope, hub.ConversationTab, error)
	Read(ctx context.Context, scope hub.WorktreeScope) (hub.ConversationTabSet, error)
	Save(ctx context.Context, next hub.ConversationTabSet, expected uint64) (hub.ConversationTabSet, error)
}
type ConversationsPort interface {
	Delete(ctx context.Context, id string) error
	Detail(ctx context.Context, id string) (hub.Detail, error)
	Fork(ctx context.Context, id string, turnID string) (product.ForkResult, error)
	Handoff(ctx context.Context, id string, handoffID string) (*hub.Handoff, error)
	LastSession(ctx context.Context) (session hub.Session, ok bool, err error)
	MarkNavigationRepliesRead(ctx context.Context, sequences []uint64) error
	NavigationAttention(ctx context.Context, query hub.NavigationAttentionQuery) (hub.NavigationAttentionSnapshot, error)
	NavigationAttentionBaseline(ctx context.Context) (uint64, error)
	NavigationPage(ctx context.Context, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error)
	NavigationPinned(ctx context.Context) ([]hub.Session, error)
	Page(ctx context.Context, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error)
	RememberSession(ctx context.Context, id string) error
	Rename(ctx context.Context, id string, title string) error
	SetPinned(ctx context.Context, id string, pinned bool) error
	VersionsDisabled(ctx context.Context, id string) (string, error)
	VersionsOf(ctx context.Context, id string, activeLineID string) (map[string]product.VersionSwitch, error)
}
type DeveloperPort interface {
	Cancel(ctx context.Context) error
	Guide(jobID uint64, targetID string, trial int, text string) (developer.AgentGuidance, error)
	Plan(request developer.Request) (developer.Report, error)
	Snapshot() developer.Snapshot
	Start(request developer.Request) error
	Targets() []eval.Target
}
type DeveloperWorkspacesPort interface {
	Import(ctx context.Context, path string) (hub.DeveloperRepository, error)
	Repositories(ctx context.Context) ([]hub.DeveloperRepository, error)
	Worktrees(ctx context.Context, repositoryID string) ([]hub.DeveloperWorktree, error)
}
type GatewayPort interface {
	Snapshot() gateway.LocalSnapshot
	Start(ctx context.Context, approved bool) (gateway.Credentials, error)
	StopGeneration(ctx context.Context, generation uint64) error
}
type GitReviewPort interface {
	Diff(ctx context.Context, session string, request hub.GitDiffRequest) (hub.GitFileDiff, error)
	StatusIncluding(ctx context.Context, session string, path string) (status hub.GitReviewStatus, selectedChecked bool, err error)
	StatusWithStats(ctx context.Context, session string) (hub.GitReviewStatus, error)
}
type GoalsPort interface {
	Create(ctx context.Context, request hub.GoalCreate) (hub.GoalReceipt, error)
	Page(ctx context.Context, scope hub.GoalScope, cursor hub.GoalCursor, limit int) (hub.GoalPage, error)
}
type LocalEnginesPort interface {
	Detect(ctx context.Context) error
	Disable(ctx context.Context, expected uint64, vendor string) error
	Enable(ctx context.Context, expected uint64, vendor string) error
	EngineName(id string) string
	Install(ctx context.Context, vendor string, method string) error
	ProbeExecutable(ctx context.Context, vendor string, command string) (hub.LocalEngineCandidate, error)
	RefreshModels(ctx context.Context, vendor string) ([]string, error)
	SaveModels(ctx context.Context, expected uint64, vendor string, models []string) error
	Snapshot() product.LocalEnginesView
	Targets() []hub.Target
}
type MemoryPort interface {
	Forget(ctx context.Context, session string, expected memory.File) error
	Page(ctx context.Context, session string, after string) ([]memory.File, string, error)
	Read(ctx context.Context, session string, path string) (memory.File, string, error)
	Save(ctx context.Context, session string, expected memory.File, text string) error
}
type PluginsPort interface {
	Approve(ctx context.Context, id string, bundleDigest string, workspace string) error
	CommitInstall(ctx context.Context, req hub.PluginCommitRequest) (hub.InstalledPlugin, error)
	ExternalMCPConfigJSON(ctx context.Context, id string, workspace string) (string, error)
	Get(ctx context.Context, id string) (hub.InstalledPlugin, error)
	InspectInstall(ctx context.Context, sourcePath string) (hub.PluginInspectReceipt, error)
	List(ctx context.Context) ([]hub.InstalledPlugin, error)
	RenderDeclarativePanel(ctx context.Context, id string, workspace string) (hub.DeclarativePanelView, error)
	SetEnabled(ctx context.Context, id string, expectedRevision uint64, enabled bool) (hub.InstalledPlugin, error)
	Uninstall(ctx context.Context, id string) error
}
type PreferencesPort interface {
	Read(ctx context.Context) (hub.Preferences, error)
	Snapshot() hub.Preferences
	Update(ctx context.Context, update hub.PreferenceUpdate) (hub.Preferences, error)
}
type SearchPort interface {
	Archived(ctx context.Context, ids []string) (map[string]bool, error)
	FindMessages(ctx context.Context, query string, cursor hub.MessageSearchCursor, limit int) (hub.MessageSearchPage, error)
	Progress() (hub.MessageIndexProgress, string)
}
type SettingsPort interface {
	Approve(ctx context.Context, sessionID string, kind string, item string, approve bool) (product.SettingsView, error)
	ApproveExact(ctx context.Context, sessionID string, kind string, item string, fingerprint string) (product.SettingsView, error)
	AuthorizeMCP(ctx context.Context, scope product.SettingsScope, serverID string, open func(string) error) (product.MCPCredential, error)
	Load(ctx context.Context, scope product.SettingsScope) (product.SettingsView, error)
	MCPCredential(ctx context.Context, scope product.SettingsScope, serverID string) (product.MCPCredential, error)
	Probe(scope product.SettingsScope, serverID string) (product.MCPProbe, bool)
	ProbeMCP(ctx context.Context, scope product.SettingsScope, serverID string) (product.MCPProbe, error)
	Reset(ctx context.Context, scope product.SettingsScope, section string) (product.SettingsView, error)
	RevokeMCP(ctx context.Context, scope product.SettingsScope, serverID string) (product.MCPCredential, error)
	RevokeWorkspaceApproval(ctx context.Context, workspace string, kind string, item string) error
	Save(ctx context.Context, scope product.SettingsScope, section string, expected string, desired hub.Capabilities) (product.SettingsView, error)
	SaveDefaultPermission(ctx context.Context, scope product.SettingsScope, expected hub.PermissionPolicy, policy hub.PermissionPolicy, confirmed bool) (product.SettingsView, error)
	SetEnabled(ctx context.Context, scope product.SettingsScope, kind string, item string, enabled bool) (product.SettingsView, error)
	SetOverride(ctx context.Context, sessionID string, override bool) (product.SettingsView, error)
	WorkspaceApprovals(ctx context.Context) ([]product.WorkspaceApprovalView, error)
}
type SubagentTranscriptsPort interface {
	Locate(ctx context.Context, parent product.TraceTarget, row product.Subagent, near uint64) (product.TraceTarget, error)
	Newer(ctx context.Context, target product.TraceTarget, after uint64) (product.TranscriptChunk, error)
	Older(ctx context.Context, target product.TraceTarget, before uint64) (product.TranscriptChunk, error)
	Tail(ctx context.Context, target product.TraceTarget) (product.TranscriptChunk, error)
}
type TeamsPort interface {
	CancelQueuedTask(ctx context.Context, lead string, team string, worker string, task string) error
	CreateTeam(ctx context.Context, lead string) (hub.TeamDetail, error)
	EditQueuedTask(ctx context.Context, lead string, team string, worker string, task string, scope string, claims []hub.ResourceClaim) error
	EndTeam(ctx context.Context, lead string, team string) error
	EnqueueWorker(ctx context.Context, lead string, team string, worker string, scope string, claims []hub.ResourceClaim) (hub.WorkerTask, error)
	Resume(ctx context.Context, lead string, team string, worker string) error
	SetWorkerLifecycle(ctx context.Context, lead string, team string, worker string, state hub.WorkerLifecycle) error
	Status(worker string) product.WorkerPumpStatus
	Stop(ctx context.Context, lead string, team string, worker string) error
	StopExecution(ctx context.Context, lead string, team string, worker string, executionID string) error
	Team(ctx context.Context, lead string, team string) (hub.TeamDetail, error)
	TeamForLead(ctx context.Context, lead string) (hub.TeamDetail, error)
	WorkerTasks(ctx context.Context, lead string, team string, worker string, after uint64, limit int) (hub.WorkerTaskPage, error)
}
type TracesPort interface {
	Around(ctx context.Context, target product.TraceTarget, sequence uint64, hint product.TraceHint) (product.TraceChunk, error)
	Detail(ctx context.Context, target product.TraceTarget, step product.TraceStep) (product.TraceDetail, error)
	Newer(ctx context.Context, target product.TraceTarget, cursor product.TraceCursor) (product.TraceChunk, error)
	Older(ctx context.Context, target product.TraceTarget, cursor product.TraceCursor) (product.TraceChunk, error)
	Raw(ctx context.Context, target product.TraceTarget, uri string, offset int64) (agentcontext.TextPage, error)
	Search(ctx context.Context, target product.TraceTarget, query string, after uint64, highWater uint64) (product.TraceSearchPage, error)
	Tail(ctx context.Context, target product.TraceTarget) (product.TraceChunk, error)
}
type TranscriptsPort interface {
	Around(ctx context.Context, sessionID string, sequence uint64) (product.TranscriptChunk, error)
	Newer(ctx context.Context, sessionID string, after uint64) (product.TranscriptChunk, error)
	Older(ctx context.Context, sessionID string, before uint64) (product.TranscriptChunk, error)
	Tail(ctx context.Context, sessionID string) (product.TranscriptChunk, error)
}
type TurnsPort interface {
	Active(id string) (executionID string, active bool)
	AnyActive() bool
	CancelQueued(ctx context.Context, id string, inputID string) error
	Continue(ctx context.Context, id string) (product.TurnStart, error)
	Edit(ctx context.Context, id string, turnID string, text string) (product.TurnStart, error)
	EditQueued(ctx context.Context, id string, inputID string, text string) (hub.PendingInput, error)
	Engine(id string) (engine.Description, bool)
	EngineCapabilities(engineID string) product.TurnCapabilities
	Interject(ctx context.Context, id string, executionID string, text string) (product.InterjectResult, error)
	Queue(ctx context.Context, id string, text string) (hub.PendingInput, error)
	Queued(ctx context.Context, id string) ([]hub.PendingInput, error)
	Regenerate(ctx context.Context, id string, turnID string) (product.TurnStart, error)
	SelectVersion(ctx context.Context, id string, lineID string) error
	SendQueued(ctx context.Context, id string, inputID string) (product.TurnStart, error)
	StopSubagent(ctx context.Context, id string, executionID string, childSessionID string) error
	Subagents(ctx context.Context, id string) (product.LiveSubagents, error)
	UndoChanges(ctx context.Context, session string, turn string, revision uint64) error
}
type WorkspaceFeaturesPort interface {
	DetectGit(ctx context.Context) error
	DisableGit(ctx context.Context, expected uint64) error
	EnableGit(ctx context.Context, expected uint64) error
	SetTurnChanges(ctx context.Context, expected uint64, on bool) error
	Snapshot() product.WorkspaceFeaturesView
}
type WorkspaceViewsPort interface {
	Read(ctx context.Context, id string) (hub.WorkspaceView, error)
	Save(ctx context.Context, view hub.WorkspaceView, expected uint64) (hub.WorkspaceView, error)
}
type Operations interface {
	AbandonWait(ctx context.Context, id string, target product.WaitTarget) error
	AddWorker(ctx context.Context, lead string, team string, name string, target hub.Target, accountAndBillingApproved bool) (hub.Worker, error)
	AdoptWorkerChanges(ctx context.Context, lead string, team string, worker string, evidenceID string, revision uint64, approved bool) (result hub.Worker, err error)
	ArchiveProjectSkill(ctx context.Context, workspace string, name string) (string, error)
	AudioPlayback(ctx context.Context, id string, branchID string, manifestURI string) (media.Manifest, []byte, error)
	AvailableTargets() []hub.Target
	BotOverview(ctx context.Context, leadSessionID string) (product.BotOverviewSnapshot, error)
	BotTriggersEnabled() bool
	BrowseAutomations(ctx context.Context) ([]hub.Automation, error)
	BrowseWorkspaceSessions(ctx context.Context, workspace string, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error)
	BrowseWorkspaces(ctx context.Context, query string, cursor hub.WorkspaceCursor, limit int) (hub.WorkspacePage, error)
	CancelContextCompaction(sessionID string)
	CaptureComposerFile(ctx context.Context, scope hub.ComposerDraftScope, path string) (hub.ComposerFile, error)
	CaptureComposerImage(ctx context.Context, scope hub.ComposerDraftScope, data []byte) (hub.ComposerFile, error)
	CaptureComposerText(ctx context.Context, scope hub.ComposerDraftScope, text string) (hub.ComposerFile, error)
	CaptureWorkspaceExcerpt(ctx context.Context, observed hub.Session, excerpt product.WorkspaceExcerpt) (hub.ComposerFile, error)
	CompanionExperienceEnabled() bool
	ComposerCatalog(ctx context.Context, id string, query product.ComposerCatalogQuery) (product.ComposerCatalogPage, error)
	ComposerEntry(ctx context.Context, id string, entryID string) (product.ComposerEntryDetail, error)
	ComposerFileRecord(ctx context.Context, selection product.ComposerFileSelection) (hub.ComposerFile, error)
	ComposerHomeCatalog(ctx context.Context, workspace string, query product.ComposerCatalogQuery) (product.ComposerCatalogPage, error)
	ComposerHomeEntry(ctx context.Context, workspace string, entryID string) (product.ComposerEntryDetail, error)
	ConfigureBotWakePolicy(ctx context.Context, leadSessionID string, policy product.AutoWakePolicy) error
	ContextCompactionPending(sessionID string) bool
	ContextCompactionSupported(detail hub.Detail) bool
	ContinueCompanionGroup(ctx context.Context, owner string, id string, expected uint64, target *product.WaitTarget, approved bool) (hub.CompanionRound, error)
	Create(ctx context.Context, title string, workspace string) (hub.Session, error)
	CreateBotEventRule(ctx context.Context, rule hub.BotEventRule) (hub.BotEventRule, error)
	CreateBotTrigger(ctx context.Context, trigger hub.BotTrigger) (hub.BotTrigger, error)
	CreateBotWebhookTrigger(ctx context.Context, owner string, targetKind hub.BotTriggerTargetKind, targetID string, title string, prompt string) (hub.BotTrigger, string, error)
	CreateComposerSession(ctx context.Context, captured hub.ComposerDraft, title string, workspace string) (hub.Session, hub.ComposerDraft, error)
	CreateWithRoute(ctx context.Context, title string, workspace string, target hub.Target) (hub.Session, error)
	DeleteBotEventRule(ctx context.Context, owner string, id string, expectedRev uint64) error
	DeleteBotTrigger(ctx context.Context, owner string, id string, expectedRev uint64) error
	DeleteCompanionExperience(ctx context.Context, owner string, id string, expectedRev uint64) error
	DraftAttachments(id string) []product.DraftAttachment
	DraftWorkspaceReferences(id string) []product.DraftWorkspaceReference
	EffectiveSettings(ctx context.Context, id string) (hub.Settings, error)
	EnableDurableWaits(ctx context.Context, id string, enabled bool) error
	EnqueueComposerWorkerFileDraft(ctx context.Context, lead string, team string, worker string, prompt string, claims []hub.ResourceClaim, selections []product.ComposerPreparation, references []product.DraftReferenceSelection, files []product.ComposerFileSelection) (hub.WorkerTask, error)
	ExportConversations(ctx context.Context, request product.ConversationExport, path string) (product.ConversationExportResult, error)
	FirstAvailableTarget(engine string) (hub.Target, bool)
	HasWorktrees() bool
	InspectCompatibility(ctx context.Context, id string, file string) (receipt compatibility.Receipt, err error)
	InspectorAt(ctx context.Context, id string, branchID string, path []product.ChildHop, query string, after uint64, highWater uint64) (product.InspectorPage, error)
	InspectorReadAt(ctx context.Context, id string, branchID string, path []product.ChildHop, uri string, offset int64) (agentcontext.TextPage, error)
	ListBotEventRules(ctx context.Context, owner string) ([]hub.BotEventRule, error)
	ListBotTriggers(ctx context.Context, owner string) ([]hub.BotTrigger, error)
	ListCompanionExperience(ctx context.Context, owner string, scope hub.CompanionExperienceScope, companionID string, includeArchived bool) ([]hub.CompanionExperienceItem, error)
	ListGroupSharedSpecIDs(ctx context.Context, owner string, groupID string) ([]string, error)
	ListWorkspaceDirectory(ctx context.Context, id string, branch string, dir string) (product.WorkspaceDirectoryListing, error)
	ListWorkspaceDirectoryProgress(ctx context.Context, id string, branch string, dir string, first int, emit func(product.WorkspaceDirectoryListing)) (product.WorkspaceDirectoryListing, error)
	MediaIndex(ctx context.Context, id string, branchID string, sourceURI string, after uint64, highWater uint64) (storage.ArtifactIndexPage, error)
	MediaManifest(ctx context.Context, id string, branchID string, manifestURI string) (media.Manifest, error)
	MediaPreview(ctx context.Context, id string, branchID string, manifestURI string) (media.Manifest, []byte, error)
	MediaReceipt(ctx context.Context, id string, branchID string, uri string) (media.Receipt, error)
	MediaReceipts(ctx context.Context, id string, branchID string, selectionID string, after uint64, highWater uint64) (storage.ArtifactIndexPage, error)
	MediaSelection(ctx context.Context, id string, branchID string, uri string) (media.Selection, error)
	MediaSelections(ctx context.Context, id string, branchID string, after uint64, highWater uint64) (storage.ArtifactIndexPage, error)
	MediaSources(ctx context.Context, id string, branchID string, after uint64, highWater uint64) (storage.ArtifactIndexPage, error)
	NewPrivateWorkspace() (string, error)
	NewTaskRoute() product.NewTaskRoute
	ObserveSessionActivity(id string) func(context.Context) (product.SessionActivity, error)
	OpenCompanion(ctx context.Context, owner string, id string, approved bool, reviewed ...hub.CompanionProfile) (hub.CompanionConversation, error)
	PendingApprovals(ctx context.Context, id string) ([]security.ApprovalRequest, error)
	PendingEngineInteractions(ctx context.Context, id string) ([]product.EngineInteraction, error)
	PendingInteractions(ctx context.Context, id string) ([]product.Interaction, error)
	PendingQuestions(ctx context.Context, id string) ([]interaction.Question, error)
	PinCompanionSkill(ctx context.Context, sourceSession string, name string, groupAllowed bool) (hub.CompanionSkill, error)
	PrepareComposerGoal(ctx context.Context, id string, workspace string, goalID string) (product.ComposerPreparation, error)
	PrepareComposerHomeSelection(ctx context.Context, workspace string, request product.ComposerSelectionRequest) (product.ComposerPreparation, error)
	PrepareComposerSelection(ctx context.Context, id string, request product.ComposerSelectionRequest) (product.ComposerPreparation, error)
	PrepareWorkspaceReference(ctx context.Context, id string, selection product.WorkspaceReferenceSelection) (product.DraftWorkspaceReference, error)
	PreviewWorkerChanges(ctx context.Context, lead string, team string, worker string) (result hub.Worker, err error)
	ProjectSkillForm(ctx context.Context, workspace string, name string) (product.SkillForm, error)
	ProjectSkills(ctx context.Context, workspace string) (product.ProjectSkills, error)
	ProvisionWorkerWorktree(ctx context.Context, lead string, team string, worker string, approved bool) (result hub.Worker, err error)
	ReadComposerFile(ctx context.Context, selection product.ComposerFileSelection, derivative bool, offset int64, limit int) (storage.ArtifactPage, error)
	ReadMediaArtifact(ctx context.Context, session string, branchID string, uri string) ([]byte, error)
	ReadWorkspaceArtifact(ctx context.Context, id string, branchID string, uri string, offset int64) (product.WorkspaceResourceBody, error)
	ReadWorkspaceFileBytes(ctx context.Context, id string, selection product.WorkspaceReferenceSelection, offset int64) (product.WorkspaceResourceBody, error)
	ReadWorkspaceFileImage(ctx context.Context, id string, selection product.WorkspaceReferenceSelection) (image.Image, error)
	ReadWorkspaceHTML(ctx context.Context, session string, branch string, name string) (product.HTMLBlock, error)
	ReadWorkspaceMedia(ctx context.Context, id string, selection product.WorkspaceReferenceSelection) ([]byte, error)
	ReadWorkspacePDFPage(ctx context.Context, id string, selection product.WorkspaceReferenceSelection, page int) ([]byte, int, error)
	ReadWorkspaceWorkbook(ctx context.Context, id string, selection product.WorkspaceReferenceSelection) ([]document.Worksheet, error)
	RemoveDraftAttachment(id string, draftID string)
	RemoveDraftWorkspaceReference(id string, draftID string)
	RemoveWorkerWorktree(ctx context.Context, lead string, team string, worker string, revision uint64, snapshot string, approved bool) (result hub.Worker, err error)
	RequestContextCompaction(ctx context.Context, sessionID string) error
	ResetShellOwner(ctx context.Context, id string, branchID string) error
	ResolveWait(ctx context.Context, id string, answer product.WaitResolution) error
	RespondApproval(ctx context.Context, id string, requestID string, allowed bool) error
	RespondEnginePermission(ctx context.Context, id string, handle product.EngineInteractionHandle, allow bool) error
	RespondEngineUserInput(ctx context.Context, id string, handle product.EngineInteractionHandle, response engine.UserInputResponse) error
	RespondQuestion(ctx context.Context, id string, questionID string, answer interaction.Answer) error
	RestoreComposerFileSelections(ctx context.Context, draft hub.ComposerDraft) ([]product.ComposerFileSelection, map[string]hub.ComposerFile, error)
	RestoreProjectSkill(ctx context.Context, workspace string, receipt string) error
	ResumeWait(ctx context.Context, id string, target product.WaitTarget) (string, error)
	RevalidateComposerPreparation(ctx context.Context, id string, prepared product.ComposerPreparation) error
	ReviewCompanionRound(ctx context.Context, owner string, id string) (product.CompanionRoundReview, error)
	ReviewWorkerRemoval(ctx context.Context, lead string, team string, worker string) (result hub.Worker, err error)
	RunCompanionGroup(ctx context.Context, owner string, id string, expected uint64, prompt string, members []string, approved bool, approvedProfiles ...hub.CompanionProfile) (out hub.CompanionRound, result error)
	RuntimeAction(ctx context.Context, kind string, id string, action string, expected string) (product.RuntimeTarget, error)
	RuntimeCount() int
	RuntimeSnapshot(ctx context.Context) (product.RuntimeSnapshot, error)
	SaveCompanionExperience(ctx context.Context, item hub.CompanionExperienceItem) (hub.CompanionExperienceItem, error)
	SaveCompanionGroup(ctx context.Context, g hub.CompanionGroup, expected uint64) (hub.CompanionGroup, error)
	SaveCompanionProfile(ctx context.Context, p hub.CompanionProfile, expected uint64) (hub.CompanionProfile, error)
	SaveInspectorBundleAt(ctx context.Context, id string, branchID string, path []product.ChildHop, highWater uint64, children bool) (product.InspectorExport, error)
	SaveProjectSkillForm(ctx context.Context, workspace string, original string, form product.SkillForm) error
	SaveSessionModelOptions(ctx context.Context, edit hub.SessionModelOptionsUpdate) (hub.SessionModelOptionsSnapshot, error)
	SchedulerSnapshot(ctx context.Context) product.SchedulerSnapshot
	SearchComposerFileCandidates(ctx context.Context, scope hub.ComposerDraftScope, workspace string, query string, limit int) (product.ComposerFileCandidatePage, error)
	SelectBranch(ctx context.Context, id string, branchID string, reason string) (hub.Branch, error)
	SessionModelOptions(ctx context.Context, id string) (hub.SessionModelOptionsSnapshot, error)
	SessionSettings(ctx context.Context, sessionID string) (hub.Settings, error)
	SetAutomationEnabled(ctx context.Context, owner string, id string, revision uint64, enabled bool, approved bool) (hub.Automation, error)
	SetBotEventRuleEnabled(ctx context.Context, owner string, id string, expectedRev uint64, enabled bool, approved bool) (hub.BotEventRule, error)
	SetBotTriggerEnabled(ctx context.Context, owner string, id string, expectedRev uint64, enabled bool, approved bool) (hub.BotTrigger, error)
	SetCompanionExperienceGroupAllowed(ctx context.Context, owner string, id string, expectedRev uint64, allowed bool) (hub.CompanionExperienceItem, error)
	SetCompanionExperienceStatus(ctx context.Context, owner string, id string, expectedRev uint64, status hub.CompanionExperienceStatus) (hub.CompanionExperienceItem, error)
	SetCompatibilityFile(ctx context.Context, id string, file string) error
	SetDefaultModel(ctx context.Context, base hub.Preferences, target hub.Target) (hub.Preferences, error)
	SetFallback(ctx context.Context, id string, targets []hub.Target) error
	SetGroupSharedSpecLinked(ctx context.Context, owner string, groupID string, itemID string, linked bool) error
	SetPermissionPolicy(ctx context.Context, id string, policy hub.PermissionPolicy, confirmed bool) error
	SetPlanMode(ctx context.Context, id string, enabled bool) error
	SetSkillsSwitch(ctx context.Context, sessionID string, enabled bool) error
	ShellJobs(ctx context.Context, id string) ([]product.ShellJob, error)
	SkillProjects(ctx context.Context, worktrees []hub.WorktreeScope, limit int) (product.SkillProjectList, error)
	StopBotWithChildren(ctx context.Context, leadSessionID string, executionID string) error
	StopCompanionGroup(ctx context.Context, owner string, groupID string, roundID string, expected uint64, operationID string) error
	StopShellJob(ctx context.Context, id string, branchID string, job string) error
	StorageUsage(ctx context.Context) (product.StorageUsage, error)
	SubmitArtifactFeedback(ctx context.Context, req product.ArtifactFeedbackSubmitRequest) (product.ArtifactFeedbackSubmitResult, error)
	SplitChatTarget(ctx context.Context, lead, session string) (product.SplitChatTarget, error)
	WorkerThread(ctx context.Context, lead, team, worker string, after, before uint64) (product.WorkerThread, error)
	PostWorkerNote(ctx context.Context, lead, team, worker, body string) (hub.TeamMessage, error)
	SubmitCompanion(ctx context.Context, owner string, id string, prompt string, approved bool, approvedProfiles ...hub.CompanionProfile) (string, error)
	SubmitComposerFileDraft(ctx context.Context, id string, prompt string, selections []product.ComposerPreparation, legacy []product.DraftReferenceSelection, captured []product.ComposerFileSelection) (string, error)
	SwitchTarget(ctx context.Context, id string, target hub.Target, reason string) (hub.Branch, error)
	TeamPendingInteractions(ctx context.Context, leadSessionID string) ([]product.WorkerPendingInteraction, error)
	TerminateCompanionGroup(ctx context.Context, owner string, id string, expected uint64, confirmed bool) (hub.CompanionRound, error)
	Upload(ctx context.Context, id string, path string) (product.DraftAttachment, error)
	ValidateTarget(target hub.Target) error
	Waits(ctx context.Context, id string) (product.WaitView, error)
	WatchWorkspaceDirectories(ctx context.Context, id string, branch string, dirs []string, notify func([]string)) error
	WatchWorkspaceFile(ctx context.Context, id string, branch string, relative string, notify func()) error
	WorkerPatch(ctx context.Context, lead string, team string, worker string, evidenceID string, offset int) (product.WorktreePatchPage, error)
	WorkspaceDirectoryUpdates(ctx context.Context, id string, branch string, dirs map[string]string) (map[string]product.WorkspaceDirectoryListing, error)
	WorkspaceFileIndex(ctx context.Context, id string, branch string) (product.WorkspaceFileIndex, error)
	WorkspaceFileTab(ctx context.Context, id string, path string) (hub.WorkspaceTab, error)
	WorkspaceResource(ctx context.Context, id string, tab hub.WorkspaceTab) (product.WorkspaceResourcePage, error)
	WorkspaceSearchIndex(ctx context.Context, id string, branch string) (product.WorkspaceFileIndex, error)
}
type PullRequestsPort interface {
	Config(ctx context.Context) (hub.PullRequestConfig, error)
	Merge(ctx context.Context, req hub.PullRequestMergeRequest) (hub.PullRequestOp, error)
	Override(ctx context.Context, req hub.PullRequestOverrideRequest) (hub.PullRequestOp, error)
	PreflightConflicts(ctx context.Context, workspace string, baseRef string, headSHA string, number int) (hub.PullRequestConflictPreflight, error)
	Refresh(ctx context.Context, query hub.PullRequestQuery) (hub.PullRequestSnapshot, error)
	SaveConfig(ctx context.Context, next hub.PullRequestConfig) (hub.PullRequestConfig, error)
	Snapshot(ctx context.Context, query hub.PullRequestQuery) (hub.PullRequestSnapshot, error)
}
type WorkspacePort interface {
	Active(string) (string, bool)
	Detail(context.Context, string) (hub.Detail, error)
	RespondInteraction(context.Context, string, product.Interaction, product.InteractionResponse) error
	Stop(context.Context, string, string) error
}

func Local(s *product.HubService) *Client {
	if s == nil {
		return nil
	}
	c := &Client{Description: Description{DataDirectory: s.DataDirectory, LaunchEngine: s.LaunchEngine, DefaultTarget: s.DefaultTarget, Targets: s.Targets, Demo: s.Demo}, Operations: s, Workspace: s.Workspace()}
	if s.Attention != nil {
		c.Attention = s.Attention
	}
	if s.Automations != nil {
		c.Automations = s.Automations
	}
	if s.Changes != nil {
		c.Changes = s.Changes
	}
	if s.Companions != nil {
		c.Companions = s.Companions
	}
	if s.ComposerDrafts != nil {
		c.ComposerDrafts = s.ComposerDrafts
	}
	if s.Connections != nil {
		c.Connections = s.Connections
	}
	if s.Connectors != nil {
		c.Connectors = s.Connectors
	}
	if s.ConversationTabs != nil {
		c.ConversationTabs = s.ConversationTabs
	}
	if s.Conversations != nil {
		c.Conversations = s.Conversations
	}
	if s.Developer != nil {
		c.Developer = s.Developer
	}
	if s.DeveloperWorkspaces != nil {
		c.DeveloperWorkspaces = s.DeveloperWorkspaces
	}
	if s.Gateway != nil {
		c.Gateway = s.Gateway
	}
	if s.GitReview != nil {
		c.GitReview = s.GitReview
	}
	if s.Goals != nil {
		c.Goals = s.Goals
	}
	if s.LocalEngines != nil {
		c.LocalEngines = s.LocalEngines
	}
	if s.Memory != nil {
		c.Memory = s.Memory
	}
	if s.Plugins != nil {
		c.Plugins = s.Plugins
	}
	if s.Preferences != nil {
		c.Preferences = s.Preferences
	}
	if s.PullRequests != nil {
		c.PullRequests = s.PullRequests
	}
	if s.Search != nil {
		c.Search = s.Search
	}
	if s.Settings != nil {
		c.Settings = s.Settings
	}
	if s.SubagentTranscripts != nil {
		c.SubagentTranscripts = s.SubagentTranscripts
	}
	if s.Teams != nil {
		c.Teams = s.Teams
	}
	if s.Traces != nil {
		c.Traces = s.Traces
	}
	if s.Transcripts != nil {
		c.Transcripts = s.Transcripts
	}
	if s.Turns != nil {
		c.Turns = s.Turns
	}
	if s.WorkspaceFeatures != nil {
		c.WorkspaceFeatures = s.WorkspaceFeatures
	}
	if s.WorkspaceViews != nil {
		c.WorkspaceViews = s.WorkspaceViews
	}
	return c
}
