package developer

import (
	"testing"
)

func TestScoreContextMatchesMagpieFormula(t *testing.T) {
	// Perfect run: >=90% cache, <=5% baseline, <=1% growth, 0% errors.
	samples := make([]ContextSample, 0, 25)
	for i := range 25 {
		in := 6000 + i*1000
		cached := in - 400
		if i == 0 {
			cached = 0
		}
		samples = append(samples, ContextSample{
			InputTokens:       in,
			CachedInputTokens: cached,
			CacheCounted:      true,
			BaselineTokens:    4000, // 2% of 200k
			PartTokens:        map[string]int{"system": 2000, "tools": 2000, "chat": in - 4000},
		})
	}
	card := ScoreContext(samples, 200_000)
	if card.Score != 100 || card.Grade != "Excellent" {
		t.Fatalf("expected 100 Excellent, got %d %s (%+v)", card.Score, card.Grade, card.Scores)
	}
	if card.Score128K != 100 {
		t.Fatalf("expected 128K score 100, got %d", card.Score128K)
	}
	if card.Compacts != 0 {
		t.Fatalf("expected 0 compacts, got %d", card.Compacts)
	}
	wantTags := map[string]bool{"cache-friendly": true, "lean": true, "steady": true}
	for _, tag := range card.Tags {
		delete(wantTags, tag.Key)
	}
	if len(wantTags) != 0 {
		t.Fatalf("missing expected tags %v in %+v", wantTags, card.Tags)
	}
}

func TestScoreContextNeutralCacheAndDualWindow(t *testing.T) {
	// Large growth (4500/turn) looks fine on 1M window (0.45% -> pace 20/20)
	// but drops pace on 128K window (3.5% -> partial pace score).
	samples := []ContextSample{
		{InputTokens: 10_000, BaselineTokens: 5_000},
		{InputTokens: 14_500, BaselineTokens: 5_000},
		{InputTokens: 19_000, BaselineTokens: 5_000},
		{InputTokens: 23_500, BaselineTokens: 5_000},
	}
	card := ScoreContext(samples, 1_000_000)
	// Uncounted cache = 0.5 * 35 = 17.5 -> rounded to 18; lean=25, pace=20, reliable=20 => 83.
	if card.Score != 83 || card.Grade != "Good" {
		t.Fatalf("expected 83 Good on 1M window, got %d %s (%+v)", card.Score, card.Grade, card.Scores)
	}
	if card.Score128K >= card.Score {
		t.Fatalf("expected 128K score (%d) < 1M score (%d) for 4500/turn growth", card.Score128K, card.Score)
	}
}

func TestScoreContextCompactionAndErrors(t *testing.T) {
	samples := []ContextSample{
		{InputTokens: 30_000, CachedInputTokens: 0, CacheCounted: true, BaselineTokens: 10_000},
		{InputTokens: 35_000, CachedInputTokens: 10_000, CacheCounted: true, BaselineTokens: 10_000},
		{InputTokens: 12_000, CachedInputTokens: 0, CacheCounted: true, BaselineTokens: 10_000}, // compaction: 12k < 35k*0.6
		{InputTokens: 15_000, CachedInputTokens: 0, CacheCounted: true, BaselineTokens: 10_000},
		{InputTokens: 18_000, CachedInputTokens: 0, CacheCounted: true, BaselineTokens: 10_000},
		{Failed: true}, // non-canceled error: 1/6 = 16.7%
		{Failed: true, Canceled: true}, // canceled error should not penalize reliable
	}
	card := ScoreContext(samples, 200_000)
	if card.Compacts != 1 {
		t.Fatalf("expected 1 compaction, got %d", card.Compacts)
	}
	if card.Errors != 1 {
		t.Fatalf("expected 1 non-canceled error, got %d", card.Errors)
	}
	if card.Calls != 7 || card.Requests != 5 {
		t.Fatalf("expected calls=7 requests=5, got %d %d", card.Calls, card.Requests)
	}
	hasTag := func(key string) bool {
		for _, tag := range card.Tags {
			if tag.Key == key {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"cache-misses", "compacts", "flaky"} {
		if !hasTag(want) {
			t.Fatalf("expected tag %q in %+v", want, card.Tags)
		}
	}
}

func TestScoreContextSessionsDoesNotCountCrossSessionAsCompaction(t *testing.T) {
	s1 := []ContextSample{
		{InputTokens: 10_000, BaselineTokens: 2_000},
		{InputTokens: 40_000, BaselineTokens: 2_000},
	}
	s2 := []ContextSample{
		{InputTokens: 5_000, BaselineTokens: 2_000}, // new task session, NOT compaction
		{InputTokens: 7_000, BaselineTokens: 2_000},
	}
	card := ScoreContextSessions([][]ContextSample{s1, s2}, 200_000)
	if card.Compacts != 0 {
		t.Fatalf("cross-session drop must not count as compaction, got %d", card.Compacts)
	}
}
