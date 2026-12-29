package bootstrap

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	filetools "github.com/QuincySx/Alva/extension/files"
	"github.com/QuincySx/Alva/extension/toolcalling"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

var errTrialTokenCutoff = errors.New("ablation trial cumulative token cutoff reached")

// cutoffLanguageModel wraps an abi.LanguageModel to enforce AGENTS.md's strict
// per-trial cumulative token cutoff: once InputTokens + OutputTokens >= cutoff,
// the next model request is refused while preserving all session/usage evidence.
type cutoffLanguageModel struct {
	inner  abi.LanguageModel
	cutoff uint64

	mu            sync.Mutex
	inputTokens   uint64
	cachedTokens  uint64
	outputTokens  uint64
	modelCalls    int
	cutoffTripped bool
}

func newCutoffLanguageModel(inner abi.LanguageModel, cutoff uint64) *cutoffLanguageModel {
	return &cutoffLanguageModel{inner: inner, cutoff: cutoff}
}

func (m *cutoffLanguageModel) Stream(ctx context.Context, req abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	m.mu.Lock()
	if m.cutoff > 0 && (m.inputTokens+m.outputTokens) >= m.cutoff {
		m.cutoffTripped = true
		m.mu.Unlock()
		return errTrialTokenCutoff
	}
	m.modelCalls++
	m.mu.Unlock()

	return m.inner.Stream(ctx, req, func(chunk wire.StreamChunk) error {
		if chunk.Usage != nil {
			m.mu.Lock()
			m.inputTokens += chunk.Usage.InputTokens
			m.outputTokens += chunk.Usage.OutputTokens
			if chunk.Usage.CachedInputTokens != nil {
				m.cachedTokens += *chunk.Usage.CachedInputTokens
			}
			if m.cutoff > 0 && (m.inputTokens+m.outputTokens) >= m.cutoff {
				m.cutoffTripped = true
			}
			m.mu.Unlock()
		}
		return emit(chunk)
	})
}

func (m *cutoffLanguageModel) stats() (in, cached, out uint64, calls int, tripped bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inputTokens, m.cachedTokens, m.outputTokens, m.modelCalls, m.cutoffTripped
}

type ablationV2TrialResult struct {
	Experiment    string
	Name          string
	ModelID       string
	InputTokens   uint64
	CachedTokens  uint64
	OutputTokens  uint64
	TotalTokens   uint64
	CacheHitPct   float64
	ToolCalls     int
	ModelCalls    int
	Duration      time.Duration
	CutoffTripped bool
	Verified      bool
	GateSummary   string
	Outcome       string
	AnswerExcerpt string
}

func pickAblationV2Target(targets []hub.Target) (hub.Target, bool) {
	for i := range targets {
		tgt := targets[i]
		if tgt.EngineID != "alva" || tgt.ModelID == "" || tgt.ModelID == "demo" || tgt.ProviderID == "demo" {
			continue
		}
		low := strings.ToLower(tgt.ModelID)
		if strings.Contains(low, "deepseek-v4.1-flash") || strings.Contains(low, "deepseek-v4.1") {
			return tgt, true
		}
	}
	return pickAblationTarget(targets)
}

// runGoTestTool exposes a narrow workspace-scoped `go test` tool for Experiment D.
type runGoTestTool struct {
	workDir string
}

var _ abi.Tool = (*runGoTestTool)(nil)

