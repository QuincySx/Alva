package developer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	filetools "github.com/QuincySx/Alva/extension/files"
	"github.com/QuincySx/Alva/harness"
	"github.com/QuincySx/Alva/platform/host/workspace"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	agentcore "github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const (
	benchPytestImage  = "alva-pi-bench-pytest:8.4.2"
	benchBrowserImage = "alva-pi-bench-browser:1.56.0"
	benchNodeImage    = "node@sha256:4e5e4d771c83a7427bf92fa7706b43a3bb0e0374ff2583319a4af2e46e05e694"
)

const maxBenchSystemPromptBytes = 8 << 10

// FocusBenchTaskIDs lists the built-in T06 task plus the four core engineering
// focus tasks used for per-task regression evaluation.
var FocusBenchTaskIDs = []string{
	"T06",
	"durable-job-queue",
	"hard-expr-eval",
	"hard-line-diff",
	"spread-plate",
}

// BenchTaskSpec describes one task loaded explicitly from built-in fixtures or
// a caller-supplied pi_bench fixtures directory.
type BenchTaskSpec struct {
	ID         string `json:"id"`
	Suite      string `json:"suite"`
	FixtureDir string `json:"fixture_dir,omitempty"`
	Prompt     string `json:"prompt"`
	GraderKind string `json:"grader_kind"` // "builtin-t06", "docker-python", "docker-browser", "docker-node-test", "docker-pytest"
	GraderPath string `json:"grader_path,omitempty"`
}

// BenchSuiteConfig configures a per-task white-box benchmark run.
type BenchSuiteConfig struct {
	Tasks           []BenchTaskSpec
	SystemPrompt    string // Optional user-selected instructions in addition to task-specific requirements.
	Model           string
	Protocol        string
	Arm             string
	Repeats         int
	MaxCallsPerTask int
	MaxOutputTokens uint32 // 0 omits max_tokens on OpenAI/Gemini routes
	PerCallTimeout  time.Duration
	TaskTimeout     time.Duration
	ContextWindow   int
	GraderDocker    bool
	SandboxDocker   bool
	GraderTimeout   time.Duration
	Execute         bool
	Progress        func(taskID string, trial int, status string, detail string)
}

// BenchModelFactory constructs an isolated LanguageModel bound to a per-task
// session identifier (for X-Session-ID / prompt_cache_key isolation).
type BenchModelFactory func(sessionID string) (abi.LanguageModel, error)

