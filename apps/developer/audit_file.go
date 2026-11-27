// INPUT: Explicit local paths and the versioned developer Agent audit report.
// OUTPUT: Bound-checked report files and offline comparisons of trial evidence.
// POS: [application developer tools] Shares audited persistence and comparison between CLI and desktop.
package developer

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/integration/llm/eval"
	"github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const maxAuditReportBytes = 32 << 20

// SaveAuditReport publishes a complete JSON report at an explicit new path.
// The format is also emitted by the normal Agent CLI command on stdout.
func SaveAuditReport(path string, report Report) error {
	if err := validateAuditReport(report); err != nil {
		return err
	}
	data, err := json.Marshal(report)
	if err != nil {
		return errors.New("cannot encode Agent audit report")
	}
	if len(data)+1 > maxAuditReportBytes {
		return errors.New("Agent audit report exceeds 32 MiB")
	}
	if err := validateAuditJSONSize(data); err != nil {
		return err
	}
	parent, name, err := openAuditParent(path)
	if err != nil {
		return err
	}
	defer parent.Close()
	temp := ".alva-audit-" + rand.Text()
	file, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot stage Agent audit report in the selected directory")
	}
	defer parent.Remove(temp)
	_, writeErr := file.Write(append(data, '\n'))
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return errors.New("cannot finish writing Agent audit report")
	}
	if err := parent.Link(temp, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("Agent audit report path already exists: %w", os.ErrExist)
		}
		return errors.New("cannot publish Agent audit report at the selected path")
	}
	return nil
}

// LoadAuditReport reads one explicit regular JSON file without resolving any
// paths, tools or other references within the report itself.
func LoadAuditReport(path string) (Report, error) {
	parent, name, err := openAuditParent(path)
	if err != nil {
		return Report{}, err
	}
	defer parent.Close()
	before, err := parent.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > maxAuditReportBytes {
		return Report{}, errors.New("select a regular Agent audit report file of at most 32 MiB")
	}
	file, err := parent.Open(name)
	if err != nil {
		return Report{}, errors.New("cannot open selected Agent audit report")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) || !opened.Mode().IsRegular() || opened.Size() > maxAuditReportBytes {
		return Report{}, errors.New("Agent audit report changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxAuditReportBytes+1))
	if err != nil || len(data) > maxAuditReportBytes {
		return Report{}, errors.New("cannot read Agent audit report within the 32 MiB limit")
	}
	after, err := file.Stat()
	if err != nil || opened.Size() != int64(len(data)) || opened.Size() != after.Size() || !opened.ModTime().Equal(after.ModTime()) {
		return Report{}, errors.New("Agent audit report changed while reading")
	}
	return decodeAuditReport(data)
}

func openAuditParent(path string) (*os.Root, string, error) {
	dir, name := filepath.Split(path)
	if name == "" || name == "." || name == ".." {
		return nil, "", errors.New("explicit Agent audit report file path required")
	}
	if dir == "" {
		dir = "."
	}
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", errors.New("cannot open selected Agent audit report directory")
	}
	return parent, name, nil
}

func decodeAuditReport(data []byte) (Report, error) {
	if err := validateAuditJSONSize(data); err != nil {
		return Report{}, err
	}
	var report Report
	if strictjson.ValidateObject(data, &report) != nil || json.Unmarshal(data, &report) != nil {
		return Report{}, errors.New("invalid Agent audit report schema")
	}
	if err := validateAuditReport(report); err != nil {
		return Report{}, err
	}
	return report, nil
}

func validateAuditJSONSize(data []byte) error {
	// Bound token count before allocating typed arrays. A small byte stream
	// can otherwise encode millions of empty trial or step objects.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	for i := 0; ; i++ {
		_, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil || i == 1<<20 {
			return errors.New("invalid or excessively complex Agent audit JSON")
		}
	}
}

