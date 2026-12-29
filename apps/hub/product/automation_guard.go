package product

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ProbeVerdict is the zero-token pre-run outcome for a scheduled automation.
type ProbeVerdict string

const (
	ProbeChanged   ProbeVerdict = "changed"
	ProbeUnchanged ProbeVerdict = "unchanged"
	ProbeUnknown   ProbeVerdict = "unknown"
)

// PreRunProbe runs a deterministic, zero-token check before waking an LLM.
type PreRunProbe func(ctx context.Context) (ProbeVerdict, string, error)

// BackgroundActionCategory classifies background agent actions into the 5
// human-understandable risk tiers.
type BackgroundActionCategory string

const (
	BgActionWeb     BackgroundActionCategory = "web"
	BgActionBrowser BackgroundActionCategory = "browser"
	BgActionFiles   BackgroundActionCategory = "files"
	BgActionSend    BackgroundActionCategory = "send"
	BgActionSpend   BackgroundActionCategory = "spend"
)

// BackgroundPermission controls whether a background run executes, pauses for
// user approval ("ask"), or refuses ("never").
type BackgroundPermission string

const (
	BgPermAllow BackgroundPermission = "allow"
	BgPermAsk   BackgroundPermission = "ask"
	BgPermNever BackgroundPermission = "never"
)

// BackgroundPolicy stores the 5-category permission matrix and daily USD budget cap.
type BackgroundPolicy struct {
	Permissions    map[BackgroundActionCategory]BackgroundPermission `json:"permissions"`
	DailyBudgetUSD float64                                           `json:"dailyBudgetUsd"` // <=0 means unlimited
}

// DefaultBackgroundPolicy allows read/local work while always requiring human
// approval before sending external messages or spending money.
func DefaultBackgroundPolicy() BackgroundPolicy {
	return BackgroundPolicy{
		Permissions: map[BackgroundActionCategory]BackgroundPermission{
			BgActionWeb:     BgPermAllow,
			BgActionBrowser: BgPermAllow,
			BgActionFiles:   BgPermAllow,
			BgActionSend:    BgPermAsk,
			BgActionSpend:   BgPermAsk,
		},
		DailyBudgetUSD: 5.0,
	}
}

// IsQuietRunReply detects "Nothing to report" background heartbeats so Alva
// suppresses noisy inbox/mobile alerts while still logging the run.
func IsQuietRunReply(reply string) bool {
	norm := strings.ToLower(strings.TrimSpace(reply))
	if norm == "" {
		return true
	}
	for _, marker := range []string{"nothing to report", "(no output)", "无事可报", "暂无变化", "没有新变化"} {
		if norm == marker || strings.HasPrefix(norm, "[delivery skipped]") {
			return true
		}
	}
	return false
}

// AutomationGuard enforces zero-token pre-run probes, daily USD budget hard
// circuit breaking, and the 5-category background permission matrix.
type AutomationGuard struct {
	mu       sync.Mutex
	policy   BackgroundPolicy
	dayKey   string
	spentUSD float64
}

func NewAutomationGuard(policy BackgroundPolicy) *AutomationGuard {
	if len(policy.Permissions) == 0 {
		policy = DefaultBackgroundPolicy()
	}
	return &AutomationGuard{policy: policy}
}

// ShouldWakeModel runs probe (if provided) and checks the daily budget cap.
// Returns wake=false with a clear reason when no LLM tokens need to be spent.
func (g *AutomationGuard) ShouldWakeModel(ctx context.Context, now time.Time, probe PreRunProbe) (wake bool, reason string) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	g.mu.Lock()
	g.rollDayLocked(now)
	if g.policy.DailyBudgetUSD > 0 && g.spentUSD >= g.policy.DailyBudgetUSD {
		spent, capUSD := g.spentUSD, g.policy.DailyBudgetUSD
		g.mu.Unlock()
		return false, fmt.Sprintf("daily budget reached ($%.2f / $%.2f)", spent, capUSD)
	}
	g.mu.Unlock()

	if probe != nil {
		verdict, note, err := probe(ctx)
		if err == nil && verdict == ProbeUnchanged {
			if note == "" {
				note = "probe unchanged"
			}
			return false, note
		}
	}
	return true, ""
}

// RecordSpend adds model cost to the current UTC day's spend counter.
func (g *AutomationGuard) RecordSpend(amountUSD float64, now time.Time) {
	if amountUSD <= 0 {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	g.mu.Lock()
	g.rollDayLocked(now)
	g.spentUSD += amountUSD
	g.mu.Unlock()
}

// CheckAction returns the configured BackgroundPermission for a category.
func (g *AutomationGuard) CheckAction(cat BackgroundActionCategory) BackgroundPermission {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p, ok := g.policy.Permissions[cat]; ok {
		return p
	}
	return BgPermAsk
}

func (g *AutomationGuard) rollDayLocked(now time.Time) {
	k := now.Format("2006-01-02")
	if g.dayKey != k {
		g.dayKey = k
		g.spentUSD = 0
	}
}
