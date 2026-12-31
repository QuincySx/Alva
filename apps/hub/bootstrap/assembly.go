package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	browserextension "github.com/QuincySx/Alva/extension/browser"
	compatibilityextension "github.com/QuincySx/Alva/extension/compatibility"
	diagnostictools "github.com/QuincySx/Alva/extension/diagnostics"
	filetools "github.com/QuincySx/Alva/extension/files"
	"github.com/QuincySx/Alva/extension/hooks"
	"github.com/QuincySx/Alva/extension/loader"
	managedmcp "github.com/QuincySx/Alva/extension/mcp"
	mediaextension "github.com/QuincySx/Alva/extension/media"
	memoryplugin "github.com/QuincySx/Alva/extension/memory"
	"github.com/QuincySx/Alva/extension/ptc"
	"github.com/QuincySx/Alva/extension/shell"
	skillextension "github.com/QuincySx/Alva/extension/skill"
	"github.com/QuincySx/Alva/extension/subagent"
	"github.com/QuincySx/Alva/harness"
	"github.com/QuincySx/Alva/harness/coding"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/engine/alva"

	"github.com/QuincySx/Alva/integration/llm/provider"
	mcpprotocol "github.com/QuincySx/Alva/integration/protocol/mcp"
	"github.com/QuincySx/Alva/integration/protocol/skill"
	"github.com/QuincySx/Alva/platform/host"
	browserhost "github.com/QuincySx/Alva/platform/host/browser"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	"github.com/QuincySx/Alva/platform/system/document"
	"github.com/QuincySx/Alva/platform/system/keychain"
	nativemedia "github.com/QuincySx/Alva/platform/system/media"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
	ownedprocess "github.com/QuincySx/Alva/platform/system/process"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/memory"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type ExternalEngine struct {
	Vendor              string
	Command             string
	PrefixArgs          []string
	Env                 map[string]string
	Transport           string
	CodexSandbox        string
	CodexApprovalPolicy string
	// CLIConfigDirectory reuses a complete explicit vendor CLI configuration.
	// The CLI alone reads it; this assembly only validates its canonical directory.
	CLIConfigDirectory string
	// NativeProfile (Claude stream-json only) runs the CLI with the native HOME
	// and no CLAUDE_CONFIG_DIR so it uses the user's own login; CLIConfigDirectory
	// must be that home's .claude. Only a confirmed "使用本机账号" choice sets it.
	NativeProfile      bool
	ApprovedHostAccess bool
	resolveConnection  func(context.Context, engine.Request) (map[string]string, []string, error)
}
type Config struct {
	Calls         coding.Calls
	OpenStores    StoresFactory
	OpenMemory    MemoryFactory
	OpenBindings  BindingsFactory
	DataDirectory string
	// Demo selects the offline deterministic fixture. It exists for tests, the
	// smoke QA build and the standalone CLI/server fixtures only; the shipped
	// desktop never sets it. With Demo false and no ProviderKind the
	// application is connections-only: models come from saved Connections and
	// configured external engines, and no built-in route is offered.
	Demo bool
	// OfflineDemo strictly refuses executing saved live-Connection routes when
	// Demo is set (used by explicit `alva-hub --demo` invocations).
	OfflineDemo bool
	// SkipBackgroundSearchIndex constructs SearchService for direct reads
	// without starting the background history backfill goroutine (used by cold
	// read-only CLI commands). Zero keeps backfill enabled.
	SkipBackgroundSearchIndex bool
	// DefaultEngine explicitly chooses the initial route from configured engines.
	// Empty/alva keeps the built-in route; it never starts a CLI or retargets saved sessions.
	// A launch flag wins over the application default model (Preferences.DefaultModel):
	// a named external engine is the new-task route, and a named engine (alva too)
	// limits the default/automatic rules to itself. See product.HubService.NewTaskRoute.
	DefaultEngine string
	ProviderKind  provider.Kind
	Provider      provider.Config
	// ImageCapable is an operator declaration for exactly ProviderKind/Model.
	// No protocol, model name or external route implies this capability.
	ImageCapable               bool
	audioCapable, videoCapable bool // Bound by the resolved connection, never inferred from a name.
	// FallbackKeys are the remaining saved keys of a connection route, in use
	// order after Provider.APIKey. They are set only by connection resolution;
	// each model call starts at Provider.APIKey and relays on rate-limit,
	// credential or payment rejection before any output (key_relay.go).
	FallbackKeys []string
	// DeveloperRoutes are explicit extra model routes for developer tests/evals.
	// They never change conversation routes or confer external CLI account access.
	DeveloperRoutes []developer.Route
	External        []ExternalEngine
	// EnginePlugins selects the application registry. Nil supplies all built-ins; a non-nil slice is the exact selection.
	EnginePlugins         []EnginePlugin
	GitExecutable         string
	GitHostAccessApproved bool
	// TurnChanges explicitly enables bounded workspace snapshots before execution.
	TurnChanges bool
	// WorkspaceFeatures installs the application-level "Git 与改动保存点"
	// choices: a saved Git approval builds the same Git owner as
	// GitExecutable+GitHostAccessApproved on the next start, and the saved
	// savepoint switch records like TurnChanges and changes live. The flags win.
	WorkspaceFeatures bool
	// DetectGit replaces locating Git (tests); nil uses the current user's
	// login PATH and well-known install directories.
	DetectGit *localcli.Environment
	// LocalEngines installs the application-level choice of locally installed
	// Agent CLIs (settings "使用本机账号"): saved choices register at Open and
	// later choices register live. External flags for the same vendor win.
	LocalEngines bool
	// DetectLocalEngines replaces locating installed CLIs (tests); nil uses the
	// current user's login PATH and well-known install directories.
	DetectLocalEngines *localcli.Environment
	// OpenPlugins optionally overrides opening the dedicated plugins/registry.sqlite
	// store. Nil defaults to LocalPluginRegistry.
	OpenPlugins PluginRegistryFactory
	// OpenRemoteCommands optionally overrides opening the dedicated
	// remote/commands.sqlite idempotency journal. Nil defaults to LocalRemoteCommandStore.
	OpenRemoteCommands RemoteCommandFactory
	// OpenSearchIndex optionally overrides opening the dedicated rebuildable
	// search/index.sqlite projection. Nil defaults to LocalSearchIndex.
	OpenSearchIndex SearchIndexFactory
	// Features selects which optional subsystems Open mounts. Nil defaults to
	// DefaultFeatures() so existing callers retain the full Hub profile.
	Features *FeatureSet
	// Modules registers additional explicit lifecycle modules (for example
	// test or extension background-retention modules) without modifying hosts.
	Modules []Module
	// AttentionSources registers optional read-only contributors into the core
	// Attention Inbox projection (for example future GitHub PR or Offer modules).
	AttentionSources []product.AttentionSource
	// PullRequestProvider optionally overrides the GitHub PR remote provider
	// (tests or custom transports). Nil defaults to explicit localcli gh CLI.
	PullRequestProvider hub.PullRequestProvider
	// PullRequestConflicts optionally overrides zero-token merge-tree conflict preflight.
	PullRequestConflicts hub.PullRequestConflictChecker
	// MCPVault stores MCP OAuth authorizations. Nil opens the system
	// keychain on first OAuth use; there is no plaintext fallback.
	MCPVault keychain.Vault
}
type Application struct {
	Store      ProductStorage
	coreStore  CoreProductStorage
	Repository storage.Repository
	Runtime    *hub.Runtime
	Scheduler  *product.AdmissionScheduler
	Approvals  *host.ApprovalBroker
	Questions  *host.QuestionBroker
	Shells     *shell.Sessions
	Targets    []hub.Target
	Service    *product.HubService
	// externalMu guards external/uninstalledBindings/local because a saved
	// local engine can register after Open; Close sets externalClosed.
	plugins        []EnginePlugin
	externalMu     sync.Mutex
	externalClosed bool
	external       []ExternalAdapter
	local          map[string]localRegistration
	// Factories may return a resource alongside an error. Until an adapter
	// accepts ownership, the application retains that exact supplied store.
	uninstalledBindings []storage.BindingStore
	closeMu             sync.Mutex
	closed              bool
	closeErr            error
	memoryMu            sync.Mutex
	memory              storage.MemoryStore
	memoryErr           error
	openMemory          MemoryFactory
	pendingMu           sync.Mutex
	pending             map[*ownedRunner]struct{}
	mcp                 *mcpConnector
	git                 *worktree.Manager
	changes             *product.TurnChangesService
	savepoints          *savepointsModule
	pluginRegistry      PluginStorage
	remoteCommands      RemoteCommandStorage
	searchIndex         SearchIndexStorage
	features            FeatureSet
	modules             *moduleSet
	// deps accumulates the HubService owners as Open builds them, so a failed
	// Open closes exactly what exists and the final service is built once.
	deps product.HubServiceDependencies
}

