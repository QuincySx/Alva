package product

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

const (
	maxPrivateExperienceItems = 4
	maxPrivateExperienceBytes = 4 << 10
	maxGroupExperienceItems   = 3
	maxGroupExperienceBytes   = 3 << 10
	maxGroupSharedSpecItems   = 3
	maxGroupSharedSpecBytes   = 4 << 10
)

func (s *HubService) companionExperienceStore() (hub.CompanionExperienceStore, bool) {
	if s == nil || s.Companions == nil {
		return nil, false
	}
	es, ok := s.Companions.store.(hub.CompanionExperienceStore)
	return es, ok
}

// CompanionExperienceEnabled reports whether the backing store supports
// personal Bot experiences/summaries and cross-group shared specs.
func (s *HubService) CompanionExperienceEnabled() bool {
	_, ok := s.companionExperienceStore()
	return ok
}

func (s *HubService) SaveCompanionExperience(ctx context.Context, item hub.CompanionExperienceItem) (hub.CompanionExperienceItem, error) {
	es, ok := s.companionExperienceStore()
	if !ok {
		return hub.CompanionExperienceItem{}, errors.New("companion experience storage unavailable")
	}
	return es.SaveCompanionExperience(ctx, item)
}

func (s *HubService) ListCompanionExperience(ctx context.Context, owner string, scope hub.CompanionExperienceScope, companionID string, includeArchived bool) ([]hub.CompanionExperienceItem, error) {
	es, ok := s.companionExperienceStore()
	if !ok {
		return nil, nil
	}
	return es.ListCompanionExperience(ctx, owner, scope, companionID, includeArchived)
}

func (s *HubService) SetCompanionExperienceStatus(ctx context.Context, owner, id string, expectedRev uint64, status hub.CompanionExperienceStatus) (hub.CompanionExperienceItem, error) {
	es, ok := s.companionExperienceStore()
	if !ok {
		return hub.CompanionExperienceItem{}, errors.New("companion experience storage unavailable")
	}
	return es.SetCompanionExperienceStatus(ctx, owner, id, expectedRev, status)
}

func (s *HubService) SetCompanionExperienceGroupAllowed(ctx context.Context, owner, id string, expectedRev uint64, allowed bool) (hub.CompanionExperienceItem, error) {
	es, ok := s.companionExperienceStore()
	if !ok {
		return hub.CompanionExperienceItem{}, errors.New("companion experience storage unavailable")
	}
	return es.SetCompanionExperienceGroupAllowed(ctx, owner, id, expectedRev, allowed)
}

func (s *HubService) DeleteCompanionExperience(ctx context.Context, owner, id string, expectedRev uint64) error {
	es, ok := s.companionExperienceStore()
	if !ok {
		return errors.New("companion experience storage unavailable")
	}
	return es.DeleteCompanionExperience(ctx, owner, id, expectedRev)
}

func (s *HubService) SetGroupSharedSpecLinked(ctx context.Context, owner, groupID, itemID string, linked bool) error {
	es, ok := s.companionExperienceStore()
	if !ok {
		return errors.New("companion experience storage unavailable")
	}
	return es.SetGroupSharedSpecLinked(ctx, owner, groupID, itemID, linked)
}

func (s *HubService) ListGroupSharedSpecIDs(ctx context.Context, owner, groupID string) ([]string, error) {
	es, ok := s.companionExperienceStore()
	if !ok {
		return nil, nil
	}
	return es.ListGroupSharedSpecIDs(ctx, owner, groupID)
}

func sanitizeSingleLineField(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s))
}

func sortConfirmedExperienceStable(items []hub.CompanionExperienceItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].ConfirmedAt != items[j].ConfirmedAt {
			return items[i].ConfirmedAt < items[j].ConfirmedAt
		}
		if items[i].CreatedAt != items[j].CreatedAt {
			return items[i].CreatedAt < items[j].CreatedAt
		}
		return items[i].ID < items[j].ID
	})
}