// LoadBenchTasks resolves explicit task IDs against built-in T06 and/or an
// explicit fixtures directory. It performs zero implicit discovery.
func LoadBenchTasks(taskIDs []string, fixturesDir string) ([]BenchTaskSpec, error) {
	if len(taskIDs) == 0 {
		return nil, errors.New("at least one explicit task ID is required")
	}
	expanded := make([]string, 0, len(taskIDs))
	for _, raw := range taskIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if id == "focus" {
			expanded = append(expanded, FocusBenchTaskIDs...)
			continue
		}
		expanded = append(expanded, id)
	}
	if len(expanded) == 0 {
		return nil, errors.New("at least one explicit task ID is required")
	}
	seen := map[string]bool{}
	specs := make([]BenchTaskSpec, 0, len(expanded))
	for _, id := range expanded {
		if seen[id] {
			return nil, fmt.Errorf("duplicate task ID %q", id)
		}
		seen[id] = true
		if id == releaseCaseID {
			specs = append(specs, BenchTaskSpec{
				ID:         releaseCaseID,
				Suite:      "built-in",
				Prompt:     releaseTaskPrompt,
				GraderKind: "builtin-t06",
			})
			continue
		}
		if !validBenchTaskID(id) {
			return nil, fmt.Errorf("invalid task ID %q", id)
		}
		if strings.TrimSpace(fixturesDir) == "" {
			return nil, fmt.Errorf("task %q requires explicit --fixtures directory", id)
		}
		spec, err := loadFixtureTaskSpec(fixturesDir, id)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func validBenchTaskID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func loadFixtureTaskSpec(fixturesDir, id string) (BenchTaskSpec, error) {
	absRoot, err := filepath.Abs(fixturesDir)
	if err != nil {
		return BenchTaskSpec{}, err
	}
	candidate := filepath.Join(absRoot, "tasks", id)
	if st, err := os.Stat(candidate); err != nil || !st.IsDir() {
		alt := filepath.Join(absRoot, id)
		if st2, err2 := os.Stat(alt); err2 == nil && st2.IsDir() {
			candidate = alt
		} else {
			return BenchTaskSpec{}, fmt.Errorf("fixture directory not found for task %q under %s", id, fixturesDir)
		}
	}
	promptBytes, err := os.ReadFile(filepath.Join(candidate, "prompt.md"))
	if err != nil || len(promptBytes) == 0 {
		return BenchTaskSpec{}, fmt.Errorf("task %q missing readable prompt.md", id)
	}
	repoDir := filepath.Join(candidate, "repo")
	if st, err := os.Stat(repoDir); err != nil || !st.IsDir() {
		return BenchTaskSpec{}, fmt.Errorf("task %q missing repo/ directory", id)
	}
	spec := BenchTaskSpec{
		ID:         id,
		FixtureDir: candidate,
		Prompt:     truncateUTF8(string(promptBytes), defaultPromptLimit),
	}
	switch {
	case regularFileExists(filepath.Join(candidate, "checker.py")):
		spec.GraderPath = filepath.Join(candidate, "checker.py")
		if id == "spread-plate" {
			spec.Suite = "coding-medium"
			spec.GraderKind = "docker-browser"
		} else {
			spec.Suite = "coding-medium"
			if strings.HasPrefix(id, "p09-") || id == "rate-limiter" {
				spec.Suite = "coding-short"
			}
			spec.GraderKind = "docker-python"
		}
	case dirExists(filepath.Join(candidate, "hidden_tests")) && regularFileExists(filepath.Join(candidate, "task.toml")):
		spec.Suite = "harness-bench"
		spec.GraderKind = "docker-node-test"
		spec.GraderPath = filepath.Join(candidate, "hidden_tests")
	case regularFileExists(filepath.Join(candidate, "test_outputs.py")):
		spec.Suite = "terminal-bench"
		spec.GraderKind = "docker-pytest"
		spec.GraderPath = filepath.Join(candidate, "test_outputs.py")
	default:
		return BenchTaskSpec{}, fmt.Errorf("task %q has no recognized verifier (checker.py, hidden_tests, or test_outputs.py)", id)
	}
	return spec, nil
}

func regularFileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func dirExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// RunBenchSuite executes (or plans when cfg.Execute is false) a list of tasks
// sequentially with full per-task isolation, white-box process recording, and
// Magpie-compatible context scoring.
func RunBenchSuite(ctx context.Context, cfg BenchSuiteConfig, factory BenchModelFactory) (BenchReport, error) {
	if len(cfg.Tasks) == 0 {
		return BenchReport{}, errors.New("bench suite requires at least one task")
	}
	if len(cfg.SystemPrompt) > maxBenchSystemPromptBytes || !utf8.ValidString(cfg.SystemPrompt) || strings.ContainsRune(cfg.SystemPrompt, 0) {
		return BenchReport{}, errors.New("bench system prompt must be UTF-8 without NUL and at most 8 KiB")
	}
	if cfg.Repeats <= 0 {
		cfg.Repeats = 1
	}
	if cfg.Repeats > 10 {
		return BenchReport{}, errors.New("bench repeats must be 1..10")
	}
	if cfg.MaxCallsPerTask <= 0 {
		cfg.MaxCallsPerTask = 120
	}
	if cfg.PerCallTimeout <= 0 {
		cfg.PerCallTimeout = 2 * time.Minute
	}
	if cfg.TaskTimeout <= 0 {
		cfg.TaskTimeout = 15 * time.Minute
	}
	if cfg.GraderTimeout <= 0 {
		cfg.GraderTimeout = 2 * time.Minute
	}
	if cfg.ContextWindow <= 0 {
		cfg.ContextWindow = DefaultContextWindow
	}
	if cfg.Arm == "" {
		cfg.Arm = "alva"
	}

	mode := "plan"
	if cfg.Execute {
		mode = "explicit-run"
		if factory == nil {
			return BenchReport{}, errors.New("model factory is required when Execute is true")
		}
	}

	report := BenchReport{
		Version:       benchReportVersion,
		Kind:          benchReportKind,
		Mode:          mode,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		Model:         cfg.Model,
		Protocol:      cfg.Protocol,
		ContextWindow: cfg.ContextWindow,
		Tasks:         make([]BenchTaskResult, 0, len(cfg.Tasks)*cfg.Repeats),
	}
	if cfg.SystemPrompt != "" {
		digest := sha256.Sum256([]byte(cfg.SystemPrompt))
		report.SystemPromptSHA256 = hex.EncodeToString(digest[:])
	}

	for trial := 1; trial <= cfg.Repeats; trial++ {
		for _, spec := range cfg.Tasks {
			if !cfg.Execute {
				report.Tasks = append(report.Tasks, BenchTaskResult{
					TaskID:       spec.ID,
					Suite:        spec.Suite,
					Arm:          cfg.Arm,
					Model:        cfg.Model,
					Trial:        trial,
					Status:       "pending",
					GraderStatus: "pending",
					Prompt:       spec.Prompt,
					Requests:     []BenchRequestTrace{},
				})
				continue
			}
			if err := ctx.Err(); err != nil {
				FinalizeBenchReport(&report)
				return report, err
			}
			if cfg.Progress != nil {
				cfg.Progress(spec.ID, trial, "running", "")
			}
			taskRes := runSingleBenchTask(ctx, cfg, spec, trial, factory)
			report.Tasks = append(report.Tasks, taskRes)
			if cfg.Progress != nil {
				cfg.Progress(spec.ID, trial, taskRes.Status, fmt.Sprintf("score=%d/100 reqs=%d tokens=%d", taskRes.Scorecard.Score, taskRes.Diagnostics.TotalRequests, taskRes.Diagnostics.TotalTokens))
			}
		}
	}

	FinalizeBenchReport(&report)
	return report, ctx.Err()
}

func runSingleBenchTask(ctx context.Context, cfg BenchSuiteConfig, spec BenchTaskSpec, trial int, factory BenchModelFactory) (result BenchTaskResult) {
	sessionID := fmt.Sprintf("alva-bench-%s-t%d-%s", spec.ID, trial, shortRandHex(4))
	result = BenchTaskResult{
		TaskID:    spec.ID,
		Suite:     spec.Suite,
		Arm:       cfg.Arm,
		Model:     cfg.Model,
		Trial:     trial,
		SessionID: sessionID,
		Status:    "error",
		Prompt:    spec.Prompt,
		Requests:  []BenchRequestTrace{},
	}

	started := time.Now()
	defer func() {
		result.DurationMS = time.Since(started).Milliseconds()
		samples := SamplesFromRequestTraces(result.Requests)
		result.Scorecard = ScoreContext(samples, cfg.ContextWindow)
		result.Diagnostics = ComputeBenchDiagnostics(result.Requests)
	}()

	tmpDir, err := os.MkdirTemp("", "alva-bench-"+spec.ID+"-")
	if err != nil {
		result.Error = fmt.Sprintf("create workspace: %v", err)
		return result
	}
	defer os.RemoveAll(tmpDir)

	root, err := filepath.EvalSymlinks(tmpDir)
	if err != nil {
		result.Error = fmt.Sprintf("resolve workspace: %v", err)
		return result
	}

	if spec.GraderKind == "builtin-t06" {
		if err := seedReleaseTask(root); err != nil {
			result.Error = fmt.Sprintf("seed T06 workspace: %v", err)
			return result
		}
	} else {
		if err := copyTreeNoSymlinks(filepath.Join(spec.FixtureDir, "repo"), root); err != nil {
			result.Error = fmt.Sprintf("copy fixture repo: %v", err)
			return result
		}
	}

	beforeFiles, err := snapshotWorkspaceFiles(root)
	if err != nil {
		result.Error = fmt.Sprintf("snapshot starter files: %v", err)
		return result
	}
	protectedBefore := snapshotProtectedFiles(beforeFiles)

	model, err := factory(sessionID)
	if err != nil {
		result.Error = fmt.Sprintf("build model: %v", err)
		return result
	}

	ws, err := workspace.OpenWorkspace(root)
	if err != nil {
		result.Error = fmt.Sprintf("open workspace: %v", err)
		return result
	}
	defer ws.Close()

	guard, err := security.NewGuard(root, nil, ws, security.NewPermissionManager(security.AcceptEdits, nil))
	if err != nil {
		result.Error = fmt.Sprintf("init security guard: %v", err)
		return result
	}
	refs, err := agentcontext.NewMemoryReferences(sessionID, 20<<20)
	if err != nil {
		result.Error = fmt.Sprintf("init reference backend: %v", err)
		return result
	}

	recorder := NewProcessRecorder(model, cfg.MaxCallsPerTask, cfg.PerCallTimeout)
	session := agentcore.NewMemorySession(sessionID)

	builder := harness.NewBuilder(recorder, session).
		Workspace(root).
		MaxIterations(cfg.MaxCallsPerTask + 1)

	if cfg.MaxOutputTokens > 0 {
		maxTok := cfg.MaxOutputTokens
		builder.ModelConfig(wire.ModelConfig{MaxTokens: &maxTok})
	}
	systemPrompt := cfg.SystemPrompt
	if spec.GraderKind == "builtin-t06" {
		if systemPrompt != "" {
			systemPrompt += "\n\n"
		}
		systemPrompt += releaseTaskSystem
		builder.Middleware(agentcore.BeforeTool("release-task-paths", checkReleaseTaskPath))
	}
	builder.SystemPrompt(systemPrompt)

	tools := builder.DeclaredTools()
	catalog := filetools.FileTools
	if spec.GraderKind == "builtin-t06" {
		catalog = filetools.SingleFileTools
	}
	for _, tool := range catalog(ws, guard, refs, sessionID) {
		builder.Tool(tool)
		tools = append(tools, tool)
	}
	if cfg.SandboxDocker {
		if image, workDir, ok := sandboxImageForTask(spec); ok {
			sbx, err := startBenchDockerSandbox(ctx, image, root, workDir)
			if err != nil {
				result.Error = err.Error()
				return result
			}
			defer sbx.Close()
			shellTool := newBenchSandboxShellTool(sbx, refs, sessionID, root)
			builder.Tool(shellTool)
			tools = append(tools, shellTool)
		}
	}
	retrieval := harness.NewContextRetrievalPlugin(sessionID, refs)
	plugins := []agentcore.Plugin{retrieval}
	builder.Plugin(retrieval)
	builder.Plugin(harness.NewSecurityPlugin(guard, tools, plugins...))

	taskCtx, cancel := context.WithTimeout(ctx, cfg.TaskTimeout)
	defer cancel()

	agent, err := builder.Build(taskCtx)
	if err != nil {
		result.Error = fmt.Sprintf("build harness agent: %v", err)
		return result
	}

	runErr := agent.Run(taskCtx, []wire.Message{wire.TextMessage(wire.RoleUser, spec.Prompt)}, recorder.OnEvent)
	result.Requests = recorder.Requests()

	afterFiles, snapErr := snapshotWorkspaceFiles(root)
	if snapErr == nil {
		result.FileChanges = diffWorkspaceFiles(root, beforeFiles, afterFiles)
	}

	if runErr != nil {
		switch {
		case errors.Is(runErr, context.DeadlineExceeded):
			result.Status = "timeout"
			result.Error = "task timeout exceeded"
		case errors.Is(runErr, context.Canceled):
			result.Status = "canceled"
			result.Error = "task canceled"
		case errors.Is(runErr, errReleaseTaskBudget):
			result.Status = "error"
			result.Error = "max calls per task reached"
		default:
			result.Status = "error"
			result.Error = truncateUTF8(runErr.Error(), 512)
		}
	}

	if ctx.Err() != nil {
		return result
	}

	// Enforce symlink and protected test file integrity for external fixtures.
	if spec.GraderKind != "builtin-t06" {
		if hasSymlink(root) || protectedFilesModified(spec.ID, protectedBefore, snapshotProtectedFiles(afterFiles)) {
			result.Status = "modified-protected-files"
			result.GraderStatus = "failed"
			result.Checks = []BenchCheckResult{{
				Name:    "protected_files_unchanged",
				Status:  "failed",
				Finding: "workspace contains symlink or modified starter test files",
			}}
			result.ChecksTotal = 1
			return result
		}
	}

	// Grade the workspace.
	gradeBenchTask(ctx, cfg, spec, root, &result)

	// If agent execution returned an error (other than clean pass) and grading didn't pass, keep error/timeout status.
	if runErr == nil {
		switch result.GraderStatus {
		case "passed":
			result.Status = "passed"
		case "failed":
			result.Status = "failed"
		case "skipped":
			result.Status = "skipped"
		default:
			result.Status = "error"
		}
	}
	return result
}

func gradeBenchTask(ctx context.Context, cfg BenchSuiteConfig, spec BenchTaskSpec, root string, result *BenchTaskResult) {
	if spec.GraderKind == "builtin-t06" {
		checks := gradeReleaseTask(root)
		result.Checks = make([]BenchCheckResult, 0, len(checks))
		passed := 0
		failed := false
		for _, c := range checks {
			result.Checks = append(result.Checks, BenchCheckResult{
				Name:    c.Kind,
				Status:  c.Status,
				Finding: c.Finding,
			})
			if c.Status == "passed" {
				passed++
			} else if c.Status == "failed" || c.Status == "error" {
				failed = true
			}
		}
		result.ChecksPassed = passed
		result.ChecksTotal = len(checks)
		if failed || passed != len(checks) {
			result.GraderStatus = "failed"
		} else {
			result.GraderStatus = "passed"
		}
		return
	}

	if !cfg.GraderDocker {
		result.GraderStatus = "skipped"
		result.Checks = []BenchCheckResult{{
			Name:    "docker_grader",
			Status:  "skipped",
			Finding: "pass --grader-docker to execute isolated container verification",
		}}
		result.ChecksTotal = 1
		return
	}

	gradeCtx, cancel := context.WithTimeout(ctx, cfg.GraderTimeout)
	defer cancel()

	var (
		image       string
		mountArgs   []string
		cmdArgs     []string
		workDir     = "/work"
		gradeTarget = root
	)

	// Stage hidden grader inputs only after the agent has finished.
	var overlaySource, overlayName string
	switch {
	case spec.GraderKind == "docker-node-test":
		overlaySource, overlayName = spec.GraderPath, "test"
	case spec.GraderKind == "docker-pytest" && spec.ID == "cancel-async-tasks":
		overlaySource, overlayName = filepath.Join(spec.FixtureDir, "test.py"), "test.py"
		if !regularFileExists(overlaySource) {
			result.GraderStatus = "error"
			result.Error = fmt.Sprintf("missing regular grader fixture: %s", overlaySource)
			return
		}
	}
	if overlayName != "" {
		gradeCopy, err := os.MkdirTemp("", "alva-bench-grade-")
		if err != nil {
			result.GraderStatus = "error"
			result.Error = fmt.Sprintf("create grade copy: %v", err)
			return
		}
		defer os.RemoveAll(gradeCopy)
		if err := copyTreeNoSymlinks(root, gradeCopy); err != nil {
			result.GraderStatus = "error"
			result.Error = fmt.Sprintf("copy workspace for grading: %v", err)
			return
		}
		if err := copyTreeNoSymlinks(overlaySource, filepath.Join(gradeCopy, overlayName)); err != nil {
			result.GraderStatus = "error"
			result.Error = fmt.Sprintf("stage %s for grading: %v", overlayName, err)
			return
		}
		gradeTarget = gradeCopy
	}

	switch spec.GraderKind {
	case "docker-python", "docker-browser":
		image = benchPytestImage
		if spec.GraderKind == "docker-browser" {
			image = benchBrowserImage
		}
		mountArgs = []string{
			"-v", root + ":/work:ro",
			"-v", spec.GraderPath + ":/checker.py:ro",
			"-e", "PYTHONDONTWRITEBYTECODE=1",
		}
		if strings.HasPrefix(spec.ID, "p09-") {
			cmdArgs = []string{"python", "/checker.py", "--task", spec.ID, "--repo", "/work"}
		} else {
			cmdArgs = []string{"python", "/checker.py", "/work"}
		}
	case "docker-node-test":
		image = benchNodeImage
		mountArgs = []string{"-v", gradeTarget + ":/work:ro"}
		cmdArgs = []string{"node", "--test"}
	case "docker-pytest":
		workDir = "/app"
		image = benchPytestImage
		mountArgs = []string{
			"-v", gradeTarget + ":/app:ro",
			"-v", spec.GraderPath + ":/tests/test_outputs.py:ro",
		}
		cmdArgs = []string{"python", "-m", "pytest", "-p", "no:cacheprovider", "-q", "/tests/test_outputs.py"}
	default:
		result.GraderStatus = "error"
		result.Error = "unsupported grader kind: " + spec.GraderKind
		return
	}

	containerName := "alva-dev-grade-" + shortRandHex(6)
	dockerArgs := []string{
		"run", "--rm", "--name", containerName,
		"--network", "none",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--pids-limit=128",
		"--memory=1g",
		"--cpus=2",
		"--read-only",
		"--tmpfs", "/tmp:rw,nosuid,size=128m",
		"-w", workDir,
	}
	dockerArgs = append(dockerArgs, mountArgs...)
	dockerArgs = append(dockerArgs, image)
	dockerArgs = append(dockerArgs, cmdArgs...)

	cmd := exec.CommandContext(gradeCtx, "docker", dockerArgs...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if gradeCtx.Err() != nil {
		_ = exec.Command("docker", "rm", "-f", containerName).Run()
	}

	logText := out.String()
	result.GraderLog = truncateUTF8(logText, defaultGraderLogLimit)
	checks, passed, total := parseGraderLogChecks(logText)
	if total > 0 {
		result.Checks = checks
		result.ChecksPassed = passed
		result.ChecksTotal = total
	}

	if err == nil {
		result.GraderStatus = "passed"
		if result.ChecksTotal == 0 {
			result.Checks = []BenchCheckResult{{Name: "verifier_exit_0", Status: "passed"}}
			result.ChecksPassed = 1
			result.ChecksTotal = 1
		}
		return
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		result.GraderStatus = "failed"
		if result.ChecksTotal == 0 {
			result.Checks = []BenchCheckResult{{Name: "verifier_exit_1", Status: "failed", Finding: "verifier returned exit code 1"}}
			result.ChecksTotal = 1
		}
		return
	}
	result.GraderStatus = "error"
	result.Error = truncateUTF8(fmt.Sprintf("docker grader failed: %v", err), 512)
}

var (
	reBracketCheck = regexp.MustCompile(`^\s*\[(PASS|FAIL|OK|ERROR)\]\s+(.+)$`)
	reWordCheck    = regexp.MustCompile(`^\s*(PASS|FAIL)\s+(.+)$`)
	reNodeCheck    = regexp.MustCompile(`^\s*(ok|not ok)\s+\d+\s+-\s+(.+)$`)
	reScoreLine    = regexp.MustCompile(`(?i)(?:score|passed|result)[^0-9]*(\d+)\s*/\s*(\d+)`)
	reChecksPassed = regexp.MustCompile(`^(\d+)/(\d+) checks passed$`)
)

func parseGraderLogChecks(logText string) ([]BenchCheckResult, int, int) {
	var checks []BenchCheckResult
	var summaryChecks []BenchCheckResult
	passed := 0
	summaryPassed := 0
	footerPassed, footerTotal := 0, 0
	failureList := false
	listedFailures := 0
	for _, line := range strings.Split(logText, "\n") {
		trimmed := strings.TrimSpace(line)
		if footerTotal > 0 {
			if trimmed == "FAIL" {
				failureList = true
			} else if failureList && listedFailures < footerTotal-footerPassed {
				if item, ok := strings.CutPrefix(line, "- "); ok {
					name, finding, ok := strings.Cut(strings.TrimSpace(item), ": ")
					if ok && name != "" {
						checks = append(checks, BenchCheckResult{Name: name, Status: "failed", Finding: finding})
						listedFailures++
					}
				}
			}
			continue
		}
		if m := reChecksPassed.FindStringSubmatch(trimmed); m != nil {
			p, ep := strconv.Atoi(m[1])
			n, en := strconv.Atoi(m[2])
			if ep == nil && en == nil && n > 0 && p <= n {
				footerPassed, footerTotal = p, n
				continue
			}
		}
		if m := reBracketCheck.FindStringSubmatch(line); m != nil {
			st := "failed"
			if m[1] == "PASS" || m[1] == "OK" {
				st = "passed"
				passed++
			}
			checks = append(checks, BenchCheckResult{Name: strings.TrimSpace(m[2]), Status: st})
			continue
		}
		if m := reWordCheck.FindStringSubmatch(line); m != nil {
			st := "failed"
			if m[1] == "PASS" {
				st = "passed"
				passed++
			}
			checks = append(checks, BenchCheckResult{Name: strings.TrimSpace(m[2]), Status: st})
			continue
		}
		if m := reNodeCheck.FindStringSubmatch(line); m != nil {
			st := "failed"
			if m[1] == "ok" {
				st = "passed"
				passed++
			}
			checks = append(checks, BenchCheckResult{Name: strings.TrimSpace(m[2]), Status: st})
			continue
		}
		if strings.HasPrefix(trimmed, "PASS:") || strings.HasPrefix(trimmed, "FAIL:") {
			st := "failed"
			if strings.HasPrefix(trimmed, "PASS:") {
				st = "passed"
				summaryPassed++
			}
			name := strings.TrimSpace(trimmed[5:])
			summaryChecks = append(summaryChecks, BenchCheckResult{Name: name, Status: st})
		}
	}
	if footerTotal > 0 {
		return checks, footerPassed, footerTotal
	}
	if len(checks) > 0 {
		return checks, passed, len(checks)
	}
	if len(summaryChecks) > 0 {
		return summaryChecks, summaryPassed, len(summaryChecks)
	}
	if m := reScoreLine.FindStringSubmatch(logText); m != nil {
		p, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		if tot > 0 && p <= tot {
			return nil, p, tot
		}
	}
	return nil, 0, 0
}

type fileDigest struct {
	sha256 string
	bytes  int
}

func snapshotWorkspaceFiles(root string) (map[string]fileDigest, error) {
	out := map[string]fileDigest{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "__pycache__" || d.Name() == ".pytest_cache" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[filepath.ToSlash(rel)] = fileDigest{
			sha256: hex.EncodeToString(sum[:]),
			bytes:  len(data),
		}
		return nil
	})
	return out, err
}

func snapshotProtectedFiles(files map[string]fileDigest) map[string]string {
	out := map[string]string{}
	for rel, info := range files {
		if rel == "package.json" || strings.HasPrefix(rel, "test/") || strings.HasPrefix(rel, "tests/") {
			out[rel] = info.sha256
		}
	}
	return out
}

func protectedFilesModified(taskID string, before, after map[string]string) bool {
	if taskID == "durable-job-queue" {
		for path, digest := range before {
			if after[path] != digest {
				return true
			}
		}
		return false
	}
	if len(before) != len(after) {
		return true
	}
	for path, digest := range before {
		if after[path] != digest {
			return true
		}
	}
	return false
}

func diffWorkspaceFiles(root string, before, after map[string]fileDigest) []BenchFileChange {
	var changes []BenchFileChange
	for rel, a := range after {
		b, existed := before[rel]
		if !existed {
			changes = append(changes, BenchFileChange{
				Path:    rel,
				Status:  "added",
				Bytes:   a.bytes,
				SHA256:  a.sha256,
				Preview: boundedFilePreview(filepath.Join(root, filepath.FromSlash(rel)), defaultPreviewLimit),
			})
		} else if b.sha256 != a.sha256 {
			changes = append(changes, BenchFileChange{
				Path:    rel,
				Status:  "modified",
				Bytes:   a.bytes,
				SHA256:  a.sha256,
				Preview: boundedFilePreview(filepath.Join(root, filepath.FromSlash(rel)), defaultPreviewLimit),
			})
		}
	}
	for rel, b := range before {
		if _, exists := after[rel]; !exists {
			changes = append(changes, BenchFileChange{
				Path:   rel,
				Status: "deleted",
				Bytes:  b.bytes,
				SHA256: b.sha256,
			})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	if len(changes) > 128 {
		changes = changes[:128]
	}
	return changes
}

func boundedFilePreview(path string, limit int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, int64(limit+32)))
	if err != nil || bytes.IndexByte(buf, 0) >= 0 || !utf8.Valid(buf) {
		return ""
	}
	return truncateUTF8(string(buf), limit)
}

func copyTreeNoSymlinks(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink rejected in fixture: %s", p)
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		perm := info.Mode().Perm()
		if perm == 0 {
			perm = 0644
		}
		return os.WriteFile(target, data, perm)
	})
}

