package product

import (
	"context"
	"testing"
	"time"
)

func TestAutomationGuardProbeBudgetQuietAndPermissions(t *testing.T) {
	g := NewAutomationGuard(DefaultBackgroundPolicy())
	day := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	// Zero-token probe skips waking model when unchanged.
	wake, reason := g.ShouldWakeModel(context.Background(), day, func(context.Context) (ProbeVerdict, string, error) {
		return ProbeUnchanged, "no new commits", nil
	})
	if wake || reason != "no new commits" {
		t.Fatalf("expected skip on ProbeUnchanged, got wake=%v reason=%q", wake, reason)
	}

	// ProbeChanged wakes model while within budget.
	wake, _ = g.ShouldWakeModel(context.Background(), day, func(context.Context) (ProbeVerdict, string, error) {
		return ProbeChanged, "new PR comment", nil
	})
	if !wake {
		t.Fatal("expected wake=true on ProbeChanged")
	}

	// Exceeding daily $5.00 budget blocks waking model until next day.
	g.RecordSpend(5.05, day)
	wake, _ = g.ShouldWakeModel(context.Background(), day, nil)
	if wake {
		t.Fatal("expected wake=false after exceeding daily budget")
	}
	// Next day resets budget cleanly.
	wake, _ = g.ShouldWakeModel(context.Background(), day.Add(24*time.Hour), nil)
	if !wake {
		t.Fatal("expected daily budget reset on next day")
	}

	// Default 5-category permission matrix enforces ask on send/spend.
	if g.CheckAction(BgActionSend) != BgPermAsk || g.CheckAction(BgActionSpend) != BgPermAsk {
		t.Fatal("expected send and spend to require ask by default")
	}
	if !IsQuietRunReply("Nothing to report") || !IsQuietRunReply("[Delivery Skipped] Nothing to report") || IsQuietRunReply("PR #12 failed CI") {
		t.Fatal("IsQuietRunReply classification mismatch")
	}
}