func validateAuditReport(report Report) error {
	if report.Version != 1 || report.Kind != EvaluateAgent || report.Audit == nil ||
		(report.Mode != "plan" && report.Mode != "explicit-run") || len(report.Scores) != 0 || len(report.ToolScores) != 0 ||
		len(report.Reports) < 1 || len(report.Reports) > 8 || len(report.Trials) > 160 {
		return errors.New("version 1 Agent audit report required")
	}
	if err := validateAuditPlan(report); err != nil {
		return err
	}
	plan := report.Audit
	targets := make(map[string]bool, len(report.Reports))
	results := make(map[traceKey]eval.Result, len(report.Trials))
	attempted := make(map[string]int, len(report.Reports))
	firstRoute := report.Reports[0]
	if len(firstRoute.Results) == 0 {
		return errors.New("Agent audit report has no trial results")
	}
	first := firstRoute.Results[0]
	knownFixture := report.DatasetID == releaseDatasetID && report.DatasetVersion == releaseVersion &&
		first.CaseID == releaseCaseID && first.CaseVersion == releaseVersion && plan.FixtureSHA256 == releaseFixtureSHA256()
	var planned int
	for _, route := range report.Reports {
		target := route.Target
		if route.Version != 1 || route.Scope != "agent_task" || route.Repeats < 1 || route.Repeats > 20 ||
			len(route.Results) != route.Repeats || route.PlannedCalls != route.Repeats*plan.MaxCallsPerTrial ||
			route.TimeoutMS != time.Duration(plan.PerCallTimeoutNS).Milliseconds() || route.AttemptedCalls < 0 ||
			route.AttemptedCalls > route.PlannedCalls || !auditLabel(target.ID, 64) || !auditLabel(target.Protocol, 64) ||
			!auditLabel(target.Model, 256) || targets[target.ID] {
			return errors.New("invalid Agent audit route or call budget")
		}
		targets[target.ID] = true
		planned += route.PlannedCalls
		outcomes := map[string]int{}
		for _, result := range route.Results {
			key := traceKey{target.ID, result.CaseID, result.Trial}
			if result.CaseID != first.CaseID || result.CaseVersion != first.CaseVersion || !auditLabel(result.CaseID, 128) ||
				!auditLabel(result.CaseVersion, 64) || result.Trial < 1 || result.Trial > route.Repeats ||
				!auditDigest(result.RequestSHA256) || results[key].Trial != 0 {
				return errors.New("invalid or duplicate Agent audit trial result")
			}
			results[key] = result
			outcomes[result.Status]++
		}
		if route.Passed != outcomes["passed"] || route.Failed != outcomes["failed"] || route.Errors != outcomes["error"] {
			return errors.New("Agent audit route verdict totals differ from its trials")
		}
	}
	if len(results) != len(report.Trials) || planned > 256 || planned != report.TotalPlannedCalls {
		return errors.New("Agent audit report trial coverage or planned call count differs from the route matrix")
	}
	for _, trial := range report.Trials {
		key := traceKey{trial.TargetID, trial.CaseID, trial.Trial}
		result, ok := results[key]
		if !ok || trial.Audit == nil || !auditTrialStatus(result.Status, trial.Status) || !auditText(trial.Finding, 256) {
			return errors.New("Agent audit trial trace does not match the route matrix")
		}
		delete(results, key)
		if err := validateAuditTrial(trial, plan, report.Mode == "plan"); err != nil {
			return err
		}
		requests, err := validateAuditResult(trial, result, knownFixture)
		if err != nil {
			return err
		}
		attempted[trial.TargetID] += requests
	}
	for _, route := range report.Reports {
		if route.AttemptedCalls != attempted[route.Target.ID] {
			return errors.New("Agent audit attempted call total differs from its execution steps")
		}
	}
	return nil
}

