package bootstrap

import (
	"context"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

// FeatureToggle selects an optional module state while keeping FeatureSet comparable.
type FeatureToggle uint8

const (
	// FeatureAuto keeps the module's existing default behavior.
	FeatureAuto FeatureToggle = iota
	// FeatureEnabled explicitly mounts the module (failing Open if required ports are absent).
	FeatureEnabled
	// FeatureDisabled explicitly omits the module even when underlying storage supports it.
	FeatureDisabled
)

// FeatureSet selects which optional Hub subsystems bootstrap mounts.
// DefaultFeatures() enables the full Hub profile; MinimalCoreFeatures() mounts
// only the core chat/session/runtime/settings engine with zero optional modules.
type FeatureSet struct {
	Bot          bool
	Automations  FeatureToggle
	BotTriggers  FeatureToggle
	Savepoints   FeatureToggle
	GitHubPRs    FeatureToggle
	Remote       bool
	Plugins      bool
	Search       bool
	GitWorktrees bool
	Browser      bool
	Developer    bool
}

// AutomationsEnabled reports whether ordinary Session automations are mounted.
// When Automations is FeatureAuto it follows Bot to preserve existing
// FeatureSet{Bot: true} and MinimalCoreFeatures() semantics.
func (f FeatureSet) AutomationsEnabled() bool {
	switch f.Automations {
	case FeatureEnabled:
		return true
	case FeatureDisabled:
		return false
	default:
		return f.Bot
	}
}

// DefaultFeatures returns the full Hub profile (used when Config.Features is nil).
func DefaultFeatures() FeatureSet {
	return FeatureSet{
		Bot:          true,
		Remote:       true,
		Plugins:      true,
		Search:       true,
		GitWorktrees: true,
		Browser:      true,
		Developer:    true,
	}
}

// MinimalCoreFeatures returns a core-only profile with all optional subsystems disabled.
func MinimalCoreFeatures() FeatureSet {
	return FeatureSet{}
}

// OpenOption customizes OpenWithOptions without mutating the caller's Config.
type OpenOption func(*Config)

// WithFeatures sets the explicit FeatureSet for OpenWithOptions.
func WithFeatures(features FeatureSet) OpenOption {
	return func(c *Config) {
		f := features
		c.Features = &f
	}
}

// WithAutomations explicitly enables or disables ordinary Session automations
// independently of Bot.
func WithAutomations(enabled bool) OpenOption {
	return func(c *Config) {
		f := c.effectiveFeatures()
		if enabled {
			f.Automations = FeatureEnabled
		} else {
			f.Automations = FeatureDisabled
		}
		c.Features = &f
	}
}

// WithBotTriggers explicitly enables or disables Bot scheduled/webhook triggers.
func WithBotTriggers(enabled bool) OpenOption {
	return func(c *Config) {
		f := c.effectiveFeatures()
		if enabled {
			f.BotTriggers = FeatureEnabled
		} else {
			f.BotTriggers = FeatureDisabled
		}
		c.Features = &f
	}
}

// WithSavepoints explicitly enables or disables the Turn-change savepoints module.
func WithSavepoints(enabled bool) OpenOption {
	return func(c *Config) {
		f := c.effectiveFeatures()
		if enabled {
			f.Savepoints = FeatureEnabled
		} else {
			f.Savepoints = FeatureDisabled
		}
		c.Features = &f
	}
}

// WithModules registers additional explicit lifecycle modules on Config.
func WithModules(modules ...Module) OpenOption {
	return func(c *Config) {
		c.Modules = append(append([]Module(nil), c.Modules...), modules...)
	}
}

// WithAttentionSources registers optional read-only Attention Inbox contributors.
func WithAttentionSources(sources ...product.AttentionSource) OpenOption {
	return func(c *Config) {
		c.AttentionSources = append(append([]product.AttentionSource(nil), c.AttentionSources...), sources...)
	}
}

// WithGitHubPRs explicitly enables or disables the optional GitHub PR module.
func WithGitHubPRs(enabled bool) OpenOption {
	return func(c *Config) {
		f := c.effectiveFeatures()
		if enabled {
			f.GitHubPRs = FeatureEnabled
		} else {
			f.GitHubPRs = FeatureDisabled
		}
		c.Features = &f
	}
}

// OpenWithOptions opens an Application with explicit functional options.
func OpenWithOptions(ctx context.Context, config Config, opts ...OpenOption) (*Application, error) {
	for _, opt := range opts {
		if opt != nil {
			opt(&config)
		}
	}
	return Open(ctx, config)
}

func (c Config) effectiveFeatures() FeatureSet {
	if c.Features == nil {
		return DefaultFeatures()
	}
	return *c.Features
}

// coreServiceStoreBase projects only core (non-Bot, non-Automation, non-Remote)
// product ports so HubService never implicitly accesses disabled optional stores.
type coreServiceStoreBase struct {
	hub.Store
	hub.TraceHistoryStore
	hub.WaitStore
	hub.NativeOwnerResolver
	hub.SessionModelOptionsStore
	hub.PendingStore
	hub.VersionStore
	hub.AppSettingsStore
	hub.ToolSettingsStore
	hub.ComposerDraftAdmissionStore
	hub.ComposerExecutionStore
	hub.ComposerFileOwnershipStore
	hub.ConversationTabAdmissionStore
}

type coreExtraPorts interface {
	hub.OrdinaryNavigationStore
	hub.WorkspaceNavigationStore
	hub.NavigationAttentionStore
	hub.LastSessionStore
	hub.ApprovalSettledStore
	hub.WaitingAttemptStore
	hub.SessionActivityStore
	hub.ComposerDraftStore
	hub.ComposerFileStore
	hub.DeveloperRepositoryStore
	hub.ConversationTabOwnerStore
	hub.WorkspaceViewStore
	hub.WorktreeStore
	hub.GoalStore
	PinPendingRoute(ctx context.Context, sessionID, inputID, routeKey, authFingerprint string) error
	PendingRoutePin(ctx context.Context, sessionID, inputID string) (routeKey, authFingerprint string, ok bool, err error)
	MarkPendingUncertain(ctx context.Context, id, inputID, reason string) error
}

type automationExtraPorts interface {
	hub.AutomationBrowseStore
	SetAutomationEnabledWithAuthFingerprint(ctx context.Context, owner, id string, revision uint64, enabled, approved bool, authFP string) (hub.Automation, error)
}

type botExtraPorts interface {
	hub.CompanionHistoryStore
	hub.CompanionKnowledgeStore
	hub.CompanionExperienceStore
	hub.ComposerWorkerDraftStore
	AddWorkerInWorkspace(ctx context.Context, lead, team, name, workspace string, target hub.Target) (hub.Worker, error)
	AddWorkerSeeded(ctx context.Context, lead, team, name, workspace, companionID string, companionRevision uint64, companionName, companionRole string, target hub.Target) (hub.Worker, error)
	PinWorkerTaskAuth(ctx context.Context, lead, team, worker, taskID, routeKey, authFingerprint string) error
	WorkerHeadAuthPin(ctx context.Context, lead, team, worker string) (taskID, routeKey, authFingerprint string, err error)
	EnqueueWorkerPinned(ctx context.Context, lead, team, worker, scope string, claims []hub.ResourceClaim, routeKey, authFingerprint string) (hub.WorkerTask, error)
	ClaimWorkerTaskExpected(ctx context.Context, lead, team, worker, expectedTaskID string) (hub.WorkerClaim, error)
}

type coreServiceStoreFull struct {
	coreServiceStoreBase
	coreExtraPorts
}

type coreServiceStoreWithAutomations struct {
	coreServiceStoreBase
	hub.AutomationStore
}

type coreServiceStoreWithAutomationsExtra struct {
	coreServiceStoreWithAutomations
	automationExtraPorts
}

type coreServiceStoreWithAutomationsFull struct {
	coreServiceStoreWithAutomations
	coreExtraPorts
	automationExtraPorts
}

type coreServiceStoreWithBot struct {
	coreServiceStoreBase
	hub.TeamStore
	hub.WorkerDraftStore
	hub.CompanionStore
}

type coreServiceStoreWithBotFull struct {
	coreServiceStoreWithBot
	coreExtraPorts
	botExtraPorts
}

type coreServiceStoreWithBotAndAutomations struct {
	coreServiceStoreWithBot
	hub.AutomationStore
}

type coreServiceStoreWithBotAndAutomationsFull struct {
	coreServiceStoreWithBotAndAutomations
	coreExtraPorts
	botExtraPorts
	automationExtraPorts
}

func serviceStoreForFeatures(store CoreProductStorage, features FeatureSet) product.ServiceStore {
	automations := features.AutomationsEnabled()
	if features.Bot && automations && features.Remote && features.BotTriggers != FeatureDisabled {
		if full, ok := store.(product.ServiceStore); ok {
			return full
		}
	}
	base := coreServiceStoreBase{
		TraceHistoryStore:             store,
		Store:                         store,
		WaitStore:                     store,
		NativeOwnerResolver:           store,
		SessionModelOptionsStore:      store,
		PendingStore:                  store,
		VersionStore:                  store,
		AppSettingsStore:              store,
		ToolSettingsStore:             store,
		ComposerDraftAdmissionStore:   store,
		ComposerExecutionStore:        store,
		ComposerFileOwnershipStore:    store,
		ConversationTabAdmissionStore: store,
	}
	coreExtra, hasCoreExtra := store.(coreExtraPorts)
	autoStore, hasAutoStore := store.(hub.AutomationStore)
	autoExtra, hasAutoExtra := store.(automationExtraPorts)

	if features.Bot {
		teamStore, _ := store.(hub.TeamStore)
		workerDraftStore, _ := store.(hub.WorkerDraftStore)
		companionStore, _ := store.(hub.CompanionStore)
		withBot := coreServiceStoreWithBot{
			coreServiceStoreBase: base,
			TeamStore:            teamStore,
			WorkerDraftStore:     workerDraftStore,
			CompanionStore:       companionStore,
		}
		botExtra, hasBotExtra := store.(botExtraPorts)
		if automations && hasAutoStore {
			withBoth := coreServiceStoreWithBotAndAutomations{
				coreServiceStoreWithBot: withBot,
				AutomationStore:         autoStore,
			}
			if hasCoreExtra && hasBotExtra && hasAutoExtra {
				return coreServiceStoreWithBotAndAutomationsFull{
					coreServiceStoreWithBotAndAutomations: withBoth,
					coreExtraPorts:                        coreExtra,
					botExtraPorts:                         botExtra,
					automationExtraPorts:                  autoExtra,
				}
			}
			return withBoth
		}
		if hasCoreExtra && hasBotExtra {
			return coreServiceStoreWithBotFull{
				coreServiceStoreWithBot: withBot,
				coreExtraPorts:          coreExtra,
				botExtraPorts:           botExtra,
			}
		}
		return withBot
	}

	if automations && hasAutoStore {
		withAuto := coreServiceStoreWithAutomations{
			coreServiceStoreBase: base,
			AutomationStore:      autoStore,
		}
		if hasCoreExtra && hasAutoExtra {
			return coreServiceStoreWithAutomationsFull{
				coreServiceStoreWithAutomations: withAuto,
				coreExtraPorts:                  coreExtra,
				automationExtraPorts:            autoExtra,
			}
		}
		if hasAutoExtra {
			return coreServiceStoreWithAutomationsExtra{
				coreServiceStoreWithAutomations: withAuto,
				automationExtraPorts:            autoExtra,
			}
		}
		return withAuto
	}

	if hasCoreExtra {
		return coreServiceStoreFull{
			coreServiceStoreBase: base,
			coreExtraPorts:       coreExtra,
		}
	}
	return base
}