func hasSymlink(root string) bool {
	found := false
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func shortRandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ImportPiBenchDir imports an existing pi_bench output directory (such as
// build/qa/pi-bench/<run>/<suite>) into a white-box BenchReport with per-task
// Magpie-compatible scorecards and request timelines.
func ImportPiBenchDir(dir, fixturesDir string, contextWindow int) (BenchReport, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return BenchReport{}, err
	}
	info, err := os.Stat(absDir)
	if err != nil || !info.IsDir() {
		return BenchReport{}, fmt.Errorf("pi_bench directory not found: %s", dir)
	}
	if contextWindow <= 0 {
		contextWindow = DefaultContextWindow
	}

	var manifest struct {
		Suite string `json:"suite"`
		Model string `json:"model"`
	}
	if data, err := os.ReadFile(filepath.Join(absDir, "manifest.json")); err == nil {
		_ = json.Unmarshal(data, &manifest)
	}

	var resultFiles []string
	err = filepath.WalkDir(absDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == "result.json" {
			resultFiles = append(resultFiles, p)
		}
		return nil
	})
	if err != nil {
		return BenchReport{}, err
	}
	if len(resultFiles) == 0 {
		return BenchReport{}, fmt.Errorf("no result.json files found under %s", dir)
	}
	slices.Sort(resultFiles)

	report := BenchReport{
		Version:       benchReportVersion,
		Kind:          benchReportKind,
		Mode:          "imported",
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		Model:         manifest.Model,
		Protocol:      "openai_chat",
		ContextWindow: contextWindow,
		Tasks:         make([]BenchTaskResult, 0, len(resultFiles)),
	}

	for _, rf := range resultFiles {
		taskRes, err := importSinglePiBenchResult(rf, manifest.Suite, manifest.Model, fixturesDir)
		if err != nil {
			return BenchReport{}, fmt.Errorf("import %s: %w", rf, err)
		}
		report.Tasks = append(report.Tasks, taskRes)
	}

	FinalizeBenchReport(&report)
	return report, nil
}

