package hub

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

type BotTriggerKind string

const (
	BotTriggerSchedule BotTriggerKind = "schedule"
	BotTriggerWebhook  BotTriggerKind = "webhook"
)

type BotTriggerTargetKind string

const (
	BotTriggerTargetCompanion BotTriggerTargetKind = "companion"
	BotTriggerTargetGroup     BotTriggerTargetKind = "group"
)

const (
	MaxBotTriggerTitleBytes   = 120
	MaxBotTriggerPromptBytes  = 16 << 10
	MaxBotWebhookPayloadBytes = 32 << 10
	MaxBotTriggersPerOwner    = 64
	MinBotScheduleMinutes     = 5
	MaxBotScheduleMinutes     = 10080
)

// BotTrigger defines an opt-in scheduled scan or HMAC-authenticated webhook
// trigger bound to a specific role Bot (companion) or project group.
// SecretHMAC stores only the SHA-256 hex digest of the webhook signing key (or
// is never returned in API/UI snapshots).
type BotTrigger struct {
	ID              string               `json:"id"`
	OwnerID         string               `json:"owner_id"`
	Kind            BotTriggerKind       `json:"kind"`
	TargetKind      BotTriggerTargetKind `json:"target_kind"`
	TargetID        string               `json:"target_id"`
	Title           string               `json:"title"`
	Prompt          string               `json:"prompt"`
	IntervalMinutes int64                `json:"interval_minutes,omitempty"`
	SecretHint      string               `json:"secret_hint,omitempty"`
	SecretSHA256    string               `json:"-"` // never serialized to UI/JSON
	AuthFingerprint string               `json:"auth_fingerprint,omitempty"`
	Enabled         bool                 `json:"enabled"`
	Revision        uint64               `json:"revision"`
	NextRunAt       int64                `json:"next_run_at,omitempty"`
	LastRunAt       int64                `json:"last_run_at,omitempty"`
	LastStatus      string               `json:"last_status,omitempty"`
	LastError       string               `json:"last_error,omitempty"`
	CreatedAt       int64                `json:"created_at"`
	UpdatedAt       int64                `json:"updated_at"`
}

func (t BotTrigger) Validate() error {
	if t.OwnerID == "" {
		return errors.New("trigger owner required")
	}
	if t.Kind != BotTriggerSchedule && t.Kind != BotTriggerWebhook {
		return errors.New("trigger kind must be schedule or webhook")
	}
	if t.TargetKind != BotTriggerTargetCompanion && t.TargetKind != BotTriggerTargetGroup {
		return errors.New("trigger target_kind must be companion or group")
	}
	if strings.TrimSpace(t.TargetID) == "" {
		return errors.New("trigger target_id required")
	}
	title := strings.TrimSpace(t.Title)
	if title == "" || !utf8.ValidString(title) || len(title) > MaxBotTriggerTitleBytes {
		return errors.New("trigger title must be 1..120 UTF-8 bytes")
	}
	prompt := strings.TrimSpace(t.Prompt)
	if prompt == "" || !utf8.ValidString(prompt) || len(prompt) > MaxBotTriggerPromptBytes {
		return errors.New("trigger prompt must be 1..16384 UTF-8 bytes")
	}
	if t.Kind == BotTriggerSchedule {
		if t.IntervalMinutes < MinBotScheduleMinutes || t.IntervalMinutes > MaxBotScheduleMinutes {
			return errors.New("schedule interval must be 5..10080 minutes")
		}
	}
	return nil
}

// BotTriggerStore is an optional narrow port for persistent Bot/group schedule
// and webhook triggers plus durable webhook replay nonces.
type BotTriggerStore interface {
	CreateBotTrigger(ctx context.Context, trigger BotTrigger) (BotTrigger, error)
	ListBotTriggers(ctx context.Context, owner string) ([]BotTrigger, error)
	BotTrigger(ctx context.Context, owner, id string) (BotTrigger, error)
	SetBotTriggerEnabled(ctx context.Context, owner, id string, expectedRev uint64, enabled bool, authFP string, nextRunAt int64) (BotTrigger, error)
	RecordBotTriggerOutcome(ctx context.Context, owner, id string, at, nextRunAt int64, status, lastErr string, disable bool) error
	DeleteBotTrigger(ctx context.Context, owner, id string, expectedRev uint64) error
	RecordWebhookNonce(ctx context.Context, triggerID, nonce string, expiresAt int64) (fresh bool, err error)
}