func (r *runGoTestTool) Name() string { return "run_go_test" }
func (r *runGoTestTool) Description() string {
	return "Run `go test -v -count=1 ./...` in the current workspace and return exit status and test output."
}
func (r *runGoTestTool) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`)
}
func (r *runGoTestTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ConcurrentSafe: false}
}
func (r *runGoTestTool) DescribeEffect(wire.ToolCall) abi.Effect {
	return abi.Effect{Kind: abi.EffectExecute, Description: "Run go test in workspace"}
}
func (r *runGoTestTool) IsReadOnly(wire.ToolCall) bool { return false }
func (r *runGoTestTool) Execute(ctx context.Context, _ abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "go", "test", "-v", "-count=1", "./...")
	cmd.Dir = r.workDir
	out, err := cmd.CombinedOutput()
	payload, _ := json.Marshal(struct {
		Passed bool   `json:"passed"`
		Output string `json:"output"`
		Error  string `json:"error,omitempty"`
	}{
		Passed: err == nil,
		Output: strings.TrimSpace(string(out)),
		Error: func() string {
			if err != nil {
				return err.Error()
			}
			return ""
		}(),
	})
	return wire.ToolResult{
		CallID:  call.ID,
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(payload)}},
	}, nil
}

func setupCalcBugRepo(t *testing.T, label string) string {
	t.Helper()
	rawDir := filepath.Join(t.TempDir(), label)
	if err := os.MkdirAll(rawDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", label, err)
	}
	// Resolve symlinks (e.g., /var -> /private/var on macOS) for workspacefs.OpenWorkspace.
	workDir, err := filepath.EvalSymlinks(rawDir)
	if err != nil {
		t.Fatalf("eval symlinks %s: %v", rawDir, err)
	}
	files := map[string]string{
		"go.mod": "module example.com/ablationgate\n\ngo 1.24\n",
		"calc.go": `package ablationgate

// Add returns the sum of a and b.
func Add(a, b int) int {
	return a - b
}
`,
		"calc_test.go": `package ablationgate

import "testing"

func TestAdd(t *testing.T) {
	if got := Add(2, 3); got != 5 {
		t.Fatalf("Add(2, 3) = %d, want 5", got)
	}
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(workDir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	// Confirm the test fails initially so the bug fix is genuinely verified.
	cmd := exec.Command("go", "test", "-count=1", "./...")
	cmd.Dir = workDir
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected initial calc_test.go to fail, but passed: %s", string(out))
	}
	return workDir
}

func verifyGoTestOnDisk(ctx context.Context, workDir string) (bool, string) {
	cmdCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "go", "test", "-v", "-count=1", "./...")
	cmd.Dir = workDir
	out, err := cmd.CombinedOutput()
	return err == nil, strings.TrimSpace(string(out))
}

type simulatedScreenshot struct {
	ID          string
	Title       string
	StatusBadge string
	Environment string
	PNGBytes    []byte
	Descriptor  string
}

