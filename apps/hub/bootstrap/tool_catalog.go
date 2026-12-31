package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/protocol/skill"
)

// Note on tool catalogs: self-authorizing two-stage gateway tools (`mcp` and
// `aep_<hex>`) call Guard.Authorize internally and MUST keep their native
// gateways rather than being wrapped behind an outer `call_tool` meta-tool,
// which would trigger repeated approval loops under DurableWaits.

// filterBotIsolatedPlugins applies strict per-Bot MCP/AEP allowlist isolation
// when a CompanionProfile enables IsolatePlugins. Unlisted MCP servers and AEP
// bundles are stripped before launch so neither their processes nor credentials
// are ever instantiated for that Bot.
func filterBotIsolatedPlugins(settings hub.Settings, profile hub.CompanionProfile) hub.Settings {
	if !profile.IsolatePlugins {
		return settings
	}
	out := settings
	out.MCP = slices.DeleteFunc(slices.Clone(settings.MCP), func(server hub.MCPServer) bool {
		return !slices.Contains(profile.AllowedMCP, server.ID)
	})
	out.AEP = slices.DeleteFunc(slices.Clone(settings.AEP), func(bundle hub.AEPBundle) bool {
		return !slices.Contains(profile.AllowedAEP, bundle.ID)
	})
	return out
}

// applyCompanionIsolation resolves a Companion session's profile and applies
// its plugin allowlist identically during run assembly and durable wait recipe
// validation so isolated Bots can resume approval waits without digest drift.
func applyCompanionIsolation(ctx context.Context, store hub.Store, sessionID string, settings hub.Settings) (hub.Settings, error) {
	companionStore, ok := store.(hub.CompanionStore)
	if !ok || sessionID == "" {
		return settings, nil
	}
	companion, err := companionStore.CompanionSession(ctx, sessionID)
	if errors.Is(err, hub.ErrNotFound) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	profile, err := companionStore.Companion(ctx, companion.OwnerID, companion.CompanionID)
	if err != nil {
		return settings, err
	}
	return filterBotIsolatedPlugins(settings, profile), nil
}

func (a *Application) modeDataDirectory(fallback string) string {
	if a.Service != nil && a.Service.DataDirectory != "" {
		return a.Service.DataDirectory
	}
	return fallback
}

// resolveSessionExecutionPolicy applies per-Bot companion plugin isolation and
// the session's bound ModeProfile policy through one unified path (covering
// hub.ModeIDCoding and all non-coding/custom modes identically). Both runner
// assembly and ValidateWaitRecipe invoke this helper so durable wait recipe
// digests stay in exact parity.
func (a *Application) resolveSessionExecutionPolicy(ctx context.Context, store hub.Store, sessionID, dataDir string, settings hub.Settings) (hub.Settings, *product.ModeResolvedPolicy, error) {
	var err error
	if a.features.Bot {
		if settings, err = applyCompanionIsolation(ctx, store, sessionID, settings); err != nil {
			return settings, nil, err
		}
	}
	if dataDir == "" || sessionID == "" {
		return settings, nil, nil
	}
	modeSvc, err := product.NewModeService(filepath.Join(dataDir, "modes"))
	if err != nil {
		return settings, nil, fmt.Errorf("load session mode: %w", err)
	}
	modeID := modeSvc.SessionModeID(sessionID)
	if modeID == "" {
		return settings, nil, nil
	}
	profile, ok := modeSvc.Get(modeID)
	if !ok {
		return settings, nil, fmt.Errorf("session mode %q is unavailable", modeID)
	}
	policy := product.ResolveModePolicy(profile)
	settings = product.ApplyModePolicyToSettings(settings, policy)
	return settings, &policy, nil
}

// modeSkillRepository restricts an underlying skill.Repository to an explicit
// ModeProfile.AI.Skills allowlist without broadening companion or composer scopes.
type modeSkillRepository struct {
	base    skill.Repository
	allowed map[string]bool
}

func filterModeSkills(base skill.Repository, allowed []string) skill.Repository {
	if base == nil || len(allowed) == 0 {
		return base
	}
	set := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			set[trimmed] = true
		}
	}
	if len(set) == 0 {
		return base
	}
	return &modeSkillRepository{base: base, allowed: set}
}

func (r *modeSkillRepository) List(ctx context.Context) ([]skill.Skill, error) {
	items, err := r.base.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]skill.Skill, 0, len(items))
	for _, item := range items {
		if r.allowed[item.Meta.Name] {
			out = append(out, item)
		}
	}
	return out, nil
}

func (r *modeSkillRepository) Load(ctx context.Context, name string) (skill.Document, error) {
	if !r.allowed[name] {
		return skill.Document{}, fs.ErrNotExist
	}
	return r.base.Load(ctx, name)
}

func (r *modeSkillRepository) Resources(ctx context.Context, name string) ([]string, error) {
	if !r.allowed[name] {
		return nil, fs.ErrNotExist
	}
	return r.base.Resources(ctx, name)
}

func (r *modeSkillRepository) Resource(ctx context.Context, name, path string) (skill.Resource, error) {
	if !r.allowed[name] {
		return skill.Resource{}, fs.ErrNotExist
	}
	return r.base.Resource(ctx, name, path)
}

var _ skill.Repository = (*modeSkillRepository)(nil)