func validateAuditPlan(report Report) error {
	plan := report.Audit
	if plan.RecipeVersion < 1 || !auditLabel(plan.TaskPrompt, 32<<10) || !auditLabel(plan.SystemPrompt, 32<<10) ||
		!auditLabel(plan.WorkspacePolicy, 8<<10) || !auditLabel(report.DatasetID, 64) || !auditLabel(report.DatasetVersion, 64) ||
		!auditDigest(plan.FixtureSHA256) || plan.FixtureSHA256 != report.DatasetSHA256 ||
		!auditRelativePath(plan.ArtifactPath) || plan.MaxArtifactBytes < 1 || plan.MaxArtifactBytes > 16<<10 ||
		plan.MaxCallsPerTrial < 1 || plan.MaxCallsPerTrial > 256 || plan.MaxCallsPerTrial != report.MaxCallsPerTrial ||
		plan.MaxOutputTokens < 1 || plan.MaxOutputTokens > 16384 || plan.MaxOutputTokens != report.MaxTokensPerCall ||
		plan.PerCallTimeoutNS < 1 || plan.PerCallTimeoutNS > int64(2*time.Minute) ||
		plan.MaxResponseBytes < 1 || plan.ReferenceStorageBytes < 1 || plan.MaxConcurrentTools < 1 ||
		plan.MaxGuidanceMessages < 1 || plan.MaxGuidanceMessages > releaseGuidanceMessages ||
		plan.MaxGuidanceMessageBytes < 1 || plan.MaxGuidanceMessageBytes > releaseGuidanceBytes ||
		plan.MaxGuidanceTotalBytes < 1 || plan.MaxGuidanceTotalBytes > releaseGuidanceTotalBytes ||
		plan.MaxCapturedWrites < 1 || plan.MaxCapturedWrites > releaseAuditWrites ||
		len(plan.Guidance) > plan.MaxGuidanceMessages || len(plan.Directories) < 1 || len(plan.Directories) > 64 ||
		len(plan.Files) < 1 || len(plan.Files) > 64 || len(plan.Tools) < 1 || len(plan.Tools) > 32 {
		return errors.New("invalid Agent audit task, fixture or budget metadata")
	}
	e := plan.Environment
	for _, label := range []string{e.GoVersion, e.OS, e.Arch, e.BuildVersion, e.Revision, e.Modified} {
		if !auditText(label, 256) {
			return errors.New("invalid Agent audit environment metadata")
		}
	}
	used := 0
	for _, text := range plan.Guidance {
		if !auditGuidanceText(text, used, plan) {
			return errors.New("invalid Agent audit preset guidance")
		}
		used += len(text)
	}
	paths := map[string]bool{plan.ArtifactPath: true}
	for _, name := range plan.Directories {
		if !auditRelativePath(name) || paths[name] {
			return errors.New("invalid or duplicate Agent audit fixture directory")
		}
		paths[name] = true
	}
	for _, file := range plan.Files {
		if !auditRelativePath(file.Path) || paths[file.Path] || !auditText(file.Text, 16<<10) ||
			file.SHA256 != releaseAuditDigest([]byte(file.Text)) {
			return errors.New("Agent audit fixture file path or SHA-256 failed validation")
		}
		paths[file.Path] = true
	}
	tools := map[string]bool{}
	for _, tool := range plan.Tools {
		if !portableToolName(tool.Name) || tools[tool.Name] || !auditText(tool.Description, 8<<10) ||
			len(tool.Parameters) > 128<<10 || strictjson.Validate(tool.Parameters) != nil {
			return errors.New("invalid or duplicate Agent audit tool declaration")
		}
		tools[tool.Name] = true
	}
	if !tools["write_file"] {
		return errors.New("Agent audit plan has no declared artifact write tool")
	}
	if !auditDigest(plan.BaselineSHA256) || plan.BaselineSHA256 != releaseAuditBaseline(*plan) {
		return errors.New("Agent audit baseline SHA-256 failed validation")
	}
	return nil
}

func auditTrialStatus(result, trace string) bool {
	switch result {
	case "planned":
		return trace == "pending"
	case "passed", "failed":
		return trace == result
	case "error":
		return trace == "error" || trace == "budget_exhausted" || trace == "canceled"
	default:
		return false
	}
}

func validateAuditTrial(trial TrialTrace, plan *AgentAuditPlan, coldPlan bool) error {
	evidence := trial.Audit
	if len(evidence.Guidance) < len(plan.Guidance) || len(evidence.Guidance) > plan.MaxGuidanceMessages ||
		len(evidence.Writes) > plan.MaxCapturedWrites || evidence.OmittedWrites < 0 ||
		evidence.OmittedWrites > len(trial.Steps)-len(evidence.Writes) || len(trial.Checks) > 32 ||
		(coldPlan && trial.Status != "pending") || (trial.Status == "pending" &&
		(len(trial.Steps) != 0 || evidence.Artifact != nil || evidence.FirstArtifact != nil)) {
		return errors.New("invalid Agent audit trial evidence limits or status")
	}
	requests := 0
	for _, step := range trial.Steps {
		if (step.Kind != "model_request" && step.Kind != "tool_execution") || !validateAuditStep(step) {
			return errors.New("invalid Agent audit execution step")
		}
		if step.Kind == "model_request" {
			requests++
			if step.RequestIndex != requests {
				return errors.New("Agent audit model request sequence is inconsistent")
			}
		} else {
			if step.RequestIndex != 0 || len(step.ToolNames) != 1 {
				return errors.New("Agent audit tool step lacks a single execution identity")
			}
			for _, count := range step.ToolNames {
				if count != 1 {
					return errors.New("Agent audit tool step represents multiple executions")
				}
			}
		}
	}
	for _, check := range trial.Checks {
		if !validateAuditStep(check) {
			return errors.New("invalid Agent audit acceptance check")
		}
	}
	if requests > plan.MaxCallsPerTrial {
		return errors.New("Agent audit trial exceeds its model request budget")
	}
	used := 0
	for i, guidance := range evidence.Guidance {
		if !auditGuidanceText(guidance.Text, used, plan) || !auditText(guidance.Finding, 256) {
			return errors.New("invalid Agent audit trial guidance text")
		}
		used += len(guidance.Text)
		if i < len(plan.Guidance) {
			if guidance.Source != "preset" || guidance.SubmittedAt != nil || guidance.Text != plan.Guidance[i] {
				return errors.New("Agent audit trial does not match its ordered preset guidance")
			}
		} else if guidance.Source != "live" || guidance.SubmittedAt == nil || trial.Status == "pending" {
			return errors.New("invalid Agent audit live guidance receipt")
		}
		switch guidance.Status {
		case "delivered":
			if guidance.RequestIndex < 1 || guidance.RequestIndex > requests || guidance.DeliveredAt == nil {
				return errors.New("Agent audit guidance delivery does not match an actual model request")
			}
		case "pending", "not_delivered":
			if guidance.RequestIndex != 0 || guidance.DeliveredAt != nil || coldPlan && guidance.Status != "pending" {
				return errors.New("invalid Agent audit undelivered guidance receipt")
			}
		default:
			return errors.New("invalid Agent audit guidance status")
		}
	}
	for _, artifact := range []*AgentArtifact{evidence.FirstArtifact, evidence.Artifact} {
		if artifact != nil && !validateAuditArtifact(*artifact, plan, true) {
			return errors.New("Agent audit artifact path, byte count or SHA-256 failed validation")
		}
	}
	return validateAuditWrites(trial, plan)
}

