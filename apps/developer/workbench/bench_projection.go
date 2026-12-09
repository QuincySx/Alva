package workbench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/developer"
)

const benchMarker = `<script id="alva-bench-input" type="application/json">`
const benchCompareMarker = `<script id="alva-bench-compare" type="application/json">`

// SaveBench exports a white-box BenchReport (per-task process trace +
// Magpie-compatible context scorecards) into a new standalone HTML workbench
// file without overwriting any existing file.
func SaveBench(path string, report *developer.BenchReport) error {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".html") {
		return errors.New("请选择新的绝对 .html 文件路径")
	}
	data, err := projectBench(report)
	if err != nil {
		return err
	}
	marker := benchMarker + `</script>`
	if strings.Count(page, marker) != 1 {
		return errors.New("HTML 工作台缺少任务评测报告插入位置")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	return writeNew(root, filepath.Base(path), strings.Replace(page, marker, benchMarker+string(data)+`</script>`, 1))
}

// SaveBenchCompare exports two white-box BenchReports into a standalone A/B
// comparison HTML workbench without overwriting any existing file.
func SaveBenchCompare(path, leftName string, left *developer.BenchReport, rightName string, right *developer.BenchReport) error {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".html") {
		return errors.New("请选择新的绝对 .html 文件路径")
	}
	if _, err := projectBench(left); err != nil {
		return errors.New("基线 A 报告无效: " + err.Error())
	}
	if _, err := projectBench(right); err != nil {
		return errors.New("对比 B 报告无效: " + err.Error())
	}
	if strings.TrimSpace(leftName) == "" {
		leftName = "记录 A"
	}
	if strings.TrimSpace(rightName) == "" {
		rightName = "记录 B"
	}
	payload := map[string]any{
		"left":  map[string]any{"name": leftName, "report": left},
		"right": map[string]any{"name": rightName, "report": right},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(data) > 32<<20 {
		return errors.New("A/B 对比数据超过 32 MiB")
	}
	marker := benchCompareMarker + `</script>`
	if strings.Count(page, marker) != 1 {
		return errors.New("HTML 工作台缺少 A/B 对比插入位置")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	return writeNew(root, filepath.Base(path), strings.Replace(page, marker, benchCompareMarker+string(data)+`</script>`, 1))
}

func projectBench(report *developer.BenchReport) ([]byte, error) {
	if report == nil || report.Version != 1 || report.Kind != "agent-bench" || len(report.Tasks) == 0 || len(report.Tasks) > 256 {
		return nil, errors.New("需要包含至少一个任务记录的 agent-bench 报告")
	}
	// Go's encoding/json escapes '<', '>' and '&' into \u003c/\u003e/\u0026 so
	// closing </script> tags inside prompt/tool previews remain inert.
	data, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, errors.New("任务评测数据超过 32 MiB")
	}
	return data, nil
}
