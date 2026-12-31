package hub

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func validTestFactorySpec(t *testing.T) FactoryRunSpec {
	t.Helper()
	return FactoryRunSpec{
		ID:              "nightly-run_01",
		RepoDir:         t.TempDir(),
		BaseBranch:      "main",
		Goal:            "Improve parser throughput while keeping tests green",
		VerifierCommand: "go test ./...",
		Limits: FactoryLimits{
			MaxIterations:  5,
			MaxTotalTokens: 100_000,
			PerTurnTimeout: 2 * time.Minute,
		},
		NotifyConnectorID: "im_feishu_ops",
		NotifyChatID:      "oc_factory_group",
	}
}

func TestFactoryRunSpecValidateAndDefaults(t *testing.T) {
	spec := validTestFactorySpec(t)
	if err := spec.Validate(); err != nil {
		t.Fatalf("expected valid spec, got error: %v", err)
	}
	norm := spec.Normalize()
	if norm.VerifierTimeout != DefaultFactoryVerifierTimeout {
		t.Fatalf("expected default verifier timeout %s, got %s", DefaultFactoryVerifierTimeout, norm.VerifierTimeout)
	}
	if !norm.MustPassDryRun() {
		t.Fatal("expected MustPassDryRun() to default to true")
	}

	specAllowFail := spec.Clone()
	specAllowFail.RequireDryRunPass = BoolPtr(false)
	if specAllowFail.MustPassDryRun() {
		t.Fatal("expected MustPassDryRun() to be false when explicitly set")
	}
}

func TestFactoryRunSpecRejectsMissingOrZeroHardStops(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*FactoryRunSpec)
		substr string
	}{
		{
			name:   "zero max iterations",
			mutate: func(s *FactoryRunSpec) { s.Limits.MaxIterations = 0 },
			substr: "maxIterations",
		},
		{
			name:   "negative max iterations",
			mutate: func(s *FactoryRunSpec) { s.Limits.MaxIterations = -3 },
			substr: "maxIterations",
		},
		{
			name:   "excessive max iterations",
			mutate: func(s *FactoryRunSpec) { s.Limits.MaxIterations = MaxFactoryIterationsLimit + 1 },
			substr: "maxIterations",
		},
		{
			name:   "zero max total tokens",
			mutate: func(s *FactoryRunSpec) { s.Limits.MaxTotalTokens = 0 },
			substr: "maxTotalTokens",
		},
		{
			name:   "negative max total tokens",
			mutate: func(s *FactoryRunSpec) { s.Limits.MaxTotalTokens = -10 },
			substr: "maxTotalTokens",
		},
		{
			name:   "zero per turn timeout",
			mutate: func(s *FactoryRunSpec) { s.Limits.PerTurnTimeout = 0 },
			substr: "perTurnTimeout",
		},
		{
			name:   "excessive per turn timeout",
			mutate: func(s *FactoryRunSpec) { s.Limits.PerTurnTimeout = MaxFactoryPerTurnTimeout + time.Second },
			substr: "perTurnTimeout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := validTestFactorySpec(t)
			tc.mutate(&spec)
			err := spec.Validate()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.substr)
			}
			if !strings.Contains(err.Error(), tc.substr) {
				t.Fatalf("expected error containing %q, got %q", tc.substr, err.Error())
			}
		})
	}
}

func TestFactoryRunSpecFieldValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*FactoryRunSpec)
	}{
		{"empty id", func(s *FactoryRunSpec) { s.ID = "" }},
		{"bad id chars", func(s *FactoryRunSpec) { s.ID = "run/bad" }},
		{"leading dash id", func(s *FactoryRunSpec) { s.ID = "-bad" }},
		{"empty repoDir", func(s *FactoryRunSpec) { s.RepoDir = "" }},
		{"relative repoDir", func(s *FactoryRunSpec) { s.RepoDir = "relative/repo" }},
		{"empty baseBranch", func(s *FactoryRunSpec) { s.BaseBranch = "" }},
		{"invalid baseBranch dots", func(s *FactoryRunSpec) { s.BaseBranch = "main..other" }},
		{"invalid baseBranch lock", func(s *FactoryRunSpec) { s.BaseBranch = "main.lock" }},
		{"empty goal", func(s *FactoryRunSpec) { s.Goal = "   " }},
		{"empty verifier", func(s *FactoryRunSpec) { s.VerifierCommand = "" }},
		{"negative verifier timeout", func(s *FactoryRunSpec) { s.VerifierTimeout = -time.Second }},
		{"excessive verifier timeout", func(s *FactoryRunSpec) { s.VerifierTimeout = MaxFactoryVerifierTimeout + time.Second }},
		{"connector without chat", func(s *FactoryRunSpec) { s.NotifyConnectorID = "im_1"; s.NotifyChatID = "" }},
		{"chat without connector", func(s *FactoryRunSpec) { s.NotifyConnectorID = ""; s.NotifyChatID = "chat_1" }},
		{"invalid connector id", func(s *FactoryRunSpec) { s.NotifyConnectorID = "bad connector!"; s.NotifyChatID = "chat_1" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := validTestFactorySpec(t)
			tc.mutate(&spec)
			if err := spec.Validate(); err == nil {
				t.Fatalf("expected validation error for case %q, got nil", tc.name)
			}
		})
	}
}