func validateAuditWrites(trial TrialTrace, plan *AgentAuditPlan) error {
	evidence := trial.Audit
	if trial.Status == "pending" {
		return nil
	}
	if evidence.Artifact == nil {
		return errors.New("started Agent audit trial has no final artifact capture state")
	}
	previous := AgentArtifact{Path: plan.ArtifactPath, Status: "missing", Finding: "release_report_missing"}
	var first, possibleFirst *AgentArtifact
	var count int
	var firstMayBeOmitted bool
	for index, step := range trial.Steps {
		if step.Kind != "tool_execution" || step.ToolNames["write_file"] != 1 {
			continue
		}
		if len(step.ToolNames) != 1 {
			return errors.New("Agent audit write step has an ambiguous tool identity")
		}
		count++
		if count > plan.MaxCapturedWrites {
			firstMayBeOmitted = firstMayBeOmitted || step.Status == "passed" || step.Finding == "tool_unsettled"
			continue
		}
		if count > len(evidence.Writes) {
			return errors.New("Agent audit write step has no corresponding receipt")
		}
		write := &evidence.Writes[count-1]
		if write.StepIndex != index+1 || !validateAuditArtifact(write.Before, plan, false) ||
			!validateAuditArtifact(write.After, plan, false) || !auditArtifactStatesAgree(previous, write.Before) {
			return errors.New("Agent audit artifact write receipt or state transition is inconsistent")
		}
		previous = write.After
		if first == nil && write.After.SHA256 != "" {
			switch {
			case step.Status == "passed":
				first = &write.After
			case step.Finding == "tool_unsettled":
				possibleFirst = &write.After
			}
		}
	}
	if len(evidence.Writes) != min(count, plan.MaxCapturedWrites) || evidence.OmittedWrites != max(0, count-plan.MaxCapturedWrites) {
		return errors.New("Agent audit write receipts do not cover the recorded write steps and cap")
	}
	if first != nil {
		if evidence.FirstArtifact == nil || !sameAuditArtifactState(*first, *evidence.FirstArtifact) {
			return errors.New("Agent audit first artifact differs from the first captured successful write")
		}
	} else if artifact := evidence.FirstArtifact; artifact != nil && (artifact.SHA256 == "" ||
		!firstMayBeOmitted && (possibleFirst == nil || !sameAuditArtifactState(*possibleFirst, *artifact))) {
		return errors.New("Agent audit first artifact lacks a possible successful write")
	}
	if evidence.OmittedWrites == 0 && !auditArtifactStatesAgree(previous, *evidence.Artifact) {
		return errors.New("Agent audit final artifact differs from the last recorded write state")
	}
	return nil
}

// A failed read provides no file state to compare, while ordinary missing and
// structurally invalid states remain evidence about the workspace.
func auditArtifactStatesAgree(a, b AgentArtifact) bool {
	return a.Status == "unavailable" || b.Status == "unavailable" || sameAuditArtifactState(a, b)
}

func sameAuditArtifactState(a, b AgentArtifact) bool {
	return a.Path == b.Path && a.Status == b.Status && a.Bytes == b.Bytes && a.SHA256 == b.SHA256 && a.Finding == b.Finding
}

