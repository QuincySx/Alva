package product_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/platform/system/process"
)

func openTestPluginsService(t *testing.T) *product.PluginsService {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	svc, err := product.NewPluginsService(store, dataDir, product.WithAlvaVersion("0.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	return svc
}

func sampleMiniappDir(t *testing.T, name string) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "examples", "miniapps", name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "alva-plugin.json")); err != nil {
		t.Fatalf("sample miniapp %q missing manifest at %s: %v", name, dir, err)
	}
	return dir
}

// copyBundleAsDraft copies a sample miniapp into a temp dir with manifest.files
// cleared so PackageMiniappBundle computes fresh SHA-256 digests from scratch.
func copyBundleAsDraft(t *testing.T, srcDir string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "draft")
	err := filepath.Walk(srcDir, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if rel == "alva-plugin.json" {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				return err
			}
			delete(m, "files")
			raw, err = json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
		}
		return os.WriteFile(target, raw, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func findSafeTestGit(t *testing.T) string {
	t.Helper()
	isDarwinShim := func(p string) bool {
		if runtime.GOOS != "darwin" {
			return false
		}
		if filepath.Clean(p) == "/usr/bin/git" {
			return true
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil && filepath.Clean(resolved) == "/usr/bin/git" {
			return true
		}
		return false
	}
	isRunnable := func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
	}
	var candidates []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			candidates = append(candidates, filepath.Join(dir, "git"))
		}
	}
	candidates = append(candidates, "/opt/homebrew/bin/git", "/usr/local/bin/git")
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/bin/xcode-select", "-p").Output(); err == nil {
			if devDir := strings.TrimSpace(string(out)); filepath.IsAbs(devDir) {
				candidates = append(candidates, filepath.Join(devDir, "usr", "bin", "git"))
			}
		}
		candidates = append(candidates, "/Library/Developer/CommandLineTools/usr/bin/git")
	}
	for _, cand := range candidates {
		if !isRunnable(cand) || isDarwinShim(cand) {
			continue
		}
		cmd := exec.Command(cand, "--version")
		if out, err := cmd.Output(); err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "git version ") {
			return cand
		}
	}
	t.Skip("usable git executable not available")
	return ""
}