// Features returns the effective FeatureSet this Application was opened with.
func (a *Application) Features() FeatureSet { return a.features }

// RemoteCommands returns the narrow remote-command persistence port for
// invitation hosts without coupling them to product.ServiceStore.
func (a *Application) RemoteCommands() hub.RemoteCommandStore {
	if !a.features.Remote {
		return nil
	}
	if a.remoteCommands != nil {
		return a.remoteCommands
	}
	store, _ := a.coreStore.(hub.RemoteCommandStore)
	return store
}

// Open uses only the factories selected by the program. It creates no session,
// executes no model/CLI/MCP process, and discovers no ambient account material.
// A failed construction normally returns nil. If physical cleanup is incomplete,
// it returns the retained Application with the error so Close can be retried.
func Open(ctx context.Context, config Config) (application *Application, result error) {
	config, flagged, connectionsOnly, err := validateConfig(config)
	if err != nil {
		return nil, err
	}
	dir, err := private.EnsureDir(config.DataDirectory)
	if err != nil {
		return nil, err
	}
	a := &Application{plugins: config.EnginePlugins, openMemory: config.OpenMemory, mcp: newMCPConnector(config.MCPVault), features: config.effectiveFeatures(), modules: newModuleSet()}
	defer func() {
		if result != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result = errors.Join(result, a.Close(cleanup))
			if !a.closed {
				application = a
			}
		}
	}()
	features, toolLocks, err := a.openCoreStoresAndServices(ctx, config, dir, connectionsOnly)
	if err != nil {
		return nil, err
	}
	store, repository := a.coreStore, a.Repository
	adapter := alva.NewConfigured(a.buildAlvaRunnerFactory(config, dir, connectionsOnly, alvaRunnerServices{store: store, repository: repository, approvals: a.Approvals, connections: a.deps.Connections, toolLocks: toolLocks, cooldown: a.Scheduler.Cooldown()}), func(ctx context.Context, nativeID, requestID string, decision engine.PermissionDecision) error {
		if a.Service == nil {
			return errors.New("product permission service unavailable")
		}
		return a.Service.RespondNativeApproval(ctx, "alva", nativeID, requestID, decision.Allow)
	}, alva.FactoryOptions{SystemPrompt: true, MaxTurns: true, Generation: true, DurableWaits: true, FileInputs: true, SkillInputs: true, ContextCompaction: true, Interjection: true, Fork: true, ChildControl: true, CheckFork: func(ctx context.Context, fork engine.ForkPoint) error {
		return checkForkedConversation(ctx, repository, store, fork)
	}})
	inspector, err := alva.NewRepositoryInspector(repository)
	if err != nil {
		return nil, err
	}
	descriptor := adapter.Descriptor()
	descriptor.Inspector = inspector
	if !config.Demo && !connectionsOnly {
		descriptor.Config.ProviderProtocol = string(config.ProviderKind)
		descriptor.Config.SupportsCustomHTTPHeaders = true
	}
	if err = a.Runtime.RegisterDescriptor("alva", descriptor); err != nil {
		return nil, err
	}
	target := hub.Target{EngineID: "alva", ModelID: "local-demo", ProviderID: "local", AccountSource: "local-fixture", BillingRoute: "no-billing"}
	if connectionsOnly {
		target = hub.UnconfiguredTarget()
	} else if !config.Demo {
		target.ModelID = config.Provider.Model
		target.ProviderID = string(config.ProviderKind)
		target.AccountSource = hub.ExplicitProviderAccount
		target.BillingRoute = config.Provider.Endpoint
		a.deps.LaunchImageCapable = config.ImageCapable
	}
	if err = a.openExternalAndFeatureServices(ctx, config, dir, features, flagged, target, connectionsOnly); err != nil {
		return nil, err
	}
	service, err := product.NewHubServiceWithDependencies(a.deps)
	if err != nil {
		return nil, err
	}
	service.SetScheduler(a.Scheduler)
	a.Targets = append([]hub.Target(nil), service.Targets...)
	a.Service = service
	if err = a.registerServiceModules(service, config.Modules); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *Application) registerServiceModules(service *product.HubService, extra []Module) error {
	if service.Automations != nil {
		if err := a.modules.register(newAutomationsModule(service.Automations, a.deps.AutomationStore)); err != nil {
			return err
		}
	}
	if service.Teams != nil {
		if err := a.modules.register(newTeamsModule(service.Teams)); err != nil {
			return err
		}
	}
	if service.BotTriggers != nil {
		if err := a.modules.register(newBotTriggersModule(service.BotTriggers, a.deps.BotTriggerStore)); err != nil {
			return err
		}
	}
	for _, mod := range extra {
		if err := a.modules.register(mod); err != nil {
			return err
		}
	}
	return a.modules.validate()
}

// validateConfig checks the explicit recipe and returns a defensive copy with
// canonical external CLI directories, the set of configured external vendors
// and whether the application is connections-only (no startup model route).
func validateConfig(config Config) (Config, map[string]bool, bool, error) {
	if config.OpenStores == nil {
		return config, nil, false, errors.New("Hub assembly requires an explicit storage factory")
	}
	if config.DataDirectory == "" {
		return config, nil, false, errors.New("explicit data directory required")
	}
	plugins, err := enginePlugins(config.EnginePlugins)
	if err != nil {
		return config, nil, false, err
	}
	config.EnginePlugins = plugins
	if config.OfflineDemo && !config.Demo {
		return config, nil, false, errors.New("offline demo refusal requires Demo mode")
	}
	if config.Demo && config.ImageCapable {
		return config, nil, false, errors.New("demo model does not claim image capability; operator declaration requires an explicit live route")
	}
	if !config.Demo {
		if config.ProviderKind == "" {
			if config.Provider.Endpoint != "" || config.Provider.Model != "" || config.Provider.APIKey != "" || len(config.Provider.Headers) > 0 || config.ImageCapable {
				return config, nil, false, errors.New("explicit provider protocol required for a startup model route")
			}
		} else if _, err := provider.Build(config.ProviderKind, config.Provider); err != nil {
			return config, nil, false, err
		}
	} else if config.Provider.Endpoint != "" || config.Provider.Model != "" || config.Provider.APIKey != "" || len(config.Provider.Headers) > 0 {
		return config, nil, false, errors.New("provider configuration cannot be silently ignored in demo mode")
	}
	connectionsOnly := !config.Demo && config.ProviderKind == ""
	headers := make(map[string]string, len(config.Provider.Headers))
	for k, v := range config.Provider.Headers {
		headers[k] = v
	}
	config.Provider.Headers = headers
	config.External = append([]ExternalEngine(nil), config.External...)
	seen := make(map[string]bool)
	for index, entry := range config.External {
		if !entry.ApprovedHostAccess || entry.Command == "" {
			return config, nil, false, errors.New("explicit external executable and host/account access approval required")
		}
		plugin, ok := findPlugin(plugins, entry.Vendor)
		if !ok || seen[entry.Vendor] {
			return config, nil, false, errors.New("unique supported external engine identity required")
		}
		if err := plugin.validateEntry(entry); err != nil {
			return config, nil, false, err
		}
		if entry.CLIConfigDirectory != "" {
			if !filepath.IsAbs(entry.CLIConfigDirectory) {
				return config, nil, false, errors.New("explicit CLI configuration requires an absolute existing directory")
			}
			canonical, err := filepath.EvalSymlinks(entry.CLIConfigDirectory)
			if err != nil {
				return config, nil, false, errors.New("explicit CLI configuration directory is unavailable")
			}
			info, err := os.Stat(canonical)
			if err != nil || !info.IsDir() {
				return config, nil, false, errors.New("explicit CLI configuration must be an existing directory")
			}
			config.External[index].CLIConfigDirectory = canonical
		}
		config.External[index].PrefixArgs = slices.Clone(entry.PrefixArgs)
		config.External[index].Env = maps.Clone(entry.Env)
		seen[entry.Vendor] = true
	}
	if config.DefaultEngine != "" && config.DefaultEngine != "alva" && !seen[config.DefaultEngine] {
		return config, nil, false, errors.New("default engine must be an explicitly configured external engine")
	}
	return config, seen, connectionsOnly, nil
}

