package developer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/platform/system/secretinput"
	"github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

func runBenchCLI(ctx context.Context, args []string, input io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("alva developer bench", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configFile := flags.String("config", "", "explicit versioned route JSON; default is a cold plan")
	routeID := flags.String("route", "", "route ID from --config when multiple routes are defined (defaults to first)")
	tasksArg := flags.String("tasks", "", "comma-separated task IDs (e.g. T06,durable-job-queue,hard-expr-eval,hard-line-diff,spread-plate or focus)")
	fixturesDir := flags.String("fixtures", "", "explicit pi_bench fixtures directory (required for non-T06 tasks)")
	systemPromptFile := flags.String("system-prompt-file", "", "optional UTF-8 file (up to 8 KiB) with additional system instructions for each trial")
	execute := flags.Bool("run", false, "explicitly call configured model; may incur inference charges")
	secrets := flags.Bool("secrets-stdin", false, "read {route_id: api_key} from bounded pipe/regular stdin; never env or argv")
	graderDocker := flags.Bool("grader-docker", false, "run network-disabled Docker container verifier for external tasks")
	sandboxDocker := flags.Bool("sandbox-docker", false, "attach a per-task network-disabled Docker execute_shell tool for running tests/commands")
	repeats := flags.Int("repeats", 1, "trials per task, 1..10")
	maxCalls := flags.Int("max-calls", 120, "maximum model requests per task trial, 1..500")
	perCallTimeout := flags.Duration("per-call-timeout", 2*time.Minute, "context deadline per model request, at most 10m")
	taskTimeout := flags.Duration("task-timeout", 15*time.Minute, "context deadline per task trial, at most 60m")
	graderTimeout := flags.Duration("grader-timeout", 2*time.Minute, "context deadline per container verifier run, at most 10m")
	contextWindow := flags.Int("context-window", DefaultContextWindow, "model context window in tokens for Magpie-compatible scoring")
	maxOutputTokens := flags.Uint("max-output-tokens", 0, "optional output token cap (0 omits max_tokens on OpenAI/Gemini routes)")
	outFile := flags.String("out", "", "optional new JSON file path to save the white-box BenchReport")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return errors.New("invalid bench flags")
	}
	if len(args) == 0 {
		flags.PrintDefaults()
		return nil
	}
	if flags.NArg() != 0 || *configFile == "" || *tasksArg == "" {
		return errors.New("explicit --config and --tasks are required")
	}
	if *secrets && !*execute {
		return errors.New("--secrets-stdin is only used with --run")
	}
	if *repeats < 1 || *repeats > 10 {
		return errors.New("--repeats must be 1..10")
	}
	if *maxCalls < 1 || *maxCalls > 500 {
		return errors.New("--max-calls must be 1..500")
	}
	if *perCallTimeout <= 0 || *perCallTimeout > 10*time.Minute {
		return errors.New("--per-call-timeout must be positive and at most 10m")
	}
	if *taskTimeout <= 0 || *taskTimeout > 60*time.Minute {
		return errors.New("--task-timeout must be positive and at most 60m")
	}
	if *graderTimeout <= 0 || *graderTimeout > 10*time.Minute {
		return errors.New("--grader-timeout must be positive and at most 10m")
	}
	if *contextWindow <= 0 {
		return errors.New("--context-window must be positive")
	}
	if *maxOutputTokens > 131072 {
		return errors.New("--max-output-tokens exceeds 131072")
	}

	systemPrompt, err := readBenchSystemPrompt(*systemPromptFile)
	if err != nil {
		return err
	}
	cfg, err := readConfiguration(*configFile)
	if err != nil {
		return err
	}
	selected, err := selectBenchRoute(cfg.Routes, *routeID)
	if err != nil {
		return err
	}
	taskIDs := splitCSV(*tasksArg)
	specs, err := LoadBenchTasks(taskIDs, *fixturesDir)
	if err != nil {
		return err
	}

	// Validate route configuration upfront without sending requests.
	if _, err := provider.Build(selected.Protocol, provider.Config{
		Endpoint:        selected.Endpoint,
		Model:           selected.Model,
		MaxOutputTokens: int(*maxOutputTokens),
	}); err != nil {
		return errors.New("invalid explicit provider route; no requests sent")
	}

	apiKey := ""
	if *execute && *secrets {
		data, err := secretinput.Read(ctx, input, 64<<10)
		if err != nil {
			return err
		}
		if strictjson.Validate(data) != nil {
			return errors.New("invalid credential object")
		}
		var raw map[string]json.RawMessage
		if json.Unmarshal(data, &raw) != nil || raw == nil {
			return errors.New("credential object must map route IDs to strings")
		}
		if value, ok := raw[selected.ID]; ok {
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &apiKey) != nil {
				return errors.New("credential value must be a string")
			}
		}
	}

	factory := func(sessionID string) (abi.LanguageModel, error) {
		return provider.Build(selected.Protocol, provider.Config{
			Endpoint:        selected.Endpoint,
			Model:           selected.Model,
			APIKey:          apiKey,
			MaxOutputTokens: int(*maxOutputTokens),
			Headers:         map[string]string{"X-Session-ID": sessionID},
		})
	}

	suiteCfg := BenchSuiteConfig{
		Tasks:           specs,
		SystemPrompt:    systemPrompt,
		Model:           selected.Model,
		Protocol:        string(selected.Protocol),
		Arm:             "alva",
		Repeats:         *repeats,
		MaxCallsPerTask: *maxCalls,
		MaxOutputTokens: uint32(*maxOutputTokens),
		PerCallTimeout:  *perCallTimeout,
		TaskTimeout:     *taskTimeout,
		ContextWindow:   *contextWindow,
		GraderDocker:    *graderDocker,
		SandboxDocker:   *sandboxDocker,
		GraderTimeout:   *graderTimeout,
		Execute:         *execute,
		Progress: func(taskID string, trial int, status, detail string) {
			if detail != "" {
				fmt.Fprintf(stderr, "[bench] %s trial=%d status=%s %s\n", taskID, trial, status, detail)
			} else {
				fmt.Fprintf(stderr, "[bench] %s trial=%d status=%s\n", taskID, trial, status)
			}
		},
	}

	report, runErr := RunBenchSuite(ctx, suiteCfg, factory)
	if *outFile != "" {
		if err := SaveBenchReport(*outFile, report); err != nil {
			return errors.Join(runErr, err)
		}
		fmt.Fprintf(stderr, "[bench] saved white-box report: %s (passed=%d/%d score=%d/100 128k=%d/100)\n",
			*outFile, report.Summary.Passed, report.Summary.TotalTasks, report.Summary.Scorecard.Score, report.Summary.Scorecard.Score128K)
	}
	if *outFile == "" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return errors.Join(runErr, err)
		}
	}
	return runErr
}

