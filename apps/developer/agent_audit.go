// INPUT: T06 fixture, Tool declarations, model requests and isolated report files.
// OUTPUT: Opt-in cold recipe, operator guidance receipts and bounded report evidence.
// POS: [application developer tools] Owns the explicitly enabled T06 audit history for one developer job.
package developer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuincySx/Alva/integration/llm/eval"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const (
	releaseAuditRecipeVersion = 1
	releaseGuidanceMessages   = 8
	releaseGuidanceBytes      = 2 << 10
	releaseGuidanceTotalBytes = 8 << 10
	releaseAuditWrites        = 64
)

// AgentAuditOptions explicitly enables raw evidence for the synthetic T06 case.
type AgentAuditOptions struct {
	Guidance []string `json:"guidance,omitempty"`
}

type AgentAuditPlan struct {
	RecipeVersion           int                   `json:"recipe_version"`
	Environment             AgentAuditEnvironment `json:"environment"`
	TaskPrompt              string                `json:"task_prompt"`
	SystemPrompt            string                `json:"system_prompt"`
	FixtureSHA256           string                `json:"fixture_sha256"`
	BaselineSHA256          string                `json:"baseline_sha256"`
	Directories             []string              `json:"directories"`
	Files                   []AgentAuditFile      `json:"files"`
	Tools                   []wire.ToolDefinition `json:"tools"`
	WorkspacePolicy         string                `json:"workspace_policy"`
	ArtifactPath            string                `json:"artifact_path"`
	MaxArtifactBytes        int                   `json:"max_artifact_bytes"`
	MaxCallsPerTrial        int                   `json:"max_calls_per_trial"`
	MaxOutputTokens         uint32                `json:"max_output_tokens"`
	PerCallTimeoutNS        int64                 `json:"per_call_timeout_ns"`
	MaxResponseBytes        int                   `json:"max_response_bytes"`
	ReferenceStorageBytes   int                   `json:"reference_storage_bytes"`
	MaxConcurrentTools      int                   `json:"max_concurrent_tools"`
	MaxGuidanceMessages     int                   `json:"max_guidance_messages"`
	MaxGuidanceMessageBytes int                   `json:"max_guidance_message_bytes"`
	MaxGuidanceTotalBytes   int                   `json:"max_guidance_total_bytes"`
	MaxCapturedWrites       int                   `json:"max_captured_writes"`
	Guidance                []string              `json:"guidance,omitempty"`
}