// openCoreStoresAndServices opens the selected stores and the owners that need
// nothing beyond them (Runtime, brokers, Git/savepoint ownership, search,
// connections, drafts and the other storage-backed services). Each service is
// recorded in a.deps as soon as it exists so a failed Open can still close it.
func (a *Application) openCoreStoresAndServices(ctx context.Context, config Config, dir string, connectionsOnly bool) (workspaceFeaturePlan, *core.ToolLockRegistry, error) {
	selected, err := config.OpenStores(ctx, dir)
	if !storage.Missing(selected.Product) {
		a.Store = selected.Product
		a.coreStore = selected.Product
	} else if !storage.Missing(selected.Core) {
		a.coreStore = selected.Core
		if full, ok := selected.Core.(ProductStorage); ok {
			a.Store = full
		}
	}
	if !storage.Missing(selected.Sessions) {
		a.Repository = selected.Sessions
	}
	if err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if a.coreStore == nil || a.Repository == nil {
		return workspaceFeaturePlan{}, nil, errors.New("storage factory returned incomplete or typed-nil providers")
	}
	store, repository := a.coreStore, a.Repository
	autoStore, err := selectAutomationsStore(store, a.features)
	if err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	botSel, err := selectBotStores(store, a.features)
	if err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	a.Shells = shell.NewSessions()
	features, err := planWorkspaceFeatures(ctx, config, store)
	if err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if err = a.mountGitWorktreesModule(dir, features); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	var runtimeOptions []hub.RuntimeOption
	a.savepoints, err = mountSavepointsModule(dir, store, a.git, a.features.Savepoints, features)
	if err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if a.savepoints != nil {
		a.changes = a.savepoints.service
		runtimeOptions = append(runtimeOptions, hub.WithTurnChangeRecorder(a.changes))
	}
	a.Scheduler = product.NewAdmissionScheduler(product.SchedulerConfig{})
	runtimeOptions = append(runtimeOptions, hub.WithAdmissionScheduler(a.Scheduler))
	runtime := hub.NewWithWaits(store, runtimeOptions...)
	a.Runtime = runtime
	approvals := host.NewApprovalBroker(32)
	a.Approvals = approvals
	a.Questions, err = host.NewQuestionBroker(32)
	if err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	toolLocks, err := core.NewToolLockRegistry(128)
	if err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	a.deps.Store, a.deps.Runtime, a.deps.Repository, a.deps.DataDirectory, a.deps.Demo = serviceStoreForFeatures(store, a.features), runtime, repository, dir, config.Demo
	a.deps.ExplicitOptionalModules = true
	a.deps.AutomationStore = autoStore
	a.deps.TeamStore = botSel.teamStore
	a.deps.BotTriggerStore = botSel.botTriggerStore
	a.deps.AttentionSources = append([]product.AttentionSource(nil), config.AttentionSources...)
	if err = a.mountGitHubPRsModule(config, dir, features.gitExecutable); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	a.deps.Approvals, a.deps.Questions, a.deps.Shells = a.Approvals, a.Questions, a.Shells
	a.deps.Changes, a.deps.Worktrees, a.deps.MCPConnector = a.changes, a.git, a.mcp
	if config.OpenMemory != nil {
		a.deps.WorkspaceMemory = a.workspaceMemory
	}
	a.deps.Transcripts = &product.TranscriptService{Store: store}
	if err = a.mountSearchModule(ctx, config, dir, store); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	a.deps.Documents = document.NewProcessor()
	if a.deps.Goals, err = product.NewGoalsService(store, store, repository); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if a.features.Bot {
		if a.deps.Companions, err = product.NewCompanionService(botSel.companionStore); err != nil {
			return workspaceFeaturePlan{}, nil, err
		}
		if err = a.modules.register(newCompanionsModule(a.deps.Companions)); err != nil {
			return workspaceFeaturePlan{}, nil, err
		}
	}
	if a.deps.WorkspaceViews, err = product.NewWorkspaceViewsService(store); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if err = a.mountPluginsModule(ctx, config, dir); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if err = a.mountRemoteModule(ctx, config, dir); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if a.deps.ComposerDrafts, err = product.NewComposerDraftsService(store); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if a.deps.Preferences, err = product.NewPreferencesService(ctx, store); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if a.deps.Connections, err = product.NewConnectionsService(ctx, store); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	connections := a.deps.Connections
	// Saved routes execute against their newest connection facts.
	runtime.SetRouteResolver(connections)
	a.deps.ValidateWaitRecipe = func(ctx context.Context, branch hub.Branch, settings hub.Settings) error {
		detail, err := store.Detail(ctx, branch.SessionID)
		if err != nil {
			return err
		}
		if a.features.Bot {
			if settings, err = applyCompanionIsolation(ctx, store, branch.SessionID, settings); err != nil {
				return err
			}
		}
		log, err := repository.OpenSession(ctx, branch.SessionID, branch.NativeSessionID)
		if err != nil {
			return err
		}
		compatibilitySHA, err := compatibilityFingerprint(ctx, detail.Session.Workspace, settings.CompatibilityFile)
		if err != nil {
			return err
		}
		if config.OfflineDemo && product.IsConnectionTarget(branch.Target) {
			return errors.New("demo mode refuses live saved-connection routes")
		}
		runConfig, err := resolveConnectionConfig(ctx, config, connections, branch.Target, branch.SessionID)
		if err != nil {
			return err
		}
		hash, err := hubWaitRecipe(runConfig, detail.Session.Workspace, branch.Target, settings, compatibilitySHA)
		if err != nil {
			return err
		}
		return checkHubWaitRecipe(ctx, repository, branch.SessionID, log, hash, true)
	}
	var secrets []string
	if config.Provider.APIKey != "" {
		secrets = append(secrets, config.Provider.APIKey)
	}
	if redactor, redactErr := redaction.NewRedactor(secrets...); redactErr == nil {
		runtime.SetErrorRedactor(redactor.Text)
	}
	if err = a.mountDeveloperModule(config, connections, connectionsOnly); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	if err = a.mountGatewayModule(config, connectionsOnly); err != nil {
		return workspaceFeaturePlan{}, nil, err
	}
	return features, toolLocks, nil
}