func TestFactoryBoardSchemaHelpersAndJSONRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	finished := now.Add(3 * time.Minute)
	board := FactoryBoardState{
		Version:         FactoryBoardVersion,
		RunID:           "run-42",
		Goal:            "Optimize indexing",
		BaseBranch:      "main",
		BaseCommit:      "1111111111111111111111111111111111111111",
		Status:          FactoryStatusCompleted,
		StopReason:      "goal completed",
		VerifierCommand: "go test ./...",
		VerifierLocked:  true,
		FrontierCommit:  "2222222222222222222222222222222222222222",
		TotalTokens:     12345,
		IterationsRun:   2,
		Limits: FactoryLimits{
			MaxIterations:  5,
			MaxTotalTokens: 50_000,
			PerTurnTimeout: time.Minute,
		},
		Attempts: []FactoryAttempt{
			{
				ID:               FactoryAttemptID("run-42", 1),
				Iteration:        1,
				Engine:           "alva",
				BranchRef:        FactoryAttemptRef("run-42", 1),
				CommitSHA:        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				HardGatePassed:   false,
				HardGateExitCode: 1,
				HardGateSummary:  "FAIL TestParse",
				SoftGateScore:    0,
				SoftGatePassed:   false,
				Outcome:          FactoryOutcomeReverted,
				TokensUsed:       6000,
				Lesson:           "fix TestParse edge case",
				StartedAt:        now,
				FinishedAt:       now.Add(time.Minute),
			},
			{
				ID:               FactoryAttemptID("run-42", 2),
				Iteration:        2,
				Engine:           "codex",
				BranchRef:        FactoryAttemptRef("run-42", 2),
				CommitSHA:        "2222222222222222222222222222222222222222",
				HardGatePassed:   true,
				HardGateExitCode: 0,
				HardGateSummary:  "PASS",
				SoftGateScore:    0.94,
				SoftGatePassed:   true,
				SoftGateNotes:    "clean minimal diff",
				Outcome:          FactoryOutcomePromoted,
				TokensUsed:       6345,
				StartedAt:        now.Add(time.Minute),
				FinishedAt:       finished,
			},
		},
		StartedAt:  now,
		UpdatedAt:  finished,
		FinishedAt: &finished,
	}

	if got := FactoryAttemptRef("run-42", 2); got != "refs/alva/attempts/run-42-2" {
		t.Fatalf("unexpected attempt ref: %q", got)
	}
	if got := FactoryBoardPath("/tmp/ws"); got != filepath.Join("/tmp/ws", ".alva", "factory-board.json") {
		t.Fatalf("unexpected board path: %q", got)
	}
	if !FactoryStatusCompleted.IsTerminal() || !FactoryStatusStoppedBudget.IsTerminal() || FactoryStatusRunning.IsTerminal() {
		t.Fatal("unexpected IsTerminal classification")
	}

	raw, err := json.Marshal(board)
	if err != nil {
		t.Fatalf("marshal board: %v", err)
	}
	var decoded FactoryBoardState
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal board: %v", err)
	}
	if decoded.RunID != board.RunID || len(decoded.Attempts) != 2 || decoded.Attempts[1].Outcome != FactoryOutcomePromoted {
		t.Fatalf("decoded board mismatch: %+v", decoded)
	}

	cloned := board.Clone()
	cloned.Attempts[0].Lesson = "mutated"
	if board.Attempts[0].Lesson == "mutated" {
		t.Fatal("Clone() did not isolate Attempts slice")
	}
}
