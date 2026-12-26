package hub

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

// CompanionExperienceScope distinguishes a Bot's private accumulated experience
// ("companion") from cross-project non-sensitive shared specs ("shared").
type CompanionExperienceScope string

const (
	CompanionScopePersonal CompanionExperienceScope = "companion"
	CompanionScopeShared   CompanionExperienceScope = "shared"
)

// CompanionExperienceKind classifies one experience, work summary, or shared spec.
type CompanionExperienceKind string

const (
	CompanionKindExperience CompanionExperienceKind = "experience"
	CompanionKindSummary    CompanionExperienceKind = "summary"
	CompanionKindSpec       CompanionExperienceKind = "spec"
)

// CompanionExperienceStatus controls whether an item is eligible for prompt injection.
type CompanionExperienceStatus string

const (
	CompanionExpDraft     CompanionExperienceStatus = "draft"
	CompanionExpConfirmed CompanionExperienceStatus = "confirmed"
	CompanionExpArchived  CompanionExperienceStatus = "archived"
)

const (
	MaxCompanionExpTitleBytes   = 256
	MaxCompanionExpContentBytes = 8 << 10
	MaxCompanionExpPerScope     = 200
)

// CompanionExperienceItem represents either:
//   - a Bot's personal experience or work summary (Scope == "companion"), or
//   - a cross-project non-sensitive shared spec/SOP (Scope == "shared").
//
// Sensitive credentials (e.g., signing certificates, private keys, tokens) must
// never be stored here; store only references/SOP text.
type CompanionExperienceItem struct {
	ID           string                    `json:"id"`
	OwnerID      string                    `json:"owner_id"`
	Scope        CompanionExperienceScope  `json:"scope"`
	CompanionID  string                    `json:"companion_id,omitempty"`
	Kind         CompanionExperienceKind   `json:"kind"`
	Status       CompanionExperienceStatus `json:"status"`
	GroupAllowed bool                      `json:"group_allowed,omitempty"`
	Title        string                    `json:"title"`
	Content      string                    `json:"content"`
	Revision     uint64                    `json:"revision"`
	CreatedAt    int64                     `json:"created_at"`
	UpdatedAt    int64                     `json:"updated_at"`
	ConfirmedAt  int64                     `json:"confirmed_at,omitempty"`
}

// Validate checks bounds and scope invariants without touching any storage.
func (it CompanionExperienceItem) Validate() error {
	if it.OwnerID == "" {
		return errors.New("experience owner required")
	}
	switch it.Scope {
	case CompanionScopePersonal:
		if strings.TrimSpace(it.CompanionID) == "" {
			return errors.New("personal experience requires companion_id")
		}
		if it.Kind != CompanionKindExperience && it.Kind != CompanionKindSummary {
			return errors.New("personal experience kind must be experience or summary")
		}
	case CompanionScopeShared:
		if it.CompanionID != "" {
			return errors.New("shared spec cannot bind companion_id")
		}
		if it.Kind != CompanionKindSpec {
			return errors.New("shared item kind must be spec")
		}
	default:
		return errors.New("invalid experience scope")
	}
	title := strings.TrimSpace(it.Title)
	if title == "" || !utf8.ValidString(title) || len(title) > MaxCompanionExpTitleBytes {
		return errors.New("experience title must be 1..256 UTF-8 bytes")
	}
	content := strings.TrimSpace(it.Content)
	if content == "" || !utf8.ValidString(content) || len(content) > MaxCompanionExpContentBytes {
		return errors.New("experience content must be 1..8192 UTF-8 bytes")
	}
	return nil
}

// CompanionExperienceStore is an optional narrow port for Bot personal
// experiences/summaries and explicitly linked cross-group shared specs.
type CompanionExperienceStore interface {
	SaveCompanionExperience(ctx context.Context, item CompanionExperienceItem) (CompanionExperienceItem, error)
	ListCompanionExperience(ctx context.Context, owner string, scope CompanionExperienceScope, companionID string, includeArchived bool) ([]CompanionExperienceItem, error)
	SetCompanionExperienceStatus(ctx context.Context, owner, id string, expectedRev uint64, status CompanionExperienceStatus) (CompanionExperienceItem, error)
	SetCompanionExperienceGroupAllowed(ctx context.Context, owner, id string, expectedRev uint64, allowed bool) (CompanionExperienceItem, error)
	DeleteCompanionExperience(ctx context.Context, owner, id string, expectedRev uint64) error
	SetGroupSharedSpecLinked(ctx context.Context, owner, groupID, itemID string, linked bool) error
	ListGroupSharedSpecIDs(ctx context.Context, owner, groupID string) ([]string, error)
}