// alvaRunnerServices are the owners one Alva attempt consumes. The product
// HubService itself is built after the runner factory exists, so the factory
// reads it from a.Service when an attempt actually starts.
type alvaRunnerServices struct {
	store       CoreProductStorage
	repository  storage.Repository
	approvals   *host.ApprovalBroker
	connections *product.ConnectionsService
	toolLocks   *core.ToolLockRegistry
	cooldown    *product.CooldownTracker
}

// buildAlvaRunnerFactory returns the per-attempt native Alva assembly: it
// re-resolves the saved route, settings, tools and plugins for exactly one
// attempt and hands the adapter an owned runner whose resources close with it.
func (a *Application) buildAlvaRunnerFactory(config Config, dir string, connectionsOnly bool, svc alvaRunnerServices) func(context.Context, string, engine.Request, bool) (harness.Runner, error) {
	store, repository, approvals, toolLocks := svc.store, svc.repository, svc.approvals, svc.toolLocks
	return func(ctx context.Context, nativeID string, request engine.Request, resume bool) (_ harness.Runner, factoryErr error) {
		a.pendingMu.Lock()
		var previous []*ownedRunner
		for resource := range a.pending {
			previous = append(previous, resource)
		}
		a.pendingMu.Unlock()
		for _, resource := range previous {
			if resource.ownerID == request.OwnerID && !resource.CleanupComplete() {
				return nil, errors.New("previous native resources are not physically cleaned up; close/retry cleanup before another Turn")
			}
		}
		owned := &ownedRunner{nativeID: nativeID, ownerID: request.OwnerID}
		owned.onClosed = func() { a.pendingMu.Lock(); delete(a.pending, owned); a.pendingMu.Unlock() }
		a.pendingMu.Lock()
		if a.pending == nil {
			a.pending = make(map[*ownedRunner]struct{})
		}
		a.pending[owned] = struct{}{}
		a.pendingMu.Unlock()
		var loaded []attemptResource
		var workspace *workspacefs.Workspace
		var skillFiles *skill.FS
		defer func() {
			if factoryErr != nil {
				owned.workspace, owned.skills, owned.resources = workspace, skillFiles, loaded
				factoryErr = errors.Join(factoryErr, owned.Close(context.WithoutCancel(ctx)))
			}
		}()
		// A persisted route is a factual claim, not a label. Refuse a different
		// model/provider/account/billing route instead of silently using this closure.
		expected := hub.Target{ModelID: "local-demo", ProviderID: "local", AccountSource: "local-fixture", BillingRoute: "no-billing"}
		if !config.Demo {
			expected.ModelID = config.Provider.Model
			expected.ProviderID = string(config.ProviderKind)
			expected.AccountSource = hub.ExplicitProviderAccount
			expected.BillingRoute = config.Provider.Endpoint
		}
		runConfig := config
		requestTarget := hub.Target{EngineID: "alva", ModelID: request.Model, ProviderID: request.Provider, AccountSource: request.AccountSource, BillingRoute: request.BillingRoute}
		if product.IsConnectionTarget(requestTarget) {
			if config.OfflineDemo {
				return nil, errors.New("demo mode refuses live saved-connection routes")
			}
			var err error
			runConfig, err = resolveConnectionConfig(ctx, config, svc.connections, requestTarget, request.OwnerID)
			if err != nil {
				return nil, err
			}
		} else if !config.Demo && hub.IsDemoTarget(requestTarget) {
			return nil, errors.New("saved Alva route used the removed demonstration model; choose a configured model")
		} else if connectionsOnly || request.Model != expected.ModelID || request.Provider != expected.ProviderID || request.AccountSource != expected.AccountSource || request.BillingRoute != expected.BillingRoute {
			return nil, errors.New("saved Alva route differs from explicit process configuration; choose the configured route or start a new conversation")
		}
		var log storage.Session
		var err error
		// The cut is decided before any native session exists: an unreachable
		// fork must leave nothing behind on disk.
		var forked []wire.Message
		if request.Fork != nil {
			if forked, err = prepareForkedConversation(ctx, repository, store, request); err != nil {
				return nil, err
			}
		}
		if resume {
			log, err = repository.OpenSession(ctx, request.OwnerID, nativeID)
		} else {
			log, err = repository.Create(ctx, request.OwnerID, nativeID, "")
		}
		if err != nil {
			return nil, err
		}
		if request.Fork != nil {
			// The cut copy exists before the first model request, so the
			// forked conversation starts with exactly the kept context.
			if err = writeForkedConversation(ctx, log, forked); err != nil {
				return nil, err
			}
		}
		_, release, err := repository.BeginRun(ctx, request.OwnerID, nativeID)
		if err != nil {
			return nil, err
		}
		owned.release = release
		if a.Service == nil {
			return nil, errors.New("product settings resolver unavailable")
		}
		// Application settings apply unless this session keeps its own
		// override; host items need an exact approval for this workspace.
		settings, err := a.Service.EffectiveSettings(ctx, request.OwnerID)
		if err != nil {
			return nil, err
		}
		var companion hub.CompanionConversation
		bindingErr := hub.ErrNotFound
		if a.features.Bot {
			if companionStore, ok := store.(hub.CompanionStore); ok {
				companion, bindingErr = companionStore.CompanionSession(ctx, request.OwnerID)
			}
		}
		if bindingErr != nil && !errors.Is(bindingErr, hub.ErrNotFound) {
			return nil, bindingErr
		}
		if bindingErr == nil {
			if companion.SessionID != request.OwnerID || settings.CompanionSkills == nil {
				return nil, errors.New("companion session requires its explicit restricted Skill scope")
			}
			if settings, err = applyCompanionIsolation(ctx, store, request.OwnerID, settings); err != nil {
				return nil, err
			}
			if companion.GroupID != "" {
				if settings.PersistentMemory {
					return nil, errors.New("group companion session cannot enable private persistent memory")
				}
				for _, ref := range settings.CompanionSkills.Skills {
					if !ref.GroupAllowed {
						return nil, errors.New("group Skill has not been explicitly shared")
					}
				}
			}
		}
		if settings.CompanionSkills != nil {
			if settings.CompatibilityFile != "" {
				return nil, errors.New("companion Skill scope does not allow compatibility imports; disable the project compatibility source first")
			}
			for _, ref := range settings.CompanionSkills.Skills {
				source, sourceErr := store.Detail(ctx, ref.SourceSessionID)
				if sourceErr != nil {
					return nil, sourceErr
				}
				if source.Session.Workspace != request.Workspace || source.Session.ActiveBranchID != ref.SourceBranchID {
					return nil, errors.New("companion Skill source branch or workspace changed; select it again")
				}
			}
		}
		var compatibility *compatibilityextension.Snapshot
		compatibilitySHA := ""
		if settings.CompatibilityFile != "" {
			compatibility, err = compatibilityextension.OpenFile(ctx, request.Workspace, settings.CompatibilityFile)
			if err != nil {
				return nil, err
			}
			loaded = append(loaded, compatibility)
			compatibilitySHA = compatibility.Fingerprint()
			if len(compatibility.Receipt().Agents) > 0 && !settings.SubagentsEnabled {
				return nil, errors.New("compatibility agent definitions require explicit native SubAgent opt-in")
			}
		}
		waitBackend, waits, err := openHubWaits(ctx, repository, request.OwnerID, log, settings, request, owned, runConfig, compatibilitySHA)
		if err != nil {
			return nil, err
		}
		settings = planExecutionSettings(settings)
		var modePromptPlugin *product.ModeContextPlugin
		var resolvedModePolicy *product.ModeResolvedPolicy
		var explicitCodingMode bool
		var allowedModeSkills []string
		if a.Service != nil && a.Service.DataDirectory != "" {
			modesDir := filepath.Join(a.Service.DataDirectory, "modes")
			var capSummary, memSnapshot string
			var promptFragments []string
			includeUserMem := companion.GroupID == ""
			modeSvc, modeErr := product.NewModeService(modesDir)
			if modeErr != nil {
				return nil, fmt.Errorf("load session mode: %w", modeErr)
			}
			modeID := modeSvc.SessionModeID(request.OwnerID)
			if modeID == hub.ModeIDCoding {
				explicitCodingMode = true
				if profile, ok := modeSvc.Get(modeID); ok {
					policy := product.ResolveModePolicy(profile)
					promptFragments = policy.PromptFragments
					allowedModeSkills = policy.AllowedSkills
					if policy.IsolatePlugins || len(policy.AllowedMCP) > 0 {
						settings.MCP = slices.DeleteFunc(slices.Clone(settings.MCP), func(server hub.MCPServer) bool {
							return !slices.Contains(policy.AllowedMCP, server.ID)
						})
					}
					if policy.IsolatePlugins || len(policy.AllowedAEP) > 0 {
						settings.AEP = slices.DeleteFunc(slices.Clone(settings.AEP), func(bundle hub.AEPBundle) bool {
							return !slices.Contains(policy.AllowedAEP, bundle.ID)
						})
					}
				}
			} else if modeID != "" {
				profile, ok := modeSvc.Get(modeID)
				if !ok {
					return nil, fmt.Errorf("session mode %q is unavailable", modeID)
				}
				policy := product.ResolveModePolicy(profile)
				resolvedModePolicy = &policy
				settings = product.ApplyModePolicyToSettings(settings, policy)
				capSummary = policy.CapabilitySummary
				promptFragments = policy.PromptFragments
				allowedModeSkills = policy.AllowedSkills
				if !policy.EnableMemory {
					includeUserMem = false
				}
			}
			if resolvedModePolicy == nil || resolvedModePolicy.MemoryScope != hub.ModeMemoryScopeNone {
				memIdx, memErr := product.OpenWorkspaceMemoryIndex(modesDir, request.Workspace)
				if memErr != nil {
					return nil, fmt.Errorf("open workspace memory: %w", memErr)
				}
				if companion.GroupID != "" {
					if err := memIdx.MarkSessionShared(request.OwnerID); err != nil {
						return nil, err
					}
				}
				memSnapshot = memIdx.StartupSnapshot(request.OwnerID, includeUserMem)
			}
			if capSummary != "" || len(promptFragments) > 0 || memSnapshot != "" {
				modePromptPlugin = &product.ModeContextPlugin{
					CapabilitySummary: capSummary,
					PromptFragments:   promptFragments,
					MemorySnapshot:    memSnapshot,
				}
			}
		}
		var agentLog abi.ConversationLog = log
		if waits != nil {
			agentLog = waitBackend.Log()
		}
		compaction, compactionIntent := attemptCompaction(a.Service, request, requestTarget, nativeID)
		plugins, err := harness.SessionViews(ctx, repository, request.OwnerID, nativeID, harness.WithCompaction(compaction))
		if err != nil {
			return nil, err
		}
		builder := harness.NewDemoBuilder(agentLog)
		if !runConfig.Demo {
			connID, _ := hub.ConnectionAccountID(requestTarget.AccountSource)
			model, buildErr := buildKeyRelayWithCooldown(runConfig.ProviderKind, runConfig.Provider, runConfig.FallbackKeys, connID, svc.cooldown)
			err = buildErr
			if err != nil {
				return nil, err
			}
			if request.WaitRevision == 0 && len(request.InputFiles) > 0 {
				owned.media, err = a.planComposerMedia(ctx, request, nativeID, runConfig, settings.MediaFallback, svc.connections)
				if err != nil {
					return nil, err
				}
				if owned.media != nil && owned.media.direct != nil {
					identity, ok := model.(abi.ModelIdentity)
					if !ok || identity.ProviderID() != request.Provider || identity.ModelID() != request.Model {
						return nil, errors.New("媒体输入的模型身份无法确认")
					}
					owned.media.direct.LanguageModel = model
					owned.media.direct.ModelIdentity = identity
					model = owned.media.direct
				}
			}
			builder = harness.NewBuilder(model, agentLog).Plugin(harness.StreamingResponses{})
		}
		builder.Workspace(request.Workspace)
		generation := request.Generation.Clone()
		modelConfig := wire.ModelConfig{Temperature: generation.Temperature, MaxTokens: generation.MaxTokens}
		if generation.ReasoningEffort != "" {
			effort, parseErr := wire.ParseReasoningEffort(generation.ReasoningEffort)
			if parseErr != nil {
				return nil, parseErr
			}
			modelConfig.ReasoningEffort = &effort
		}
		builder.ModelConfig(modelConfig)
		if prompt := planSystemPrompt(request.SystemPrompt, settings.PlanMode); prompt != "" {
			builder.SystemPrompt(prompt)
		}
		if request.MaxTurns != 0 {
			builder.MaxIterations(request.MaxTurns)
		}
		builder.Plugin(product.SharedLocksPlugin{Registry: toolLocks})
		workspace, err = workspacefs.OpenWorkspace(request.Workspace)
		if err != nil {
			return nil, err
		}
		var approval security.ApprovalHandler = approvals
		if waits != nil {
			approval = waits
		}
		guard, err := security.NewGuard(request.Workspace, nil, workspace, nativePermissionManager(settings, approval))
		if err != nil {
			return nil, err
		}
		backend, err := repository.BoundReferences(ctx, request.OwnerID, nativeID)
		if err != nil {
			return nil, err
		}
		{
			if a.Service == nil {
				return nil, errors.New("captured file service is unavailable")
			}
			var captured agentcontext.ReferenceBackend
			captured, err = a.Service.ComposerFileReferences(ctx, request.OwnerID, request.InputFiles, backend)
			if err != nil {
				return nil, err
			}
			backend = captured
			for i, plugin := range plugins {
				if plugin.Name() == "context-retrieval" {
					plugins[i] = harness.NewContextRetrievalPlugin(nativeID, captured)
				}
			}
		}
		tools := filetools.FileTools(workspace, guard, backend, nativeID)
		if resolvedModePolicy != nil && !resolvedModePolicy.EnableCoding {
			// Filter before installing calls, middleware and trusted tool identities.
			// A new file operation must opt in to the read-only surface.
			tools = slices.DeleteFunc(tools, func(tool abi.Tool) bool {
				switch tool.Name() {
				case "read", "list_directory", "search_files", "find_files":
					return !resolvedModePolicy.ReadOnlyFiles
				}
				return true
			})
		}
		if explicitCodingMode || (resolvedModePolicy != nil && resolvedModePolicy.EnableCoding) {
			builder.Plugin(coding.InstructionsPlugin(len(tools) > 0))
		}
		if !runConfig.Demo {
			if e := config.Calls.Install(builder, guard, tools); e != nil {
				return nil, e
			}
		}
		jsonApprovalTools := append(builder.DeclaredTools(), tools...)
		history := &product.HistoryTool{Store: store, ProductID: request.OwnerID, NativeID: nativeID}
		builder.Plugin(product.HistoryPlugin{Tool: history})
		trustedTools := append(append(append([]abi.Tool(nil), builder.DeclaredTools()...), tools...), history)
		allowTeamTools := (resolvedModePolicy == nil && !explicitCodingMode) || (resolvedModePolicy != nil && resolvedModePolicy.EnableSubagents)
		if !allowTeamTools && explicitCodingMode && a.Service != nil && a.Service.Teams != nil && sessionHasTeamBinding(ctx, a.Service.Teams.Store, request.OwnerID) {
			allowTeamTools = true
		}
		if allowTeamTools && a.features.Bot && a.Service != nil && a.Service.Teams != nil && companion.GroupID == "" {
			teamTool, teamErr := product.NewTeamTool(ctx, a.Service, request.OwnerID, nativeID, guard)
			if teamErr != nil {
				return nil, teamErr
			}
			builder.Plugin(product.TeamPlugin{Tool: teamTool})
			trustedTools = append(trustedTools, teamTool)
		} else if a.Service != nil && a.Service.Teams != nil {
			if focus, err := a.Service.ActiveWorkerReview(ctx, request.OwnerID); err != nil {
				return nil, err
			} else if focus.Required() {
				return nil, errors.New("当前模式不支持任务要求的主控核对，未启动成员")
			}
		}
		if allowTeamTools && a.features.Bot && a.Service != nil && a.Service.Companions != nil && companion.GroupID == "" {
			companionTool := &product.CompanionManageTool{Service: a.Service, ProductID: request.OwnerID, NativeID: nativeID, Guard: guard}
			builder.Plugin(product.CompanionManagePlugin{Tool: companionTool})
			trustedTools = append(trustedTools, companionTool)
		}
		// The data block formats (chart and table) are a separate prompt part
		// after the session's own SystemPrompt; it never uses that field or its
		// 8 KiB budget.
		builder.Plugin(product.DataBlocksPlugin{})
		if modePromptPlugin != nil {
			builder.Plugin(*modePromptPlugin)
		}
		if waits != nil {
			plugins = append(plugins, waits)
			trustedTools = append(trustedTools, waits.Tool())
		}
		resolveMedia, err := a.composerMediaResolver(ctx, request, nativeID)
		if err != nil {
			return nil, err
		}
		if owned.media != nil {
			owned.media.resolve = resolveMedia
		}
		if settings.MediaEnabled || (resolveMedia != nil && runConfig.ImageCapable) {
			var processor *nativemedia.Processor
			if settings.MediaEnabled && settings.MediaDecoder.Enabled {
				if !settings.MediaDecoder.HostAccessApproved {
					return nil, errors.New("media decoder snapshot lacks explicit host approval")
				}
				decoderDirectory, err := private.EnsureDir(filepath.Join(dir, "media-decoder"))
				if err != nil {
					return nil, err
				}
				processor, err = nativemedia.NewProcessor(nativemedia.ProcessorConfig{FFmpeg: settings.MediaDecoder.FFmpeg, FFprobe: settings.MediaDecoder.FFprobe, TempDirectory: decoderDirectory})
				if err != nil {
					return nil, err
				}
			}
			plugin, err := mediaextension.New(ctx, mediaextension.Config{Repository: repository, Owner: request.OwnerID, SessionID: nativeID, Cwd: request.Workspace, Route: hub.RouteKey(hub.Target{EngineID: "alva", ModelID: request.Model, ProviderID: request.Provider, AccountSource: request.AccountSource, BillingRoute: request.BillingRoute}), Guard: guard, ImageCapable: runConfig.ImageCapable, ProviderID: request.Provider, ModelID: request.Model, Processor: processor, ResolveAttachment: resolveMedia, InputsOnly: !settings.MediaEnabled})
			if err != nil {
				return nil, err
			}
			loaded = append(loaded, plugin)
			plugins = append(plugins, plugin)
			if tool := plugin.Tool(); tool != nil {
				trustedTools = append(trustedTools, tool)
			}
		}
		reportCommand := func(ctx context.Context, sessionID, id, name string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if sessionID != nativeID || request.ReportActivity == nil {
				return errors.New("native command requires actual session and durable attempt activity admission")
			}
			return request.ReportActivity(engine.Activity{ID: id, Name: name, Effect: engine.EffectUnknown})
		}
		if err = a.optionalTools(ctx, request.OwnerID, nativeID, request.Workspace, settings.Tools, workspace, guard, toolLocks, waits, reportCommand, request.RetainWorkspace, &plugins, &trustedTools, &jsonApprovalTools, &loaded); err != nil {
			return nil, err
		}
		if settings.Tools.Shell.Enabled && dir != "" {
			builder.Middleware(newRTKShellMiddleware(dir), 1600)
		}
		if waits != nil && len(jsonApprovalTools) > 0 {
			builder.Middleware(durable.JSONApprovalMiddleware(jsonApprovalTools), -9501)
		}
		if a.features.Browser && settings.Browser.Enabled {
			browserDirectory, err := private.EnsureDir(filepath.Join(dir, "browser-profiles"))
			if err != nil {
				return nil, err
			}
			launch := settings.Browser
			plugin, err := browserextension.New(ctx, browserextension.Config{Repository: repository, Owner: request.OwnerID, SessionID: nativeID, Cwd: request.Workspace, Guard: guard, ApprovedHostAccess: launch.HostAccessApproved, OperationTimeout: time.Duration(launch.OperationTimeoutMS) * time.Millisecond, Launch: browserhost.Config{Executable: launch.Executable, Cwd: request.Workspace, TempRoot: browserDirectory, Env: launch.Env, Headless: launch.Headless, Proxy: launch.Proxy, StartupTimeout: time.Duration(launch.StartupTimeoutMS) * time.Millisecond}, Report: func(ctx context.Context, a browserextension.Activity) error {
				return reportCommand(ctx, a.SessionID, a.ID, a.Name)
			}})
			if err != nil {
				return nil, err
			}
			loaded = append(loaded, plugin)
			plugins = append(plugins, plugin)
			trustedTools = append(trustedTools, plugin.Tools()...)
		}
		var hookEntries []hooks.Entry
		for _, entry := range settings.Commands.Hooks {
			if entry.Enabled {
				hookEntries = append(hookEntries, hooks.Entry{ID: entry.ID, Event: hooks.Event(entry.Event), Matcher: entry.Matcher, Process: ownedprocess.Config{Command: entry.Command, Args: entry.Args, Env: entry.Env, Cwd: request.Workspace}, Timeout: time.Duration(entry.TimeoutMS) * time.Millisecond, ApprovedHostAccess: entry.HostAccessApproved})
			}
		}
		if len(hookEntries) > 0 {
			plugin, err := hooks.New(ctx, hooks.Config{Repository: repository, Owner: request.OwnerID, SessionID: nativeID, Cwd: request.Workspace, Entries: hookEntries, Locks: toolLocks, Report: func(ctx context.Context, a hooks.Activity) error {
				return reportCommand(ctx, a.SessionID, a.ID, a.Name)
			}})
			if err != nil {
				return nil, err
			}
			for _, candidate := range builder.DeclaredTools() {
				if script, ok := candidate.(*ptc.Script); ok {
					script.Hooks = plugin
				}
			}
			loaded = append(loaded, plugin)
			plugins = append(plugins, plugin)
		}
		var diagnosticProfiles []diagnostictools.Profile
		for _, profile := range settings.Commands.Diagnostics {
			if profile.Enabled {
				diagnosticProfiles = append(diagnosticProfiles, diagnostictools.Profile{ID: profile.ID, Description: profile.Description, Process: ownedprocess.Config{Command: profile.Command, Args: profile.Args, Env: profile.Env, Cwd: request.Workspace}, Timeout: time.Duration(profile.TimeoutMS) * time.Millisecond, ApprovedHostAccess: profile.HostAccessApproved})
			}
		}
		if len(diagnosticProfiles) > 0 {
			plugin, err := diagnostictools.New(ctx, diagnostictools.Config{Repository: repository, Owner: request.OwnerID, SessionID: nativeID, Cwd: request.Workspace, Guard: guard, Profiles: diagnosticProfiles, Report: func(ctx context.Context, a diagnostictools.Activity) error {
				return reportCommand(ctx, a.SessionID, a.ID, a.Name)
			}})
			if err != nil {
				return nil, err
			}
			plugins = append(plugins, plugin)
			trustedTools = append(trustedTools, plugin.Tool())
		}
		var servers []mcpprotocol.Config
		childBindings := harness.NativeFileBindings(tools, workspace)
		if settings.PersistentMemory {
			memoryBackend, err := a.workspaceMemory(ctx, request.Workspace)
			if err != nil {
				return nil, err
			}
			plugin, err := memoryplugin.New(memoryplugin.Config{SessionID: nativeID, Service: memory.NewService(memoryBackend, memory.NoopEmbeddingProvider{}), References: backend, Guard: guard, Workspace: workspace, Cwd: request.Workspace})
			if err != nil {
				return nil, err
			}
			plugins = append(plugins, plugin)
			trustedTools = append(trustedTools, plugin.Tools()...)
		}
		if settings.SkillsEnabled || len(request.InputSkills) > 0 {
			if len(request.InputSkills) > 0 && compatibility != nil {
				return nil, errors.New("explicit selected project Skills require the native managed repository; project compatibility imports are active")
			}
			skillFiles, err = skill.OpenWithin(request.Workspace, ".alva/skills", false)
			if err != nil {
				return nil, err
			}
			if compatibility == nil {
				restricted, scopeErr := filterComposerSkills(skillFiles, request.Workspace, request.InputSkills, settings.CompanionSkills)
				if scopeErr != nil {
					return nil, scopeErr
				}
				restricted = filterModeSkills(restricted, allowedModeSkills)
				plugin := skillextension.New(restricted, nativeID, backend)
				plugins = append(plugins, plugin)
				trustedTools = append(trustedTools, plugin.Tools()...)
			}
		}
		if compatibility != nil {
			var base skill.Repository
			if skillFiles != nil {
				base = skillFiles
			}
			plugin := compatibility.Plugin(nativeID, backend, base)
			plugins = append(plugins, plugin)
			trustedTools = append(trustedTools, plugin.Tools()...)
		}
		for _, server := range settings.MCP {
			if server.Enabled && server.HostAccessApproved {
				servers = append(servers, a.mcp.protocolConfig(server, request.Workspace))
			}
		}
		if len(servers) > 0 {
			mcp, err := managedmcp.New(ctx, managedmcp.Config{Repository: repository, Owner: request.OwnerID, NativeID: nativeID, Guard: guard, Servers: servers})
			if err != nil {
				return nil, err
			}
			plugins = append(plugins, mcp)
			loaded = append(loaded, mcp)
			trustedTools = append(trustedTools, mcp.Tool())
			childBindings = append(childBindings, harness.MCPChildBinding(mcp))
		}
		if settings.SubagentsEnabled {
			var templates subagent.TemplateRegistry
			if compatibility != nil {
				templates = compatibility.Templates()
			}
			factory, childErr := harness.NewNativeChildFactory(ctx, harness.NativeChildConfig{Repository: repository, Owner: request.OwnerID, ParentID: nativeID, Cwd: request.Workspace, Guard: guard, Bindings: childBindings, Locks: toolLocks, ToolTimeout: 30 * time.Second, StreamResponses: true})
			if childErr == nil {
				var plugin *subagent.Plugin
				plugin, childErr = subagent.New(subagent.Config{SessionID: nativeID, Factory: factory, Guard: guard, References: backend, Templates: templates, Timeout: 2 * time.Minute, MaxIterations: 16, MaxDepth: 3, MaxChildren: 8, MaxParallelModels: 2})
				if childErr == nil {
					plugins = append(plugins, plugin)
					loaded = append(loaded, plugin)
					trustedTools = append(trustedTools, plugin.Tool())
					owned.subagents = plugin
				}
			}
			if childErr != nil {
				return nil, childErr
			}
		}
		for _, entry := range settings.AEP {
			if !entry.Enabled {
				continue
			}
			parent, err := private.EnsureDir(filepath.Join(dir, "aep-snapshots"))
			if err != nil {
				return nil, err
			}
			bundle, err := product.StagePinnedAEP(ctx, entry, parent)
			if err != nil {
				return nil, err
			}
			plugin, err := loader.OpenPlugin(ctx, loader.PluginConfig{Bundle: bundle, Interpreter: entry.Interpreter, InterpreterArgs: entry.InterpreterArgs, Env: entry.Env, Workspace: request.Workspace, Repository: repository, Owner: request.OwnerID, NativeID: nativeID, Guard: guard, ApprovedHostAccess: entry.HostAccessApproved, BeforeLaunch: func(ctx context.Context) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if request.ReportActivity == nil {
					return errors.New("native AEP requires a durable actual-attempt activity boundary")
				}
				return request.ReportActivity(engine.Activity{ID: "aep:" + entry.SHA256, Name: "Approved AEP " + entry.Name, Effect: engine.EffectUnknown})
			}})
			if err != nil {
				if plugin != nil {
					loaded = append(loaded, plugin)
					return nil, err
				}
				return nil, errors.Join(err, nativeCloseFailure(nativeID, "close rejected AEP snapshot", bundle.Close()))
			}
			loaded = append(loaded, plugin)
			plugins = append(plugins, plugin)
			trustedTools = append(trustedTools, plugin.Tool())
			for _, candidate := range builder.DeclaredTools() {
				if script, ok := candidate.(*ptc.Script); ok {
					script.Policies = append(script.Policies, plugin)
				}
			}
		}
		if request.TakeInterjections != nil && request.ReportDelivered != nil {
			builder.Plugin(alva.InterjectionPlugin(request.TakeInterjections, request.ReportDelivered))
		}
		for _, plugin := range plugins {
			builder.Plugin(plugin)
		}
		builder.Plugin(harness.NewSecurityPlugin(guard, trustedTools, plugins...))
		for _, tool := range tools {
			builder.Tool(tool)
		}
		runner, err := builder.Build(ctx)
		if err != nil {
			return nil, err
		}
		owned.Runner, owned.workspace, owned.skills, owned.resources = runner, workspace, skillFiles, loaded
		if waits != nil {
			owned.Runner = &durableRunner{agent: runner, controller: waits, backend: waitBackend, revision: request.WaitRevision}
		}
		if compactionIntent {
			// Admitted: this request now carries the one-shot manual intent.
			a.Service.Context.Clear(request.OwnerID)
		}
		return owned, nil
	}
}