type piBenchResultFile struct {
	Task      string            `json:"task"`
	Trial     int               `json:"trial"`
	Arm       string            `json:"arm"`
	Status    string            `json:"status"`
	Seconds   *float64          `json:"seconds"`
	Error     string            `json:"error"`
	AgentExit *int              `json:"agent_exit"`
	Calls     []piBenchCallItem `json:"calls"`
}

type piBenchCallItem struct {
	Status    int           `json:"status"`
	ToolCount int           `json:"tool_count"`
	Usage     *piBenchUsage `json:"usage"`
}

type piBenchUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func importSinglePiBenchResult(resultPath, suite, model, fixturesDir string) (BenchTaskResult, error) {
	data, err := os.ReadFile(resultPath)
	if err != nil {
		return BenchTaskResult{}, err
	}
	var raw piBenchResultFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return BenchTaskResult{}, err
	}
	status := normalizePiBenchStatus(raw.Status)
	graderStatus := status
	if status == "timeout" || status == "error" {
		graderStatus = "error"
	}

	res := BenchTaskResult{
		TaskID:       raw.Task,
		Suite:        suite,
		Arm:          raw.Arm,
		Model:        model,
		Trial:        max(1, raw.Trial),
		Status:       status,
		GraderStatus: graderStatus,
		Error:        truncateUTF8(raw.Error, 512),
		Requests:     make([]BenchRequestTrace, 0, len(raw.Calls)),
	}
	if raw.Seconds != nil {
		res.DurationMS = int64(*raw.Seconds * 1000)
	}

	runDir := filepath.Dir(resultPath)
	if graderBytes, err := os.ReadFile(filepath.Join(runDir, "grader.log")); err == nil {
		logText := string(graderBytes)
		res.GraderLog = truncateUTF8(logText, defaultGraderLogLimit)
		checks, passed, total := parseGraderLogChecks(logText)
		res.Checks = checks
		res.ChecksPassed = passed
		res.ChecksTotal = total
	}
	if fixturesDir != "" && validBenchTaskID(raw.Task) {
		if spec, err := loadFixtureTaskSpec(fixturesDir, raw.Task); err == nil {
			res.Prompt = spec.Prompt
		}
	}

	// Build request traces from metered call records.
	// Estimate baseline from request #1 prompt tokens (capped reasonably) so
	// Magpie's lean score reflects actual starting prompt overhead.
	firstBaseline := 0
	if len(raw.Calls) > 0 && raw.Calls[0].Usage != nil && raw.Calls[0].Usage.PromptTokens > 0 {
		firstBaseline = raw.Calls[0].Usage.PromptTokens
	}
	prevInput := 0
	prevCached := 0
	prevHitRate := 0.0
	for i, c := range raw.Calls {
		req := BenchRequestTrace{
			Index:        i + 1,
			Status:       "passed",
			ToolDefCount: c.ToolCount,
		}
		if c.Status < 200 || c.Status >= 300 {
			req.Status = "error"
			req.Error = fmt.Sprintf("HTTP %d", c.Status)
		}
		if c.Usage != nil {
			req.InputTokens = c.Usage.PromptTokens
			req.OutputTokens = c.Usage.CompletionTokens
			if c.Usage.TotalTokens > 0 {
				req.TotalTokens = c.Usage.TotalTokens
			} else {
				req.TotalTokens = req.InputTokens + req.OutputTokens
			}
			if c.Usage.PromptTokensDetails != nil {
				req.CacheCounted = true
				req.CachedInputTokens = min(max(0, c.Usage.PromptTokensDetails.CachedTokens), req.InputTokens)
				req.UncachedInputTokens = max(0, req.InputTokens-req.CachedInputTokens)
				if req.InputTokens > 0 {
					req.CacheHitRate = float64(req.CachedInputTokens) / float64(req.InputTokens)
				}
			} else {
				req.UncachedInputTokens = req.InputTokens
			}
			if c.Usage.CompletionTokensDetails != nil {
				req.ReasoningTokens = c.Usage.CompletionTokensDetails.ReasoningTokens
			}
			base := min(firstBaseline, req.InputTokens)
			req.Breakdown = BenchPromptBreakdown{
				System: base / 2,
				Tools:  base - base/2,
				Chat:   max(0, req.InputTokens-base),
			}
			if i == 0 {
				req.DeltaInputTokens = req.InputTokens
			} else if prevInput > 0 && req.InputTokens > 0 {
				req.DeltaInputTokens = req.InputTokens - prevInput
				req.Compacted = IsCompaction(prevInput, req.InputTokens)
				if req.CacheCounted && prevCached > 0 && req.InputTokens >= 2000 {
					if req.CachedInputTokens == 0 || (req.CachedInputTokens < prevCached*85/100 && (prevHitRate-req.CacheHitRate) >= 0.25) {
						req.CacheDropped = true
					}
				}
			}
			if req.InputTokens > 0 {
				prevInput = req.InputTokens
				prevCached = req.CachedInputTokens
				prevHitRate = req.CacheHitRate
			}
		}
		res.Requests = append(res.Requests, req)
	}
	return res, nil
}

func normalizePiBenchStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pass", "passed":
		return "passed"
	case "fail", "failed":
		return "failed"
	case "timeout":
		return "timeout"
	case "modified-protected-files":
		return "modified-protected-files"
	default:
		return "error"
	}
}

// SaveBenchReport writes a BenchReport JSON atomically to a new explicit file
// without overwriting an existing file.
func SaveBenchReport(path string, report BenchReport) error {
	if report.Version != benchReportVersion || report.Kind != benchReportKind {
		return errors.New("version 1 agent-bench report required")
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return errors.New("cannot encode bench report")
	}
	if len(data)+1 > maxAuditReportBytes {
		return errors.New("bench report exceeds 32 MiB")
	}
	parent, name, err := openAuditParent(path)
	if err != nil {
		return err
	}
	defer parent.Close()
	temp := ".alva-bench-" + rand.Text()
	file, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot stage bench report in selected directory")
	}
	defer parent.Remove(temp)
	_, writeErr := file.Write(append(data, '\n'))
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return errors.New("cannot finish writing bench report")
	}
	if err := parent.Link(temp, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("bench report path already exists: %w", os.ErrExist)
		}
		return errors.New("cannot publish bench report at selected path")
	}
	return nil
}

// LoadBenchReport loads one explicit regular BenchReport JSON file up to 32 MiB.
func LoadBenchReport(path string) (BenchReport, error) {
	parent, name, err := openAuditParent(path)
	if err != nil {
		return BenchReport{}, err
	}
	defer parent.Close()
	info, err := parent.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxAuditReportBytes {
		return BenchReport{}, errors.New("select a regular bench report file of at most 32 MiB")
	}
	file, err := parent.Open(name)
	if err != nil {
		return BenchReport{}, errors.New("cannot open bench report file")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxAuditReportBytes+1))
	if err != nil || len(data) > maxAuditReportBytes {
		return BenchReport{}, errors.New("cannot read bench report within 32 MiB limit")
	}
	var report BenchReport
	if err := json.Unmarshal(data, &report); err != nil {
		return BenchReport{}, errors.New("invalid bench report JSON")
	}
	if report.Version != benchReportVersion || report.Kind != benchReportKind {
		return BenchReport{}, errors.New("version 1 agent-bench report required")
	}
	return report, nil
}
