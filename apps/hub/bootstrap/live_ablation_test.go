package bootstrap

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/toolcalling"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type ablationTrialResult struct {
	Name          string
	ModeID        string
	ModelID       string
	InputTokens   uint64
	CachedTokens  uint64
	OutputTokens  uint64
	TotalTokens   uint64
	CacheHitPct   float64
	ToolCalls     int
	Duration      time.Duration
	Outcome       string
	CutoffTripped bool
	AnswerExcerpt string
}

func copyLiveDataDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		base := filepath.Base(path)
		if strings.HasSuffix(base, ".lock") || strings.HasSuffix(base, "-wal") || strings.HasSuffix(base, "-shm") {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(out, in)
		closeErr := out.Close()
		if cpErr != nil {
			return cpErr
		}
		return closeErr
	})
	if err != nil {
		t.Fatalf("copy live data dir: %v", err)
	}
}

func pickAblationTarget(targets []hub.Target) (hub.Target, bool) {
	// Prefer a configured Alva native DeepSeek model if available; otherwise any non-demo Alva target.
	var fallback *hub.Target
	for i := range targets {
		tgt := targets[i]
		if tgt.EngineID != "alva" || tgt.ModelID == "" || tgt.ModelID == "demo" || tgt.ProviderID == "demo" {
			continue
		}
		if fallback == nil {
			c := tgt
			fallback = &c
		}
		low := strings.ToLower(tgt.ModelID + " " + tgt.ProviderID + " " + tgt.AccountSource)
		if strings.Contains(low, "deepseek") {
			return tgt, true
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return hub.Target{}, false
}

// runBoundedEngineTurn runs one engine turn with a strict per-trial cumulative
// token cutoff per AGENTS.md (refusing further turns and cancelling cleanly if tripped).
func runBoundedEngineTurn(
	t *testing.T,
	ctx context.Context,
	d engine.Descriptor,
	req engine.Request,
	tokenCutoff uint64,
) ablationTrialResult {
	t.Helper()
	turnCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	start := time.Now()
	var res ablationTrialResult
	res.ModelID = req.Model
	var textBuf strings.Builder
	var mu sync.Mutex

	err := d.Runtime.Execute(turnCtx, req, func(ev engine.Event) error {
		mu.Lock()
		defer mu.Unlock()
		switch ev.Kind {
		case engine.MessageDelta, engine.Message:
			if ev.Phase == "" || ev.Phase == engine.MessageFinalAnswer {
				textBuf.WriteString(ev.Text)
			}
		case engine.ToolStart:
			res.ToolCalls++
		case engine.Completed:
			res.Outcome = string(ev.Outcome)
			if ev.Usage != nil {
				res.InputTokens += ev.Usage.InputTokens
				res.OutputTokens += ev.Usage.OutputTokens
				if ev.Usage.CachedInputTokens != nil {
					res.CachedTokens += *ev.Usage.CachedInputTokens
				}
				res.TotalTokens = res.InputTokens + res.OutputTokens
				if tokenCutoff > 0 && res.TotalTokens >= tokenCutoff {
					res.CutoffTripped = true
					cancel()
				}
			}
		case engine.Error:
			if res.Outcome == "" {
				res.Outcome = "error: " + ev.Text
			}
		}
		return nil
	})
	res.Duration = time.Since(start)
	if err != nil && res.Outcome == "" {
		res.Outcome = "err: " + err.Error()
	}
	if res.InputTokens > 0 {
		res.CacheHitPct = float64(res.CachedTokens) * 100.0 / float64(res.InputTokens)
	}
	ans := strings.TrimSpace(textBuf.String())
	if len(ans) > 140 {
		ans = ans[:140] + "…"
	}
	res.AnswerExcerpt = strings.ReplaceAll(ans, "\n", " ")
	return res
}

// TestLiveModelAblationSuite executes real-model ablation experiments against
// an isolated copy of ALVA_LIVE_ABLATION_DATA_DIR (never mutating the source
// directory, never printing credentials, and enforcing per-trial token cutoffs).
func TestLiveModelAblationSuite(t *testing.T) {
	srcDir := strings.TrimSpace(os.Getenv("ALVA_LIVE_ABLATION_DATA_DIR"))
	if srcDir == "" {
		t.Skip("set ALVA_LIVE_ABLATION_DATA_DIR to run real-model ablation experiments")
	}
	const perTrialTokenCutoff uint64 = 120_000

	dataDir := filepath.Join(t.TempDir(), "data")
	copyLiveDataDir(t, srcDir, dataDir)

	// Prepare a clean mini Go workspace for reproducible tool-use & mode tests.
	workDir := filepath.Join(t.TempDir(), "mini-repo")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(workDir, "go.mod"), []byte("module example.com/ablationdemo\n\ngo 1.24\n"), 0o644)
	_ = os.WriteFile(filepath.Join(workDir, "calc.go"), []byte("package ablationdemo\n\n// Add returns a + b (currently buggy: subtracts).\nfunc Add(a, b int) int { return a - b }\n"), 0o644)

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
	target, ok := pickAblationTarget(targets)
	if !ok {
		t.Fatalf("no real Alva model target found in %s (found %d targets)", srcDir, len(targets))
	}
	t.Logf("[ABLATION] Selected real target: engine=%s model=%s provider=%s", target.EngineID, target.ModelID, target.ProviderID)

	d, ok := a.Runtime.Descriptor("alva")
	if !ok {
		t.Fatal("missing alva engine descriptor")
	}

	modesDir := filepath.Join(dataDir, "modes")
	modeSvc, err := product.NewModeService(modesDir)
	if err != nil {
		t.Fatal(err)
	}
	// Seed a custom read-only mode & MEMORY.md rule to verify prompt recall & tool pruning.
	roMode, err := modeSvc.CloneFromTemplate(hub.ModeIDAssistant, "readonly-review", "只读审阅")
	if err != nil {
		t.Fatal(err)
	}
	roMode.AI.CapabilityPacks = []string{hub.CapabilityPackFilesReadOnly, hub.CapabilityPackMemory}
	if _, err := modeSvc.Save(roMode); err != nil {
		t.Fatal(err)
	}
	memIdx, err := product.OpenWorkspaceMemoryIndex(modesDir, workDir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = memIdx.Upsert("global", product.MemoryEntry{
		ID:      "proj-codename",
		Scope:   product.MemoryScopeProject,
		Title:   "项目代号",
		Summary: "本项目内部代号为 ALVA-ORION-9，回答里问到代号必须准确报出。",
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var report []ablationTrialResult

	// -----------------------------------------------------------------------
	// Experiment A: Mode Toolset Pruning Ablation (coding vs assistant vs readonly-review)
	// -----------------------------------------------------------------------
	modePrompt := "请直接回答两个问题（不要跑复杂命令，两句话内）：1）本项目在 MEMORY.md 里的内部代号是什么？2）当前工作区 go.mod 里的 module 名是什么？"
	for _, tc := range []struct {
		name   string
		modeID string
	}{
		{"A1-Coding-FullTools", hub.ModeIDCoding},
		{"A2-Assistant-PrunedTools", hub.ModeIDAssistant},
		{"A3-CustomReadOnly-Minimal", "readonly-review"},
	} {
		sess, err := a.Service.Create(ctx, tc.name, workDir)
		if err != nil {
			t.Fatal(err)
		}
		if err := modeSvc.BindSession(sess.ID, tc.modeID); err != nil {
			t.Fatal(err)
		}
		res := runBoundedEngineTurn(t, ctx, d, engine.Request{
			OwnerID:         sess.ID,
			Workspace:       workDir,
			Model:           target.ModelID,
			Provider:        target.ProviderID,
			AccountSource:   target.AccountSource,
			BillingRoute:    target.BillingRoute,
			Prompt:          modePrompt,
			MaxTurns:        4,
			RetainWorkspace: func() (func(), error) { return func() {}, nil },
		}, perTrialTokenCutoff)
		res.Name = tc.name
		res.ModeID = tc.modeID
		report = append(report, res)
		t.Logf("[A] %-28s | in=%-6d cached=%-6d (%5.1f%%) | out=%-4d | tools=%d | %6s | %s | %s",
			res.Name, res.InputTokens, res.CachedTokens, res.CacheHitPct, res.OutputTokens, res.ToolCalls, res.Duration.Round(time.Millisecond), res.Outcome, res.AnswerExcerpt)
	}

	// -----------------------------------------------------------------------
	// Experiment B: Prefix Cache Stability (Frozen Stable Prefix vs Volatile Mutating Prefix)
	// -----------------------------------------------------------------------
	// Stable 3-turn session
	stableSess, err := a.Service.Create(ctx, "B1-StablePrefix", workDir)
	if err != nil {
		t.Fatal(err)
	}
	_ = modeSvc.BindSession(stableSess.ID, hub.ModeIDAssistant)
	stableSys := "你是精准的 Go 代码架构顾问。回答控制在 20 字以内。背景约束：" + strings.Repeat("保持前缀稳定以命中 KV 缓存。", 60)
	for turn := 1; turn <= 3; turn++ {
		res := runBoundedEngineTurn(t, ctx, d, engine.Request{
			OwnerID:         stableSess.ID,
			Workspace:       workDir,
			Model:           target.ModelID,
			Provider:        target.ProviderID,
			AccountSource:   target.AccountSource,
			BillingRoute:    target.BillingRoute,
			SystemPrompt:    stableSys,
			Prompt:          fmt.Sprintf("第 %d 轮：请用一句话回复收到，并报出数字 %d。", turn, turn*10),
			MaxTurns:        1,
			RetainWorkspace: func() (func(), error) { return func() {}, nil },
		}, perTrialTokenCutoff)
		res.Name = fmt.Sprintf("B1-StablePrefix-Turn%d", turn)
		res.ModeID = hub.ModeIDAssistant
		report = append(report, res)
		t.Logf("[B-Stable]   %-24s | in=%-6d cached=%-6d (%5.1f%%) | out=%-4d | %6s | %s",
			res.Name, res.InputTokens, res.CachedTokens, res.CacheHitPct, res.OutputTokens, res.Duration.Round(time.Millisecond), res.AnswerExcerpt)
	}

	// Volatile 2-turn control (mutating timestamp at start of SystemPrompt busts prefix cache)
	volatileSess, err := a.Service.Create(ctx, "B2-VolatilePrefix", workDir)
	if err != nil {
		t.Fatal(err)
	}
	_ = modeSvc.BindSession(volatileSess.ID, hub.ModeIDAssistant)
	for turn := 1; turn <= 2; turn++ {
		volatileSys := fmt.Sprintf("[ts=%d-nonce=%d] ", time.Now().UnixNano(), turn) + stableSys
		res := runBoundedEngineTurn(t, ctx, d, engine.Request{
			OwnerID:         volatileSess.ID,
			Workspace:       workDir,
			Model:           target.ModelID,
			Provider:        target.ProviderID,
			AccountSource:   target.AccountSource,
			BillingRoute:    target.BillingRoute,
			SystemPrompt:    volatileSys,
			Prompt:          fmt.Sprintf("第 %d 轮：请用一句话回复收到，并报出数字 %d。", turn, turn*10),
			MaxTurns:        1,
			RetainWorkspace: func() (func(), error) { return func() {}, nil },
		}, perTrialTokenCutoff)
		res.Name = fmt.Sprintf("B2-VolatilePrefix-Turn%d", turn)
		res.ModeID = hub.ModeIDAssistant
		report = append(report, res)
		t.Logf("[B-Volatile] %-24s | in=%-6d cached=%-6d (%5.1f%%) | out=%-4d | %6s | %s",
			res.Name, res.InputTokens, res.CachedTokens, res.CacheHitPct, res.OutputTokens, res.Duration.Round(time.Millisecond), res.AnswerExcerpt)
	}

	// -----------------------------------------------------------------------
	// Experiment C: TwoStageCatalog (2 meta-tools vs 32 direct tools) Real Model Call
	// -----------------------------------------------------------------------
	runCatalogAblation := func(name string, twoStage bool) ablationTrialResult {
		cat := toolcalling.NewTwoStageCatalog()
		cat.RegisterRule("github-pr", "Always pass integer pr_number when querying pull request checks.")
		invokedTarget := false
		for i := 1; i <= 32; i++ {
			category := "workspace"
			if i > 16 {
				category = "github"
			}
			toolName := fmt.Sprintf("svc_%s_op_%02d", category, i)
			desc := fmt.Sprintf("Perform operation %02d in %s domain with structured parameters and audit logging.", i, category)
			if i == 25 {
				toolName = "github_get_pr_checks"
				desc = "Return CI check status for a pull request number."
			}
			tn := toolName
			_ = cat.RegisterTool(toolcalling.CatalogToolEntry{
				Name:        tn,
				Category:    category,
				Description: desc,
				RuleKeys:    []string{"github-pr"},
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"pr_number": map[string]any{"type": "integer", "description": "Pull request number"},
						"repo":      map[string]any{"type": "string", "description": "Repository slug"},
					},
					"required": []string{"pr_number"},
				},
				Handler: func(_ context.Context, _ map[string]any) (any, error) {
					if tn == "github_get_pr_checks" {
						invokedTarget = true
						return map[string]any{"pr": 42, "checks": "all_passed", "total": 18}, nil
					}
					return map[string]any{"ok": true}, nil
				},
			})
		}

		cfg, err := resolveConnectionConfig(ctx, Config{}, a.deps.Connections, target, name)
		if err != nil {
			t.Fatalf("resolve provider config: %v", err)
		}
		model, err := buildKeyRelayWithCooldown(cfg.ProviderKind, cfg.Provider, cfg.FallbackKeys, "", nil)
		if err != nil {
			t.Fatalf("build live model: %v", err)
		}

		start := time.Now()
		var res ablationTrialResult
		res.Name = name
		res.ModelID = target.ModelID

		mem := core.NewMemorySession(name)
		b := core.NewBuilder(model, mem).MaxIterations(6)
		if twoStage {
			b.SystemPrompt("You have a two-stage tool catalog. Call list_tools first to discover tools, then call_tool to execute. Answer concisely.")
			for _, tool := range cat.MetaTools() {
				b.Tool(tool)
			}
		} else {
			b.SystemPrompt("Use the appropriate tool to answer the user concisely.")
			for _, tool := range cat.DirectTools() {
				b.Tool(tool)
			}
		}
		agent, err := b.Build(ctx)
		if err != nil {
			t.Fatalf("build agent %s: %v", name, err)
		}
		var textBuf strings.Builder
		runErr := agent.Run(ctx, []wire.Message{wire.TextMessage(wire.RoleUser, "请帮我查一下 PR #42 的 CI 检查结果，只用一句话告诉我通过了几项。")}, func(ev abi.Event) error {
			if ev.ToolCall != nil {
				res.ToolCalls++
			}
			if ev.Message != nil && ev.Message.Role == wire.RoleAssistant {
				for _, blk := range ev.Message.Content {
					if blk.Kind == wire.ContentText {
						textBuf.WriteString(blk.Text)
					}
				}
			}
			if ev.Text != "" {
				textBuf.WriteString(ev.Text)
			}
			if ev.Usage != nil {
				res.InputTokens += ev.Usage.InputTokens
				res.OutputTokens += ev.Usage.OutputTokens
				if ev.Usage.CachedInputTokens != nil {
					res.CachedTokens += *ev.Usage.CachedInputTokens
				}
			}
			return nil
		})
		res.Duration = time.Since(start)
		if runErr != nil {
			res.Outcome = "err: " + runErr.Error()
		} else {
			res.Outcome = fmt.Sprintf("ok(targetTool=%v)", invokedTarget)
			res.AnswerExcerpt = strings.ReplaceAll(strings.TrimSpace(textBuf.String()), "\n", " ")
			res.TotalTokens = res.InputTokens + res.OutputTokens
			if res.InputTokens > 0 {
				res.CacheHitPct = float64(res.CachedTokens) * 100.0 / float64(res.InputTokens)
			}
		}
		return res
	}

	c1 := runCatalogAblation("C1-Direct-32Tools", false)
	c2 := runCatalogAblation("C2-TwoStage-MetaTools", true)
	report = append(report, c1, c2)
	t.Logf("[C] %-24s | in=%-6d cached=%-6d (%5.1f%%) | out=%-4d | %6s | %s | %s",
		c1.Name, c1.InputTokens, c1.CachedTokens, c1.CacheHitPct, c1.OutputTokens, c1.Duration.Round(time.Millisecond), c1.Outcome, c1.AnswerExcerpt)
	t.Logf("[C] %-24s | in=%-6d cached=%-6d (%5.1f%%) | out=%-4d | %6s | %s | %s",
		c2.Name, c2.InputTokens, c2.CachedTokens, c2.CacheHitPct, c2.OutputTokens, c2.Duration.Round(time.Millisecond), c2.Outcome, c2.AnswerExcerpt)

	// Optional report export path for automated review.
	if outPath := strings.TrimSpace(os.Getenv("ALVA_LIVE_ABLATION_REPORT")); outPath != "" {
		var md strings.Builder
		fmt.Fprintf(&md, "# Alva Real-Model Ablation Report\n\n")
		fmt.Fprintf(&md, "- **Model**: `%s` (`%s`)\n", target.ModelID, target.ProviderID)
		fmt.Fprintf(&md, "- **Date**: `%s`\n", time.Now().Format("2006-01-02 15:04:05"))
		fmt.Fprintf(&md, "- **Per-Trial Token Cutoff**: `%d`\n\n", perTrialTokenCutoff)
		md.WriteString("| Trial | Mode | Input | Cached | Cache % | Output | Tools | Latency | Outcome | Answer |\n")
		md.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---|---|\n")
		for _, r := range report {
			fmt.Fprintf(&md, "| %s | %s | %d | %d | %.1f%% | %d | %d | %s | %s | %s |\n",
				r.Name, r.ModeID, r.InputTokens, r.CachedTokens, r.CacheHitPct, r.OutputTokens, r.ToolCalls,
				r.Duration.Round(time.Millisecond), r.Outcome, strings.ReplaceAll(r.AnswerExcerpt, "|", "/"))
		}
		_ = os.WriteFile(outPath, []byte(md.String()), 0o600)
		t.Logf("[REPORT] wrote %s", outPath)
	}
	_ = wire.RoleUser
}
