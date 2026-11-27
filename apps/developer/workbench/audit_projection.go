// INPUT: A completed T06 Report from the shared developer model evaluation owner.
// OUTPUT: A bounded JSON projection of only the fields consumed by the offline workbench.
// POS: [application developer tools] Keeps executable HTML independent of current evaluation evidence.
package workbench

import (
	"encoding/json"
	"errors"

	"github.com/QuincySx/Alva/apps/developer"
)

func projectAudit(report *developer.Report) ([]byte, error) {
	if report == nil || report.Version != 1 || report.Kind != developer.EvaluateAgent || report.Mode != "explicit-run" ||
		report.DatasetID != "agent-workspace" || report.DatasetVersion != "1" || report.Audit == nil || report.Audit.ArtifactPath != "out/release.json" ||
		len(report.Trials) == 0 || len(report.Trials) > 160 ||
		len(report.Reports) == 0 || len(report.Reports) > 8 {
		return nil, errors.New("需要已经结束的 T06 审计报告")
	}
	files := make([]map[string]any, 0, len(report.Audit.Files))
	for _, file := range report.Audit.Files {
		files = append(files, map[string]any{"path": file.Path, "text": file.Text})
	}
	trials := make([]map[string]any, 0, len(report.Trials))
	for _, trial := range report.Trials {
		if trial.CaseID != "T06" || trial.Audit == nil || trial.Status == "running" {
			return nil, errors.New("需要已经结束的 T06 审计报告")
		}
		trials = append(trials, projectTrial(trial))
	}
	routes := make([]map[string]any, 0, len(report.Reports))
	for _, route := range report.Reports {
		results := make([]map[string]any, 0, len(route.Results))
		for _, result := range route.Results {
			row := map[string]any{"case_id": result.CaseID, "trial": result.Trial, "duration_ms": result.DurationMS, "tool_calls": result.ToolCalls}
			if result.Usage != nil && result.Usage.TotalTokens > 0 {
				row["usage"] = map[string]any{"total_tokens": result.Usage.TotalTokens}
			}
			results = append(results, row)
		}
		routes = append(routes, map[string]any{
			"target": map[string]any{"id": route.Target.ID, "configured_model": route.Target.Model}, "results": results,
		})
	}
	// The default JSON encoder escapes raw-text delimiters, including any
	// closing script tag carried in an operator message or a report field.
	data, err := json.Marshal(map[string]any{
		"version": report.Version, "kind": report.Kind, "mode": report.Mode, "dataset_id": report.DatasetID, "dataset_version": report.DatasetVersion,
		"audit":  map[string]any{"task_prompt": report.Audit.TaskPrompt, "artifact_path": report.Audit.ArtifactPath, "files": files},
		"trials": trials, "reports": routes, "max_calls_per_trial": report.MaxCallsPerTrial,
	})
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, errors.New("审计数据超过 32 MiB")
	}
	return data, nil
}

func projectTrial(trial developer.TrialTrace) map[string]any {
	steps := make([]map[string]any, 0, len(trial.Steps))
	for _, step := range trial.Steps {
		row := map[string]any{"kind": step.Kind, "status": step.Status, "tool_names": step.ToolNames}
		if step.RequestIndex > 0 {
			row["request_index"] = step.RequestIndex
		}
		if step.DurationMS != nil {
			row["duration_ms"] = *step.DurationMS
		}
		steps = append(steps, row)
	}
	checks := make([]map[string]any, 0, len(trial.Checks))
	for _, check := range trial.Checks {
		checks = append(checks, map[string]any{"kind": check.Kind, "status": check.Status, "finding": check.Finding})
	}
	guidance := make([]map[string]any, 0, len(trial.Audit.Guidance))
	for _, message := range trial.Audit.Guidance {
		guidance = append(guidance, map[string]any{
			"text": message.Text, "source": message.Source, "status": message.Status, "request_index": message.RequestIndex,
		})
	}
	writes := make([]map[string]any, 0, len(trial.Audit.Writes))
	for _, write := range trial.Audit.Writes {
		writes = append(writes, map[string]any{
			"step_index": write.StepIndex, "before": map[string]any{"status": write.Before.Status},
			"after": map[string]any{"status": write.After.Status, "bytes": write.After.Bytes, "sha256": write.After.SHA256},
		})
	}
	audit := map[string]any{"guidance": guidance, "writes": writes, "omitted_writes": trial.Audit.OmittedWrites}
	if artifact := trial.Audit.Artifact; artifact != nil {
		audit["artifact"] = map[string]any{"status": artifact.Status, "data": artifact.Data, "bytes": artifact.Bytes, "sha256": artifact.SHA256}
	}
	return map[string]any{
		"target_id": trial.TargetID, "case_id": trial.CaseID, "trial": trial.Trial, "status": trial.Status,
		"steps": steps, "checks": checks, "audit": audit,
	}
}
