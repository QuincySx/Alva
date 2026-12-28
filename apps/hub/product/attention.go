package product

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// AttentionSource allows optional modules (for example future GitHub PR
// reviews, Bot proposals/offers, or external watchers) to contribute read-only
// inbox items into the core Attention projection without coupling core Hub to
// module internals. Removing the module removes its items cleanly.
type AttentionSource interface {
	Name() string
	Collect(ctx context.Context) ([]hub.AttentionItem, error)
}

// AttentionService builds a bounded, read-only AttentionSnapshot across core
// session approvals, questions, durable waits, failures, and any registered
// optional AttentionSource contributors. Reading never triggers execution,
// consumes requests, or mutates persistence.
type AttentionService struct {
	service *HubService
	mu      sync.RWMutex
	sources []AttentionSource
}

func newAttentionService(service *HubService, sources []AttentionSource) *AttentionService {
	clean := make([]AttentionSource, 0, len(sources))
	for _, src := range sources {
		if src != nil {
			clean = append(clean, src)
		}
	}
	return &AttentionService{service: service, sources: clean}
}

// RegisterSource adds an optional read-only contributor (duplicate names replace
// the earlier contributor).
func (a *AttentionService) RegisterSource(src AttentionSource) error {
	if a == nil || src == nil || strings.TrimSpace(src.Name()) == "" {
		return errors.New("attention source with non-empty name required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	name := src.Name()
	for i, existing := range a.sources {
		if existing.Name() == name {
			a.sources[i] = src
			return nil
		}
	}
	a.sources = append(a.sources, src)
	return nil
}

// UnregisterSource removes an optional contributor by name.
func (a *AttentionService) UnregisterSource(name string) {
	if a == nil || name == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	kept := a.sources[:0]
	for _, src := range a.sources {
		if src.Name() != name {
			kept = append(kept, src)
		}
	}
	a.sources = kept
}

// Snapshot collects bounded core session attention items and all registered
// optional contributors globally. Reading never triggers execution or mutates state.
func (a *AttentionService) Snapshot(ctx context.Context) (hub.AttentionSnapshot, error) {
	return a.Query(ctx, hub.AttentionQuery{})
}

// Query collects a bounded, read-only AttentionSnapshot optionally scoped to a
// companion group (matching items tagged with GroupID or belonging to that
// group's workspace), a workspace path, or a subset of AttentionKind values.
func (a *AttentionService) Query(ctx context.Context, query hub.AttentionQuery) (hub.AttentionSnapshot, error) {
	if a == nil || a.service == nil || a.service.Conversations == nil {
		return hub.AttentionSnapshot{}, errors.New("attention service unavailable")
	}
	if err := ctx.Err(); err != nil {
		return hub.AttentionSnapshot{}, err
	}

	groupID := strings.TrimSpace(query.GroupID)
	workspaceFilter := strings.TrimSpace(query.Workspace)
	if groupID != "" && workspaceFilter == "" && a.service.Companions != nil {
		if g, err := a.service.Companions.readGroup(ctx, hub.LocalCompanionOwner, groupID); err == nil {
			workspaceFilter = strings.TrimSpace(g.Workspace)
		}
	}
	var kindSet map[hub.AttentionKind]bool
	if len(query.Kinds) > 0 {
		kindSet = make(map[hub.AttentionKind]bool, len(query.Kinds))
		for _, k := range query.Kinds {
			kindSet[k] = true
		}
	}

	page, err := a.service.Conversations.Page(ctx, "", hub.SessionCursor{}, hub.MaxAttentionSessions)
	if err != nil {
		return hub.AttentionSnapshot{}, err
	}

	var items []hub.AttentionItem
	for _, sess := range page.Sessions {
		if err := ctx.Err(); err != nil {
			return hub.AttentionSnapshot{}, err
		}
		var sessGroupID string
		if a.service.Companions != nil {
			if binding, bErr := a.service.Companions.Session(ctx, sess.ID); bErr == nil {
				sessGroupID = binding.GroupID
			}
		}
		title := strings.TrimSpace(sess.Title)
		if title == "" {
			title = sess.ID
		}
		switch sess.Status {
		case hub.Running:
			approvals, err := a.service.PendingApprovals(ctx, sess.ID)
			if err == nil {
				for _, req := range approvals {
					summary := strings.TrimSpace(req.InputSummary)
					if summary == "" {
						summary = strings.TrimSpace(req.ToolName)
					}
					items = append(items, hub.AttentionItem{
						ID:        "core:approval:" + sess.ID + ":" + req.ID,
						Source:    "core",
						Kind:      hub.AttentionKindApproval,
						Severity:  hub.AttentionOwnerTurn,
						GroupID:   sessGroupID,
						SessionID: sess.ID,
						RequestID: req.ID,
						TargetID:  sess.ID,
						Version:   req.ArgumentsSHA256,
						Title:     title,
						Summary:   summary,
						Workspace: sess.Workspace,
						UpdatedAt: sess.UpdatedAt,
					})
				}
			}
			questions, err := a.service.PendingQuestions(ctx, sess.ID)
			if err == nil {
				for _, q := range questions {
					items = append(items, hub.AttentionItem{
						ID:        "core:question:" + sess.ID + ":" + q.ID,
						Source:    "core",
						Kind:      hub.AttentionKindQuestion,
						Severity:  hub.AttentionOwnerTurn,
						GroupID:   sessGroupID,
						SessionID: sess.ID,
						RequestID: q.ID,
						TargetID:  sess.ID,
						Title:     title,
						Summary:   strings.TrimSpace(q.Prompt),
						Workspace: sess.Workspace,
						UpdatedAt: sess.UpdatedAt,
					})
				}
			}
		case engine.Waiting:
			items = append(items, hub.AttentionItem{
				ID:        "core:wait:" + sess.ID,
				Source:    "core",
				Kind:      hub.AttentionKindWait,
				Severity:  hub.AttentionOwnerTurn,
				GroupID:   sessGroupID,
				SessionID: sess.ID,
				TargetID:  sess.ID,
				Title:     title,
				Workspace: sess.Workspace,
				UpdatedAt: sess.UpdatedAt,
			})
		case engine.Failed:
			items = append(items, hub.AttentionItem{
				ID:        "core:failed:" + sess.ID,
				Source:    "core",
				Kind:      hub.AttentionKindFailed,
				Severity:  hub.AttentionProblem,
				GroupID:   sessGroupID,
				SessionID: sess.ID,
				TargetID:  sess.ID,
				Title:     title,
				Workspace: sess.Workspace,
				UpdatedAt: sess.UpdatedAt,
			})
		}
	}

	a.mu.RLock()
	sources := append([]AttentionSource(nil), a.sources...)
	a.mu.RUnlock()

	var sourceErrors []string
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return hub.AttentionSnapshot{}, err
		}
		extra, err := src.Collect(ctx)
		if err != nil {
			sourceErrors = append(sourceErrors, fmt.Sprintf("%s: %v", src.Name(), err))
			continue
		}
		for _, item := range extra {
			if item.Source == "" {
				item.Source = src.Name()
			}
			if item.Severity == "" {
				item.Severity = hub.AttentionOwnerTurn
			}
			if item.ID == "" {
				item.ID = item.Source + ":" + string(item.Kind) + ":" + item.TargetID + ":" + item.RequestID
			}
			items = append(items, item)
		}
	}

	if groupID != "" || workspaceFilter != "" || len(kindSet) > 0 {
		filtered := items[:0]
		for _, item := range items {
			if len(kindSet) > 0 && !kindSet[item.Kind] {
				continue
			}
			if groupID != "" {
				matchGroup := item.GroupID == groupID
				matchWorkspace := workspaceFilter != "" && strings.TrimSpace(item.Workspace) == workspaceFilter && (item.GroupID == "" || item.GroupID == groupID)
				if !matchGroup && !matchWorkspace {
					continue
				}
			} else if workspaceFilter != "" && strings.TrimSpace(item.Workspace) != workspaceFilter {
				continue
			}
			filtered = append(filtered, item)
		}
		items = filtered
	}

	sort.Slice(items, func(i, j int) bool {
		ri, rj := attentionRank(items[i]), attentionRank(items[j])
		if ri != rj {
			return ri < rj
		}
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return items[i].ID < items[j].ID
	})

	snap := hub.AttentionSnapshot{SourceErrors: sourceErrors}
	for _, item := range items {
		switch item.Severity {
		case hub.AttentionOwnerTurn:
			snap.OwnerTurnCount++
		case hub.AttentionProblem:
			snap.ProblemCount++
		}
	}
	if len(items) > hub.MaxAttentionItems {
		snap.Truncated = true
		items = items[:hub.MaxAttentionItems]
	}
	snap.Items = items
	return snap, nil
}

func attentionRank(item hub.AttentionItem) int {
	if item.Severity == hub.AttentionOwnerTurn {
		switch item.Kind {
		case hub.AttentionKindApproval:
			return 0
		case hub.AttentionKindQuestion:
			return 1
		case hub.AttentionKindWait:
			return 2
		case hub.AttentionKindPullReview:
			return 3
		case hub.AttentionKindOffer:
			return 4
		default:
			return 5
		}
	}
	return 10
}