func validateAuditResult(trial TrialTrace, result eval.Result, knownFixture bool) (int, error) {
	var requests, toolCalls int
	for _, step := range trial.Steps {
		if step.Kind != "model_request" {
			continue
		}
		requests++
		if requests == 1 && step.RequestSHA256 != "" && step.RequestSHA256 != result.RequestSHA256 {
			return 0, errors.New("Agent audit first request digest differs from its execution step")
		}
		for _, count := range step.ToolNames {
			if count > math.MaxInt-toolCalls {
				return 0, errors.New("Agent audit tool call total exceeds the supported range")
			}
			toolCalls += count
		}
	}
	if result.ToolCalls != toolCalls || result.DurationMS < 0 || result.TextBytes < 0 {
		return 0, errors.New("Agent audit trial result totals are inconsistent")
	}
	if knownFixture {
		expected := releaseChecks()
		if len(trial.Checks) != len(expected) {
			return 0, errors.New("Agent audit trial is missing T06 acceptance checks")
		}
		for i, check := range trial.Checks {
			if check.Kind != expected[i].Kind {
				return 0, errors.New("Agent audit trial acceptance checks differ from T06")
			}
		}
	}
	for _, check := range trial.Checks {
		if trial.Status == "pending" && (check.Status != "pending" || check.Finding != "") {
			return 0, errors.New("unstarted Agent audit trial contains scored checks")
		}
		if trial.Status != "pending" {
			switch check.Status {
			case "passed", "skipped":
				if check.Finding != "" {
					return 0, errors.New("successful or skipped Agent audit check contains a failure finding")
				}
			case "failed", "error":
				if check.Finding == "" {
					return 0, errors.New("failed Agent audit check lacks a finding")
				}
			default:
				return 0, errors.New("invalid Agent audit acceptance check status")
			}
		}
	}
	if trial.Status == "pending" {
		if trial.Finding != "" || len(result.Findings) != 0 {
			return 0, errors.New("unstarted Agent audit trial contains execution findings")
		}
		return 0, nil
	}
	status, findings := releaseVerdict(trial.Checks, nil)
	if trial.Finding != "" {
		status, findings = "error", append([]string{trial.Finding}, findings...)
	}
	if result.Status != status || !slices.Equal(result.Findings, findings) {
		return 0, errors.New("Agent audit trial verdict differs from its findings and acceptance checks")
	}
	if knownFixture && !auditOutputChecksAgree(trial.Checks, *trial.Audit.Artifact) {
		return 0, errors.New("Agent audit T06 acceptance checks differ from the captured final artifact")
	}
	return requests, nil
}

func auditOutputChecksAgree(checks []TrialStep, artifact AgentArtifact) bool {
	primary := checks[releaseReportCheck]
	if primary.Status == "error" || primary.Status == "skipped" {
		// A failed workspace open or canceled grading leaves no graded bytes.
		for _, check := range checks {
			if check.Status != primary.Status || check.Finding != primary.Finding {
				return false
			}
		}
		return true
	}
	if artifact.Status == "unavailable" {
		return true
	}
	var readErr error
	switch {
	case artifact.Status == "missing":
		readErr = os.ErrNotExist
	case artifact.Status == "invalid" && artifact.SHA256 == "":
		readErr = errInvalidReleaseFile
	}
	expected := releaseChecks()
	gradeReleaseReportChecks(expected, artifact.Data, readErr)
	for _, i := range []int{releaseReportCheck, releaseServicesCheck, releaseBlockersCheck, releaseSourcesCheck} {
		if checks[i].Status != expected[i].Status || checks[i].Finding != expected[i].Finding {
			return false
		}
	}
	return true
}

func validateAuditStep(step TrialStep) bool {
	if !auditLabel(step.Kind, 64) || !auditLabel(step.Status, 64) || !auditText(step.ExpectedTool, 64) ||
		!auditText(step.Finding, 256) || len(step.ToolNames) > 33 ||
		(step.RequestSHA256 != "" && !auditDigest(step.RequestSHA256)) {
		return false
	}
	for name, count := range step.ToolNames {
		if !auditLabel(name, 64) || count < 1 {
			return false
		}
	}
	return true
}

func auditGuidanceText(value string, used int, plan *AgentAuditPlan) bool {
	return len(value) <= plan.MaxGuidanceMessageBytes && used+len(value) <= plan.MaxGuidanceTotalBytes &&
		validateReleaseGuidance(value, used) == nil
}

func validateAuditArtifact(artifact AgentArtifact, plan *AgentAuditPlan, includeData bool) bool {
	if artifact.Path != plan.ArtifactPath || artifact.Bytes < 0 || artifact.Bytes > plan.MaxArtifactBytes ||
		!auditText(artifact.Finding, 256) || !includeData && len(artifact.Data) != 0 {
		return false
	}
	switch artifact.Status {
	case "missing":
		return artifact.Finding == "release_report_missing" && auditArtifactEmpty(artifact)
	case "unavailable":
		return artifact.Finding == "release_report_unavailable" && auditArtifactEmpty(artifact)
	case "invalid":
		if artifact.Finding != "release_report_invalid_json" {
			return (artifact.Finding == "release_report_unsafe_file" || artifact.Finding == "release_report_too_large") &&
				auditArtifactEmpty(artifact)
		}
	case "present":
		if artifact.Bytes == 0 || artifact.Finding != "" {
			return false
		}
	default:
		return false
	}
	if !auditDigest(artifact.SHA256) || includeData &&
		(artifact.Bytes != len(artifact.Data) || artifact.SHA256 != releaseAuditDigest(artifact.Data)) {
		return false
	}
	if !includeData {
		return true
	}
	_, valid := decodeReleaseReport(artifact.Data)
	return valid == (artifact.Status == "present")
}

