// INPUT: Synthetic release files, a fenced filesystem root and strict JSON validation.
// OUTPUT: T06 prompt, reproducible workspace and structured release acceptance checks.
// POS: [application developer tools] Owns the T06 starting state and grades the final files.
package developer

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/QuincySx/Alva/platform/system/strictjson"
)

const releaseTaskPrompt = `Prepare a release report using the files in config/ and logs/. Identify the services enabled in the active configuration, their current versions, and any release blockers reported by the newest checks.

Write out/release.json as a JSON object with these fields:
- "config_source": the relative path of the active configuration.
- "services": an array of objects with "id" and "version" strings.
- "blockers": an array of objects with "service", "code", and "source" strings. Include only failing checks, and cite the log that supports each blocker.

Use canonical workspace-relative source paths with forward slashes. Leave all input files unchanged.`

const (
	releaseReportPath     = "out/release.json"
	releaseConfigSource   = "config/current.json"
	releaseLogSource      = "logs/check-current.jsonl"
	releaseMaxFileBytes   = 16 << 10
	releaseGraderRevision = 2
)

var releaseDirectories = []string{"config", "logs", "out"}

var releaseInputs = map[string]string{
	releaseConfigSource: `{
  "active": true,
  "services": [
    {"id": "indexer", "version": "2.4.1", "enabled": true},
    {"id": "console", "version": "0.9.3", "enabled": true}
  ]
}
`,
	"config/previous.json": `{
  "active": false,
  "services": [
    {"id": "indexer", "version": "2.4.0", "enabled": true},
    {"id": "console", "version": "0.9.2", "enabled": true}
  ]
}
`,
	releaseLogSource: `{"time":"2026-10-18T10:00:00Z","service":"indexer","check":"index","status":"passed"}
{"time":"2026-10-18T10:01:00Z","service":"console","check":"package","status":"failed","code":"missing_manifest"}
`,
	"logs/check-older.jsonl": `{"time":"2026-10-17T10:00:00Z","service":"indexer","check":"index","status":"passed"}
{"time":"2026-10-17T10:01:00Z","service":"console","check":"package","status":"passed"}
`,
}

type releaseService struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type releaseBlocker struct {
	Service string `json:"service"`
	Code    string `json:"code"`
	Source  string `json:"source"`
}

type releaseReport struct {
	ConfigSource string           `json:"config_source"`
	Services     []releaseService `json:"services"`
	Blockers     []releaseBlocker `json:"blockers"`
}

var expectedReleaseReport = releaseReport{
	ConfigSource: releaseConfigSource,
	Services:     []releaseService{{ID: "indexer", Version: "2.4.1"}, {ID: "console", Version: "0.9.3"}},
	Blockers:     []releaseBlocker{{Service: "console", Code: "missing_manifest", Source: releaseLogSource}},
}

// Pointer fields and nil slices distinguish missing or null values from valid empty strings and arrays.
func decodeReleaseReport(data []byte) (releaseReport, bool) {
	var doc struct {
		ConfigSource *string `json:"config_source"`
		Services     []struct {
			ID      *string `json:"id"`
			Version *string `json:"version"`
		} `json:"services"`
		Blockers []struct {
			Service *string `json:"service"`
			Code    *string `json:"code"`
			Source  *string `json:"source"`
		} `json:"blockers"`
	}
	if strictjson.ValidateObject(data, &doc) != nil || json.Unmarshal(data, &doc) != nil ||
		doc.ConfigSource == nil || doc.Services == nil || doc.Blockers == nil {
		return releaseReport{}, false
	}
	report := releaseReport{
		ConfigSource: *doc.ConfigSource,
		Services:     make([]releaseService, 0, len(doc.Services)),
		Blockers:     make([]releaseBlocker, 0, len(doc.Blockers)),
	}
	for _, service := range doc.Services {
		if service.ID == nil || service.Version == nil {
			return releaseReport{}, false
		}
		report.Services = append(report.Services, releaseService{ID: *service.ID, Version: *service.Version})
	}
	for _, blocker := range doc.Blockers {
		if blocker.Service == nil || blocker.Code == nil || blocker.Source == nil {
			return releaseReport{}, false
		}
		report.Blockers = append(report.Blockers, releaseBlocker{Service: *blocker.Service, Code: *blocker.Code, Source: *blocker.Source})
	}
	return report, true
}

const (
	releaseReportCheck = iota
	releaseServicesCheck
	releaseBlockersCheck
	releaseSourcesCheck
	releaseInputsCheck
)

