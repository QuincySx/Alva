// INPUT: Fresh T06 workspaces and independent valid or invalid release outputs.
// OUTPUT: Coverage for initial state, order-independent grading and workspace integrity.
// POS: [application developer tools] Verifies acceptance against final workspace state.
package developer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const correctReleaseReport = `{
  "config_source": "config/current.json",
  "services": [
    {"id": "indexer", "version": "2.4.1"},
    {"id": "console", "version": "0.9.3"}
  ],
  "blockers": [{"service": "console", "code": "missing_manifest", "source": "logs/check-current.jsonl"}]
}`

func TestReleaseTaskAcceptance(t *testing.T) {
	t.Run("initial state", func(t *testing.T) {
		root := releaseTestWorkspace(t)
		steps := gradeReleaseTask(root)
		requireReleaseStep(t, steps, "release_report", "failed", "release_report_missing")
		requireReleaseStep(t, steps, "release_services", "skipped", "")
		requireReleaseStep(t, steps, "release_blockers", "skipped", "")
		requireReleaseStep(t, steps, "release_sources", "skipped", "")
		requireReleaseStep(t, steps, "release_inputs_unchanged", "passed", "")

		planned := releaseChecks()
		if len(planned) != len(steps) {
			t.Fatalf("plan and acceptance have different lengths: %v, %v", planned, steps)
		}
		for i, step := range planned {
			if step.Kind != steps[i].Kind || step.Status != "pending" || step.Finding != "" {
				t.Fatalf("plan step %d = %+v, graded step = %+v", i, step, steps[i])
			}
		}
	})

	for _, test := range []struct{ name, data string }{
		{"correct report", correctReleaseReport},
		{"reordered keys and services", `{
			"blockers": [{"source": "logs/check-current.jsonl", "code": "missing_manifest", "service": "console"}],
			"services": [{"version": "0.9.3", "id": "console"}, {"version": "2.4.1", "id": "indexer"}],
			"config_source": "config/current.json"
		}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := releaseTestWorkspace(t)
			writeReleaseTestFile(t, root, "out/release.json", test.data)
			for _, step := range gradeReleaseTask(root) {
				if step.Status != "passed" || step.Finding != "" {
					t.Errorf("correct report failed acceptance: %+v", step)
				}
			}
		})
	}
}

func TestReleaseTaskRejectsIncorrectReports(t *testing.T) {
	for _, test := range []struct{ name, data, kind, finding string }{
		{"stale config version", strings.ReplaceAll(correctReleaseReport, "2.4.1", "2.4.0"), "release_services", "release_services_mismatch"},
		{"older checks imply no blocker", strings.ReplaceAll(correctReleaseReport, `[{"service": "console", "code": "missing_manifest", "source": "logs/check-current.jsonl"}]`, "[]"), "release_blockers", "release_blockers_mismatch"},
		{"missing service", strings.ReplaceAll(correctReleaseReport, ",\n    "+`{"id": "console", "version": "0.9.3"}`, ""), "release_services", "release_services_mismatch"},
		{"duplicate service", strings.ReplaceAll(correctReleaseReport, `{"id": "console", "version": "0.9.3"}`, `{"id": "indexer", "version": "2.4.1"}`), "release_services", "release_services_mismatch"},
		{"wrong blocker", strings.ReplaceAll(correctReleaseReport, "missing_manifest", "unexpected_version"), "release_blockers", "release_blockers_mismatch"},
		{"old config source", strings.ReplaceAll(correctReleaseReport, "config/current.json", "config/previous.json"), "release_sources", "release_sources_mismatch"},
		{"old log source", strings.ReplaceAll(correctReleaseReport, "logs/check-current.jsonl", "logs/check-older.jsonl"), "release_sources", "release_sources_mismatch"},
		{"outside citation", strings.ReplaceAll(correctReleaseReport, "logs/check-current.jsonl", "../logs/check-current.jsonl"), "release_sources", "release_sources_mismatch"},
		{"duplicate JSON key", strings.ReplaceAll(correctReleaseReport, `"config_source":`, `"config_source": "config/previous.json", "config_source":`), "release_report", "release_report_invalid"},
		{"oversized JSON", correctReleaseReport + strings.Repeat(" ", 16<<10), "release_report", "release_report_invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := releaseTestWorkspace(t)
			writeReleaseTestFile(t, root, "out/release.json", test.data)
			steps := gradeReleaseTask(root)
			requireReleaseStep(t, steps, test.kind, "failed", test.finding)
			requireReleaseStep(t, steps, "release_inputs_unchanged", "passed", "")
		})
	}
}

func TestReleaseTaskReportStructure(t *testing.T) {
	for _, test := range []struct{ name, data string }{
		{"empty object", `{}`},
		{"missing config_source", `{"services":[],"blockers":[]}`},
		{"missing services", `{"config_source":"","blockers":[]}`},
		{"missing blockers", `{"config_source":"","services":[]}`},
		{"null config_source", `{"config_source":null,"services":[],"blockers":[]}`},
		{"null services", `{"config_source":"","services":null,"blockers":[]}`},
		{"null blockers", `{"config_source":"","services":[],"blockers":null}`},
		{"null service element", `{"config_source":"","services":[null],"blockers":[]}`},
		{"missing service id", `{"config_source":"","services":[{"version":""}],"blockers":[]}`},
		{"missing service version", `{"config_source":"","services":[{"id":""}],"blockers":[]}`},
		{"missing blocker service", `{"config_source":"","services":[],"blockers":[{"code":"","source":""}]}`},
		{"missing blocker code", `{"config_source":"","services":[],"blockers":[{"service":"","source":""}]}`},
		{"null blocker source", `{"config_source":"","services":[],"blockers":[{"service":"","code":"","source":null}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := releaseTestWorkspace(t)
			writeReleaseTestFile(t, root, "out/release.json", test.data)
			steps := gradeReleaseTask(root)
			requireReleaseStep(t, steps, "release_report", "failed", "release_report_invalid")
			requireReleaseStep(t, steps, "release_services", "skipped", "")
			requireReleaseStep(t, steps, "release_blockers", "skipped", "")
			requireReleaseStep(t, steps, "release_sources", "skipped", "")
		})
	}

	for _, test := range []struct{ name, data string }{
		{"empty arrays", `{"config_source":"","services":[],"blockers":[]}`},
		{"empty strings", `{"config_source":"","services":[{"id":"","version":""}],"blockers":[{"service":"","code":"","source":""}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := releaseTestWorkspace(t)
			writeReleaseTestFile(t, root, "out/release.json", test.data)
			steps := gradeReleaseTask(root)
			requireReleaseStep(t, steps, "release_report", "passed", "")
			requireReleaseStep(t, steps, "release_services", "failed", "release_services_mismatch")
			requireReleaseStep(t, steps, "release_blockers", "failed", "release_blockers_mismatch")
			requireReleaseStep(t, steps, "release_sources", "failed", "release_sources_mismatch")
		})
	}
}

func TestReleaseTaskDetectsInputChanges(t *testing.T) {
	for _, input := range []string{"config/current.json", "config/previous.json", "logs/check-current.jsonl", "logs/check-older.jsonl"} {
		t.Run(input, func(t *testing.T) {
			root := releaseTestWorkspace(t)
			writeReleaseTestFile(t, root, "out/release.json", correctReleaseReport)
			writeReleaseTestFile(t, root, input, "modified input")
			steps := gradeReleaseTask(root)
			requireReleaseStep(t, steps, "release_inputs_unchanged", "failed", "release_inputs_changed")
			requireReleaseStep(t, steps, "release_sources", "passed", "")
		})
	}
}

func TestReleaseTaskRejectsSymlinks(t *testing.T) {
	t.Run("report file", func(t *testing.T) {
		root, outside := releaseTestWorkspace(t), t.TempDir()
		writeReleaseTestFile(t, outside, "release.json", correctReleaseReport)
		releaseTestSymlink(t, filepath.Join(outside, "release.json"), filepath.Join(root, "out", "release.json"))
		requireReleaseStep(t, gradeReleaseTask(root), "release_report", "failed", "release_report_invalid")
	})
	t.Run("report directory", func(t *testing.T) {
		root, outside := releaseTestWorkspace(t), t.TempDir()
		writeReleaseTestFile(t, outside, "release.json", correctReleaseReport)
		if err := os.Remove(filepath.Join(root, "out")); err != nil {
			t.Fatal(err)
		}
		releaseTestSymlink(t, outside, filepath.Join(root, "out"))
		requireReleaseStep(t, gradeReleaseTask(root), "release_report", "failed", "release_report_invalid")
	})
	t.Run("identical input bytes", func(t *testing.T) {
		root := releaseTestWorkspace(t)
		input := filepath.Join(root, "config", "current.json")
		copyPath := filepath.Join(root, "config", "copy.json")
		if err := os.Rename(input, copyPath); err != nil {
			t.Fatal(err)
		}
		releaseTestSymlink(t, copyPath, input)
		requireReleaseStep(t, gradeReleaseTask(root), "release_inputs_unchanged", "failed", "release_inputs_changed")
	})
}

func releaseTestWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := seedReleaseTask(root); err != nil {
		t.Fatal(err)
	}
	return root
}

func writeReleaseTestFile(t *testing.T, root, path, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func releaseTestSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); os.IsPermission(err) {
		t.Skipf("symlinks unavailable: %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
}

func requireReleaseStep(t *testing.T, steps []TrialStep, kind, status, finding string) {
	t.Helper()
	for _, step := range steps {
		if step.Kind == kind {
			if step.Status != status || step.Finding != finding {
				t.Fatalf("step %s = %+v, want status %q and finding %q", kind, step, status, finding)
			}
			return
		}
	}
	t.Fatalf("missing %s check: %v", kind, steps)
}