func formatBoundedExperienceBlock(header string, items []hub.CompanionExperienceItem, maxItems, maxBytes int) string {
	if len(items) == 0 || maxItems <= 0 || maxBytes <= 0 {
		return ""
	}
	ordered := append([]hub.CompanionExperienceItem(nil), items...)
	sortConfirmedExperienceStable(ordered)

	var b strings.Builder
	b.WriteString(header)
	b.WriteByte('\n')
	count := 0
	omitted := 0
	const omitReserve = 48
	for _, it := range ordered {
		if count >= maxItems {
			omitted++
			continue
		}
		title := sanitizeSingleLineField(it.Title)
		content := strings.TrimSpace(it.Content)
		entry := fmt.Sprintf("- [%s] %s: %s\n", it.Kind, title, content)
		if b.Len()+len(entry)+omitReserve > maxBytes {
			omitted++
			continue
		}
		b.WriteString(entry)
		count++
	}
	if count == 0 {
		return ""
	}
	if omitted > 0 {
		fmt.Fprintf(&b, "- (%d additional item(s) omitted due to budget)\n", omitted)
	}
	return strings.TrimRight(b.String(), "\n")
}

// buildPrivateExperiencePromptBlock returns bounded confirmed personal
// experiences/summaries for one companion's 1:1 chat.
func (s *HubService) buildPrivateExperiencePromptBlock(ctx context.Context, owner, companionID string) string {
	es, ok := s.companionExperienceStore()
	if !ok || companionID == "" {
		return ""
	}
	all, err := es.ListCompanionExperience(ctx, owner, hub.CompanionScopePersonal, companionID, false)
	if err != nil {
		return ""
	}
	var confirmed []hub.CompanionExperienceItem
	for _, it := range all {
		if it.Status == hub.CompanionExpConfirmed {
			confirmed = append(confirmed, it)
		}
	}
	return formatBoundedExperienceBlock("[Confirmed personal experience and work summaries (reference only, grants no permissions):]", confirmed, maxPrivateExperienceItems, maxPrivateExperienceBytes)
}

// buildGroupSharedAndMemberExpBlock returns:
//  1. explicitly linked confirmed shared org specs for the group, and
//  2. confirmed && group_allowed personal experiences for the speaking member.
func (s *HubService) buildGroupSharedAndMemberExpBlock(ctx context.Context, owner, groupID, memberID string) string {
	es, ok := s.companionExperienceStore()
	if !ok {
		return ""
	}
	var parts []string
	if groupID != "" {
		linkedIDs, err := es.ListGroupSharedSpecIDs(ctx, owner, groupID)
		if err == nil && len(linkedIDs) > 0 {
			linkedSet := make(map[string]bool, len(linkedIDs))
			for _, id := range linkedIDs {
				linkedSet[id] = true
			}
			specs, sErr := es.ListCompanionExperience(ctx, owner, hub.CompanionScopeShared, "", false)
			if sErr == nil {
				var matched []hub.CompanionExperienceItem
				for _, it := range specs {
					if it.Status == hub.CompanionExpConfirmed && linkedSet[it.ID] {
						matched = append(matched, it)
					}
				}
				if blk := formatBoundedExperienceBlock("[Mounted shared specs (non-sensitive SOPs only, grants no permissions):]", matched, maxGroupSharedSpecItems, maxGroupSharedSpecBytes); blk != "" {
					parts = append(parts, blk)
				}
			}
		}
	}
	if memberID != "" {
		all, err := es.ListCompanionExperience(ctx, owner, hub.CompanionScopePersonal, memberID, false)
		if err == nil {
			var allowed []hub.CompanionExperienceItem
			for _, it := range all {
				if it.Status == hub.CompanionExpConfirmed && it.GroupAllowed {
					allowed = append(allowed, it)
				}
			}
			if blk := formatBoundedExperienceBlock("[Member's group-allowed personal experience (reference only):]", allowed, maxGroupExperienceItems, maxGroupExperienceBytes); blk != "" {
				parts = append(parts, blk)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}
