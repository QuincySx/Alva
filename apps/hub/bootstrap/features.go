package bootstrap

import (
	"context"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

// FeatureSet selects which optional Hub subsystems bootstrap mounts.
// DefaultFeatures() enables the full Hub profile; MinimalCoreFeatures() mounts
// only the core chat/session/runtime/settings engine with zero optional modules.
type FeatureSet struct {
	Bot          bool
	Remote       bool
	Plugins      bool
	Search       bool
	GitWorktrees bool
	Browser      bool
	Developer    bool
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

// coreServiceStoreBase projects only core (non-Bot, non-Remote) product ports
// so NewHubServiceWithDependencies leaves Teams/Automations/Delegation/RemoteCommands
// absent when those features are disabled while keeping core navigation,
// session-activity, waiting-attempt, approval-settlement, and pending-route-pin ports.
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

type coreServiceStoreFull struct {
	coreServiceStoreBase
	coreExtraPorts
}

type botExtraPorts interface {
	hub.CompanionHistoryStore
	hub.CompanionKnowledgeStore
	hub.CompanionExperienceStore
	hub.BotTriggerClaimStore
	hub.AutomationBrowseStore
	hub.ComposerWorkerDraftStore
	SetAutomationEnabledWithAuthFingerprint(ctx context.Context, owner, id string, revision uint64, enabled, approved bool, authFP string) (hub.Automation, error)
	AddWorkerInWorkspace(ctx context.Context, lead, team, name, workspace string, target hub.Target) (hub.Worker, error)
	AddWorkerSeeded(ctx context.Context, lead, team, name, workspace, companionID string, companionRevision uint64, companionName, companionRole string, target hub.Target) (hub.Worker, error)
	PinWorkerTaskAuth(ctx context.Context, lead, team, worker, taskID, routeKey, authFingerprint string) error
	WorkerHeadAuthPin(ctx context.Context, lead, team, worker string) (taskID, routeKey, authFingerprint string, err error)
	EnqueueWorkerPinned(ctx context.Context, lead, team, worker, scope string, claims []hub.ResourceClaim, routeKey, authFingerprint string) (hub.WorkerTask, error)
	ClaimWorkerTaskExpected(ctx context.Context, lead, team, worker, expectedTaskID string) (hub.WorkerClaim, error)
}

type coreServiceStoreWithBot struct {
	coreServiceStoreBase
	hub.TeamStore
	hub.WorkerDraftStore
	hub.AutomationStore
	hub.CompanionStore
}

type coreServiceStoreWithBotFull struct {
	coreServiceStoreWithBot
	coreExtraPorts
	botExtraPorts
}

func serviceStoreForFeatures(store ProductStorage, features FeatureSet) product.ServiceStore {
	if features.Bot && features.Remote {
		return store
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
	if features.Bot {
		withBot := coreServiceStoreWithBot{
			coreServiceStoreBase: base,
			TeamStore:            store,
			WorkerDraftStore:     store,
			AutomationStore:      store,
			CompanionStore:       store,
		}
		if botExtra, hasBotExtra := store.(botExtraPorts); hasCoreExtra && hasBotExtra {
			return coreServiceStoreWithBotFull{
				coreServiceStoreWithBot: withBot,
				coreExtraPorts:          coreExtra,
				botExtraPorts:           botExtra,
			}
		}
		return withBot
	}
	if hasCoreExtra {
		return coreServiceStoreFull{
			coreServiceStoreBase: base,
			coreExtraPorts:       coreExtra,
		}
	}
	return base
}