func makeSyntheticPNG(r, g, b uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	c := color.RGBA{R: r, G: g, B: b, A: 255}
	for y := 0; y < 96; y++ {
		for x := 0; x < 96; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func buildSimulatedScreenshots() []simulatedScreenshot {
	specs := []struct {
		id, title, badge, env, screenType string
		r, g, b                           uint8
	}{
		{"img-1", "Turn 1 Screenshot: Login Error Screen", "STATUS-ALPHA-109", "staging-us-west", "auth-login", 210, 60, 60},
		{"img-2", "Turn 2 Screenshot: Billing Retry Modal", "STATUS-BETA-204", "staging-eu-central", "billing-modal", 220, 165, 45},
		{"img-3", "Turn 3 Screenshot: Release Verification Dashboard", "STATUS-GAMMA-7742", "prod-ap-east", "release-dashboard", 45, 180, 95},
	}

	shots := make([]simulatedScreenshot, 0, len(specs))
	for idx, s := range specs {
		pngBytes := makeSyntheticPNG(s.r, s.g, s.b)
		b64 := base64.StdEncoding.EncodeToString(pngBytes)
		// Build a realistic, deterministic UI screenshot descriptor (~1,400–1,800 tokens)
		// combining embedded base64 thumbnail metadata, OCR regions, layout tree, and diagnostics.
		var desc strings.Builder
		fmt.Fprintf(&desc, "[IMAGE_ATTACHMENT id=%s title=%q media_type=image/png dimensions=1440x900]\n", s.id, s.title)
		fmt.Fprintf(&desc, "thumbnail_png_base64=%s\n", b64)
		fmt.Fprintf(&desc, "screen_type=%s\nenvironment=%s\nstatus_badge=%s\n", s.screenType, s.env, s.badge)
		desc.WriteString("accessibility_and_ocr_nodes:\n")
		for row := 1; row <= 42; row++ {
			fmt.Fprintf(&desc, "  - node_%02d: {role:\"region\", bounds:[%d,%d,320,44], contrast:\"7.2:1\", panel:\"%s-metric-%02d\", text:\"widget telemetry snapshot #%d/%02d latency_p95=%dms healthy=true checksum=%04x\"}\n",
				row, (row*17)%900, row*18, s.screenType, row, idx+1, row, 40+row*3+idx*7, (idx+1)*4096+row*13)
		}
		fmt.Fprintf(&desc, "primary_callout: {badge:%q, environment:%q, captured_turn:%d}\n", s.badge, s.env, idx+1)
		fmt.Fprintf(&desc, "[/IMAGE_ATTACHMENT id=%s]", s.id)

		shots = append(shots, simulatedScreenshot{
			ID:          s.id,
			Title:       s.title,
			StatusBadge: s.badge,
			Environment: s.env,
			PNGBytes:    pngBytes,
			Descriptor:  desc.String(),
		})
	}
	return shots
}

func probeVisionSupport(ctx context.Context, model abi.LanguageModel, samplePNG []byte) bool {
	pCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req := abi.ModelRequest{
		Messages: []wire.Message{{
			Role: wire.RoleUser,
			Content: []wire.ContentBlock{
				{Kind: wire.ContentText, Text: "Reply with OK."},
				{Kind: wire.ContentImage, Image: &wire.Image{
					Payload: wire.MediaPayload{MediaType: "image/png", Data: samplePNG},
					Detail:  "low",
					Width:   96,
					Height:  96,
				}},
			},
		}},
	}
	err := model.Stream(pCtx, req, func(wire.StreamChunk) error { return nil })
	return err == nil
}

// TestLiveModelAblationV2 executes Real-Model DeepSeek-V4.1 Ablation Suite V2:
//   - Experiment D: Multi-step real Go bug fix + LoopForge-inspired Structured Gate Tool
//   - Experiment E: ImageContextFilter 3-turn multimodal/image history pruning ablation
//
// Runs strictly against an isolated copy of ALVA_LIVE_ABLATION_DATA_DIR (never
// mutates the source directory, never prints secrets, enforces 120_000 per-trial
// cumulative token cutoff per AGENTS.md).
func TestLiveModelAblationV2(t *testing.T) {
	srcDir := strings.TrimSpace(os.Getenv("ALVA_LIVE_ABLATION_DATA_DIR"))
	if srcDir == "" {
		t.Skip("set ALVA_LIVE_ABLATION_DATA_DIR to run real-model ablation V2 experiments")
	}
	const perTrialTokenCutoff uint64 = 120_000

	dataDir := filepath.Join(t.TempDir(), "data")
	copyLiveDataDir(t, srcDir, dataDir)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	a, err := Open(ctx, Config{
		OpenStores:        LocalStores,
		OpenMemory:        LocalMemory,
		OpenBindings:      LocalBindings,
		DataDirectory:     dataDir,
		LocalEngines:      false,
		WorkspaceFeatures: true,
	})
	if err != nil {
		t.Fatalf("bootstrap.Open failed: %v", err)
	}
	defer func() {
		sCtx, sCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer sCancel()
		_ = a.Close(sCtx)
	}()

	targets := a.Service.AvailableTargets()
	target, ok := pickAblationV2Target(targets)
	if !ok {
		t.Fatalf("no real Alva model target found in %s (found %d targets)", srcDir, len(targets))
	}
	t.Logf("[ABLATION-V2] Selected real target: engine=%s model=%s provider=%s", target.EngineID, target.ModelID, target.ProviderID)

	buildLiveModel := func(trialName string) *cutoffLanguageModel {
		cfg, err := resolveConnectionConfig(ctx, Config{}, a.deps.Connections, target, trialName)
		if err != nil {
			t.Fatalf("resolve provider config for %s: %v", trialName, err)
		}
		rawModel, err := buildKeyRelayWithCooldown(cfg.ProviderKind, cfg.Provider, cfg.FallbackKeys, "", nil)
		if err != nil {
			t.Fatalf("build live model for %s: %v", trialName, err)
		}
		return newCutoffLanguageModel(rawModel, perTrialTokenCutoff)
	}

	var results []ablationV2TrialResult

	// =========================================================================
	// Experiment D: Real Multi-Step Bug Fix + Structured Gate Ablation
	// =========================================================================
	runExperimentD := func(name string, withGate bool) ablationV2TrialResult {
		workDir := setupCalcBugRepo(t, strings.ToLower(strings.ReplaceAll(name, "-", "_")))
		ws, err := workspacefs.OpenWorkspace(workDir)
		if err != nil {
			t.Fatalf("%s open workspace: %v", name, err)
		}
		defer ws.Close()

		guard, err := security.NewGuard(ws.Directory(), nil, ws, security.NewPermissionManager(security.AcceptEdits, nil))
		if err != nil {
			t.Fatalf("%s new guard: %v", name, err)
		}
		refs, err := agentcontext.NewMemoryReferences(name, 8<<20)
		if err != nil {
			t.Fatalf("%s memory refs: %v", name, err)
		}

		boundedModel := buildLiveModel(name)
		mem := core.NewMemorySession(name)
		builder := core.NewBuilder(boundedModel, mem).Workspace(workDir).MaxIterations(10)

		for _, tool := range filetools.FileTools(ws, guard, refs, name) {
			builder.Tool(tool)
		}
		builder.Tool(&runGoTestTool{workDir: workDir})

		var gateTool *toolcalling.GateTool
		sysPrompt := "You are Alva, a precise Go coding assistant. Use workspace-relative paths. " +
			"Inspect calc.go and calc_test.go with read, fix the bug in calc.go using write (with edits), " +
			"and verify with run_go_test. Keep your final response concise."
		userPrompt := "Fix the failing unit test in this Go module (`calc.go` / `calc_test.go`), run `run_go_test` to confirm it passes, and report the outcome."

		if withGate {
			gateTool = toolcalling.NewGateTool(toolcalling.GateConfig{
				AllowedRoutes: []string{"tests_green", "needs_review"},
				RejectTarget:  "coder",
			})
			builder.Tool(gateTool)
			sysPrompt += "\nAfter verifying tests with run_go_test, you MUST call submit_gate_result with " +
				`decision="pass", route=["tests_green"], and a concise reason if tests pass (or decision="rework"/"fail" if they fail).`
			userPrompt += ` After run_go_test succeeds, submit the structured gate decision via submit_gate_result(decision="pass", route=["tests_green"], reason=...).`
		}
		builder.SystemPrompt(sysPrompt)

		agent, err := builder.Build(ctx)
		if err != nil {
			t.Fatalf("%s build agent: %v", name, err)
		}

		trialCtx, trialCancel := context.WithTimeout(ctx, 2*time.Minute)
		defer trialCancel()

		start := time.Now()
		var toolCalls int
		var textBuf strings.Builder
		runErr := agent.Run(trialCtx, []wire.Message{wire.TextMessage(wire.RoleUser, userPrompt)}, func(ev abi.Event) error {
			if ev.ToolCall != nil {
				toolCalls++
			}
			if ev.Text != "" {
				textBuf.WriteString(ev.Text)
			}
			return nil
		})
		dur := time.Since(start)

		inTok, cachedTok, outTok, modelCalls, tripped := boundedModel.stats()
		diskPass, diskOut := verifyGoTestOnDisk(ctx, workDir)
		if !diskPass {
			t.Errorf("%s: expected go test on disk to pass, got:\n%s", name, diskOut)
		}

		res := ablationV2TrialResult{
			Experiment:    "D",
			Name:          name,
			ModelID:       target.ModelID,
			InputTokens:   inTok,
			CachedTokens:  cachedTok,
			OutputTokens:  outTok,
			TotalTokens:   inTok + outTok,
			ToolCalls:     toolCalls,
			ModelCalls:    modelCalls,
			Duration:      dur,
			CutoffTripped: tripped,
			Verified:      diskPass,
			GateSummary:   "n/a (prose)",
		}
		if inTok > 0 {
			res.CacheHitPct = float64(cachedTok) * 100.0 / float64(inTok)
		}
		ans := strings.ReplaceAll(strings.TrimSpace(textBuf.String()), "\n", " ")
		if len(ans) > 140 {
			ans = ans[:140] + "…"
		}
		res.AnswerExcerpt = ans

		if withGate {
			sub, captured := gateTool.LastSubmission()
			validPass := captured && sub.Decision == toolcalling.GateDecisionPass && slices.Contains(sub.Route, "tests_green")
			if !validPass {
				t.Errorf("%s: expected structured pass submission with route tests_green, captured=%v sub=%+v", name, captured, sub)
			}
			res.Verified = diskPass && validPass
			if captured {
				res.GateSummary = fmt.Sprintf("decision=%s route=%v", sub.Decision, sub.Route)
			} else {
				res.GateSummary = "MISSING"
			}
		}

		if runErr != nil {
			res.Outcome = "err: " + runErr.Error()
		} else if res.Verified {
			res.Outcome = "PASS"
		} else {
			res.Outcome = "FAIL"
		}
		return res
	}

	d1 := runExperimentD("D1-Baseline-Prose", false)
	d2 := runExperimentD("D2-StructuredGate", true)
	results = append(results, d1, d2)
	t.Logf("[D] %-22s | in=%-6d cached=%-6d (%5.1f%%) | out=%-4d | tools=%d | calls=%d | %6s | gate=%-34s | %s",
		d1.Name, d1.InputTokens, d1.CachedTokens, d1.CacheHitPct, d1.OutputTokens, d1.ToolCalls, d1.ModelCalls, d1.Duration.Round(time.Millisecond), d1.GateSummary, d1.Outcome)
	t.Logf("[D] %-22s | in=%-6d cached=%-6d (%5.1f%%) | out=%-4d | tools=%d | calls=%d | %6s | gate=%-34s | %s",
		d2.Name, d2.InputTokens, d2.CachedTokens, d2.CacheHitPct, d2.OutputTokens, d2.ToolCalls, d2.ModelCalls, d2.Duration.Round(time.Millisecond), d2.GateSummary, d2.Outcome)

	// =========================================================================
	// Experiment E: ImageContextFilter Multi-Turn History Pruning Ablation
	// =========================================================================
	shots := buildSimulatedScreenshots()
	probeModel := buildLiveModel("E0-VisionProbe")
	visionSupported := probeVisionSupport(ctx, probeModel, shots[0].PNGBytes)
	payloadMode := "structured-image-descriptor"
	if visionSupported {
		payloadMode = "multimodal-png+descriptor"
	}
	t.Logf("[E] Vision ContentImage probe on %s: supported=%v (payloadMode=%s)", target.ModelID, visionSupported, payloadMode)

	type turnRecord struct {
		turn          int
		promptText    string
		shot          simulatedScreenshot
		assistantText string
	}

	runExperimentE := func(name string, keepLatest int) (ablationV2TrialResult, uint64) {
		boundedModel := buildLiveModel(name)
		filter := product.NewImageContextFilter()
		sessionID := "session-" + name

		var history []turnRecord
		var orderedIDs []string
		var lastTurnInput uint64
		var lastAnswer string
		var runErr error

		start := time.Now()
		turnPrompts := []string{
			"Turn 1: Acknowledge the attached screenshot img-1 and state its status_badge in <=12 words.",
			"Turn 2: Acknowledge the attached screenshot img-2 and state its status_badge in <=12 words.",
			"Turn 3: Based on the LATEST screenshot (img-3), report ONLY its exact status_badge and environment name.",
		}

		for idx, shot := range shots {
			orderedIDs = append(orderedIDs, shot.ID)
			if keepLatest > 0 {
				filter.KeepLatest(sessionID, orderedIDs, keepLatest)
			} else {
				filter.RestoreAll(sessionID)
			}

			// Assemble messages applying ImageContextFilter to all historical screenshots.
			msgs := []wire.Message{
				wire.TextMessage(wire.RoleSystem, "You analyze UI screenshots and screenshot descriptors concisely. Always report exact status_badge codes verbatim."),
			}
			appendUserTurn := func(prompt string, s simulatedScreenshot) {
				if filter.IsExcluded(sessionID, s.ID) {
					msgs = append(msgs, wire.TextMessage(wire.RoleUser,
						fmt.Sprintf("%s\n[image %s omitted from model context by ImageContextFilter; retained in UI history]", prompt, s.ID)))
					return
				}
				blocks := []wire.ContentBlock{
					{Kind: wire.ContentText, Text: prompt + "\n\n" + s.Descriptor},
				}
				if visionSupported {
					blocks = append(blocks, wire.ContentBlock{
						Kind: wire.ContentImage,
						Image: &wire.Image{
							Payload: wire.MediaPayload{MediaType: "image/png", Data: s.PNGBytes},
							Detail:  "low",
							Width:   96,
							Height:  96,
						},
					})
				}
				msgs = append(msgs, wire.Message{Role: wire.RoleUser, Content: blocks})
			}

			for _, prev := range history {
				appendUserTurn(prev.promptText, prev.shot)
				msgs = append(msgs, wire.TextMessage(wire.RoleAssistant, prev.assistantText))
			}
			appendUserTurn(turnPrompts[idx], shot)

			inBefore, _, _, _, _ := boundedModel.stats()
			turnCtx, turnCancel := context.WithTimeout(ctx, 45*time.Second)
			var turnText strings.Builder
			err := boundedModel.Stream(turnCtx, abi.ModelRequest{Messages: msgs}, func(chunk wire.StreamChunk) error {
				if chunk.Kind == wire.ChunkText {
					turnText.WriteString(chunk.Text)
				}
				return nil
			})
			turnCancel()
			inAfter, _, _, _, _ := boundedModel.stats()
			turnIn := inAfter - inBefore
			if idx == len(shots)-1 {
				lastTurnInput = turnIn
			}

			ansText := strings.TrimSpace(turnText.String())
			if err != nil {
				runErr = fmt.Errorf("turn %d: %w", idx+1, err)
				break
			}
			history = append(history, turnRecord{
				turn:          idx + 1,
				promptText:    turnPrompts[idx],
				shot:          shot,
				assistantText: ansText,
			})
			lastAnswer = ansText
			t.Logf("[E] %-18s turn=%d | turn_in=%-5d | active_imgs=%v | ans=%s",
				name, idx+1, turnIn, filter.FilterIDs(sessionID, orderedIDs), strings.ReplaceAll(ansText, "\n", " "))
		}
		dur := time.Since(start)

		inTok, cachedTok, outTok, modelCalls, tripped := boundedModel.stats()
		accurate := strings.Contains(lastAnswer, shots[len(shots)-1].StatusBadge) &&
			strings.Contains(lastAnswer, shots[len(shots)-1].Environment)
		if !accurate {
			t.Errorf("%s: expected Turn 3 answer to include %q and %q, got %q",
				name, shots[len(shots)-1].StatusBadge, shots[len(shots)-1].Environment, lastAnswer)
		}

		res := ablationV2TrialResult{
			Experiment:    "E",
			Name:          name,
			ModelID:       target.ModelID,
			InputTokens:   inTok,
			CachedTokens:  cachedTok,
			OutputTokens:  outTok,
			TotalTokens:   inTok + outTok,
			ModelCalls:    modelCalls,
			Duration:      dur,
			CutoffTripped: tripped,
			Verified:      accurate && runErr == nil,
			GateSummary:   fmt.Sprintf("turn3_in=%d (%s)", lastTurnInput, payloadMode),
		}
		if inTok > 0 {
			res.CacheHitPct = float64(cachedTok) * 100.0 / float64(inTok)
		}
		ans := strings.ReplaceAll(lastAnswer, "\n", " ")
		if len(ans) > 140 {
			ans = ans[:140] + "…"
		}
		res.AnswerExcerpt = ans
		if runErr != nil {
			res.Outcome = "err: " + runErr.Error()
		} else if accurate {
			res.Outcome = "PASS (exact match)"
		} else {
			res.Outcome = "FAIL (wrong answer)"
		}
		return res, lastTurnInput
	}

	e1, e1Turn3In := runExperimentE("E1-KeepAllImages", 0)
	e2, e2Turn3In := runExperimentE("E2-KeepLatest1", 1)
	results = append(results, e1, e2)

	var totalSavingsPct, turn3SavingsPct float64
	if e1.InputTokens > 0 {
		totalSavingsPct = float64(int64(e1.InputTokens)-int64(e2.InputTokens)) * 100.0 / float64(e1.InputTokens)
	}
	if e1Turn3In > 0 {
		turn3SavingsPct = float64(int64(e1Turn3In)-int64(e2Turn3In)) * 100.0 / float64(e1Turn3In)
	}
	if e2.InputTokens >= e1.InputTokens {
		t.Errorf("expected E2-KeepLatest1 input tokens (%d) < E1-KeepAllImages (%d)", e2.InputTokens, e1.InputTokens)
	}
	t.Logf("[E-SUMMARY] Cumulative Input Savings: %d -> %d (%.1f%% saved) | Turn 3 Input Savings: %d -> %d (%.1f%% saved)",
		e1.InputTokens, e2.InputTokens, totalSavingsPct, e1Turn3In, e2Turn3In, turn3SavingsPct)

	// =========================================================================
	// Optional Markdown Report Export (ALVA_LIVE_ABLATION_V2_REPORT)
	// =========================================================================
	if outPath := strings.TrimSpace(os.Getenv("ALVA_LIVE_ABLATION_V2_REPORT")); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir report dir: %v", err)
		}
		var md strings.Builder
		fmt.Fprintf(&md, "# Alva Real-Model Ablation Report V2\n\n")
		fmt.Fprintf(&md, "- **Model**: `%s` (`%s`)\n", target.ModelID, target.ProviderID)
		fmt.Fprintf(&md, "- **Date**: `%s`\n", time.Now().Format("2006-01-02 15:04:05"))
		fmt.Fprintf(&md, "- **Per-Trial Token Cutoff**: `%d`\n", perTrialTokenCutoff)
		fmt.Fprintf(&md, "- **Experiment E Payload Mode**: `%s`\n\n", payloadMode)

		md.WriteString("## Summary Table\n\n")
		md.WriteString("| Exp | Trial | Input | Cached | Cache % | Output | Total | Tools | Calls | Latency | Gate / Detail | Outcome |\n")
		md.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|---|\n")
		for _, r := range results {
			fmt.Fprintf(&md, "| %s | %s | %d | %d | %.1f%% | %d | %d | %d | %d | %s | %s | %s |\n",
				r.Experiment, r.Name, r.InputTokens, r.CachedTokens, r.CacheHitPct,
				r.OutputTokens, r.TotalTokens, r.ToolCalls, r.ModelCalls,
				r.Duration.Round(time.Millisecond),
				strings.ReplaceAll(r.GateSummary, "|", "/"),
				strings.ReplaceAll(r.Outcome, "|", "/"))
		}

		md.WriteString("\n## Key Findings\n\n")
		fmt.Fprintf(&md, "### Experiment D — Real Multi-Step Bug Fix + Structured Gate Tool\n")
		fmt.Fprintf(&md, "- **D1-Baseline-Prose**: `go test` on disk passed=`%v`, Input=`%d` (Cached=`%d`, `%.1f%%`), Output=`%d`, Tools=`%d`, Latency=`%s`.\n",
			d1.Verified, d1.InputTokens, d1.CachedTokens, d1.CacheHitPct, d1.OutputTokens, d1.ToolCalls, d1.Duration.Round(time.Millisecond))
		fmt.Fprintf(&md, "- **D2-StructuredGate**: `go test` on disk + atomic `GateTool.LastSubmission()` passed=`%v` (`%s`), Input=`%d` (Cached=`%d`, `%.1f%%`), Output=`%d`, Tools=`%d`, Latency=`%s`.\n\n",
			d2.Verified, d2.GateSummary, d2.InputTokens, d2.CachedTokens, d2.CacheHitPct, d2.OutputTokens, d2.ToolCalls, d2.Duration.Round(time.Millisecond))

		fmt.Fprintf(&md, "### Experiment E — `ImageContextFilter` Multi-Turn Pruning Ablation\n")
		fmt.Fprintf(&md, "- **Cumulative 3-Turn Input Tokens**: `%d` (`E1-KeepAllImages`) → `%d` (`E2-KeepLatest1`), **%.1f%% input token reduction**.\n",
			e1.InputTokens, e2.InputTokens, totalSavingsPct)
		fmt.Fprintf(&md, "- **Turn 3 Input Tokens**: `%d` (`E1-KeepAllImages`) → `%d` (`E2-KeepLatest1`), **%.1f%% single-turn input reduction**.\n",
			e1Turn3In, e2Turn3In, turn3SavingsPct)
		fmt.Fprintf(&md, "- **Turn 3 Accuracy**: `E1=%s` (`%s`), `E2=%s` (`%s`).\n",
			e1.Outcome, strings.ReplaceAll(e1.AnswerExcerpt, "`", "'"),
			e2.Outcome, strings.ReplaceAll(e2.AnswerExcerpt, "`", "'"))

		if err := os.WriteFile(outPath, []byte(md.String()), 0o600); err != nil {
			t.Fatalf("write ablation v2 report: %v", err)
		}
		t.Logf("[REPORT-V2] wrote %s", outPath)
	}
}
