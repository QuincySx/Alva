// INPUT: The launch route, committed application preferences and current connection/engine route snapshots.
// OUTPUT: NewTaskRoute/NewTaskRouteSource precedence, FirstAvailableTarget order and the field-level CAS SetDefaultModel.
// POS: [L7 Hub product] One documented initial-route policy for new tasks; saved sessions and drafts keep their own route.
package product

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

// NewTaskRouteSource names the rule that chose a new task's initial route.
type NewTaskRouteSource string

const (
	// NewTaskRouteLaunch: the launch configuration chose the route
	// (--default-engine naming an external engine, or a startup route).
	NewTaskRouteLaunch NewTaskRouteSource = "launch"
	// NewTaskRouteDefault: the application default model (默认模型).
	NewTaskRouteDefault NewTaskRouteSource = "default"
	// NewTaskRouteAutomatic: no explicit default; the first available route.
	NewTaskRouteAutomatic NewTaskRouteSource = "automatic"
	// NewTaskRouteNone: nothing is available; Target is the typed placeholder.
	NewTaskRouteNone NewTaskRouteSource = "none"
)

// NewTaskRoute is the initial route of a new task, tab or draft and why.
type NewTaskRoute struct {
	Target hub.Target
	Source NewTaskRouteSource
	// Unavailable marks an explicit default that no longer resolves: its
	// connection or model was disabled or deleted, its protocol changed or its
	// engine is gone. Target is then the saved default itself, never a
	// substitute; nothing can be sent until the user chooses another route.
	Unavailable bool
}

// NewTaskRoute resolves the route a new task, tab or draft without a route of
// its own starts on. Precedence, first match wins:
//
//  1. Launch: a DefaultTarget other than the connections-only placeholder,
//     i.e. --default-engine naming a configured external engine, or the
//     explicit startup route of a --live/demo launch.
//  2. Default: the explicit application default model. When it no longer
//     resolves the result is that default marked Unavailable; it is never
//     silently replaced by a same-named model or another account.
//  3. Automatic: FirstAvailableTarget.
//  4. None: the typed placeholder.
//
// An explicit --default-engine (LaunchEngine) also restricts rules 2 and 3 to
// that engine, so the launch flag keeps deciding the engine. The result is
// recomputed from current snapshots on every call; callers apply it only to
// work that has no saved route, so existing sessions and drafts never move.
func (s *HubService) NewTaskRoute() NewTaskRoute {
	if !hub.IsUnconfiguredTarget(s.DefaultTarget) {
		return NewTaskRoute{Target: s.DefaultTarget, Source: NewTaskRouteLaunch}
	}
	if s.Preferences != nil {
		if saved := s.Preferences.Snapshot().DefaultModel; !saved.IsZero() && (s.LaunchEngine == "" || saved.EngineID == s.LaunchEngine) {
			if current, ok := s.availableRoute(saved.Target()); ok {
				return NewTaskRoute{Target: current, Source: NewTaskRouteDefault}
			}
			return NewTaskRoute{Target: saved.Target(), Source: NewTaskRouteDefault, Unavailable: true}
		}
	}
	if target, ok := s.FirstAvailableTarget(s.LaunchEngine); ok {
		return NewTaskRoute{Target: target, Source: NewTaskRouteAutomatic}
	}
	return NewTaskRoute{Target: hub.UnconfiguredTarget(), Source: NewTaskRouteNone}
}

// FirstAvailableTarget is the automatic new-task choice, in this stable order:
// enabled saved connections in their saved order (each one's enabled models in
// their saved order), then startup-configured external engines, then the
// user-enabled local engines (Claude, Codex, Pi). A non-empty engine keeps only
// that engine's routes. The connections-only placeholder is never a candidate.
func (s *HubService) FirstAvailableTarget(engine string) (hub.Target, bool) {
	var candidates []hub.Target
	if s.Connections != nil {
		candidates = append(candidates, s.Connections.Targets()...)
	}
	candidates = append(candidates, s.Targets...)
	if s.LocalEngines != nil {
		candidates = append(candidates, s.LocalEngines.Targets()...)
	}
	for _, target := range candidates {
		if target.Validate() != nil || hub.IsUnconfiguredTarget(target) || engine != "" && target.EngineID != engine {
			continue
		}
		return target, true
	}
	return hub.Target{}, false
}

// availableRoute returns the current configured route equal to target under the
// shared admission rule (a connection route survives cosmetic edits and endpoint
// moves, never a protocol change), carrying the newest connection facts.
func (s *HubService) availableRoute(target hub.Target) (hub.Target, bool) {
	if target.Validate() != nil || hub.IsUnconfiguredTarget(target) {
		return hub.Target{}, false
	}
	key := hub.RouteKey(target)
	for _, candidate := range s.AvailableTargets() {
		// The same comparison as ValidateConfiguredTarget, keeping the match.
		if hub.RouteKey(candidate) == key && (candidate.ProviderID == target.ProviderID || !IsConnectionTarget(target)) {
			return candidate, true
		}
	}
	return hub.Target{}, false
}

// newSessionTarget is the route a session created without an explicit route
// starts on: the resolved new-task route, or the placeholder when the explicit
// default is unavailable or nothing is configured, so no Turn can start there.
func (s *HubService) newSessionTarget() hub.Target {
	route := s.NewTaskRoute()
	if route.Unavailable || route.Source == NewTaskRouteNone {
		return s.DefaultTarget
	}
	return route.Target
}

// SetDefaultModel saves target as the explicit application default model, or
// clears it back to automatic when target is the zero Target. base is the
// committed preference snapshot the choice was made from. A new default must be
// available now. A concurrent edit of another preference field (another
// window's theme or sidebar width) is merged once; a concurrent change of the
// default itself returns hub.ErrPreferenceConflict and saves nothing.
func (s *HubService) SetDefaultModel(ctx context.Context, base hub.Preferences, target hub.Target) (hub.Preferences, error) {
	if s.Preferences == nil {
		return hub.Preferences{}, errors.New("application preference service is unavailable")
	}
	var route hub.ModelRoute
	if target.EngineID != "" {
		current, ok := s.availableRoute(target)
		if !ok {
			return hub.Preferences{}, ErrRouteUnavailable
		}
		route = hub.RouteOf(current)
	}
	update := hub.PreferenceUpdate{ExpectedRevision: base.Revision, DefaultModel: &route}
	value, err := s.Preferences.Update(ctx, update)
	if !errors.Is(err, hub.ErrPreferenceConflict) {
		return value, err
	}
	fresh, err := s.Preferences.Read(ctx)
	if err != nil {
		return hub.Preferences{}, err
	}
	if fresh.DefaultModel != base.DefaultModel {
		if fresh.DefaultModel == route {
			return fresh, nil
		}
		return hub.Preferences{}, hub.ErrPreferenceConflict
	}
	update.ExpectedRevision = fresh.Revision
	return s.Preferences.Update(ctx, update)
}
