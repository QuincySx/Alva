package developer

import (
	"math"
	"slices"
)

const (
	// DefaultContextWindow matches Magpie's fallback window when a model's
	// declared context window is not provided.
	DefaultContextWindow = 200_000
	// ReferenceContextWindow provides a normalized 128K baseline so large
	// 1M-window models do not mask per-turn prompt growth or start-up overhead.
	ReferenceContextWindow = 128_000
)

// ContextScorePart is one weighted component of the 0-100 context scorecard.
type ContextScorePart struct {
	Key    string  `json:"key"`
	Points float64 `json:"points"`
	Most   float64 `json:"most"`
}

// ContextScoreTag mirrors Magpie's diagnostic tags on an agent or task run.
type ContextScoreTag struct {
	Key   string  `json:"key"`
	Tone  string  `json:"tone"`
	Value float64 `json:"value"`
}

// ContextSample is one completed or failed model request fed into ScoreContext.
type ContextSample struct {
	InputTokens        int
	CachedInputTokens  int
	CacheCounted       bool // true when the provider reported cache read telemetry for this request
	BaselineTokens     int  // system + tools (+ skills + memory)
	MCPTokens          int  // subset of tools belonging to MCP servers
	PartTokens         map[string]int
	Failed             bool // non-canceled request failure
	Canceled           bool
	HasToolDefinitions bool
}

// ContextScorecard holds the Magpie-compatible 0-100 context score and
// underlying summary metrics for one task trial or an aggregated suite.
type ContextScorecard struct {
	Window         int                `json:"window"`
	Score          int                `json:"score"`
	Grade          string             `json:"grade"`
	Scores         []ContextScorePart `json:"scores"`
	Tags           []ContextScoreTag  `json:"tags"`
	Calls          int                `json:"calls"`
	Requests       int                `json:"requests"`
	Errors         int                `json:"errors"`
	CacheCounted   bool               `json:"cache_counted"`
	CacheRate      float64            `json:"cache_rate"`
	Baseline       int                `json:"baseline"`
	Growth         int                `json:"growth"`
	MCP            int                `json:"mcp"`
	MedianPrompt   int                `json:"median_prompt"`
	P90Prompt      int                `json:"p90_prompt"`
	PeakFill       float64            `json:"peak_fill"`
	Compacts       int                `json:"compacts"`
	Shares         map[string]float64 `json:"shares,omitempty"`
	Score128K      int                `json:"score_128k,omitempty"`
	Grade128K      string             `json:"grade_128k,omitempty"`
	Scores128K     []ContextScorePart `json:"scores_128k,omitempty"`
}

// IsCompaction reports whether a prompt transition represents a context
// compaction under Magpie's definition (previous >= 20k and next < 60%).
func IsCompaction(prevInput, nextInput int) bool {
	return prevInput >= 20_000 && nextInput < prevInput*6/10
}

// ScoreContext computes the Magpie-compatible context scorecard over one
// session's ordered request samples. It also computes the 128K normalized
// reference score when window != ReferenceContextWindow.
func ScoreContext(samples []ContextSample, window int) ContextScorecard {
	return ScoreContextSessions([][]ContextSample{samples}, window)
}

// ScoreContextSessions aggregates the Magpie-compatible context scorecard
// across multiple independent task sessions without treating cross-session
// boundaries as compactions or turn growth.
func ScoreContextSessions(sessions [][]ContextSample, window int) ContextScorecard {
	if window <= 0 {
		window = DefaultContextWindow
	}
	card := ContextScorecard{
		Window: window,
		Tags:   []ContextScoreTag{},
		Shares: map[string]float64{},
	}

	var (
		prompts []int
		bases   []int
		growths []int
		mcps    []int
		parts   = map[string]int{}
		cached  int64
		counted int64
	)

	for _, samples := range sessions {
		prevInput := 0
		hasPrev := false
		for _, s := range samples {
			card.Calls++
			if s.Failed && !s.Canceled {
				card.Errors++
			}
			if s.InputTokens <= 0 {
				continue
			}
			card.Requests++
			prompts = append(prompts, s.InputTokens)
			bases = append(bases, max(0, s.BaselineTokens))
			if s.MCPTokens > 0 {
				mcps = append(mcps, s.MCPTokens)
			}
			fill := float64(s.InputTokens) / float64(window)
			if fill > card.PeakFill {
				card.PeakFill = fill
			}
			if s.CacheCounted {
				cached += int64(min(max(0, s.CachedInputTokens), s.InputTokens))
				counted += int64(s.InputTokens)
			}
			for k, v := range s.PartTokens {
				if v > 0 {
					parts[k] += v
				}
			}
			if hasPrev {
				if IsCompaction(prevInput, s.InputTokens) {
					card.Compacts++
				} else if delta := s.InputTokens - prevInput; delta > 0 {
					growths = append(growths, delta)
				}
			}
			prevInput = s.InputTokens
			hasPrev = true
		}
	}

	card.MedianPrompt = medianInt(prompts)
	card.P90Prompt = quantileInt(prompts, 0.9)
	card.Baseline = medianInt(bases)
	card.Growth = medianInt(growths)
	card.MCP = medianInt(mcps)
	if counted > 0 {
		card.CacheCounted = true
		card.CacheRate = float64(cached) / float64(counted)
	}
	totalParts := 0
	for _, n := range parts {
		totalParts += n
	}
	if totalParts > 0 {
		for k, n := range parts {
			card.Shares[k] = float64(n) / float64(totalParts)
		}
	}

	score, grade, breakdown := computeScoreParts(card, window)
	card.Score = score
	card.Grade = grade
	card.Scores = breakdown
	card.Tags = computeScoreTags(card, window)

	if window != ReferenceContextWindow {
		s128, g128, b128 := computeScoreParts(card, ReferenceContextWindow)
		card.Score128K = s128
		card.Grade128K = g128
		card.Scores128K = b128
	} else {
		card.Score128K = score
		card.Grade128K = grade
		card.Scores128K = breakdown
	}
	return card
}

