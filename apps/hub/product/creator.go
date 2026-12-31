package product

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/system/process"
)

const (
	// DefaultCreatorDryRunTimeout bounds Creator dry-run verification when
	// CreatorDryRunOptions.Timeout is unset.
	DefaultCreatorDryRunTimeout = 15 * time.Second
	// MaxCreatorDryRunTimeout caps Creator dry-run verification duration.
	MaxCreatorDryRunTimeout = 2 * time.Minute

	creatorMaxSmokeOutputBytes = 64 << 10 // 64 KiB
	creatorDryRunProbeFile     = "alva-dryrun-probe.json"
	creatorDryRunProbePayload  = `{"probe":"alva-creator-dryrun","ok":true}`
	creatorUndeclaredToolName  = "__alva_creator_dryrun_undeclared_tool__"
)

// CreatorDryRunOptions configures isolated zero-credential, zero-network
// dry-run verification of a packaged L2 miniapp bundle.
type CreatorDryRunOptions struct {
	// Timeout bounds the entire dry-run verification (default 15s, max 2m).
	Timeout time.Duration
	// SmokeCommand optionally executes a shell command inside the ephemeral
	// scratch workspace under an OS sandbox with AllowNetwork=false and a
	// minimal credential-free environment.
	SmokeCommand string
	// Theme sets the initial light/dark theme for the ephemeral MiniappSession.
	Theme string
	// FallbackNoSandbox permits running SmokeCommand without OS sandboxing on
	// platforms where no OS sandbox backend exists. Default false fails closed.
	FallbackNoSandbox bool
}

// CreatorDryRunCheck records the outcome of one isolated dry-run check.
type CreatorDryRunCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// CreatorDryRunReport summarizes a Creator dry-run validation run.
// DryRunMiniappBundle NEVER calls CommitInstall; human approval remains the
// explicit gate using Inspect.StagingToken.
type CreatorDryRunReport struct {
	Passed    bool                     `json:"passed"`
	Checks    []CreatorDryRunCheck     `json:"checks"`
	Inspect   hub.PluginInspectReceipt `json:"inspect"`
	BundleDir string                   `json:"bundle_dir"`
	Duration  time.Duration            `json:"duration"`
}