func readBenchSystemPrompt(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBenchSystemPromptBytes {
		return "", errors.New("--system-prompt-file requires a regular file of at most 8 KiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open bench system prompt: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBenchSystemPromptBytes+1))
	if err != nil {
		return "", fmt.Errorf("read bench system prompt: %w", err)
	}
	return string(data), nil
}

func runBenchImportCLI(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("alva developer bench-import", flag.ContinueOnError)
	flags.SetOutput(stderr)
	piBenchDir := flags.String("pi-bench-dir", "", "explicit pi_bench output directory containing <task>/<trial>/<arm>/result.json")
	fixturesDir := flags.String("fixtures", "", "optional explicit fixtures directory to attach prompt.md")
	contextWindow := flags.Int("context-window", DefaultContextWindow, "context window in tokens for Magpie-compatible scoring")
	outFile := flags.String("out", "", "optional new JSON file path to save the imported BenchReport")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return errors.New("invalid bench-import flags")
	}
	if len(args) == 0 {
		flags.PrintDefaults()
		return nil
	}
	if flags.NArg() != 0 || *piBenchDir == "" {
		return errors.New("explicit --pi-bench-dir is required")
	}
	report, err := ImportPiBenchDir(*piBenchDir, *fixturesDir, *contextWindow)
	if err != nil {
		return err
	}
	if *outFile != "" {
		if err := SaveBenchReport(*outFile, report); err != nil {
			return err
		}
		fmt.Fprintf(stderr, "[bench-import] saved %s (%d tasks, score=%d/100)\n", *outFile, len(report.Tasks), report.Summary.Scorecard.Score)
		return nil
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func selectBenchRoute(routes []route, id string) (route, error) {
	if len(routes) == 0 {
		return route{}, errors.New("at least one route required in config")
	}
	if id == "" {
		return routes[0], nil
	}
	for _, r := range routes {
		if r.ID == id {
			return r, nil
		}
	}
	return route{}, fmt.Errorf("route %q not found in config", id)
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