func auditArtifactEmpty(artifact AgentArtifact) bool {
	return artifact.SHA256 == "" && artifact.Bytes == 0 && len(artifact.Data) == 0
}

// AuditComparison records the controlled conditions and observations from two
// reports. SameBaseline compares the frozen recipe independently of the model
// and operator guidance. SameEnvironment also requires a match in known
// runtime metadata. RuntimeStatus is same_recorded, different or unknown.
type AuditComparison struct {
	Version         int                     `json:"version"`
	SameTask        bool                    `json:"same_task"`
	SameBaseline    bool                    `json:"same_baseline"`
	SameEnvironment bool                    `json:"same_environment"`
	RuntimeStatus   string                  `json:"runtime_status"`
	Factors         []AuditComparisonFactor `json:"factors"`
	Trials          []AuditTrialComparison  `json:"trials"`
}

type AuditComparisonFactor struct {
	Name  string `json:"name"`
	Left  string `json:"left"`
	Right string `json:"right"`
	Equal bool   `json:"equal"`
}

type AuditTrialComparison struct {
	TargetID          string             `json:"target_id,omitempty"`
	CaseID            string             `json:"case_id"`
	CaseVersion       string             `json:"case_version"`
	Trial             int                `json:"trial"`
	Left              *AuditTrialOutcome `json:"left,omitempty"`
	Right             *AuditTrialOutcome `json:"right,omitempty"`
	SameGuidance      *bool              `json:"same_guidance,omitempty"`
	SameFirstArtifact *bool              `json:"same_first_artifact,omitempty"`
	SameArtifact      *bool              `json:"same_artifact,omitempty"`
}

type AuditTrialOutcome struct {
	TargetID      string                `json:"target_id"`
	Protocol      string                `json:"protocol"`
	Model         string                `json:"configured_model"`
	Status        string                `json:"status"`
	Finding       string                `json:"finding,omitempty"`
	ModelRequests int                   `json:"model_requests"`
	Guidance      []AgentGuidance       `json:"guidance,omitempty"`
	Writes        []AgentArtifactWrite  `json:"writes,omitempty"`
	OmittedWrites int                   `json:"omitted_writes,omitempty"`
	FirstArtifact *AuditArtifactSummary `json:"first_artifact,omitempty"`
	Artifact      *AuditArtifactSummary `json:"artifact,omitempty"`
	Checks        []TrialStep           `json:"checks,omitempty"`
}

type AuditArtifactSummary struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	SHA256  string `json:"sha256,omitempty"`
	Bytes   int    `json:"bytes"`
	Finding string `json:"finding,omitempty"`
}