// openExternalAndFeatureServices installs the configured external engines and
// the saved local-engine, Git and savepoint choices, then records the
// route list and the owners that depend on the launch route.
func (a *Application) openExternalAndFeatureServices(ctx context.Context, config Config, dir string, features workspaceFeaturePlan, flagged map[string]bool, target hub.Target, connectionsOnly bool) error {
	store := a.coreStore
	var targets []hub.Target
	if !connectionsOnly {
		// The placeholder only types new sessions; it is never a selectable route.
		targets = append(targets, target)
	}
	for _, entry := range config.External {
		external, err := a.installExternal(ctx, config.OpenBindings, dir, entry)
		if err != nil {
			return err
		}
		targets = append(targets, external)
	}
	var err error
	if config.LocalEngines {
		localStore, ok := store.(hub.LocalEnginesStore)
		if !ok {
			return errors.New(`hub module "local-engines" requires hub.LocalEnginesStore`)
		}
		// Saved local CLI choices register like the flags above; a flag for the
		// same vendor wins and the saved choice is shown as startup-configured.
		if a.deps.LocalEngines, err = a.openLocalEngines(ctx, config.OpenBindings, dir, localStore, flagged, config.DetectLocalEngines); err != nil {
			return err
		}
	}
	if err = a.mountWorkspaceFeaturesModule(config, store, features); err != nil {
		return err
	}
	// The launch flag wins over the application default model: a named external
	// engine becomes the launch route, and any named engine (alva too) limits
	// the default/automatic new-task rules to itself (product.NewTaskRoute).
	a.deps.Targets, a.deps.TargetsConfigured, a.deps.DefaultTarget, a.deps.LaunchEngine = targets, true, target, config.DefaultEngine
	if config.DefaultEngine != "" && config.DefaultEngine != "alva" {
		for _, candidate := range targets {
			if candidate.EngineID == config.DefaultEngine {
				a.deps.DefaultTarget = candidate
				break
			}
		}
	}
	if err = a.mountGitDependentModules(store); err != nil {
		return err
	}
	return a.mountConversationTabsModule(store)
}