// PackageMiniappBundle reads a draft alva-plugin.json (schema_version: 1) and
// bundle files from srcDir via *os.Root (rejecting symlinks, hardlinks, `..`,
// oversize files, >256 files, and >32 MiB total), computes deterministic
// lowercase SHA-256 digests for every non-manifest file, validates the sealed
// manifest (requiring stage:miniapp and miniapp.entry), and atomically writes
// the sealed bundle into outDir.
func PackageMiniappBundle(ctx context.Context, srcDir, outDir string) (hub.PluginManifest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return hub.PluginManifest{}, err
	}
	if strings.TrimSpace(srcDir) == "" {
		return hub.PluginManifest{}, fmt.Errorf("%w: source directory required", hub.ErrInvalidPluginManifest)
	}
	if strings.TrimSpace(outDir) == "" {
		return hub.PluginManifest{}, fmt.Errorf("%w: output directory required", hub.ErrInvalidPluginManifest)
	}

	absSrc, err := filepath.Abs(srcDir)
	if err != nil {
		return hub.PluginManifest{}, err
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return hub.PluginManifest{}, err
	}
	absSrc = filepath.Clean(absSrc)
	absOut = filepath.Clean(absOut)

	srcInfo, err := os.Lstat(absSrc)
	if err != nil {
		return hub.PluginManifest{}, err
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.IsDir() {
		return hub.PluginManifest{}, fmt.Errorf("%w: source path must be a non-symlink directory", hub.ErrInvalidPluginManifest)
	}

	// Prevent self-overwrite or recursive nesting in either direction between
	// srcDir and outDir (both raw and symlink-resolved paths) so atomic directory
	// replacement can never delete srcDir or sibling files inside outDir.
	resolvedSrc := resolvePathWithAncestors(absSrc)
	resolvedOut := resolvePathWithAncestors(absOut)
	if pathsOverlapOrNest(absSrc, absOut) ||
		pathsOverlapOrNest(resolvedSrc, resolvedOut) ||
		pathsOverlapOrNest(absSrc, resolvedOut) ||
		pathsOverlapOrNest(resolvedSrc, absOut) {
		return hub.PluginManifest{}, fmt.Errorf("%w: source and output directories must not overlap or nest", hub.ErrInvalidPluginManifest)
	}

	if outInfo, statErr := os.Lstat(absOut); statErr == nil {
		if outInfo.Mode()&os.ModeSymlink != 0 {
			return hub.PluginManifest{}, fmt.Errorf("%w: output path must not be a symlink", hub.ErrInvalidPluginManifest)
		}
		if !outInfo.IsDir() {
			return hub.PluginManifest{}, fmt.Errorf("%w: output path exists and is not a directory", hub.ErrInvalidPluginManifest)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return hub.PluginManifest{}, statErr
	}

	srcRoot, err := os.OpenRoot(absSrc)
	if err != nil {
		return hub.PluginManifest{}, err
	}
	defer srcRoot.Close()

	draftBytes, err := readRegularInRoot(ctx, srcRoot, "alva-plugin.json", hub.MaxPluginManifestBytes)
	if err != nil {
		return hub.PluginManifest{}, fmt.Errorf("%w: read draft alva-plugin.json: %v", hub.ErrInvalidPluginManifest, err)
	}
	manifest, err := decodeDraftPluginManifest(draftBytes)
	if err != nil {
		return hub.PluginManifest{}, err
	}
	if manifest.SchemaVersion != hub.PluginManifestSchemaVersion {
		return hub.PluginManifest{}, fmt.Errorf("%w: unsupported schema_version %d", hub.ErrInvalidPluginManifest, manifest.SchemaVersion)
	}
	if manifest.Miniapp == nil {
		return hub.PluginManifest{}, fmt.Errorf("%w: miniapp section is required", hub.ErrInvalidPluginManifest)
	}
	hasMiniappCap := false
	for _, capName := range manifest.Capabilities {
		if capName == "stage:miniapp" {
			hasMiniappCap = true
			break
		}
	}
	if !hasMiniappCap {
		return hub.PluginManifest{}, fmt.Errorf("%w: miniapp bundle requires capability \"stage:miniapp\"", hub.ErrInvalidPluginManifest)
	}
	if !hub.ValidPluginRelPath(manifest.Miniapp.Entry) {
		return hub.PluginManifest{}, fmt.Errorf("%w: invalid miniapp.entry %q", hub.ErrInvalidPluginManifest, manifest.Miniapp.Entry)
	}

	outParent := filepath.Dir(absOut)
	if err := os.MkdirAll(outParent, 0o755); err != nil {
		return hub.PluginManifest{}, err
	}
	stageDir, err := os.MkdirTemp(outParent, ".alva-creator-pkg-*")
	if err != nil {
		return hub.PluginManifest{}, err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	stageRoot, err := os.OpenRoot(stageDir)
	if err != nil {
		return hub.PluginManifest{}, err
	}
	defer stageRoot.Close()

	var budget stagingBudget
	files := make(map[string]string)
	if err := packageCopyAndHashTree(ctx, srcRoot, stageRoot, "", 0, &budget, files); err != nil {
		return hub.PluginManifest{}, err
	}
	if len(files) == 0 {
		return hub.PluginManifest{}, fmt.Errorf("%w: bundle contains no non-manifest files", hub.ErrInvalidPluginManifest)
	}
	if _, ok := files[manifest.Miniapp.Entry]; !ok {
		return hub.PluginManifest{}, fmt.Errorf("%w: miniapp.entry %q not found in source directory", hub.ErrInvalidPluginManifest, manifest.Miniapp.Entry)
	}

	manifest.Files = files
	if len(manifest.Targets) > 0 {
		updatedTargets := make(map[string]hub.PluginBinaryTarget, len(manifest.Targets))
		for platformKey, target := range manifest.Targets {
			digest, ok := files[target.Path]
			if !ok {
				return hub.PluginManifest{}, fmt.Errorf("%w: target %s binary missing (%s)", hub.ErrInvalidPluginManifest, platformKey, target.Path)
			}
			if target.SHA256 != "" && target.SHA256 != digest {
				return hub.PluginManifest{}, fmt.Errorf("%w: target %s binary SHA-256 mismatch", hub.ErrPluginDigestMismatch, platformKey)
			}
			target.SHA256 = digest
			updatedTargets[platformKey] = target
		}
		manifest.Targets = updatedTargets
	}

	if err := manifest.Validate(); err != nil {
		return hub.PluginManifest{}, err
	}

	sealedManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return hub.PluginManifest{}, err
	}
	sealedManifest = append(sealedManifest, '\n')
	if len(sealedManifest) > hub.MaxPluginManifestBytes {
		return hub.PluginManifest{}, fmt.Errorf("%w: sealed alva-plugin.json exceeds %d byte limit", hub.ErrInvalidPluginManifest, hub.MaxPluginManifestBytes)
	}
	if err := budget.addFile(int64(len(sealedManifest))); err != nil {
		return hub.PluginManifest{}, err
	}

	mf, err := stageRoot.OpenFile("alva-plugin.json", os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return hub.PluginManifest{}, err
	}
	if _, err := mf.Write(sealedManifest); err != nil {
		_ = mf.Close()
		return hub.PluginManifest{}, err
	}
	if err := mf.Sync(); err != nil {
		_ = mf.Close()
		return hub.PluginManifest{}, err
	}
	if err := mf.Close(); err != nil {
		return hub.PluginManifest{}, err
	}
	if err := stageRoot.Close(); err != nil {
		return hub.PluginManifest{}, err
	}

	if err := replaceDirectoryAtomic(stageDir, absOut); err != nil {
		return hub.PluginManifest{}, err
	}
	keepStage = true
	return manifest, nil
}

func decodeDraftPluginManifest(data []byte) (hub.PluginManifest, error) {
	if len(data) == 0 || len(data) > hub.MaxPluginManifestBytes {
		return hub.PluginManifest{}, fmt.Errorf("%w: manifest size out of bounds", hub.ErrInvalidPluginManifest)
	}
	var m hub.PluginManifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return hub.PluginManifest{}, fmt.Errorf("%w: %v", hub.ErrInvalidPluginManifest, err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return hub.PluginManifest{}, fmt.Errorf("%w: trailing content after manifest JSON", hub.ErrInvalidPluginManifest)
	}
	return m, nil
}

func packageCopyAndHashTree(
	ctx context.Context,
	srcRoot, dstRoot *os.Root,
	rel string,
	depth int,
	budget *stagingBudget,
	files map[string]string,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > maxPluginDepth {
		return fmt.Errorf("%w: plugin directory depth exceeds %d", hub.ErrInvalidPluginManifest, maxPluginDepth)
	}
	openName := "."
	if rel != "" {
		openName = rel
	}
	dirFile, err := srcRoot.Open(openName)
	if err != nil {
		return err
	}
	entries, err := dirFile.ReadDir(-1)
	dirFile.Close()
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, entry := range entries {
		name := entry.Name()
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return fmt.Errorf("%w: invalid entry name %q", hub.ErrInvalidPluginManifest, name)
		}
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		if !hub.ValidPluginRelPath(childRel) {
			return fmt.Errorf("%w: invalid relative path %q", hub.ErrInvalidPluginManifest, childRel)
		}
		st, err := srcRoot.Lstat(childRel)
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlinks forbidden in miniapp bundle (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		if st.IsDir() {
			if err := dstRoot.Mkdir(childRel, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err := packageCopyAndHashTree(ctx, srcRoot, dstRoot, childRel, depth+1, budget, files); err != nil {
				return err
			}
			continue
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file forbidden in miniapp bundle (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		if isHardlinked(st) {
			return fmt.Errorf("%w: hardlinked file forbidden in miniapp bundle (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		if childRel == "alva-plugin.json" {
			// Re-emitted deterministically after hashing every other file.
			continue
		}
		if err := budget.addFile(st.Size()); err != nil {
			return err
		}
		digest, err := copyAndHashRegularBetweenRoots(ctx, srcRoot, dstRoot, childRel, st.Size(), st.Mode().Perm())
		if err != nil {
			return err
		}
		files[childRel] = digest
	}
	return nil
}

func copyAndHashRegularBetweenRoots(
	ctx context.Context,
	srcRoot, dstRoot *os.Root,
	rel string,
	expectedSize int64,
	perm fs.FileMode,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	in, err := srcRoot.Open(rel)
	if err != nil {
		return "", err
	}
	defer in.Close()

	mode := fs.FileMode(0o600)
	if perm&0o111 != 0 {
		mode = 0o700
	}
	out, err := dstRoot.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(in, expectedSize+1))
	closeErr := out.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n != expectedSize {
		return "", fmt.Errorf("%w: file size changed during packaging (%s)", hub.ErrInvalidPluginManifest, rel)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func resolvePathWithAncestors(p string) string {
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	cur := cleaned
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...))
		}
	}
}

func pathWithinOrEqual(child, parent string) bool {
	child = filepath.Clean(child)
	parent = filepath.Clean(parent)
	if child == parent {
		return true
	}
	sep := string(os.PathSeparator)
	if strings.HasSuffix(parent, sep) {
		return strings.HasPrefix(child, parent)
	}
	return strings.HasPrefix(child, parent+sep)
}

func pathsOverlapOrNest(a, b string) bool {
	return pathWithinOrEqual(a, b) || pathWithinOrEqual(b, a)
}

func replaceDirectoryAtomic(stageDir, outDir string) error {
	if _, err := os.Lstat(outDir); errors.Is(err, os.ErrNotExist) {
		return os.Rename(stageDir, outDir)
	} else if err != nil {
		return err
	}

	backupToken, err := randomHexToken(6)
	if err != nil {
		return err
	}
	backupDir := filepath.Join(filepath.Dir(outDir), ".alva-creator-old-"+backupToken)
	if err := os.Rename(outDir, backupDir); err != nil {
		return err
	}
	if err := os.Rename(stageDir, outDir); err != nil {
		_ = os.Rename(backupDir, outDir)
		return err
	}
	_ = os.RemoveAll(backupDir)
	return nil
}

// DryRunMiniappBundle executes zero-credential, zero-network, timeout-bounded
// dry-run verification on bundleDir:
//  1. Calls plugins.InspectInstall (SHA-256, bounds, semver, capability diff)
//     and captures the staging token & receipt without executing plugin code.
//  2. Performs static offline safety audit on manifest.Miniapp.Entry HTML
//     (and any bundled HTML/CSS assets) rejecting external network URLs.
//  3. Mounts an isolated MiniappHost + MiniappSession against an ephemeral
//     scratch workspace with zero credentials, stub catalog, and deny-all tool
//     invoker, and runs automated httptest smoke probes.
//  4. If opts.SmokeCommand is set, runs it in the scratch workspace under
//     process.SandboxPolicy (AllowNetwork=false, DefaultSensitiveReadDenies,
//     scrubbed minimal env) with strict timeout.
//
// DryRunMiniappBundle NEVER calls CommitInstall; human approval remains the
// explicit gate.
func DryRunMiniappBundle(
	ctx context.Context,
	bundleDir string,
	plugins *PluginsService,
	opts CreatorDryRunOptions,
) (CreatorDryRunReport, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	if plugins == nil {
		return CreatorDryRunReport{Duration: time.Since(start)}, errors.New("plugins service required")
	}
	if strings.TrimSpace(bundleDir) == "" {
		return CreatorDryRunReport{Duration: time.Since(start)}, fmt.Errorf("%w: bundle directory required", hub.ErrInvalidPluginManifest)
	}
	absBundle, err := filepath.Abs(bundleDir)
	if err != nil {
		return CreatorDryRunReport{Duration: time.Since(start)}, err
	}
	absBundle = filepath.Clean(absBundle)

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultCreatorDryRunTimeout
	}
	if timeout > MaxCreatorDryRunTimeout {
		timeout = MaxCreatorDryRunTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	report := CreatorDryRunReport{
		BundleDir: absBundle,
		Checks:    make([]CreatorDryRunCheck, 0, 10),
	}
	addCheck := func(name string, passed bool, detail string) {
		report.Checks = append(report.Checks, CreatorDryRunCheck{
			Name:   name,
			Passed: passed,
			Detail: strings.TrimSpace(detail),
		})
	}
	finish := func(retErr error) (CreatorDryRunReport, error) {
		allPassed := len(report.Checks) > 0 && retErr == nil
		for _, c := range report.Checks {
			if !c.Passed {
				allPassed = false
				break
			}
		}
		report.Passed = allPassed
		if !allPassed && report.Inspect.StagingToken != "" {
			plugins.discardStagedToken(report.Inspect.StagingToken)
			report.Inspect.StagingToken = ""
		}
		report.Duration = time.Since(start)
		return report, retErr
	}

	// Step 1: Phase-1 InspectInstall (verifies SHA-256, bounds, semver, capabilities
	// without executing any host code) and capture staging token + receipt.
	receipt, err := plugins.InspectInstall(runCtx, absBundle)
	if err != nil {
		addCheck("inspect_install", false, err.Error())
		return finish(err)
	}
	report.Inspect = receipt
	addCheck("inspect_install", true, fmt.Sprintf("id=%s version=%s bundle=%s",
		receipt.Manifest.ID, receipt.Manifest.Version, shortDigest(receipt.BundleSHA256)))

	if receipt.Manifest.Miniapp == nil {
		err := fmt.Errorf("%w: plugin %q does not declare a miniapp", hub.ErrInvalidPluginManifest, receipt.Manifest.ID)
		addCheck("manifest_miniapp", false, err.Error())
		return finish(err)
	}
	addCheck("manifest_miniapp", true, fmt.Sprintf("entry=%s state_dirs=%d",
		receipt.Manifest.Miniapp.Entry, len(receipt.Manifest.EffectiveMiniappStateDirs())))

	// Use the private verified staged directory created by InspectInstall so all
	// subsequent checks operate on the exact TOCTOU-free inspected snapshot.
	verifiedDir := plugins.stagedDirForToken(receipt.StagingToken)
	if verifiedDir == "" {
		verifiedDir = absBundle
	}

	// Step 2: Static offline safety audit on manifest.Miniapp.Entry HTML
	// (and any bundled HTML/CSS assets).
	if auditErr := auditMiniappBundleOffline(runCtx, verifiedDir, receipt.Manifest); auditErr != nil {
		addCheck("offline_html_audit", false, auditErr.Error())
	} else {
		addCheck("offline_html_audit", true, "entry HTML valid UTF-8 and offline-safe")
	}

	// Step 3: Isolated MiniappHost + MiniappSession against an ephemeral scratch
	// workspace with zero credentials, stub catalog, and deny-all tool invoker.
	scratchDir, err := os.MkdirTemp("", "alva-creator-dryrun-*")
	if err != nil {
		addCheck("scratch_workspace", false, err.Error())
		return finish(err)
	}
	defer os.RemoveAll(scratchDir)
	if resolvedScratch, rErr := filepath.EvalSymlinks(scratchDir); rErr == nil {
		scratchDir = filepath.Clean(resolvedScratch)
	}

	runDryRunHTTPProbes(runCtx, verifiedDir, scratchDir, receipt, opts.Theme, addCheck)

	// Step 4: Optional sandboxed SmokeCommand inside scratchDir (AllowNetwork=false,
	// DefaultSensitiveReadDenies, scrubbed minimal env, strict timeout).
	if smokeCmd := strings.TrimSpace(opts.SmokeCommand); smokeCmd != "" {
		ok, detail := runCreatorSmokeCommand(runCtx, scratchDir, smokeCmd, opts.FallbackNoSandbox)
		addCheck("smoke_command", ok, detail)
	}

	return finish(nil)
}

func (s *PluginsService) stagedDirForToken(token string) string {
	if s == nil || token == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.staged[token]; ok && st != nil {
		return st.dir
	}
	return ""
}

func (s *PluginsService) discardStagedToken(token string) {
	if s == nil || token == "" {
		return
	}
	s.mu.Lock()
	st, ok := s.staged[token]
	if ok {
		delete(s.staged, token)
	}
	s.mu.Unlock()
	if ok && st != nil && st.dir != "" {
		_ = os.RemoveAll(st.dir)
	}
}

func runDryRunHTTPProbes(
	ctx context.Context,
	verifiedDir string,
	scratchDir string,
	receipt hub.PluginInspectReceipt,
	theme string,
	addCheck func(name string, passed bool, detail string),
) {
	if err := ctx.Err(); err != nil {
		addCheck("miniapp_mount", false, err.Error())
		return
	}

	host := NewMiniappHost()
	defer host.Close()

	ephemeralPlugin := hub.InstalledPlugin{
		ID:           receipt.Manifest.ID,
		Name:         receipt.Manifest.Name,
		Version:      receipt.Manifest.Version,
		BundleSHA256: receipt.BundleSHA256,
		BinarySHA256: receipt.BinarySHA256,
		SkillSHA256:  receipt.SkillSHA256,
		PackageDir:   verifiedDir,
		Manifest:     receipt.Manifest,
		Enabled:      true,
	}

	sess, err := host.Mount(MiniappSessionConfig{
		Plugin:       ephemeralPlugin,
		WorkspaceDir: scratchDir,
		Theme:        theme,
		Callbacks: MiniappHostCallbacks{
			Catalog: func(context.Context, string) ([]MiniappCatalogItem, error) {
				return []MiniappCatalogItem{}, nil
			},
			InvokeTool: func(context.Context, string, json.RawMessage) (any, error) {
				return nil, errors.New("tool invocation denied in dry-run sandbox")
			},
			StageDraft: func(context.Context, MiniappDraftRequest) error {
				return nil
			},
			ShowToast: func(context.Context, string) error {
				return nil
			},
			SetLivePill: func(context.Context, MiniappLivePillSpec) error {
				return nil
			},
		},
	})
	if err != nil {
		addCheck("miniapp_mount", false, err.Error())
		return
	}
	defer host.Unmount(ephemeralPlugin.ID)
	addCheck("miniapp_mount", true, "mounted "+sess.EntryURL())

	baseURL := MiniappScheme + "://" + ephemeralPlugin.ID

	// Probe 1: GET /app/<entry> -> 200, text/html, Content-Security-Policy header.
	{
		req := httptest.NewRequest(http.MethodGet, baseURL+"/app/"+receipt.Manifest.Miniapp.Entry, nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		host.ServeHTTP(rec, req)
		ct := rec.Header().Get("Content-Type")
		csp := rec.Header().Get("Content-Security-Policy")
		switch {
		case rec.Code != http.StatusOK:
			addCheck("probe_entry_html", false, fmt.Sprintf("expected 200, got %d", rec.Code))
		case !strings.HasPrefix(strings.ToLower(ct), "text/html"):
			addCheck("probe_entry_html", false, fmt.Sprintf("expected text/html content-type, got %q", ct))
		case strings.TrimSpace(csp) == "":
			addCheck("probe_entry_html", false, "missing Content-Security-Policy header")
		case rec.Body.Len() == 0:
			addCheck("probe_entry_html", false, "empty entry HTML response")
		default:
			addCheck("probe_entry_html", true, fmt.Sprintf("200 %s (%d bytes)", ct, rec.Body.Len()))
		}
	}

	// Probe 2: GET /alva-tokens.css -> 200.
	{
		req := httptest.NewRequest(http.MethodGet, baseURL+"/alva-tokens.css", nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		host.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "--alva-bg") {
			addCheck("probe_tokens_css", false, fmt.Sprintf("expected 200 with Alva CSS tokens, got %d", rec.Code))
		} else {
			addCheck("probe_tokens_css", true, "200 text/css")
		}
	}

	// Probe 3: POST /_alva/state/write + read + list round-trip inside declared state_dirs.
	stateDirs := receipt.Manifest.EffectiveMiniappStateDirs()
	probeRel := stateDirs[0] + "/" + creatorDryRunProbeFile
	{
		writeBody, _ := json.Marshal(map[string]string{
			"path":    probeRel,
			"content": creatorDryRunProbePayload,
		})
		writeReq := httptest.NewRequest(http.MethodPost, baseURL+"/_alva/state/write", bytes.NewReader(writeBody)).WithContext(ctx)
		writeReq.Header.Set("Content-Type", "application/json")
		writeReq.Header.Set(MiniappBridgeTokenHeader, sess.BridgeToken())
		writeRec := httptest.NewRecorder()
		host.ServeHTTP(writeRec, writeReq)

		readBody, _ := json.Marshal(map[string]string{"path": probeRel})
		readReq := httptest.NewRequest(http.MethodPost, baseURL+"/_alva/state/read", bytes.NewReader(readBody)).WithContext(ctx)
		readReq.Header.Set("Content-Type", "application/json")
		readReq.Header.Set(MiniappBridgeTokenHeader, sess.BridgeToken())
		readRec := httptest.NewRecorder()
		host.ServeHTTP(readRec, readReq)

		listBody, _ := json.Marshal(map[string]string{"path": stateDirs[0]})
		listReq := httptest.NewRequest(http.MethodPost, baseURL+"/_alva/state/list", bytes.NewReader(listBody)).WithContext(ctx)
		listReq.Header.Set("Content-Type", "application/json")
		listReq.Header.Set(MiniappBridgeTokenHeader, sess.BridgeToken())
		listRec := httptest.NewRecorder()
		host.ServeHTTP(listRec, listReq)

		var readResp struct {
			Content string `json:"content"`
		}
		var listResp struct {
			Entries []struct {
				Name string `json:"name"`
			} `json:"entries"`
		}
		foundInList := false
		if listRec.Code == http.StatusOK && json.Unmarshal(listRec.Body.Bytes(), &listResp) == nil {
			for _, e := range listResp.Entries {
				if e.Name == creatorDryRunProbeFile {
					foundInList = true
					break
				}
			}
		}

		switch {
		case writeRec.Code != http.StatusOK:
			addCheck("probe_state_roundtrip", false, fmt.Sprintf("state/write returned %d: %s", writeRec.Code, strings.TrimSpace(writeRec.Body.String())))
		case readRec.Code != http.StatusOK || json.Unmarshal(readRec.Body.Bytes(), &readResp) != nil || readResp.Content != creatorDryRunProbePayload:
			addCheck("probe_state_roundtrip", false, fmt.Sprintf("state/read mismatch (status %d)", readRec.Code))
		case listRec.Code != http.StatusOK || !foundInList:
			addCheck("probe_state_roundtrip", false, fmt.Sprintf("state/list missing probe file (status %d)", listRec.Code))
		default:
			addCheck("probe_state_roundtrip", true, "write/read/list verified in "+stateDirs[0])
		}
		_ = os.Remove(filepath.Join(scratchDir, filepath.FromSlash(probeRel)))
	}

	// Probe 4: POST /_alva/state/read without valid X-Alva-Bridge-Token -> 403.
	{
		body, _ := json.Marshal(map[string]string{"path": probeRel})
		req := httptest.NewRequest(http.MethodPost, baseURL+"/_alva/state/read", bytes.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		host.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			addCheck("probe_bridge_auth_rejected", false, fmt.Sprintf("expected 403 without token, got %d", rec.Code))
		} else {
			addCheck("probe_bridge_auth_rejected", true, "403 Forbidden without X-Alva-Bridge-Token")
		}
	}

	// Probe 5: POST /_alva/tool/invoke with an undeclared tool -> 403.
	{
		undeclaredTool := creatorUndeclaredToolName
		if receipt.Manifest.Requires != nil {
			declared := make(map[string]bool, len(receipt.Manifest.Requires.Tools))
			for _, t := range receipt.Manifest.Requires.Tools {
				declared[t] = true
			}
			for declared[undeclaredTool] {
				undeclaredTool += "_x"
			}
		}
		body, _ := json.Marshal(map[string]any{"name": undeclaredTool})
		req := httptest.NewRequest(http.MethodPost, baseURL+"/_alva/tool/invoke", bytes.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(MiniappBridgeTokenHeader, sess.BridgeToken())
		rec := httptest.NewRecorder()
		host.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			addCheck("probe_undeclared_tool_denied", false, fmt.Sprintf("expected 403 for undeclared tool, got %d", rec.Code))
		} else {
			addCheck("probe_undeclared_tool_denied", true, "403 Forbidden for undeclared tool")
		}
	}
}

func runCreatorSmokeCommand(ctx context.Context, scratchDir, command string, fallbackNoSandbox bool) (bool, string) {
	homeDir, _ := os.UserHomeDir()
	policy := &process.SandboxPolicy{
		WorkspaceDir:          scratchDir,
		DenyReadDirs:          process.DefaultSensitiveReadDenies(homeDir),
		AllowNetwork:          false,
		FallbackIfUnavailable: fallbackNoSandbox,
	}

	tmpSub := filepath.Join(scratchDir, ".alva-dryrun-tmp")
	if err := os.MkdirAll(tmpSub, 0o700); err != nil {
		return false, "create scratch tmp dir failed: " + err.Error()
	}

	// Strictly scrubbed minimal env: ZERO host API keys, tokens, or credentials.
	env := map[string]string{
		"HOME":   scratchDir,
		"TMPDIR": tmpSub,
		"LC_ALL": "C",
	}
	if pathVal := sanitizeEnvValue(os.Getenv("PATH"), 4096); pathVal != "" {
		env["PATH"] = pathVal
	}
	if langVal := sanitizeEnvValue(os.Getenv("LANG"), 128); langVal != "" {
		env["LANG"] = langVal
	}

	shellBin := "/bin/sh"
	shellArgs := []string{"-c", command}
	if runtime.GOOS == "windows" {
		shellBin = "cmd.exe"
		shellArgs = []string{"/C", command}
	}

	code, stdout, stderr, timedOut, err := runManagedProcess(ctx, process.Config{
		Command: shellBin,
		Args:    shellArgs,
		Cwd:     scratchDir,
		Env:     env,
		Sandbox: policy,
	}, creatorMaxSmokeOutputBytes)
	summary := summarizeCommandOutput(stdout, stderr)
	if err != nil {
		if summary != "" {
			return false, fmt.Sprintf("smoke command error: %v (%s)", err, summary)
		}
		return false, "smoke command error: " + err.Error()
	}
	if timedOut {
		return false, "smoke command timed out"
	}
	if code != 0 {
		if summary != "" {
			return false, fmt.Sprintf("smoke command exited %d: %s", code, summary)
		}
		return false, fmt.Sprintf("smoke command exited %d", code)
	}
	if summary == "" {
		return true, "exit 0"
	}
	return true, "exit 0: " + summary
}

var (
	htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlTagRe     = regexp.MustCompile(`(?is)<(script|link|iframe|embed|object|base|img|audio|video|source|track)\b([^>]*)>`)
	htmlAttrRe    = regexp.MustCompile(`(?is)\b([a-z][a-z0-9_-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)
	cssExtURLRe   = regexp.MustCompile(`(?i)(?:@import\s+(?:url\s*\(\s*)?["']?|url\s*\(\s*["']?)(https?://|//)`)
)

func auditMiniappBundleOffline(ctx context.Context, bundleDir string, manifest hub.PluginManifest) error {
	root, err := os.OpenRoot(bundleDir)
	if err != nil {
		return err
	}
	defer root.Close()

	entry := manifest.Miniapp.Entry
	entryBytes, err := readRegularInRoot(ctx, root, entry, maxPluginArchiveBytes)
	if err != nil {
		return fmt.Errorf("read entry HTML %s: %w", entry, err)
	}
	if err := auditOfflineHTMLDocument(entry, entryBytes); err != nil {
		return err
	}

	// Also audit any additional HTML or CSS assets declared in manifest.Files.
	rels := make([]string, 0, len(manifest.Files))
	for rel := range manifest.Files {
		if rel != entry {
			rels = append(rels, rel)
		}
	}
	sort.Strings(rels)
	for _, rel := range rels {
		lower := strings.ToLower(rel)
		switch {
		case strings.HasSuffix(lower, ".html"), strings.HasSuffix(lower, ".htm"):
			b, rErr := readRegularInRoot(ctx, root, rel, maxPluginArchiveBytes)
			if rErr != nil {
				return fmt.Errorf("read HTML asset %s: %w", rel, rErr)
			}
			if err := auditOfflineHTMLDocument(rel, b); err != nil {
				return err
			}
		case strings.HasSuffix(lower, ".css"):
			b, rErr := readRegularInRoot(ctx, root, rel, maxPluginArchiveBytes)
			if rErr != nil {
				return fmt.Errorf("read CSS asset %s: %w", rel, rErr)
			}
			if !utf8.Valid(b) {
				return fmt.Errorf("CSS asset %s is not valid UTF-8", rel)
			}
			if m := cssExtURLRe.FindString(string(b)); m != "" {
				return fmt.Errorf("CSS asset %s references external URL (%s)", rel, strings.TrimSpace(m))
			}
		}
	}
	return nil
}

func auditOfflineHTMLDocument(rel string, raw []byte) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf("entry HTML %s is empty", rel)
	}
	if !utf8.Valid(raw) {
		return fmt.Errorf("entry HTML %s is not valid UTF-8", rel)
	}
	content := string(raw)
	if !strings.Contains(content, "<") || !strings.Contains(content, ">") {
		return fmt.Errorf("entry HTML %s does not appear to contain HTML markup", rel)
	}

	cleaned := htmlCommentRe.ReplaceAllString(content, "")
	for _, tagMatch := range htmlTagRe.FindAllStringSubmatch(cleaned, -1) {
		tag := strings.ToLower(tagMatch[1])
		attrs := tagMatch[2]
		for _, attrMatch := range htmlAttrRe.FindAllStringSubmatch(attrs, -1) {
			attrName := strings.ToLower(attrMatch[1])
			val := attrMatch[2]
			if val == "" {
				val = attrMatch[3]
			}
			if val == "" {
				val = attrMatch[4]
			}
			if !isDisallowedTagAttr(tag, attrName) {
				continue
			}
			if isExternalNetworkURL(val) {
				return fmt.Errorf("offline CSP violation in %s: <%s %s=%q> references external URL", rel, tag, attrName, strings.TrimSpace(val))
			}
		}
	}
	if m := cssExtURLRe.FindString(cleaned); m != "" {
		return fmt.Errorf("offline CSP violation in %s: external CSS URL (%s)", rel, strings.TrimSpace(m))
	}
	return nil
}

func isDisallowedTagAttr(tag, attr string) bool {
	switch tag {
	case "script", "iframe", "embed", "img", "audio", "video", "source", "track":
		return attr == "src"
	case "link", "base":
		return attr == "href"
	case "object":
		return attr == "data"
	default:
		return false
	}
}

func isExternalNetworkURL(raw string) bool {
	u := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(u, "http://") ||
		strings.HasPrefix(u, "https://") ||
		strings.HasPrefix(u, "//") ||
		strings.HasPrefix(u, "ws://") ||
		strings.HasPrefix(u, "wss://") ||
		strings.HasPrefix(u, "ftp://")
}

func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	return d
}