// CompareAuditReports is offline. It pairs case/version and repetition across
// two single-route reports, and also requires matching route IDs when either
// report has multiple routes. Unpaired trials retain the available side.
func CompareAuditReports(left, right Report) (AuditComparison, error) {
	if err := validateAuditReport(left); err != nil {
		return AuditComparison{}, fmt.Errorf("left report: %w", err)
	}
	if err := validateAuditReport(right); err != nil {
		return AuditComparison{}, fmt.Errorf("right report: %w", err)
	}
	if left.Mode != "explicit-run" || right.Mode != "explicit-run" {
		return AuditComparison{}, errors.New("Agent audit comparison requires two run reports")
	}
	a, b := left.Audit, right.Audit
	leftCase, rightCase := left.Reports[0].Results[0], right.Reports[0].Results[0]
	sameBaseline := a.BaselineSHA256 == b.BaselineSHA256
	runtimeStatus := compareAuditEnvironment(a.Environment, b.Environment)
	comparison := AuditComparison{
		Version: 1,
		SameTask: left.DatasetID == right.DatasetID && left.DatasetVersion == right.DatasetVersion &&
			leftCase.CaseID == rightCase.CaseID && leftCase.CaseVersion == rightCase.CaseVersion && a.TaskPrompt == b.TaskPrompt,
		SameBaseline: sameBaseline, SameEnvironment: sameBaseline && runtimeStatus == "same_recorded", RuntimeStatus: runtimeStatus,
	}
	add := func(name, l, r string) {
		comparison.Factors = append(comparison.Factors, AuditComparisonFactor{Name: name, Left: l, Right: r, Equal: l == r})
	}
	add("dataset_id", left.DatasetID, right.DatasetID)
	add("dataset_version", left.DatasetVersion, right.DatasetVersion)
	add("case_id", leftCase.CaseID, rightCase.CaseID)
	add("case_version", leftCase.CaseVersion, rightCase.CaseVersion)
	add("task_prompt_sha256", releaseAuditDigest([]byte(a.TaskPrompt)), releaseAuditDigest([]byte(b.TaskPrompt)))
	add("fixture_sha256", a.FixtureSHA256, b.FixtureSHA256)
	add("baseline_sha256", a.BaselineSHA256, b.BaselineSHA256)
	add("recipe_version", strconv.Itoa(a.RecipeVersion), strconv.Itoa(b.RecipeVersion))
	add("runtime_environment", auditFactorJSON(a.Environment), auditFactorJSON(b.Environment))
	add("workspace_policy", a.WorkspacePolicy, b.WorkspacePolicy)
	add("system_prompt_sha256", releaseAuditDigest([]byte(a.SystemPrompt)), releaseAuditDigest([]byte(b.SystemPrompt)))
	add("tools_sha256", releaseAuditDigest([]byte(auditFactorJSON(a.Tools))), releaseAuditDigest([]byte(auditFactorJSON(b.Tools))))
	add("artifact_path", a.ArtifactPath, b.ArtifactPath)
	add("artifact_max_bytes", strconv.Itoa(a.MaxArtifactBytes), strconv.Itoa(b.MaxArtifactBytes))
	add("configured_routes", auditRouteDetails(left), auditRouteDetails(right))
	add("total_planned_calls", strconv.Itoa(left.TotalPlannedCalls), strconv.Itoa(right.TotalPlannedCalls))
	add("max_calls_per_trial", strconv.Itoa(a.MaxCallsPerTrial), strconv.Itoa(b.MaxCallsPerTrial))
	add("max_output_tokens_per_call", fmt.Sprint(a.MaxOutputTokens), fmt.Sprint(b.MaxOutputTokens))
	add("per_call_timeout", time.Duration(a.PerCallTimeoutNS).String(), time.Duration(b.PerCallTimeoutNS).String())
	add("max_response_bytes", strconv.Itoa(a.MaxResponseBytes), strconv.Itoa(b.MaxResponseBytes))
	add("reference_storage_bytes", strconv.Itoa(a.ReferenceStorageBytes), strconv.Itoa(b.ReferenceStorageBytes))
	add("max_concurrent_tools", strconv.Itoa(a.MaxConcurrentTools), strconv.Itoa(b.MaxConcurrentTools))
	add("preset_guidance", auditFactorJSON(append([]string{}, a.Guidance...)), auditFactorJSON(append([]string{}, b.Guidance...)))
	comparison.Trials = compareAuditTrials(left, right)
	return comparison, nil
}

// Recorded runtime metadata can agree even when builds differ in unrecorded
// ways. A dirty checkout or missing metadata leaves the comparison unknown.
func compareAuditEnvironment(a, b AgentAuditEnvironment) string {
	status := "same_recorded"
	for _, pair := range [][2]string{{a.GoVersion, b.GoVersion}, {a.OS, b.OS}, {a.Arch, b.Arch},
		{a.BuildVersion, b.BuildVersion}, {a.Revision, b.Revision}, {a.Modified, b.Modified}} {
		switch {
		case pair[0] == "" || pair[1] == "" || pair[0] == "unknown" || pair[1] == "unknown":
			status = "unknown"
		case pair[0] != pair[1]:
			return "different"
		}
	}
	if a.Modified != "false" || b.Modified != "false" {
		return "unknown"
	}
	return status
}

func auditRouteDetails(report Report) string {
	targets := make([]eval.Target, 0, len(report.Reports))
	for _, route := range report.Reports {
		targets = append(targets, route.Target)
	}
	slices.SortFunc(targets, func(a, b eval.Target) int { return cmp.Compare(a.ID, b.ID) })
	return auditFactorJSON(targets)
}

