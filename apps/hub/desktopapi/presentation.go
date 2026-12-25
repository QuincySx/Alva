package desktopapi

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/QuincySx/Alva/apps/gateway"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
)

// Only identity and capabilities cross this boundary. Never send transcript,
// messages or an entire session detail to query compaction support.
type PresentationQuery struct {
	Session, Branch, Engine string
	References              bool
}
type ConnectionResult struct {
	Test     hub.ConnectionTest
	Revision uint64
}
type PresentationData struct {
	Preferences         hub.Preferences
	Connections         []hub.ModelConnection
	Targets             []hub.Target
	NewTaskRoute        product.NewTaskRoute
	FirstTargets        map[string]hub.Target
	RuntimeCount        int
	HasWorktrees        bool
	ChangesRecording    bool
	AutomationsError    bool
	LocalEngines        product.LocalEnginesView
	LocalTargets        []hub.Target
	WorkspaceFeatures   product.WorkspaceFeaturesView
	Gateway             gateway.LocalSnapshot
	Engines             map[string]engine.Description
	AnyActive           bool
	ModelPrefs          map[string]hub.ModelPreference
	LastTests           map[string]ConnectionResult
	SelectedID          string
	DraftAttachments    []product.DraftAttachment
	DraftReferences     []product.DraftWorkspaceReference
	CompactionPending   bool
	CompactionSupported bool
}
type presentationSource struct{ client *Client }

func PresentationSource(client *Client) PresentationPort { return presentationSource{client} }

// Sample cheap in-memory revisions once per lease. No database reads or
// outbound traffic on an unchanged tick. Rare fields reconcile separately.
func (p presentationSource) Watch(ctx context.Context, notify func()) error {
	type stamp struct {
		preferences, connections uint64
		active                   bool
	}
	c := p.client
	var last stamp
	var catalog []hub.ModelConnection
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		var current stamp
		if c.Preferences != nil {
			current.preferences = c.Preferences.Snapshot().Revision
		}
		if c.Connections != nil {
			// Read publishes a generation even if storage returned identical values.
			// Comparing only the generation would cause an endless refresh loop.
			entries, gen := c.Connections.SnapshotAfter(last.connections)
			current.connections = gen
			if gen != last.connections {
				if reflect.DeepEqual(entries, catalog) {
					last.connections = gen
				}
				catalog = entries
			}
		}
		if c.Turns != nil {
			current.active = c.Turns.AnyActive()
		}
		if current != last && ctx.Err() == nil && notify != nil {
			notify()
		}
		last = current
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (p presentationSource) Read(callCtx context.Context, q PresentationQuery) (PresentationData, error) {
	raw := p.client
	selectedID, hasRefs := q.Session, q.References
	startErrSeq, _ := raw.TransportErrorState()
	checkStep := func() error {
		if err := callCtx.Err(); err != nil {
			return err
		}
		if seq, err := raw.TransportErrorState(); seq != startErrSeq {
			if err != nil {
				return err
			}
			return errors.New("desktop IPC transport error during presentation refresh")
		}
		return nil
	}

	var next PresentationData
	if raw.Preferences != nil {
		prefs, err := raw.Preferences.Read(callCtx)
		if err != nil {
			return PresentationData{}, err
		}
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.Preferences = prefs
	}
	if raw.Connections != nil {
		conns, err := raw.Connections.Read(callCtx)
		if err != nil {
			return PresentationData{}, err
		}
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.Connections = conns
	}

	if raw.Operations != nil {
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		targets := raw.AvailableTargets()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		route := raw.NewTaskRoute()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		firstTargets := map[string]hub.Target{}
		if t, ok := raw.FirstAvailableTarget(""); ok {
			firstTargets[""] = t
		}
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		if launch := raw.LaunchEngine; launch != "" {
			if t, ok := raw.FirstAvailableTarget(launch); ok {
				firstTargets[launch] = t
			}
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
		}
		runtimeCount := raw.RuntimeCount()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		hasWorktrees := raw.HasWorktrees()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.Targets = slices.Clone(targets)
		next.NewTaskRoute = route
		next.FirstTargets = firstTargets
		next.RuntimeCount = runtimeCount
		next.HasWorktrees = hasWorktrees
		next.SelectedID = selectedID
		if hasRefs {
			attachments := raw.DraftAttachments(selectedID)
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
			references := raw.DraftWorkspaceReferences(selectedID)
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
			next.DraftAttachments = slices.Clone(attachments)
			next.DraftReferences = slices.Clone(references)
		} else {
			next.DraftAttachments = nil
			next.DraftReferences = nil
		}
		if selectedID != "" {
			pending := raw.ContextCompactionPending(selectedID)
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
			supported := raw.ContextCompactionSupported(hub.Detail{Session: hub.Session{ActiveBranchID: q.Branch}, Branches: []hub.Branch{{ID: q.Branch, Target: hub.Target{EngineID: q.Engine}}}})
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
			next.CompactionPending = pending
			next.CompactionSupported = supported
		} else {
			next.CompactionPending = false
			next.CompactionSupported = false
		}
	}

	if raw.LocalEngines != nil {
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		view := raw.LocalEngines.Snapshot()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		localTargets := raw.LocalEngines.Targets()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.LocalEngines = view
		next.LocalTargets = slices.Clone(localTargets)
	}
	if raw.WorkspaceFeatures != nil {
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		view := raw.WorkspaceFeatures.Snapshot()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.WorkspaceFeatures = view
	}
	if raw.Changes != nil {
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		rec := raw.Changes.Recording()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.ChangesRecording = rec
	}
	if raw.Automations != nil {
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		hasErr := raw.Automations.HasError()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.AutomationsError = hasErr
	}
	if raw.Gateway != nil {
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		snap := raw.Gateway.Snapshot()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		next.Gateway = snap
	}
	if raw.Turns != nil {
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		anyActive := raw.Turns.AnyActive()
		if err := checkStep(); err != nil {
			return PresentationData{}, err
		}
		engineIDs := map[string]struct{}{
			"alva":   {},
			"codex":  {},
			"claude": {},
			"pi":     {},
		}
		for _, target := range next.Targets {
			if target.EngineID != "" {
				engineIDs[target.EngineID] = struct{}{}
			}
		}
		engines := make(map[string]engine.Description, len(engineIDs))
		for id := range engineIDs {
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
			if desc, ok := raw.Turns.Engine(id); ok {
				engines[id] = desc
			}
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
		}
		next.AnyActive = anyActive
		next.Engines = engines
	}
	if raw.Connections != nil {
		modelPrefs := make(map[string]hub.ModelPreference, len(next.Targets))
		for _, target := range next.Targets {
			key := hub.RouteKey(target)
			if _, seen := modelPrefs[key]; seen {
				continue
			}
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
			modelPrefs[key] = raw.Connections.ModelPreference(target)
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
		}
		lastTests := make(map[string]ConnectionResult, len(next.Connections))
		for _, entry := range next.Connections {
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
			if test, rev, ok := raw.Connections.LastTest(entry.ID); ok {
				lastTests[entry.ID] = ConnectionResult{Test: test, Revision: rev}
			}
			if err := checkStep(); err != nil {
				return PresentationData{}, err
			}
		}
		next.ModelPrefs = modelPrefs
		next.LastTests = lastTests
	}

	if err := checkStep(); err != nil {
		return PresentationData{}, err
	}

	return next, nil
}