type AgentAuditEnvironment struct {
	GoVersion    string `json:"go_version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	BuildVersion string `json:"build_version"`
	Revision     string `json:"revision"`
	Modified     string `json:"modified"`
}

type AgentAuditFile struct {
	Path   string `json:"path"`
	Text   string `json:"text"`
	SHA256 string `json:"sha256"`
}

type AgentAuditTrial struct {
	Guidance      []AgentGuidance      `json:"guidance,omitempty"`
	Writes        []AgentArtifactWrite `json:"writes,omitempty"`
	OmittedWrites int                  `json:"omitted_writes,omitempty"`
	FirstArtifact *AgentArtifact       `json:"first_artifact,omitempty"`
	Artifact      *AgentArtifact       `json:"artifact,omitempty"`
}

// AgentGuidance is exact operator text. Delivered means it reached the bound
// model adapter in the named request. The receipt does not indicate adoption.
type AgentGuidance struct {
	Text         string     `json:"text"`
	Source       string     `json:"source"`
	Status       string     `json:"status"`
	RequestIndex int        `json:"request_index,omitempty"`
	SubmittedAt  *time.Time `json:"submitted_at,omitempty"`
	DeliveredAt  *time.Time `json:"delivered_at,omitempty"`
	Finding      string     `json:"finding,omitempty"`
}

// AgentArtifact keeps exact bytes for the final capture. Write receipts retain
// only the size and digest of bounded reads before and after the tool call.
type AgentArtifact struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Bytes   int    `json:"bytes"`
	SHA256  string `json:"sha256,omitempty"`
	Data    []byte `json:"data,omitempty"`
	Finding string `json:"finding,omitempty"`
}

type AgentArtifactWrite struct {
	StepIndex int           `json:"step_index"`
	Before    AgentArtifact `json:"before"`
	After     AgentArtifact `json:"after"`
}

func planReleaseAudit(report *Report, audit *AgentAuditOptions, options eval.Options) error {
	if audit == nil {
		return nil
	}
	if report.Kind != EvaluateAgent {
		return errors.New("audit is only available for the T06 agent evaluation")
	}
	if len(audit.Guidance) > releaseGuidanceMessages {
		return errors.New("at most eight guidance messages per T06 trial")
	}
	used := 0
	for _, message := range audit.Guidance {
		if err := validateReleaseGuidance(message, used); err != nil {
			return err
		}
		used += len(message)
	}
	plan := &AgentAuditPlan{
		RecipeVersion: releaseAuditRecipeVersion, Environment: releaseAuditEnvironment(), TaskPrompt: releaseTaskPrompt, SystemPrompt: releaseTaskSystem,
		FixtureSHA256: releaseFixtureSHA256(), Directories: slices.Clone(releaseDirectories),
		Tools:           releaseInitialRequest(report.MaxTokensPerCall).Tools,
		WorkspacePolicy: "Fresh synthetic temporary workspace per trial. Relative paths only. Read references are isolated in memory. Only out/release.json can be written.",
		ArtifactPath:    releaseReportPath, MaxArtifactBytes: releaseMaxFileBytes, MaxCallsPerTrial: options.MaxCalls,
		MaxOutputTokens: report.MaxTokensPerCall, PerCallTimeoutNS: int64(options.Timeout),
		MaxResponseBytes: releaseMaxResponseBytes, ReferenceStorageBytes: releaseMaxReferenceBytes, MaxConcurrentTools: releaseMaxConcurrentTools,
		MaxGuidanceMessages: releaseGuidanceMessages, MaxGuidanceMessageBytes: releaseGuidanceBytes, MaxGuidanceTotalBytes: releaseGuidanceTotalBytes,
		MaxCapturedWrites: releaseAuditWrites, Guidance: slices.Clone(audit.Guidance),
	}
	for _, path := range slices.Sorted(maps.Keys(releaseInputs)) {
		value := releaseInputs[path]
		plan.Files = append(plan.Files, AgentAuditFile{Path: path, Text: value, SHA256: releaseAuditDigest([]byte(value))})
	}
	plan.BaselineSHA256 = releaseAuditBaseline(*plan)
	report.Audit = plan
	for i := range report.Trials {
		trial := &AgentAuditTrial{}
		for _, message := range plan.Guidance {
			trial.Guidance = append(trial.Guidance, AgentGuidance{Text: message, Source: "preset", Status: "pending"})
		}
		report.Trials[i].Audit = trial
	}
	return nil
}

func releaseAuditDigest(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func releaseAuditBaseline(plan AgentAuditPlan) string {
	plan.BaselineSHA256, plan.Guidance = "", nil
	plan.Environment = AgentAuditEnvironment{}
	data, err := json.Marshal(plan)
	if err != nil {
		return ""
	}
	return releaseAuditDigest(data)
}

func releaseAuditEnvironment() AgentAuditEnvironment {
	environment := AgentAuditEnvironment{
		GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		BuildVersion: "unknown", Revision: "unknown", Modified: "unknown",
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" {
			environment.BuildVersion = info.Main.Version
		}
		for _, item := range info.Settings {
			switch item.Key {
			case "vcs.revision":
				environment.Revision = item.Value
			case "vcs.modified":
				environment.Modified = item.Value
			}
		}
	}
	return environment
}

func validateReleaseGuidance(message string, used int) error {
	if len(message) > releaseGuidanceBytes || used+len(message) > releaseGuidanceTotalBytes ||
		!utf8.ValidString(message) || strings.TrimSpace(message) == "" ||
		strings.ContainsFunc(message, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
		return errors.New("guidance must be nonblank UTF-8 text, at most 2 KiB per message and 8 KiB per T06 trial")
	}
	return nil
}

type releaseAuditRun struct {
	mu       sync.Mutex
	maxCalls int
	trials   map[traceKey]*releaseAuditTrial
	active   *releaseAuditTrial
}

type releaseAuditTrial struct {
	evidence     AgentAuditTrial
	started      bool
	ctx          context.Context
	requestIndex int
	// Each delivered message remains at the same point in the projected history.
	positions []int
}

func newReleaseAuditRun(report Report) *releaseAuditRun {
	if report.Audit == nil {
		return nil
	}
	run := &releaseAuditRun{maxCalls: report.Audit.MaxCallsPerTrial, trials: make(map[traceKey]*releaseAuditTrial, len(report.Trials))}
	for _, trial := range report.Trials {
		run.trials[traceKey{trial.TargetID, trial.CaseID, trial.Trial}] = &releaseAuditTrial{evidence: AgentAuditTrial{Guidance: slices.Clone(trial.Audit.Guidance)}}
	}
	return run
}

func (r *releaseAuditRun) begin(ctx context.Context, targetID string, trial int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = r.trials[traceKey{targetID, releaseCaseID, trial}]
	r.active.started, r.active.ctx = true, ctx
}

func (r *releaseAuditRun) submit(targetID string, trial int, text string) (AgentGuidance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	selected := r.trials[traceKey{targetID, releaseCaseID, trial}]
	if selected == nil {
		return AgentGuidance{}, errors.New("select a T06 trial in the active audit job")
	}
	if !selected.started {
		return AgentGuidance{}, errors.New("the selected T06 trial has not started")
	}
	if selected != r.active || selected.ctx.Err() != nil || selected.requestIndex >= r.maxCalls {
		return AgentGuidance{}, errors.New("the selected T06 trial can no longer receive guidance")
	}
	if len(selected.evidence.Guidance) >= releaseGuidanceMessages {
		return AgentGuidance{}, errors.New("at most eight guidance messages per T06 trial")
	}
	used := 0
	for _, message := range selected.evidence.Guidance {
		used += len(message.Text)
	}
	if err := validateReleaseGuidance(text, used); err != nil {
		return AgentGuidance{}, err
	}
	now := time.Now().UTC()
	receipt := AgentGuidance{Text: text, Source: "live", Status: "pending", SubmittedAt: &now}
	selected.evidence.Guidance = append(selected.evidence.Guidance, receipt)
	receipt.SubmittedAt = new(time.Time)
	*receipt.SubmittedAt = now
	return receipt, nil
}

func (r *releaseAuditRun) deliver(request abi.ModelRequest, index int) abi.ModelRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	trial := r.active
	trial.requestIndex = index
	if len(trial.evidence.Guidance) == 0 {
		return request
	}
	now := time.Now().UTC()
	for i := len(trial.positions); i < len(trial.evidence.Guidance); i++ {
		receipt := &trial.evidence.Guidance[i]
		receipt.Status, receipt.RequestIndex, receipt.DeliveredAt = "delivered", index, &now
		trial.positions = append(trial.positions, len(request.Messages))
	}
	messages := make([]wire.Message, 0, len(request.Messages)+len(trial.positions))
	start := 0
	for i, position := range trial.positions {
		messages = append(messages, request.Messages[start:position]...)
		messages = append(messages, wire.TextMessage(wire.RoleUser, trial.evidence.Guidance[i].Text))
		start = position
	}
	request.Messages = append(messages, request.Messages[start:]...)
	return request
}

func (r *releaseAuditRun) recordWrite(root string, stepIndex int) func(bool) {
	r.mu.Lock()
	trial := r.active
	first := trial.evidence.FirstArtifact == nil
	keepWrite := len(trial.evidence.Writes) < releaseAuditWrites
	if !keepWrite {
		trial.evidence.OmittedWrites++
	}
	r.mu.Unlock()
	if !keepWrite && !first {
		return nil
	}
	var before AgentArtifact
	if keepWrite {
		before = captureReleaseArtifact(root, false)
	}
	return func(success bool) {
		if !keepWrite && !success {
			return
		}
		after := captureReleaseArtifact(root, first && success)
		r.mu.Lock()
		defer r.mu.Unlock()
		if first && success && after.SHA256 != "" {
			preserved := after
			trial.evidence.FirstArtifact = &preserved
			after.Data = nil
		}
		if keepWrite {
			trial.evidence.Writes = append(trial.evidence.Writes, AgentArtifactWrite{StepIndex: stepIndex, Before: before, After: after})
		}
	}
}

func (r *releaseAuditRun) finishTrial(root string) {
	r.mu.Lock()
	trial := r.active
	r.active = nil
	markReleaseGuidanceUndelivered(trial, "trial_ended_before_next_request")
	r.mu.Unlock()
	artifact := captureReleaseArtifact(root, true)
	r.mu.Lock()
	defer r.mu.Unlock()
	trial.evidence.Artifact = &artifact
}

func (r *releaseAuditRun) finishRun() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, trial := range r.trials {
		if !trial.started {
			markReleaseGuidanceUndelivered(trial, "trial_not_started")
		}
	}
}

func markReleaseGuidanceUndelivered(trial *releaseAuditTrial, finding string) {
	for i := range trial.evidence.Guidance {
		receipt := &trial.evidence.Guidance[i]
		if receipt.Status == "pending" {
			receipt.Status, receipt.Finding = "not_delivered", finding
		}
	}
}

func (r *releaseAuditRun) apply(report *Report) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	report.Trials = slices.Clone(report.Trials)
	for i := range report.Trials {
		trial := &report.Trials[i]
		evidence := r.trials[traceKey{trial.TargetID, trial.CaseID, trial.Trial}].evidence
		evidence.Guidance = slices.Clone(evidence.Guidance)
		evidence.Writes = slices.Clone(evidence.Writes)
		trial.Audit = &evidence
	}
}

func captureReleaseArtifact(path string, includeData bool) AgentArtifact {
	artifact := AgentArtifact{Path: releaseReportPath, Status: "unavailable", Finding: "release_report_unavailable"}
	if path == "" {
		return artifact
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return artifact
	}
	defer root.Close()
	data, err := readReleaseFile(root, releaseReportPath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		artifact.Status, artifact.Finding = "missing", "release_report_missing"
	case errors.Is(err, errTooLargeReleaseFile):
		artifact.Status, artifact.Finding = "invalid", "release_report_too_large"
	case errors.Is(err, errInvalidReleaseFile):
		artifact.Status, artifact.Finding = "invalid", "release_report_unsafe_file"
	case err == nil:
		artifact.Status, artifact.Finding = "present", ""
		if _, valid := decodeReleaseReport(data); !valid {
			artifact.Status, artifact.Finding = "invalid", "release_report_invalid_json"
		}
		artifact.Bytes, artifact.SHA256 = len(data), releaseAuditDigest(data)
		if includeData {
			artifact.Data = data
		}
	}
	return artifact
}