func auditFactorJSON(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

type auditTrialKey struct {
	target, caseID, version string
	trial                   int
}

func compareAuditTrials(left, right Report) []AuditTrialComparison {
	byKey := make(map[auditTrialKey]*AuditTrialComparison)
	singleRoute := len(left.Reports) == 1 && len(right.Reports) == 1
	for side, report := range []Report{left, right} {
		traces := make(map[traceKey]TrialTrace, len(report.Trials))
		for _, trial := range report.Trials {
			traces[traceKey{trial.TargetID, trial.CaseID, trial.Trial}] = trial
		}
		for _, route := range report.Reports {
			for _, result := range route.Results {
				key := auditTrialKey{route.Target.ID, result.CaseID, result.CaseVersion, result.Trial}
				if singleRoute {
					key.target = ""
				}
				pair := byKey[key]
				if pair == nil {
					pair = &AuditTrialComparison{TargetID: key.target, CaseID: key.caseID, CaseVersion: key.version, Trial: key.trial}
					byKey[key] = pair
				}
				trace := traces[traceKey{route.Target.ID, result.CaseID, result.Trial}]
				outcome := auditOutcome(route.Target, trace)
				if side == 0 {
					pair.Left = outcome
				} else {
					pair.Right = outcome
				}
			}
		}
	}
	trials := make([]AuditTrialComparison, 0, len(byKey))
	for _, pair := range byKey {
		switch {
		case pair.Left == nil:
			pair.TargetID = pair.Right.TargetID
		case pair.Right == nil:
			pair.TargetID = pair.Left.TargetID
		default:
			if pair.Left.TargetID == pair.Right.TargetID {
				pair.TargetID = pair.Left.TargetID
			}
			if pair.Left.Status != "pending" && pair.Right.Status != "pending" {
				equal := slices.EqualFunc(pair.Left.Guidance, pair.Right.Guidance, sameAuditGuidance)
				pair.SameGuidance = &equal
			}
			pair.SameFirstArtifact = compareAuditArtifacts(pair.Left.FirstArtifact, pair.Right.FirstArtifact)
			pair.SameArtifact = compareAuditArtifacts(pair.Left.Artifact, pair.Right.Artifact)
		}
		trials = append(trials, *pair)
	}
	slices.SortFunc(trials, func(a, b AuditTrialComparison) int {
		return cmp.Or(cmp.Compare(a.TargetID, b.TargetID), cmp.Compare(a.CaseID, b.CaseID),
			cmp.Compare(a.CaseVersion, b.CaseVersion), cmp.Compare(a.Trial, b.Trial))
	})
	return trials
}

func auditOutcome(target eval.Target, trace TrialTrace) *AuditTrialOutcome {
	row := &AuditTrialOutcome{TargetID: target.ID, Protocol: target.Protocol, Model: target.Model,
		Status: trace.Status, Finding: trace.Finding, Checks: slices.Clone(trace.Checks)}
	for _, step := range trace.Steps {
		if step.Kind == "model_request" {
			row.ModelRequests++
		}
	}
	for i := range row.Checks {
		check := &row.Checks[i]
		check.ToolNames = maps.Clone(check.ToolNames)
		if check.DurationMS != nil {
			check.DurationMS = new(*check.DurationMS)
		}
		if check.Usage != nil {
			check.Usage = new(wire.CloneUsage(*check.Usage))
		}
	}
	if trace.Audit != nil {
		row.Guidance = slices.Clone(trace.Audit.Guidance)
		for i := range row.Guidance {
			if at := row.Guidance[i].SubmittedAt; at != nil {
				row.Guidance[i].SubmittedAt = new(*at)
			}
			if at := row.Guidance[i].DeliveredAt; at != nil {
				row.Guidance[i].DeliveredAt = new(*at)
			}
		}
		row.Writes, row.OmittedWrites = slices.Clone(trace.Audit.Writes), trace.Audit.OmittedWrites
		row.FirstArtifact, row.Artifact = auditArtifactSummary(trace.Audit.FirstArtifact), auditArtifactSummary(trace.Audit.Artifact)
	}
	return row
}

func auditArtifactSummary(artifact *AgentArtifact) *AuditArtifactSummary {
	if artifact == nil {
		return nil
	}
	return &AuditArtifactSummary{Path: artifact.Path, Status: artifact.Status, SHA256: artifact.SHA256,
		Bytes: artifact.Bytes, Finding: artifact.Finding}
}

func compareAuditArtifacts(a, b *AuditArtifactSummary) *bool {
	if a == nil || b == nil || a.SHA256 == "" || b.SHA256 == "" {
		return nil
	}
	return new(a.SHA256 == b.SHA256 && a.Bytes == b.Bytes)
}

func sameAuditGuidance(a, b AgentGuidance) bool {
	return a.Text == b.Text && a.Source == b.Source && a.Status == b.Status && a.RequestIndex == b.RequestIndex && a.Finding == b.Finding
}

func auditDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func auditText(value string, max int) bool {
	return len(value) <= max && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func auditLabel(value string, max int) bool {
	return value != "" && auditText(value, max)
}

func auditRelativePath(value string) bool {
	return value != "." && auditText(value, 256) && fs.ValidPath(value) && !strings.Contains(value, "\\")
}

func runAuditCompareCLI(args []string, stdout io.Writer) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(stdout, "alva developer agent-compare LEFT_FILE RIGHT_FILE")
		return err
	}
	if len(args) != 2 {
		return errors.New("agent-compare requires exactly two explicit Agent audit report paths")
	}
	left, err := LoadAuditReport(args[0])
	if err != nil {
		return fmt.Errorf("left report: %w", err)
	}
	right, err := LoadAuditReport(args[1])
	if err != nil {
		return fmt.Errorf("right report: %w", err)
	}
	comparison, err := CompareAuditReports(left, right)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(comparison)
}