// Close never closes a fact store underneath still-running owned execution. A
// deadline leaves the application intact for a later explicit Close retry.
func (a *Application) Close(ctx context.Context) error {
	a.closeMu.Lock()
	defer a.closeMu.Unlock()
	if a.closed {
		return a.closeErr
	}
	var errMu sync.Mutex
	var phase1Err error
	var retainedErr error
	addPhase1 := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		phase1Err = errors.Join(phase1Err, err)
		errMu.Unlock()
	}
	addRetained := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		retainedErr = errors.Join(retainedErr, err)
		errMu.Unlock()
	}

	// Phase 1: initiate close/cancel across all runtime owners, services, and
	// external adapters concurrently without allowing one timeout to skip others.
	var wg sync.WaitGroup
	launch := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	if a.modules != nil {
		launch(func() { addPhase1(a.modules.close(ctx)) })
	}
	if a.deps.WorkspaceViews != nil {
		launch(func() { addPhase1(a.deps.WorkspaceViews.Close(ctx)) })
	}
	if a.deps.ComposerDrafts != nil {
		launch(func() { addPhase1(a.deps.ComposerDrafts.Close(ctx)) })
	}
	if a.deps.Documents != nil {
		launch(func() {
			err := a.deps.Documents.Close(ctx)
			addPhase1(err)
			if err == nil && !a.deps.Documents.CleanupComplete() {
				addPhase1(errors.New("document processing physical cleanup incomplete; stores retained"))
			}
		})
	}
	if a.deps.Preferences != nil {
		launch(func() { addPhase1(a.deps.Preferences.Close(ctx)) })
	}
	if a.deps.Connections != nil {
		launch(func() { addPhase1(a.deps.Connections.Close(ctx)) })
	}
	// LocalEngines stops live registration before closing external adapters and uninstalled bindings.
	launch(func() {
		if a.deps.LocalEngines != nil {
			addPhase1(a.deps.LocalEngines.Close(ctx))
		}
		a.externalMu.Lock()
		a.externalClosed = true
		externals := append([]ExternalAdapter(nil), a.external...)
		bindings := append([]storage.BindingStore(nil), a.uninstalledBindings...)
		a.uninstalledBindings = nil
		a.externalMu.Unlock()
		var remaining []storage.BindingStore
		var bindMu sync.Mutex
		var extWG sync.WaitGroup
		for _, adapter := range externals {
			extWG.Add(1)
			go func(ad ExternalAdapter) {
				defer extWG.Done()
				addPhase1(ad.Close(ctx))
			}(adapter)
		}
		for _, binding := range bindings {
			if err := binding.Close(); err != nil {
				addPhase1(err)
				bindMu.Lock()
				remaining = append(remaining, binding)
				bindMu.Unlock()
			}
		}
		extWG.Wait()
		if len(remaining) > 0 {
			a.externalMu.Lock()
			a.uninstalledBindings = append(a.uninstalledBindings, remaining...)
			a.externalMu.Unlock()
		}
	})
	if a.Runtime != nil || a.savepoints != nil {
		launch(func() {
			var rtErr error
			if a.Runtime != nil {
				rtErr = a.Runtime.Close(ctx)
				addPhase1(rtErr)
			}
			if rtErr == nil && a.savepoints != nil {
				addPhase1(a.savepoints.close(ctx))
			}
		})
	}
	if a.Shells != nil {
		launch(func() {
			shellCloseErr := a.Shells.Close(ctx)
			addRetained(shellCloseErr)
			if !a.Shells.CleanupComplete() {
				addPhase1(errors.New("session shell physical cleanup incomplete; fact stores retained"))
			}
		})
	}
	wg.Wait()

	// Close interactive brokers and drain pending native runners only after
	// Runtime and services have cancelled active turns, so an in-flight
	// prompt settles as cancelled rather than an unexpected broker expiry.
	if a.Approvals != nil {
		addPhase1(a.Approvals.Close())
	}
	if a.Questions != nil {
		a.Questions.Close()
	}

	a.pendingMu.Lock()
	var pending []*ownedRunner
	for runner := range a.pending {
		pending = append(pending, runner)
	}
	a.pendingMu.Unlock()
	if len(pending) > 0 {
		var pendingWG sync.WaitGroup
		for _, runner := range pending {
			pendingWG.Add(1)
			go func(r *ownedRunner) {
				defer pendingWG.Done()
				rErr := r.Close(ctx)
				addRetained(rErr)
				if !r.CleanupComplete() {
					addPhase1(errors.New("native runner resource cleanup incomplete; stores remain open for Close retry"))
				}
			}(runner)
		}
		pendingWG.Wait()
	}

	if phase1Err != nil {
		return errors.Join(retainedErr, phase1Err)
	}

	// Phase 2: close persistent stores only after all Phase 1 owners physically completed.
	var storeErr error
	a.memoryMu.Lock()
	if a.memory != nil {
		if closeErr := a.memory.Close(); closeErr != nil {
			storeErr = errors.Join(storeErr, closeErr)
		}
	}
	a.memoryMu.Unlock()
	if a.pluginRegistry != nil {
		if closeErr := a.pluginRegistry.Close(); closeErr != nil {
			storeErr = errors.Join(storeErr, closeErr)
		}
	}
	if a.remoteCommands != nil {
		if closeErr := a.remoteCommands.Close(); closeErr != nil {
			storeErr = errors.Join(storeErr, closeErr)
		}
	}
	if a.searchIndex != nil {
		if closeErr := a.searchIndex.Close(); closeErr != nil {
			storeErr = errors.Join(storeErr, closeErr)
		}
	}
	if a.Repository != nil {
		if closeErr := a.Repository.Close(); closeErr != nil {
			storeErr = errors.Join(storeErr, closeErr)
		}
	}
	if a.coreStore != nil {
		if closeErr := a.coreStore.Close(); closeErr != nil {
			storeErr = errors.Join(storeErr, closeErr)
		}
	}
	if a.Service != nil {
		a.Service.SetScheduler(nil)
	}
	if storeErr != nil {
		return errors.Join(retainedErr, storeErr)
	}
	a.closed = true
	a.closeErr = retainedErr
	return retainedErr
}

func sessionHasTeamBinding(ctx context.Context, store hub.TeamStore, sessionID string) bool {
	if store == nil || sessionID == "" {
		return false
	}
	if channels, ok := store.(hub.TeamChannelStore); ok {
		ch, err := channels.TeamChannel(ctx, sessionID)
		return err == nil && ch.Team.ID != ""
	}
	team, err := store.TeamForLead(ctx, sessionID)
	return err == nil && team.Team.ID != ""
}