func runCreatorTestGit(t *testing.T, gitExe, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitExe, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + filepath.Dir(gitExe) + ":/usr/bin:/bin",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Creator Test",
		"GIT_AUTHOR_EMAIL=creator@alva.local",
		"GIT_COMMITTER_NAME=Creator Test",
		"GIT_COMMITTER_EMAIL=creator@alva.local",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestCreatorEndToEndSoftwareFactoryMiniapp(t *testing.T) {
	ctx := t.Context()
	svc := openTestPluginsService(t)
	srcSample := sampleMiniappDir(t, "software-factory")

	// Committed sample bundle itself must pass dry-run directly (exact SHA-256).
	committedReport, err := product.DryRunMiniappBundle(ctx, srcSample, svc, product.CreatorDryRunOptions{})
	if err != nil {
		t.Fatalf("DryRunMiniappBundle(committed software-factory): %v", err)
	}
	if !committedReport.Passed || committedReport.Inspect.StagingToken == "" {
		t.Fatalf("committed software-factory dry-run failed: %+v", committedReport)
	}

	// Step 1: Package from draft -> DryRunMiniappBundle -> Passed == true with StagingToken.
	draftDir := copyBundleAsDraft(t, srcSample)
	sealedDir := filepath.Join(t.TempDir(), "sealed-software-factory")
	manifest, err := product.PackageMiniappBundle(ctx, draftDir, sealedDir)
	if err != nil {
		t.Fatalf("PackageMiniappBundle: %v", err)
	}
	if manifest.ID != "software-factory" || manifest.Files["ui/index.html"] == "" {
		t.Fatalf("unexpected packaged manifest: %+v", manifest)
	}

	report, err := product.DryRunMiniappBundle(ctx, sealedDir, svc, product.CreatorDryRunOptions{
		Timeout: 15 * time.Second,
	})
	if err != nil {
		t.Fatalf("DryRunMiniappBundle: %v", err)
	}
	if !report.Passed {
		t.Fatalf("expected dry-run Passed=true, checks=%+v", report.Checks)
	}
	if report.Inspect.StagingToken == "" {
		t.Fatal("expected non-empty StagingToken")
	}

	// DryRunMiniappBundle must NEVER auto-commit.
	installedBefore, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(installedBefore) != 0 {
		t.Fatalf("dry-run must not auto-commit plugins, found %d", len(installedBefore))
	}

	// Prepare real Git repo for FactoryOrchestrator + workspace approval.
	gitExe := findSafeTestGit(t)
	repoDir := filepath.Join(t.TempDir(), "factory-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runCreatorTestGit(t, gitExe, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runCreatorTestGit(t, gitExe, repoDir, "add", "app.txt")
	runCreatorTestGit(t, gitExe, repoDir, "commit", "-m", "init")

	// Step 2: Explicit human CommitInstall + Approve -> AcquireMiniapp under LOCK_SH.
	committed, err := svc.CommitInstall(ctx, hub.PluginCommitRequest{
		StagingToken: report.Inspect.StagingToken,
		Enable:       true,
		Approve:      false,
	})
	if err != nil {
		t.Fatalf("CommitInstall: %v", err)
	}
	if _, err := svc.AcquireMiniapp(ctx, "software-factory", repoDir); !errors.Is(err, hub.ErrPluginApprovalRequired) {
		t.Fatalf("expected ErrPluginApprovalRequired before explicit Approve, got %v", err)
	}
	if err := svc.Approve(ctx, "software-factory", committed.BundleSHA256, repoDir); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	lease, err := svc.AcquireMiniapp(ctx, "software-factory", repoDir)
	if err != nil {
		t.Fatalf("AcquireMiniapp: %v", err)
	}
	defer lease.Release()

	// Step 3: Mount software-factory in real MiniappHost and run real FactoryOrchestrator.
	host := product.NewMiniappHost()
	defer host.Close()
	sess, err := host.Mount(product.MiniappSessionConfig{
		Plugin:       lease.Plugin,
		WorkspaceDir: repoDir,
		Theme:        "light",
	})
	if err != nil {
		t.Fatalf("MiniappHost.Mount: %v", err)
	}

	orch := product.NewFactoryOrchestrator(product.FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req product.FactoryCandidateRequest) (product.FactoryCandidateResult, error) {
			if req.Iteration == 1 {
				// First attempt fails hard gate so board records a reverted attempt.
				if err := os.WriteFile(filepath.Join(req.WorktreeDir, "app.txt"), []byte("broken\n"), 0o644); err != nil {
					return product.FactoryCandidateResult{}, err
				}
				return product.FactoryCandidateResult{Engine: "alva", Summary: "try broken", TokensUsed: 250}, nil
			}
			if err := os.WriteFile(filepath.Join(req.WorktreeDir, "app.txt"), []byte("v1-good\n"), 0o644); err != nil {
				return product.FactoryCandidateResult{}, err
			}
			return product.FactoryCandidateResult{Engine: "alva", Summary: "ship v1", TokensUsed: 400, Done: true}, nil
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (product.FactorySoftVerdict, error) {
			return product.FactorySoftVerdict{Passed: true, Score: 0.94, Notes: "clean minimal change"}, nil
		},
	})

	boardState, err := orch.Run(ctx, hub.FactoryRunSpec{
		ID:              "sf-e2e-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Promote v1-good to frontier",
		VerifierCommand: "grep -qv broken app.txt",
		VerifierTimeout: 10 * time.Second,
		Limits: hub.FactoryLimits{
			MaxIterations:  4,
			MaxTotalTokens: 5000,
			PerTurnTimeout: 15 * time.Second,
		},
	})
	if err != nil {
		t.Fatalf("FactoryOrchestrator.Run: %v", err)
	}
	if boardState.Status != hub.FactoryStatusCompleted || len(boardState.Attempts) != 2 {
		t.Fatalf("unexpected factory board state: status=%s attempts=%d", boardState.Status, len(boardState.Attempts))
	}

	// Verify software-factory miniapp reads the exact live .alva/factory-board.json via POST /_alva/state/read.
	readPayload, _ := json.Marshal(map[string]string{"path": ".alva/factory-board.json"})
	req := httptest.NewRequest(http.MethodPost, "alva-app://software-factory/_alva/state/read", bytes.NewReader(readPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(product.MiniappBridgeTokenHeader, sess.BridgeToken())
	rec := httptest.NewRecorder()
	host.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from state/read, got %d: %s", rec.Code, rec.Body.String())
	}

	var bridgeResp struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bridgeResp); err != nil {
		t.Fatalf("decode bridge response: %v", err)
	}
	var liveBoard hub.FactoryBoardState
	if err := json.Unmarshal([]byte(bridgeResp.Content), &liveBoard); err != nil {
		t.Fatalf("decode factory-board.json content: %v", err)
	}
	if liveBoard.RunID != "sf-e2e-1" ||
		liveBoard.Status != hub.FactoryStatusCompleted ||
		liveBoard.FrontierCommit != boardState.FrontierCommit ||
		len(liveBoard.Attempts) != 2 ||
		liveBoard.Attempts[0].Outcome != hub.FactoryOutcomeReverted ||
		liveBoard.Attempts[1].Outcome != hub.FactoryOutcomePromoted {
		t.Fatalf("live board mismatch: %+v", liveBoard)
	}
}

func TestCreatorEndToEndMotionStudioMiniappAndMediaRange(t *testing.T) {
	ctx := t.Context()
	svc := openTestPluginsService(t)
	srcSample := sampleMiniappDir(t, "motion-studio")

	// Committed sample bundle itself must pass dry-run directly.
	committedReport, err := product.DryRunMiniappBundle(ctx, srcSample, svc, product.CreatorDryRunOptions{})
	if err != nil {
		t.Fatalf("DryRunMiniappBundle(committed motion-studio): %v", err)
	}
	if !committedReport.Passed || committedReport.Inspect.StagingToken == "" {
		t.Fatalf("committed motion-studio dry-run failed: %+v", committedReport)
	}

	// Step 1: Package from draft -> DryRunMiniappBundle -> Passed == true.
	draftDir := copyBundleAsDraft(t, srcSample)
	sealedDir := filepath.Join(t.TempDir(), "sealed-motion-studio")
	manifest, err := product.PackageMiniappBundle(ctx, draftDir, sealedDir)
	if err != nil {
		t.Fatalf("PackageMiniappBundle: %v", err)
	}
	if manifest.ID != "motion-studio" || manifest.Files["ui/index.html"] == "" {
		t.Fatalf("unexpected packaged manifest: %+v", manifest)
	}

	report, err := product.DryRunMiniappBundle(ctx, sealedDir, svc, product.CreatorDryRunOptions{
		Theme: "dark",
	})
	if err != nil {
		t.Fatalf("DryRunMiniappBundle: %v", err)
	}
	if !report.Passed || report.Inspect.StagingToken == "" {
		t.Fatalf("expected motion-studio dry-run pass, got: %+v", report)
	}

	// Step 2: Explicit human CommitInstall + Approve -> AcquireMiniapp under LOCK_SH.
	workspace := t.TempDir()
	committed, err := svc.CommitInstall(ctx, hub.PluginCommitRequest{
		StagingToken: report.Inspect.StagingToken,
		Enable:       true,
		Approve:      false,
	})
	if err != nil {
		t.Fatalf("CommitInstall: %v", err)
	}
	if err := svc.Approve(ctx, "motion-studio", committed.BundleSHA256, workspace); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	lease, err := svc.AcquireMiniapp(ctx, "motion-studio", workspace)
	if err != nil {
		t.Fatalf("AcquireMiniapp: %v", err)
	}
	defer lease.Release()

	// Step 3: Mount motion-studio in real MiniappHost and verify Range streaming + scriptless CSP.
	host := product.NewMiniappHost()
	defer host.Close()
	sess, err := host.Mount(product.MiniappSessionConfig{
		Plugin:       lease.Plugin,
		WorkspaceDir: workspace,
		Theme:        "dark",
	})
	if err != nil {
		t.Fatalf("MiniappHost.Mount: %v", err)
	}

	mediaPath := filepath.Join(workspace, ".alva", "apps", "motion-studio", "media", "clip.mp4")
	if err := os.MkdirAll(filepath.Dir(mediaPath), 0o755); err != nil {
		t.Fatal(err)
	}
	fixtureBytes := []byte("0123456789ABCDEF-MOTION-STUDIO-MP4-FIXTURE-PAYLOAD")
	if err := os.WriteFile(mediaPath, fixtureBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	rangeReq := httptest.NewRequest(http.MethodGet, "alva-app://motion-studio/media/.alva/apps/motion-studio/media/clip.mp4", nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeRec := httptest.NewRecorder()
	host.ServeHTTP(rangeRec, rangeReq)

	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d: %s", rangeRec.Code, rangeRec.Body.String())
	}
	gotSlice, _ := io.ReadAll(rangeRec.Body)
	if !bytes.Equal(gotSlice, fixtureBytes[:16]) {
		t.Fatalf("range bytes mismatch: got %q, want %q", string(gotSlice), string(fixtureBytes[:16]))
	}
	if csp := rangeRec.Header().Get("Content-Security-Policy"); csp != product.MiniappMediaCSP || !strings.Contains(csp, "script-src 'none'") {
		t.Fatalf("expected scriptless MiniappMediaCSP, got %q", csp)
	}

	// Verify timeline.json state write/read round-trip inside .alva/apps/motion-studio.
	timelineJSON := `{"version":1,"fps":30,"duration":6,"tracks":[{"id":"title","name":"主标题"}]}`
	writeBody, _ := json.Marshal(map[string]string{
		"path":    ".alva/apps/motion-studio/timeline.json",
		"content": timelineJSON,
	})
	wReq := httptest.NewRequest(http.MethodPost, "alva-app://motion-studio/_alva/state/write", bytes.NewReader(writeBody))
	wReq.Header.Set("Content-Type", "application/json")
	wReq.Header.Set(product.MiniappBridgeTokenHeader, sess.BridgeToken())
	wRec := httptest.NewRecorder()
	host.ServeHTTP(wRec, wReq)
	if wRec.Code != http.StatusOK {
		t.Fatalf("timeline state/write failed: %d %s", wRec.Code, wRec.Body.String())
	}

	rBody, _ := json.Marshal(map[string]string{"path": ".alva/apps/motion-studio/timeline.json"})
	rReq := httptest.NewRequest(http.MethodPost, "alva-app://motion-studio/_alva/state/read", bytes.NewReader(rBody))
	rReq.Header.Set("Content-Type", "application/json")
	rReq.Header.Set(product.MiniappBridgeTokenHeader, sess.BridgeToken())
	rRec := httptest.NewRecorder()
	host.ServeHTTP(rRec, rReq)
	if rRec.Code != http.StatusOK {
		t.Fatalf("timeline state/read failed: %d %s", rRec.Code, rRec.Body.String())
	}
	var tlResp struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rRec.Body.Bytes(), &tlResp); err != nil || tlResp.Content != timelineJSON {
		t.Fatalf("timeline state/read mismatch: err=%v content=%q want=%q", err, tlResp.Content, timelineJSON)
	}
}

func TestCreatorDryRunSmokeCommandSandboxAndScrubbedEnv(t *testing.T) {
	ctx := t.Context()
	svc := openTestPluginsService(t)
	srcSample := sampleMiniappDir(t, "software-factory")

	// Inject a synthetic credential env var; dry-run smoke command must never see it.
	t.Setenv("ALVA_CREATOR_TEST_SECRET_KEY", "sk-secret-must-not-leak")

	sandboxProbe := &process.SandboxPolicy{WorkspaceDir: t.TempDir()}
	fallback := !process.SandboxEffective(sandboxProbe)

	passReport, err := product.DryRunMiniappBundle(ctx, srcSample, svc, product.CreatorDryRunOptions{
		SmokeCommand:      `test -z "$ALVA_CREATOR_TEST_SECRET_KEY" && printf "ok" > check.txt && test "$(cat check.txt)" = "ok"`,
		FallbackNoSandbox: fallback,
	})
	if err != nil {
		t.Fatalf("DryRunMiniappBundle with SmokeCommand: %v", err)
	}
	if !passReport.Passed {
		t.Fatalf("expected smoke command dry-run pass, checks=%+v", passReport.Checks)
	}

	failReport, err := product.DryRunMiniappBundle(ctx, srcSample, svc, product.CreatorDryRunOptions{
		SmokeCommand:      `echo "boom" >&2; exit 7`,
		FallbackNoSandbox: fallback,
	})
	if err != nil {
		t.Fatalf("unexpected infra error for failing smoke command: %v", err)
	}
	if failReport.Passed {
		t.Fatalf("expected dry-run fail when smoke command exits 7: %+v", failReport)
	}
}

func TestCreatorNegativeSecurityAndValidationCases(t *testing.T) {
	ctx := t.Context()
	svc := openTestPluginsService(t)

	// 1. External <script src="https://evil.example/x.js"> must fail dry-run offline audit.
	t.Run("external_script_rejected_by_dry_run", func(t *testing.T) {
		draft := copyBundleAsDraft(t, sampleMiniappDir(t, "software-factory"))
		badHTML := `<!doctype html><html><head><script src="https://evil.example/x.js"></script></head><body>evil</body></html>`
		if err := os.WriteFile(filepath.Join(draft, "ui", "index.html"), []byte(badHTML), 0o644); err != nil {
			t.Fatal(err)
		}
		sealed := filepath.Join(t.TempDir(), "sealed-evil")
		if _, err := product.PackageMiniappBundle(ctx, draft, sealed); err != nil {
			t.Fatalf("PackageMiniappBundle: %v", err)
		}
		report, err := product.DryRunMiniappBundle(ctx, sealed, svc, product.CreatorDryRunOptions{})
		if err != nil {
			t.Fatalf("DryRunMiniappBundle unexpected error: %v", err)
		}
		if report.Passed {
			t.Fatalf("expected dry-run to fail for external script URL, checks=%+v", report.Checks)
		}
		if report.Inspect.StagingToken != "" {
			t.Fatalf("failed dry-run must discard staging token, got %q", report.Inspect.StagingToken)
		}
		foundAuditFail := false
		for _, c := range report.Checks {
			if c.Name == "offline_html_audit" && !c.Passed && strings.Contains(c.Detail, "evil.example") {
				foundAuditFail = true
			}
		}
		if !foundAuditFail {
			t.Fatalf("expected offline_html_audit failure mentioning evil.example, checks=%+v", report.Checks)
		}
	})

	// 2. External <link href="https://..."> and <iframe src="http://..."> rejected too.
	t.Run("external_link_and_iframe_rejected", func(t *testing.T) {
		for _, html := range []string{
			`<!doctype html><html><head><link rel="stylesheet" href="https://cdn.example/app.css"></head><body>x</body></html>`,
			`<!doctype html><html><body><iframe src="http://evil.example/frame"></iframe></body></html>`,
		} {
			draft := copyBundleAsDraft(t, sampleMiniappDir(t, "software-factory"))
			if err := os.WriteFile(filepath.Join(draft, "ui", "index.html"), []byte(html), 0o644); err != nil {
				t.Fatal(err)
			}
			sealed := filepath.Join(t.TempDir(), "sealed")
			if _, err := product.PackageMiniappBundle(ctx, draft, sealed); err != nil {
				t.Fatalf("PackageMiniappBundle: %v", err)
			}
			report, err := product.DryRunMiniappBundle(ctx, sealed, svc, product.CreatorDryRunOptions{})
			if err != nil {
				t.Fatalf("DryRunMiniappBundle error: %v", err)
			}
			if report.Passed {
				t.Fatalf("expected dry-run fail for %q", html)
			}
		}
	})

	// 3. Symlink in source directory rejected by PackageMiniappBundle.
	t.Run("symlink_in_source_rejected", func(t *testing.T) {
		draft := copyBundleAsDraft(t, sampleMiniappDir(t, "software-factory"))
		outside := filepath.Join(t.TempDir(), "secret.txt")
		if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(draft, "ui", "leak.txt")); err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		_, err := product.PackageMiniappBundle(ctx, draft, outDir)
		if !errors.Is(err, hub.ErrInvalidPluginManifest) {
			t.Fatalf("expected ErrInvalidPluginManifest for symlink, got %v", err)
		}
		if _, statErr := os.Stat(outDir); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("failed packaging must not leave output dir behind, stat err=%v", statErr)
		}
	})

	// 4. Missing stage:miniapp capability rejected by PackageMiniappBundle.
	t.Run("missing_stage_miniapp_capability_rejected", func(t *testing.T) {
		draft := copyBundleAsDraft(t, sampleMiniappDir(t, "software-factory"))
		raw, err := os.ReadFile(filepath.Join(draft, "alva-plugin.json"))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		m["capabilities"] = []string{"workspace:read"}
		updated, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(draft, "alva-plugin.json"), updated, 0o644); err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		_, err = product.PackageMiniappBundle(ctx, draft, outDir)
		if !errors.Is(err, hub.ErrInvalidPluginManifest) {
			t.Fatalf("expected ErrInvalidPluginManifest when stage:miniapp missing, got %v", err)
		}
	})

	// 5. Reverse nesting (srcDir nested inside existing outDir) must be rejected
	// without deleting srcDir or sibling files inside outDir.
	t.Run("reverse_nesting_src_inside_out_rejected_without_data_loss", func(t *testing.T) {
		parentOut := filepath.Join(t.TempDir(), "plugin")
		draft := filepath.Join(parentOut, "draft")
		siblingFile := filepath.Join(parentOut, "keep.txt")
		if err := os.MkdirAll(filepath.Join(draft, "ui"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(siblingFile, []byte("precious-sibling"), 0o644); err != nil {
			t.Fatal(err)
		}
		srcSample := sampleMiniappDir(t, "software-factory")
		for _, rel := range []string{"alva-plugin.json", filepath.Join("ui", "index.html")} {
			raw, err := os.ReadFile(filepath.Join(srcSample, rel))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(draft, rel), raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}

		_, err := product.PackageMiniappBundle(ctx, draft, parentOut)
		if !errors.Is(err, hub.ErrInvalidPluginManifest) {
			t.Fatalf("expected ErrInvalidPluginManifest for srcDir inside outDir, got %v", err)
		}
		if got, err := os.ReadFile(siblingFile); err != nil || string(got) != "precious-sibling" {
			t.Fatalf("sibling file must survive rejected packaging: err=%v got=%q", err, string(got))
		}
		if _, err := os.Stat(filepath.Join(draft, "alva-plugin.json")); err != nil {
			t.Fatalf("srcDir draft manifest must survive rejected packaging: %v", err)
		}
	})
}