func computeScoreParts(card ContextScorecard, window int) (int, string, []ContextScorePart) {
	w := float64(max(window, 1))
	cache := 0.5
	if card.CacheCounted {
		cache = clamp01(card.CacheRate / 0.9)
	}
	lean := clamp01(1 - (float64(card.Baseline)/w-0.05)/0.25)
	pace := clamp01(1 - (float64(card.Growth)/w-0.01)/0.05)
	errRate := float64(card.Errors) / float64(max(1, card.Calls))
	reliable := clamp01(1 - errRate/0.2)

	parts := []ContextScorePart{
		{Key: "cache", Points: math.Round(cache * 35), Most: 35},
		{Key: "lean", Points: math.Round(lean * 25), Most: 25},
		{Key: "pace", Points: math.Round(pace * 20), Most: 20},
		{Key: "reliable", Points: math.Round(reliable * 20), Most: 20},
	}
	total := 0.0
	for _, p := range parts {
		total += p.Points
	}
	score := int(total)
	return score, scoreGrade(score), parts
}

func computeScoreTags(card ContextScorecard, window int) []ContextScoreTag {
	w := float64(max(window, 1))
	tags := []ContextScoreTag{}
	add := func(key, tone string, value float64) {
		tags = append(tags, ContextScoreTag{Key: key, Tone: tone, Value: value})
	}
	switch {
	case card.CacheCounted && card.CacheRate >= 0.8:
		add("cache-friendly", "good", card.CacheRate)
	case card.CacheCounted && card.CacheRate < 0.4 && card.Requests >= 5:
		add("cache-misses", "warn", card.CacheRate)
	}
	switch base := float64(card.Baseline) / w; {
	case base <= 0.06:
		add("lean", "good", float64(card.Baseline))
	case base >= 0.2:
		add("heavy-start", "warn", float64(card.Baseline))
	}
	if card.MCP >= 5000 && float64(card.MCP) >= 0.3*float64(card.Baseline) {
		add("mcp-heavy", "info", float64(card.MCP))
	}
	if s := card.Shares["results"]; s >= 0.3 {
		add("tool-heavy", "info", s)
	}
	if s := card.Shares["files"]; s >= 0.25 {
		add("file-reader", "info", s)
	}
	if s := card.Shares["memory"]; s >= 0.1 {
		add("memory-heavy", "info", s)
	}
	if g := float64(card.Growth) / w; g >= 0.03 {
		add("fills-fast", "warn", float64(card.Growth))
	}
	if card.PeakFill >= 0.85 {
		add("near-full", "warn", card.PeakFill)
	}
	if card.Compacts > 0 {
		add("compacts", "info", float64(card.Compacts))
	}
	errRate := float64(card.Errors) / float64(max(1, card.Calls))
	switch {
	case card.Calls >= 20 && errRate < 0.01:
		add("steady", "good", errRate)
	case card.Calls >= 5 && errRate >= 0.1:
		add("flaky", "warn", errRate)
	}
	return tags
}

func scoreGrade(score int) string {
	switch {
	case score >= 85:
		return "Excellent"
	case score >= 70:
		return "Good"
	case score >= 50:
		return "Fair"
	default:
		return "Needs care"
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func medianInt(values []int) int {
	return quantileInt(values, 0.5)
}

func quantileInt(values []int, q float64) int {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	idx := int(math.Floor(float64(len(sorted)-1) * q))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