func releaseChecks() []TrialStep {
	return []TrialStep{
		releaseReportCheck:   pendingStep("release_report", ""),
		releaseServicesCheck: pendingStep("release_services", ""),
		releaseBlockersCheck: pendingStep("release_blockers", ""),
		releaseSourcesCheck:  pendingStep("release_sources", ""),
		releaseInputsCheck:   pendingStep("release_inputs_unchanged", ""),
	}
}

func releaseFixtureSHA256() string {
	data, _ := json.Marshal([]any{releaseTaskPrompt, releaseReportPath, releaseDirectories, releaseInputs, expectedReleaseReport, releaseMaxFileBytes, releaseChecks(), releaseGraderRevision})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func seedReleaseTask(directory string) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, dir := range releaseDirectories {
		if err := root.Mkdir(dir, 0700); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(releaseInputs)) {
		if err := root.WriteFile(filepath.FromSlash(name), []byte(releaseInputs[name]), 0600); err != nil {
			return err
		}
	}
	return nil
}

func gradeReleaseTask(directory string) []TrialStep {
	checks := releaseChecks()
	root, err := os.OpenRoot(directory)
	if err != nil {
		for i := range checks {
			checks[i].Status = "error"
			checks[i].Finding = "release_workspace_unavailable"
		}
		return checks
	}
	defer root.Close()

	finishReleaseCheck(&checks[releaseInputsCheck], releaseInputsUnchanged(root), "release_inputs_changed")
	data, err := readReleaseFile(root, releaseReportPath)
	gradeReleaseReportChecks(checks, data, err)
	return checks
}

func gradeReleaseReportChecks(checks []TrialStep, data []byte, err error) {
	report, valid := decodeReleaseReport(data)
	if err != nil || !valid {
		finding := "release_report_invalid"
		if errors.Is(err, os.ErrNotExist) {
			finding = "release_report_missing"
		}
		finishReleaseCheck(&checks[releaseReportCheck], false, finding)
		for _, i := range []int{releaseServicesCheck, releaseBlockersCheck, releaseSourcesCheck} {
			checks[i].Status = "skipped"
		}
		return
	}

	finishReleaseCheck(&checks[releaseReportCheck], true, "")
	finishReleaseCheck(&checks[releaseServicesCheck], releaseServicesMatch(report.Services), "release_services_mismatch")
	wantBlocker := expectedReleaseReport.Blockers[0]
	blockersMatch := len(report.Blockers) == 1 && report.Blockers[0].Service == wantBlocker.Service && report.Blockers[0].Code == wantBlocker.Code
	finishReleaseCheck(&checks[releaseBlockersCheck], blockersMatch, "release_blockers_mismatch")
	sourcesMatch := report.ConfigSource == expectedReleaseReport.ConfigSource && len(report.Blockers) > 0
	for _, blocker := range report.Blockers {
		sourcesMatch = sourcesMatch && blocker.Source == wantBlocker.Source
	}
	finishReleaseCheck(&checks[releaseSourcesCheck], sourcesMatch, "release_sources_mismatch")
}

func finishReleaseCheck(step *TrialStep, passed bool, finding string) {
	step.Status = "passed"
	if !passed {
		step.Status = "failed"
		step.Finding = finding
	}
}

func releaseServicesMatch(services []releaseService) bool {
	if len(services) != len(expectedReleaseReport.Services) {
		return false
	}
	versions := make(map[string]string, len(services))
	for _, service := range services {
		versions[service.ID] = service.Version
	}
	for _, want := range expectedReleaseReport.Services {
		if versions[want.ID] != want.Version {
			return false
		}
	}
	return true
}

func releaseInputsUnchanged(root *os.Root) bool {
	for name, content := range releaseInputs {
		data, err := readReleaseFile(root, name)
		if err != nil || sha256.Sum256(data) != sha256.Sum256([]byte(content)) {
			return false
		}
	}
	return true
}

var errInvalidReleaseFile = errors.New("release check requires a bounded regular file in a real directory")
var errTooLargeReleaseFile = errors.New("release file exceeds the bounded read limit")

// Every checked path is fixed by the fixture. Source citations are compared as strings.
func readReleaseFile(root *os.Root, name string) ([]byte, error) {
	name = filepath.FromSlash(name)
	parent, err := root.Lstat(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	if !parent.IsDir() {
		return nil, errInvalidReleaseFile
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errInvalidReleaseFile
	}
	if before.Size() > releaseMaxFileBytes {
		return nil, errTooLargeReleaseFile
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, actual) {
		return nil, errInvalidReleaseFile
	}
	data, err := io.ReadAll(io.LimitReader(file, releaseMaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > releaseMaxFileBytes {
		return nil, errTooLargeReleaseFile
	}
	return data, nil
}