// BotTriggerClaimStore extends BotTriggerStore with bounded due-trigger reads
// and atomic CAS claiming so concurrent ticks never double-fire a schedule.
type BotTriggerClaimStore interface {
	BotTriggerStore
	DueBotTriggers(ctx context.Context, at int64, limit int) ([]BotTrigger, error)
	ClaimBotTriggerRun(ctx context.Context, owner, id string, expectedRev uint64, at, nextRunAt int64) (claimed bool, err error)
}

const (
	MaxBotEventChainDepth    = 3
	MaxBotEventRulesPerOwner = 64
)

// BotEventRule binds an upstream companion or group terminal outcome
// (completed/failed/any) to a downstream companion or group (Stigmergy /
// event-driven Bot chaining without a chat loop).
type BotEventRule struct {
	ID              string               `json:"id"`
	OwnerID         string               `json:"owner_id"`
	Title           string               `json:"title"`
	SourceKind      BotTriggerTargetKind `json:"source_kind"`
	SourceID        string               `json:"source_id"`
	MatchStatus     string               `json:"match_status"` // completed | failed | any
	TargetKind      BotTriggerTargetKind `json:"target_kind"`
	TargetID        string               `json:"target_id"`
	Prompt          string               `json:"prompt"`
	AuthFingerprint string               `json:"auth_fingerprint,omitempty"`
	Enabled         bool                 `json:"enabled"`
	Revision        uint64               `json:"revision"`
	LastRunAt       int64                `json:"last_run_at,omitempty"`
	LastStatus      string               `json:"last_status,omitempty"`
	LastError       string               `json:"last_error,omitempty"`
	CreatedAt       int64                `json:"created_at"`
	UpdatedAt       int64                `json:"updated_at"`
}

func (r BotEventRule) Validate() error {
	if r.OwnerID == "" {
		return errors.New("event rule owner required")
	}
	if r.SourceKind != BotTriggerTargetCompanion && r.SourceKind != BotTriggerTargetGroup {
		return errors.New("event rule source_kind must be companion or group")
	}
	if strings.TrimSpace(r.SourceID) == "" {
		return errors.New("event rule source_id required")
	}
	switch r.MatchStatus {
	case "completed", "failed", "any":
	default:
		return errors.New("event rule match_status must be completed, failed or any")
	}
	if r.TargetKind != BotTriggerTargetCompanion && r.TargetKind != BotTriggerTargetGroup {
		return errors.New("event rule target_kind must be companion or group")
	}
	if strings.TrimSpace(r.TargetID) == "" {
		return errors.New("event rule target_id required")
	}
	if r.SourceKind == r.TargetKind && strings.TrimSpace(r.SourceID) == strings.TrimSpace(r.TargetID) {
		return errors.New("event rule cannot directly trigger itself")
	}
	title := strings.TrimSpace(r.Title)
	if title == "" || !utf8.ValidString(title) || len(title) > MaxBotTriggerTitleBytes {
		return errors.New("event rule title must be 1..120 UTF-8 bytes")
	}
	prompt := strings.TrimSpace(r.Prompt)
	if prompt == "" || !utf8.ValidString(prompt) || len(prompt) > MaxBotTriggerPromptBytes {
		return errors.New("event rule prompt must be 1..16384 UTF-8 bytes")
	}
	return nil
}

// BotEventChainStore persists opt-in event-driven Bot chaining rules.
type BotEventChainStore interface {
	CreateBotEventRule(ctx context.Context, rule BotEventRule) (BotEventRule, error)
	ListBotEventRules(ctx context.Context, owner string) ([]BotEventRule, error)
	MatchingBotEventRules(ctx context.Context, owner string, sourceKind BotTriggerTargetKind, sourceID, status string) ([]BotEventRule, error)
	SetBotEventRuleEnabled(ctx context.Context, owner, id string, expectedRev uint64, enabled bool, authFP string) (BotEventRule, error)
	RecordBotEventRuleOutcome(ctx context.Context, owner, id string, at int64, status, lastErr string, disable bool) error
	DeleteBotEventRule(ctx context.Context, owner, id string, expectedRev uint64) error
}
