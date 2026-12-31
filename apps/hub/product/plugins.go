package product

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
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
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
)

const (
	maxPluginArchiveBytes     int64 = 32 << 20 // 32 MiB
	maxPluginFiles                  = 256
	maxPluginArchiveEntries         = maxPluginFiles * 4
	maxPluginDepth                  = 16
	maxPluginPanelOutputBytes int64 = 2 << 20 // 2 MiB
	pluginStagingTTL                = 10 * time.Minute
	pluginPanelTimeout              = 5 * time.Second
)

// PluginsOption customizes a PluginsService.
type PluginsOption func(*PluginsService)

// WithAlvaVersion overrides the host Alva SemVer used to validate min_alva_version.
func WithAlvaVersion(version string) PluginsOption {
	return func(s *PluginsService) {
		if _, err := hub.ParseSemVer(version); err == nil {
			s.alvaVersion = version
		}
	}
}

// WithHubExecutable sets the launcher command emitted by ExternalMCPConfig.
func WithHubExecutable(exe string) PluginsOption {
	return func(s *PluginsService) {
		if strings.TrimSpace(exe) != "" {
			s.hubExecutable = strings.TrimSpace(exe)
		}
	}
}

type stagedPlugin struct {
	dir       string
	receipt   hub.PluginInspectReceipt
	expiresAt time.Time
}

type pluginLeaseKey struct {
	id     string
	digest string
}

// PluginBinaryLease holds a verified binary path and tracks an active plugin
// process so upgrades and uninstalls can drain older generations cleanly.
type PluginBinaryLease struct {
	Path     string
	Digest   string
	Manifest hub.PluginManifest
	once     sync.Once
	release  func()
}

// Release ends the active process lease. It is safe to call multiple times.
func (l *PluginBinaryLease) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		if l.release != nil {
			l.release()
		}
	})
}

// PluginMiniappLease holds a verified installed L2 miniapp generation and tracks
// an active generation lease (in-process + cross-process LOCK_SH) so upgrades
// and uninstalls drain live miniapp sessions cleanly.
type PluginMiniappLease struct {
	Plugin  hub.InstalledPlugin
	once    sync.Once
	release func()
}

// Release ends the active miniapp generation lease. It is safe to call multiple times.
func (l *PluginMiniappLease) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		if l.release != nil {
			l.release()
		}
	})
}

// PluginsService owns 2-phase TOCTOU-free plugin staging, immutable package
// installation/upgrades, fingerprint-bound execution approvals, and process leases.
type PluginsService struct {
	store         hub.PluginStore
	dataDir       string
	alvaVersion   string
	hubExecutable string
	owner         concurrentOwner
	now           func() time.Time

	mu       sync.Mutex
	staged   map[string]*stagedPlugin
	leases   map[pluginLeaseKey]int
	drainCh  map[pluginLeaseKey][]chan struct{}
	opLocks  map[string]*sync.Mutex
}

// NewPluginsService constructs a PluginsService backed by store and dataDir.
func NewPluginsService(store hub.PluginStore, dataDir string, opts ...PluginsOption) (*PluginsService, error) {
	if storage.Missing(store) {
		return nil, errors.New("plugin storage required")
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("plugin data directory required")
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	s := &PluginsService{
		store:         store,
		dataDir:       absDir,
		alvaVersion:   hub.DefaultAlvaVersion,
		hubExecutable: "alva-hub",
		owner:         newConcurrentOwner(storage.ErrClosed),
		now:           func() time.Time { return time.Now().UTC() },
		staged:        make(map[string]*stagedPlugin),
		leases:        make(map[pluginLeaseKey]int),
		drainCh:       make(map[pluginLeaseKey][]chan struct{}),
		opLocks:       make(map[string]*sync.Mutex),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// Close stops admission, cancels in-flight calls, and removes unclaimed staging dirs.
func (s *PluginsService) Close(ctx context.Context) error {
	err := s.owner.close(ctx)
	s.mu.Lock()
	dirs := make([]string, 0, len(s.staged))
	for tok, st := range s.staged {
		dirs = append(dirs, st.dir)
		delete(s.staged, tok)
	}
	s.mu.Unlock()
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
	return err
}

func (s *PluginsService) pluginLifecycleLock(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	mu, ok := s.opLocks[id]
	if !ok {
		mu = &sync.Mutex{}
		s.opLocks[id] = mu
	}
	return mu
}

func (s *PluginsService) stagingBaseDir() (string, error) {
	return private.EnsureDir(filepath.Join(s.dataDir, "plugins", "staging"))
}

func (s *PluginsService) packagesBaseDir() (string, error) {
	return private.EnsureDir(filepath.Join(s.dataDir, "plugins", "packages"))
}

func (s *PluginsService) locksBaseDir() (string, error) {
	return private.EnsureDir(filepath.Join(s.dataDir, "plugins", "locks"))
}

func (s *PluginsService) generationLockPath(id, digest string) (string, error) {
	dir, err := s.locksBaseDir()
	if err != nil {
		return "", err
	}
	short := digest
	if len(short) > 16 {
		short = short[:16]
	}
	return filepath.Join(dir, id+"-"+short+".lock"), nil
}

func (s *PluginsService) pruneExpiredStagedLocked(now time.Time) []string {
	var expired []string
	for tok, st := range s.staged {
		if !now.Before(st.expiresAt) {
			expired = append(expired, st.dir)
			delete(s.staged, tok)
		}
	}
	return expired
}

// InspectInstall implements Phase 1 of TOCTOU-free plugin installation/upgrade:
// extracts a local directory, .zip, or .tar.gz into a private 0700 staging dir
// via *os.Root, verifies every declared SHA-256 and min_alva_version without
// executing any plugin code, and returns an expiring staging_token + receipt.
func (s *PluginsService) InspectInstall(ctx context.Context, sourcePath string) (hub.PluginInspectReceipt, error) {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return hub.PluginInspectReceipt{}, err
	}
	defer done()

	if strings.TrimSpace(sourcePath) == "" {
		return hub.PluginInspectReceipt{}, fmt.Errorf("%w: source path required", hub.ErrInvalidPluginManifest)
	}
	absSource, err := filepath.Abs(sourcePath)
	if err != nil {
		return hub.PluginInspectReceipt{}, err
	}
	info, err := os.Lstat(absSource)
	if err != nil {
		return hub.PluginInspectReceipt{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return hub.PluginInspectReceipt{}, fmt.Errorf("%w: plugin source must not be a symlink", hub.ErrInvalidPluginManifest)
	}

	stagingParent, err := s.stagingBaseDir()
	if err != nil {
		return hub.PluginInspectReceipt{}, err
	}
	opID, err := randomHexToken(12)
	if err != nil {
		return hub.PluginInspectReceipt{}, err
	}
	stagingDir := filepath.Join(stagingParent, opID)
	if err := os.Mkdir(stagingDir, 0o700); err != nil {
		return hub.PluginInspectReceipt{}, err
	}
	keepStaging := false
	defer func() {
		if !keepStaging {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	switch {
	case info.IsDir():
		if err := extractDirToStaging(ctx, absSource, stagingDir); err != nil {
			return hub.PluginInspectReceipt{}, err
		}
	case info.Mode().IsRegular() && strings.HasSuffix(strings.ToLower(absSource), ".zip"):
		if info.Size() > maxPluginArchiveBytes {
			return hub.PluginInspectReceipt{}, fmt.Errorf("%w: zip archive exceeds %d byte limit", hub.ErrInvalidPluginManifest, maxPluginArchiveBytes)
		}
		if err := extractZipToStaging(ctx, absSource, stagingDir); err != nil {
			return hub.PluginInspectReceipt{}, err
		}
	case info.Mode().IsRegular() && (strings.HasSuffix(strings.ToLower(absSource), ".tar.gz") || strings.HasSuffix(strings.ToLower(absSource), ".tgz")):
		if info.Size() > maxPluginArchiveBytes {
			return hub.PluginInspectReceipt{}, fmt.Errorf("%w: tar.gz archive exceeds %d byte limit", hub.ErrInvalidPluginManifest, maxPluginArchiveBytes)
		}
		if err := extractTarGzToStaging(ctx, absSource, stagingDir); err != nil {
			return hub.PluginInspectReceipt{}, err
		}
	default:
		return hub.PluginInspectReceipt{}, fmt.Errorf("%w: unsupported plugin source (expected directory, .zip, or .tar.gz)", hub.ErrInvalidPluginManifest)
	}

	manifest, bundleSHA, binarySHA, skillSHA, err := verifyStagedBundle(ctx, stagingDir, s.alvaVersion, true)
	if err != nil {
		return hub.PluginInspectReceipt{}, err
	}

	// Diff against existing installed generation (if any).
	existing, err := s.store.InstalledPlugin(ctx, manifest.ID)
	var oldVersion string
	versionChange := "install"
	var capsAdded []string
	requiresApproval := true
	if err == nil {
		oldVersion = existing.Version
		oldV, _ := hub.ParseSemVer(existing.Version)
		newV, _ := hub.ParseSemVer(manifest.Version)
		switch hub.CompareSemVer(newV, oldV) {
		case 1:
			versionChange = "upgrade"
		case 0:
			versionChange = "reinstall"
		default:
			versionChange = "downgrade"
		}
		capsAdded = hub.ManifestPrivilegesAdded(existing.Manifest, manifest)
		approvals, _ := s.store.ListPluginApprovals(ctx, manifest.ID)
		hasMatchingApproval := false
		for _, a := range approvals {
			if a.BundleSHA256 == bundleSHA && a.BinarySHA256 == binarySHA {
				hasMatchingApproval = true
				break
			}
		}
		if binarySHA == existing.BinarySHA256 && skillSHA == existing.SkillSHA256 && len(capsAdded) == 0 && hasMatchingApproval {
			requiresApproval = false
		}
	} else if !errors.Is(err, hub.ErrPluginNotFound) {
		return hub.PluginInspectReceipt{}, err
	} else {
		capsAdded = hub.ManifestPrivilegesAdded(hub.PluginManifest{}, manifest)
	}

	token, err := randomHexToken(16)
	if err != nil {
		return hub.PluginInspectReceipt{}, err
	}
	now := s.now()
	expiresAt := now.Add(pluginStagingTTL)
	receipt := hub.PluginInspectReceipt{
		StagingToken:      token,
		ExpiresAt:         expiresAt,
		Manifest:          manifest,
		BundleSHA256:      bundleSHA,
		BinarySHA256:      binarySHA,
		SkillSHA256:       skillSHA,
		OldVersion:        oldVersion,
		VersionChange:     versionChange,
		CapabilitiesAdded: capsAdded,
		RequiresApproval:  requiresApproval,
		NativeProcess:     manifest.Effects.NativeProcess || len(manifest.Targets) > 0,
	}

	s.mu.Lock()
	expiredDirs := s.pruneExpiredStagedLocked(now)
	s.staged[token] = &stagedPlugin{dir: stagingDir, receipt: receipt, expiresAt: expiresAt}
	s.mu.Unlock()
	for _, d := range expiredDirs {
		_ = os.RemoveAll(d)
	}
	keepStaging = true
	return receipt, nil
}

// CommitInstall implements Phase 2: promotes the exact previously inspected
// staged directory into immutable <DataDir>/plugins/packages/<id>/<ver>/<digest>/,
// updates SQLite with CAS, revokes stale approvals on digest/capability changes,
// rolls back promoted files if SQLite fails, and drains older process leases.
func (s *PluginsService) CommitInstall(ctx context.Context, req hub.PluginCommitRequest) (hub.InstalledPlugin, error) {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	defer done()

	now := s.now()
	s.mu.Lock()
	expiredDirs := s.pruneExpiredStagedLocked(now)
	st, ok := s.staged[req.StagingToken]
	if ok {
		delete(s.staged, req.StagingToken)
	}
	s.mu.Unlock()
	for _, d := range expiredDirs {
		_ = os.RemoveAll(d)
	}
	if !ok || !now.Before(st.expiresAt) {
		if st != nil {
			_ = os.RemoveAll(st.dir)
		}
		return hub.InstalledPlugin{}, hub.ErrPluginStagingExpired
	}
	defer func() {
		// Cleanup staged dir if it was not moved away.
		_ = os.RemoveAll(st.dir)
	}()

	// Re-verify staged directory integrity before promoting (never re-opens source).
	manifest, bundleSHA, binarySHA, skillSHA, err := verifyStagedBundle(ctx, st.dir, s.alvaVersion, false)
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	if bundleSHA != st.receipt.BundleSHA256 || binarySHA != st.receipt.BinarySHA256 || skillSHA != st.receipt.SkillSHA256 || manifest.ID != st.receipt.Manifest.ID || manifest.Version != st.receipt.Manifest.Version {
		return hub.InstalledPlugin{}, fmt.Errorf("%w: staged bundle changed after inspection", hub.ErrPluginDigestMismatch)
	}
	if req.Approve && normalizeApprovalWorkspace(req.ApproveWorkspace) == "" {
		return hub.InstalledPlugin{}, fmt.Errorf("%w: explicit workspace required for plugin approval", hub.ErrPluginApprovalRequired)
	}

	// Serialize per-plugin lifecycle mutations (CommitInstall <-> Uninstall).
	opMu := s.pluginLifecycleLock(manifest.ID)
	opMu.Lock()
	defer opMu.Unlock()

	pkgBase, err := s.packagesBaseDir()
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	versionParent, err := private.EnsureDir(filepath.Join(pkgBase, manifest.ID, manifest.Version))
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	destDir := filepath.Join(versionParent, bundleSHA[:16])

	createdDest := false
	if _, statErr := os.Lstat(destDir); errors.Is(statErr, os.ErrNotExist) {
		if err := os.Rename(st.dir, destDir); err != nil {
			return hub.InstalledPlugin{}, err
		}
		createdDest = true
	} else if statErr != nil {
		return hub.InstalledPlugin{}, statErr
	} else {
		// Reinstall of identical immutable slot: verify existing immutable dir matches exact digest.
		_, existingSHA, existingBinSHA, _, vErr := verifyStagedBundle(ctx, destDir, s.alvaVersion, false)
		if vErr != nil || existingSHA != bundleSHA || existingBinSHA != binarySHA {
			return hub.InstalledPlugin{}, fmt.Errorf("%w: existing immutable slot corrupted", hub.ErrPluginDigestMismatch)
		}
	}

	destRel := path.Join(manifest.ID, manifest.Version, bundleSHA[:16])
	rollbackDest := func() {
		if !createdDest {
			return
		}
		// Never remove a slot that now belongs to a winning concurrent generation.
		if cur, curErr := s.store.InstalledPlugin(context.WithoutCancel(ctx), manifest.ID); curErr == nil && cur.PackageDir == destDir {
			return
		}
		_ = removeRelUnderBase(pkgBase, destRel)
	}

	// Read current generation (if any) for CAS and approval-invalidation checks.
	var expectedRev uint64
	var oldBundleDigest, oldBinaryDigest, oldSkillDigest string
	var oldManifest hub.PluginManifest
	isFirstInstall := false
	existing, err := s.store.InstalledPlugin(ctx, manifest.ID)
	if errors.Is(err, hub.ErrPluginNotFound) {
		isFirstInstall = true
	} else if err != nil {
		rollbackDest()
		return hub.InstalledPlugin{}, err
	} else {
		expectedRev = existing.Revision
		oldBundleDigest = existing.BundleSHA256
		oldBinaryDigest = existing.BinarySHA256
		oldSkillDigest = existing.SkillSHA256
		oldManifest = existing.Manifest
	}

	next := hub.InstalledPlugin{
		ID:           manifest.ID,
		Name:         manifest.Name,
		Version:      manifest.Version,
		BundleSHA256: bundleSHA,
		BinarySHA256: binarySHA,
		SkillSHA256:  skillSHA,
		PackageDir:   destDir,
		Manifest:     manifest,
		Enabled:      req.Enable,
	}

	// Atomically switch generation + revoke stale approvals + record optional grant in one SQLite tx.
	// Any change to bundle, binary, or SKILL digest, or added capabilities/miniapp/requires privileges revokes prior approvals.
	mustRevoke := isFirstInstall ||
		oldBundleDigest != bundleSHA ||
		oldBinaryDigest != binarySHA ||
		oldSkillDigest != skillSHA ||
		len(hub.ManifestPrivilegesAdded(oldManifest, manifest)) > 0
	var grant *hub.PluginApproval
	if req.Approve {
		normWS := normalizeApprovalWorkspace(req.ApproveWorkspace)
		if normWS == "" {
			rollbackDest()
			return hub.InstalledPlugin{}, fmt.Errorf("%w: explicit workspace required for plugin approval", hub.ErrPluginApprovalRequired)
		}
		grant = &hub.PluginApproval{
			PluginID:     manifest.ID,
			Workspace:    normWS,
			BundleSHA256: bundleSHA,
			BinarySHA256: binarySHA,
			ApprovedAt:   now,
		}
	}
	committed, err := s.store.CommitPluginGeneration(ctx, expectedRev, next, mustRevoke, grant)
	if err != nil {
		rollbackDest()
		return hub.InstalledPlugin{}, err
	}

	// Gracefully drain old-generation active leases (both in-process and cross-process flock).
	if oldBundleDigest != "" && oldBundleDigest != bundleSHA {
		if err := s.drainLeases(ctx, manifest.ID, oldBundleDigest); err != nil {
			return committed, err
		}
	}
	return committed, nil
}

// List returns all installed plugins in deterministic ID order.
func (s *PluginsService) List(ctx context.Context) ([]hub.InstalledPlugin, error) {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return s.store.ListPlugins(ctx)
}

// Get returns one installed plugin by ID.
func (s *PluginsService) Get(ctx context.Context, id string) (hub.InstalledPlugin, error) {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	defer done()
	return s.store.InstalledPlugin(ctx, id)
}

// SetEnabled toggles enablement using optimistic CAS revision checking.
func (s *PluginsService) SetEnabled(ctx context.Context, id string, expectedRevision uint64, enabled bool) (hub.InstalledPlugin, error) {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	defer done()
	return s.store.SetPluginEnabled(ctx, id, expectedRevision, enabled)
}

// Approve records explicit user consent bound to the plugin's exact bundle and
// binary SHA-256 fingerprint for an explicit non-empty workspace (never wildcard).
func (s *PluginsService) Approve(ctx context.Context, id, bundleDigest, workspace string) error {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	normWS := normalizeApprovalWorkspace(workspace)
	if normWS == "" {
		return fmt.Errorf("%w: explicit workspace required for plugin approval", hub.ErrPluginApprovalRequired)
	}
	installed, err := s.store.InstalledPlugin(ctx, id)
	if err != nil {
		return err
	}
	if bundleDigest != "" && installed.BundleSHA256 != bundleDigest {
		return fmt.Errorf("%w: approval fingerprint does not match installed generation", hub.ErrPluginDigestMismatch)
	}
	return s.store.SavePluginApproval(ctx, hub.PluginApproval{
		PluginID:     installed.ID,
		Workspace:    normWS,
		BundleSHA256: installed.BundleSHA256,
		BinarySHA256: installed.BinarySHA256,
		ApprovedAt:   s.now(),
	})
}

// Uninstall drains active process leases, removes the plugin and approvals from
// SQLite, and deletes only <DataDir>/plugins/packages/<id> (never workspace data).
// Generation lockfile inodes are retained so concurrent flock callers never split inodes.
func (s *PluginsService) Uninstall(ctx context.Context, id string) error {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if !hub.ValidPluginID(id) {
		return hub.ErrPluginNotFound
	}
	opMu := s.pluginLifecycleLock(id)
	opMu.Lock()
	defer opMu.Unlock()

	installed, err := s.store.InstalledPlugin(ctx, id)
	if err != nil {
		return err
	}
	lockFile, err := s.drainAllLeasesHoldLock(ctx, installed.ID, installed.BundleSHA256)
	if err != nil {
		return err
	}
	defer releaseGenerationSharedLock(lockFile)
	if err := s.store.DeletePlugin(ctx, id); err != nil {
		return err
	}
	if pkgBase, err := s.packagesBaseDir(); err == nil {
		_ = removeRelUnderBase(pkgBase, installed.ID)
	}
	return nil
}

// AcquireBinary verifies that plugin id is installed, enabled, approved for
// workspace (or globally), and that its host binary on disk still matches its
// pinned SHA-256, then registers and returns a tracked process lease.
func (s *PluginsService) AcquireBinary(ctx context.Context, id, workspace string) (*PluginBinaryLease, error) {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()

	normWS := normalizeApprovalWorkspace(workspace)
	if normWS == "" {
		return nil, hub.ErrPluginApprovalRequired
	}

	var (
		installed hub.InstalledPlugin
		target    hub.PluginBinaryTarget
		lockFile  *os.File
	)
	for attempt := 0; attempt < 3; attempt++ {
		initial, readErr := s.store.InstalledPlugin(ctx, id)
		if readErr != nil {
			return nil, readErr
		}
		lockPath, lockErr := s.generationLockPath(initial.ID, initial.BundleSHA256)
		if lockErr != nil {
			return nil, lockErr
		}
		lf, acquireErr := acquireGenerationSharedLock(lockPath)
		if acquireErr != nil {
			return nil, acquireErr
		}
		// Re-read registry and approvals while holding LOCK_SH so an upgrade
		// or uninstall cannot race between digest check and lease acquisition.
		current, curErr := s.store.InstalledPlugin(ctx, id)
		if curErr != nil {
			releaseGenerationSharedLock(lf)
			return nil, curErr
		}
		if current.BundleSHA256 != initial.BundleSHA256 {
			releaseGenerationSharedLock(lf)
			continue
		}
		if !current.Enabled {
			releaseGenerationSharedLock(lf)
			return nil, hub.ErrPluginNotEnabled
		}
		tgt, ok := current.Manifest.TargetFor(runtime.GOOS, runtime.GOARCH)
		if !ok || current.BinarySHA256 == "" {
			releaseGenerationSharedLock(lf)
			return nil, fmt.Errorf("%w: no native binary for %s-%s", hub.ErrInvalidPluginManifest, runtime.GOOS, runtime.GOARCH)
		}
		approvals, appErr := s.store.ListPluginApprovals(ctx, id)
		if appErr != nil {
			releaseGenerationSharedLock(lf)
			return nil, appErr
		}
		approved := false
		for _, a := range approvals {
			if a.BundleSHA256 == current.BundleSHA256 && a.BinarySHA256 == current.BinarySHA256 &&
				a.Workspace != "" && a.Workspace == normWS {
				approved = true
				break
			}
		}
		if !approved {
			releaseGenerationSharedLock(lf)
			return nil, hub.ErrPluginApprovalRequired
		}
		installed = current
		target = tgt
		lockFile = lf
		break
	}
	if lockFile == nil {
		return nil, fmt.Errorf("%w: plugin generation changed during acquire", hub.ErrPluginDigestMismatch)
	}

	// Re-verify the entire installed bundle (manifest + all declared files + binary SHA-256)
	// directly through *os.Root while holding LOCK_SH.
	verifiedManifest, actualBundleSHA, actualBinarySHA, _, err := verifyStagedBundle(ctx, installed.PackageDir, s.alvaVersion, false)
	if err != nil {
		releaseGenerationSharedLock(lockFile)
		return nil, err
	}
	if actualBundleSHA != installed.BundleSHA256 || actualBinarySHA != installed.BinarySHA256 || actualBinarySHA != target.SHA256 || verifiedManifest.ID != installed.ID || verifiedManifest.Version != installed.Version {
		releaseGenerationSharedLock(lockFile)
		return nil, fmt.Errorf("%w: plugin bundle tampered on disk", hub.ErrPluginDigestMismatch)
	}

	key := pluginLeaseKey{id: installed.ID, digest: installed.BundleSHA256}
	s.mu.Lock()
	s.leases[key]++
	s.mu.Unlock()

	binPath := filepath.Join(installed.PackageDir, filepath.FromSlash(target.Path))
	return &PluginBinaryLease{
		Path:     binPath,
		Digest:   actualBinarySHA,
		Manifest: installed.Manifest,
		release: func() {
			releaseGenerationSharedLock(lockFile)
			s.releaseLease(key)
		},
	}, nil
}

// AcquireMiniapp verifies that plugin id is installed, enabled, declares an L2
// miniapp, has explicit user approval bound to its current BundleSHA256/BinarySHA256
// for workspace, and still passes full bundle integrity verification on disk,
// returning a tracked generation lease holding LOCK_SH until Release.
func (s *PluginsService) AcquireMiniapp(ctx context.Context, id, workspace string) (*PluginMiniappLease, error) {
	ctx, done, err := s.owner.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()

	normWS := normalizeApprovalWorkspace(workspace)
	if normWS == "" {
		return nil, hub.ErrPluginApprovalRequired
	}

	var (
		installed hub.InstalledPlugin
		lockFile  *os.File
	)
	for attempt := 0; attempt < 3; attempt++ {
		initial, readErr := s.store.InstalledPlugin(ctx, id)
		if readErr != nil {
			return nil, readErr
		}
		lockPath, lockErr := s.generationLockPath(initial.ID, initial.BundleSHA256)
		if lockErr != nil {
			return nil, lockErr
		}
		lf, acquireErr := acquireGenerationSharedLock(lockPath)
		if acquireErr != nil {
			return nil, acquireErr
		}
		// Re-read registry and approvals while holding LOCK_SH so an upgrade
		// or uninstall cannot race between digest check and lease acquisition.
		current, curErr := s.store.InstalledPlugin(ctx, id)
		if curErr != nil {
			releaseGenerationSharedLock(lf)
			return nil, curErr
		}
		if current.BundleSHA256 != initial.BundleSHA256 {
			releaseGenerationSharedLock(lf)
			continue
		}
		if !current.Enabled {
			releaseGenerationSharedLock(lf)
			return nil, hub.ErrPluginNotEnabled
		}
		if current.Manifest.Miniapp == nil {
			releaseGenerationSharedLock(lf)
			return nil, fmt.Errorf("%w: plugin %q does not declare a miniapp", hub.ErrInvalidPluginManifest, id)
		}
		approvals, appErr := s.store.ListPluginApprovals(ctx, id)
		if appErr != nil {
			releaseGenerationSharedLock(lf)
			return nil, appErr
		}
		approved := false
		for _, a := range approvals {
			if a.BundleSHA256 == current.BundleSHA256 && a.BinarySHA256 == current.BinarySHA256 &&
				a.Workspace != "" && a.Workspace == normWS {
				approved = true
				break
			}
		}
		if !approved {
			releaseGenerationSharedLock(lf)
			return nil, hub.ErrPluginApprovalRequired
		}
		installed = current
		lockFile = lf
		break
	}
	if lockFile == nil {
		return nil, fmt.Errorf("%w: plugin generation changed during acquire", hub.ErrPluginDigestMismatch)
	}

	verifiedManifest, actualBundleSHA, actualBinarySHA, _, err := verifyStagedBundle(ctx, installed.PackageDir, s.alvaVersion, false)
	if err != nil {
		releaseGenerationSharedLock(lockFile)
		return nil, err
	}
	if actualBundleSHA != installed.BundleSHA256 || actualBinarySHA != installed.BinarySHA256 || verifiedManifest.ID != installed.ID || verifiedManifest.Version != installed.Version {
		releaseGenerationSharedLock(lockFile)
		return nil, fmt.Errorf("%w: plugin bundle tampered on disk", hub.ErrPluginDigestMismatch)
	}

	key := pluginLeaseKey{id: installed.ID, digest: installed.BundleSHA256}
	s.mu.Lock()
	s.leases[key]++
	s.mu.Unlock()

	return &PluginMiniappLease{
		Plugin: installed,
		release: func() {
			releaseGenerationSharedLock(lockFile)
			s.releaseLease(key)
		},
	}, nil
}

func (s *PluginsService) releaseLease(key pluginLeaseKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leases[key] > 1 {
		s.leases[key]--
		return
	}
	delete(s.leases, key)
	for _, ch := range s.drainCh[key] {
		close(ch)
	}
	delete(s.drainCh, key)
}

func (s *PluginsService) drainLeases(ctx context.Context, id, digest string) error {
	key := pluginLeaseKey{id: id, digest: digest}
	for {
		s.mu.Lock()
		if s.leases[key] == 0 {
			s.mu.Unlock()
			break
		}
		ch := make(chan struct{})
		s.drainCh[key] = append(s.drainCh[key], ch)
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	lockPath, err := s.generationLockPath(id, digest)
	if err != nil {
		return err
	}
	return drainGenerationExclusiveLock(ctx, lockPath)
}

func (s *PluginsService) drainAllLeasesHoldLock(ctx context.Context, id, activeDigest string) (*os.File, error) {
	for {
		s.mu.Lock()
		var waitCh chan struct{}
		for key, count := range s.leases {
			if key.id == id && count > 0 {
				waitCh = make(chan struct{})
				s.drainCh[key] = append(s.drainCh[key], waitCh)
				break
			}
		}
		s.mu.Unlock()
		if waitCh == nil {
			break
		}
		select {
		case <-waitCh:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if activeDigest == "" {
		return nil, nil
	}
	lockPath, err := s.generationLockPath(id, activeDigest)
	if err != nil {
		return nil, err
	}
	return holdExclusiveFileLock(ctx, lockPath)
}

// RenderDeclarativePanel invokes an installed plugin's panel-view driver under
// a verified binary lease and the service owner context with bounded stdout (<= 2 MiB) and timeout.
func (s *PluginsService) RenderDeclarativePanel(ctx context.Context, id, workspace string) (hub.DeclarativePanelView, error) {
	ownerCtx, done, err := s.owner.begin(ctx)
	if err != nil {
		return hub.DeclarativePanelView{}, err
	}
	defer done()
	lease, err := s.AcquireBinary(ownerCtx, id, workspace)
	if err != nil {
		return hub.DeclarativePanelView{}, err
	}
	defer lease.Release()

	absWS := normalizeApprovalWorkspace(workspace)
	args := []string{"panel-view", "--root", absWS, "--json"}
	if lease.Manifest.RightPanel != nil && len(lease.Manifest.RightPanel.DriverArgs) > 0 {
		args = make([]string, len(lease.Manifest.RightPanel.DriverArgs))
		for i, a := range lease.Manifest.RightPanel.DriverArgs {
			args[i] = strings.ReplaceAll(a, "${WORKSPACE_ROOT}", absWS)
		}
	}

	// Always cap panel rendering at pluginPanelTimeout even when caller ctx has a longer deadline.
	runCtx, cancel := context.WithTimeout(ownerCtx, pluginPanelTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, lease.Path, args...)
	cmd.Dir = absWS
	cmd.Env = MinimalPluginEnv()
	PreparePluginCommand(cmd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return hub.DeclarativePanelView{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, limit: 16 << 10}
	if err := cmd.Start(); err != nil {
		return hub.DeclarativePanelView{}, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(stdoutPipe, maxPluginPanelOutputBytes+1))
	waitErr := cmd.Wait()
	if readErr != nil {
		return hub.DeclarativePanelView{}, readErr
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return hub.DeclarativePanelView{}, fmt.Errorf("plugin panel-view failed: %w: %s", waitErr, msg)
		}
		return hub.DeclarativePanelView{}, fmt.Errorf("plugin panel-view failed: %w", waitErr)
	}
	if int64(len(raw)) > maxPluginPanelOutputBytes {
		return hub.DeclarativePanelView{}, errors.New("plugin panel-view output exceeds 2 MiB budget")
	}
	var view hub.DeclarativePanelView
	if err := json.Unmarshal(raw, &view); err != nil {
		return hub.DeclarativePanelView{}, fmt.Errorf("invalid declarative panel JSON: %w", err)
	}
	if err := view.Validate(); err != nil {
		return hub.DeclarativePanelView{}, err
	}
	if view.PluginID == "" {
		view.PluginID = lease.Manifest.ID
	}
	return view, nil
}

// ExternalMCPConfig returns an upgrade-proof MCP configuration snippet pointing
// external Agents (Claude Code, Codex, Pi, DeepSeek Harness) through the stable
// first-party `alva-hub plugin-exec` broker rather than versioned binary paths.
func (s *PluginsService) ExternalMCPConfig(ctx context.Context, id, workspace string) (map[string]any, error) {
	installed, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if installed.Manifest.MCP == nil {
		return nil, fmt.Errorf("%w: plugin %q does not declare an MCP server", hub.ErrInvalidPluginManifest, id)
	}
	wsArg := strings.TrimSpace(workspace)
	if wsArg == "" {
		wsArg = "."
	}
	serverName := installed.Manifest.MCP.Name
	args := []string{"plugin-exec", "--data-dir", s.dataDir, "--plugin", installed.ID, "--workspace", wsArg, "--", "mcp"}
	return map[string]any{
		"mcpServers": map[string]any{
			serverName: map[string]any{
				"command": s.hubExecutable,
				"args":    args,
			},
		},
	}, nil
}

// MinimalPluginEnv returns a scrubbed environment allowlist for plugin helper
// processes so ambient parent API keys and credentials are never leaked.
func MinimalPluginEnv() []string {
	env := make([]string, 0, 6)
	for _, key := range []string{"PATH", "HOME", "TMPDIR", "USER", "LANG", "LC_ALL"} {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	return env
}

func normalizeApprovalWorkspace(workspace string) string {
	w := strings.TrimSpace(workspace)
	if w == "" {
		return ""
	}
	if abs, err := filepath.Abs(w); err == nil {
		w = filepath.Clean(abs)
	} else {
		w = filepath.Clean(w)
	}
	if resolved, err := filepath.EvalSymlinks(w); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return w
}

// removeRelUnderBase removes rel strictly inside baseDir via *os.Root without
// ever following symlinks or escaping baseDir.
func removeRelUnderBase(baseDir, rel string) error {
	if !hub.ValidPluginRelPath(rel) {
		return fmt.Errorf("%w: invalid relative cleanup path %q", hub.ErrInvalidPluginManifest, rel)
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return removeInRoot(root, rel, 0)
}

func removeInRoot(root *os.Root, rel string, depth int) error {
	if depth > maxPluginDepth+4 {
		return errors.New("cleanup path depth exceeded")
	}
	st, err := root.Lstat(rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
		f, err := root.Open(rel)
		if err != nil {
			return err
		}
		entries, readErr := f.ReadDir(-1)
		_ = f.Close()
		if readErr != nil {
			return readErr
		}
		for _, entry := range entries {
			if err := removeInRoot(root, rel+"/"+entry.Name(), depth+1); err != nil {
				return err
			}
		}
	}
	return root.Remove(rel)
}

type limitedWriter struct {
	w       *bytes.Buffer
	limit   int
	written int
}

func (lw *limitedWriter) Write(p []byte) (int, error) {
	rem := lw.limit - lw.written
	if rem > 0 {
		chunk := p
		if len(chunk) > rem {
			chunk = chunk[:rem]
		}
		_, _ = lw.w.Write(chunk)
		lw.written += len(chunk)
	}
	return len(p), nil
}

func randomHexToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type stagingBudget struct {
	files int
	bytes int64
}

func (b *stagingBudget) addFile(size int64) error {
	b.files++
	if b.files > maxPluginFiles {
		return fmt.Errorf("%w: plugin exceeds %d file limit", hub.ErrInvalidPluginManifest, maxPluginFiles)
	}
	if size < 0 || b.bytes+size > maxPluginArchiveBytes {
		return fmt.Errorf("%w: plugin exceeds %d byte size limit", hub.ErrInvalidPluginManifest, maxPluginArchiveBytes)
	}
	b.bytes += size
	return nil
}

func extractDirToStaging(ctx context.Context, srcDir, dstDir string) error {
	srcRoot, err := os.OpenRoot(srcDir)
	if err != nil {
		return err
	}
	defer srcRoot.Close()
	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		return err
	}
	defer dstRoot.Close()

	var budget stagingBudget
	return copyRootTree(ctx, srcRoot, dstRoot, "", 0, &budget)
}

func copyRootTree(ctx context.Context, srcRoot, dstRoot *os.Root, rel string, depth int, budget *stagingBudget) error {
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
		st, err := srcRoot.Lstat(childRel)
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlinks forbidden in plugin bundle (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		if st.IsDir() {
			if err := dstRoot.Mkdir(childRel, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err := copyRootTree(ctx, srcRoot, dstRoot, childRel, depth+1, budget); err != nil {
				return err
			}
			continue
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file forbidden in plugin bundle (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		if isHardlinked(st) {
			return fmt.Errorf("%w: hardlinked file forbidden in plugin bundle (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		if err := budget.addFile(st.Size()); err != nil {
			return err
		}
		if err := copyRegularBetweenRoots(ctx, srcRoot, dstRoot, childRel, st.Size(), st.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func copyRegularBetweenRoots(ctx context.Context, srcRoot, dstRoot *os.Root, rel string, expectedSize int64, perm fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	in, err := srcRoot.Open(rel)
	if err != nil {
		return err
	}
	defer in.Close()
	mode := fs.FileMode(0o600)
	if perm&0o111 != 0 {
		mode = 0o700
	}
	out, err := dstRoot.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(in, expectedSize+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != expectedSize {
		return fmt.Errorf("%w: file size changed during staging (%s)", hub.ErrInvalidPluginManifest, rel)
	}
	return nil
}

func ensureRootParents(dstRoot *os.Root, rel string) error {
	dir := path.Dir(rel)
	if dir == "." || dir == "" {
		return nil
	}
	parts := strings.Split(dir, "/")
	if len(parts) > maxPluginDepth {
		return fmt.Errorf("%w: plugin archive depth exceeds %d", hub.ErrInvalidPluginManifest, maxPluginDepth)
	}
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		if err := dstRoot.Mkdir(cur, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

func extractZipToStaging(ctx context.Context, zipPath, dstDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("%w: open zip: %v", hub.ErrInvalidPluginManifest, err)
	}
	defer zr.Close()

	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		return err
	}
	defer dstRoot.Close()

	var budget stagingBudget
	if len(zr.File) > maxPluginArchiveEntries {
		return fmt.Errorf("%w: zip archive exceeds entry limit (%d)", hub.ErrInvalidPluginManifest, maxPluginArchiveEntries)
	}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink forbidden in zip archive (%s)", hub.ErrInvalidPluginManifest, f.Name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if mode != 0 && !mode.IsRegular() {
			return fmt.Errorf("%w: non-regular entry forbidden in zip archive (%s)", hub.ErrInvalidPluginManifest, f.Name)
		}
		rel := strings.TrimPrefix(f.Name, "./")
		if !hub.ValidPluginRelPath(rel) {
			return fmt.Errorf("%w: invalid archive path %q", hub.ErrInvalidPluginManifest, f.Name)
		}
		if strings.Count(rel, "/") > maxPluginDepth {
			return fmt.Errorf("%w: archive depth exceeds %d (%s)", hub.ErrInvalidPluginManifest, maxPluginDepth, rel)
		}
		if err := ensureRootParents(dstRoot, rel); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		perm := fs.FileMode(0o600)
		if mode&0o111 != 0 {
			perm = 0o700
		}
		out, err := dstRoot.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
		if err != nil {
			rc.Close()
			return err
		}
		remaining := maxPluginArchiveBytes - budget.bytes
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		rcErr := rc.Close()
		outErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if rcErr != nil {
			return rcErr
		}
		if outErr != nil {
			return outErr
		}
		if err := budget.addFile(n); err != nil {
			return err
		}
	}
	return nil
}

func extractTarGzToStaging(ctx context.Context, archivePath, dstDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(io.LimitReader(f, maxPluginArchiveBytes+1))
	if err != nil {
		return fmt.Errorf("%w: open gzip: %v", hub.ErrInvalidPluginManifest, err)
	}
	defer gz.Close()

	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		return err
	}
	defer dstRoot.Close()

	tr := tar.NewReader(io.LimitReader(gz, maxPluginArchiveBytes*2))
	var budget stagingBudget
	entryCount := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: read tar: %v", hub.ErrInvalidPluginManifest, err)
		}
		entryCount++
		if entryCount > maxPluginArchiveEntries {
			return fmt.Errorf("%w: tar archive exceeds entry limit (%d)", hub.ErrInvalidPluginManifest, maxPluginArchiveEntries)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg, tar.TypeRegA:
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		default:
			return fmt.Errorf("%w: non-regular entry forbidden in tar archive (%s)", hub.ErrInvalidPluginManifest, hdr.Name)
		}
		rel := strings.TrimPrefix(hdr.Name, "./")
		if !hub.ValidPluginRelPath(rel) {
			return fmt.Errorf("%w: invalid archive path %q", hub.ErrInvalidPluginManifest, hdr.Name)
		}
		if strings.Count(rel, "/") > maxPluginDepth {
			return fmt.Errorf("%w: archive depth exceeds %d (%s)", hub.ErrInvalidPluginManifest, maxPluginDepth, rel)
		}
		if err := ensureRootParents(dstRoot, rel); err != nil {
			return err
		}
		perm := fs.FileMode(0o600)
		if hdr.Mode&0o111 != 0 {
			perm = 0o700
		}
		out, err := dstRoot.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		remaining := maxPluginArchiveBytes - budget.bytes
		n, copyErr := io.Copy(out, io.LimitReader(tr, remaining+1))
		outErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if outErr != nil {
			return outErr
		}
		if err := budget.addFile(n); err != nil {
			return err
		}
	}
	return nil
}

func verifyStagedBundle(ctx context.Context, dir, hostAlvaVersion string, ensureBinExec bool) (hub.PluginManifest, string, string, string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return hub.PluginManifest{}, "", "", "", err
	}
	defer root.Close()

	manifestBytes, err := readRegularInRoot(ctx, root, "alva-plugin.json", hub.MaxPluginManifestBytes)
	if err != nil {
		return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: read alva-plugin.json: %v", hub.ErrInvalidPluginManifest, err)
	}
	manifest, err := hub.ParsePluginManifest(manifestBytes)
	if err != nil {
		return hub.PluginManifest{}, "", "", "", err
	}

	hostVer, err := hub.ParseSemVer(hostAlvaVersion)
	if err != nil {
		return hub.PluginManifest{}, "", "", "", err
	}
	minVer, err := hub.ParseSemVer(manifest.MinAlvaVersion)
	if err != nil {
		return hub.PluginManifest{}, "", "", "", err
	}
	if hub.CompareSemVer(hostVer, minVer) < 0 {
		return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: plugin requires Alva >= %s (host is %s)", hub.ErrInvalidPluginManifest, manifest.MinAlvaVersion, hostAlvaVersion)
	}

	// Enumerate every file inside staging root and verify zero symlinks + exact SHA-256s.
	actualFiles := make(map[string]fileDigest)
	if err := walkRootDigests(ctx, root, "", 0, actualFiles); err != nil {
		return hub.PluginManifest{}, "", "", "", err
	}

	if len(manifest.Files) == 0 {
		return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: manifest.files SHA-256 map is required", hub.ErrInvalidPluginManifest)
	}
	for rel, expectedSHA := range manifest.Files {
		got, ok := actualFiles[rel]
		if !ok {
			return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: declared file missing (%s)", hub.ErrPluginDigestMismatch, rel)
		}
		if got.sha256 != expectedSHA {
			return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: SHA-256 mismatch for %s", hub.ErrPluginDigestMismatch, rel)
		}
	}
	// Reject undeclared extra files (every file other than alva-plugin.json must be in manifest.files).
	for rel := range actualFiles {
		if rel == "alva-plugin.json" {
			continue
		}
		if _, ok := manifest.Files[rel]; !ok {
			return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: undeclared file in plugin bundle (%s)", hub.ErrInvalidPluginManifest, rel)
		}
	}

	// Verify declared platform targets.
	for platformKey, target := range manifest.Targets {
		got, ok := actualFiles[target.Path]
		if !ok {
			return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: target %s binary missing (%s)", hub.ErrPluginDigestMismatch, platformKey, target.Path)
		}
		if got.sha256 != target.SHA256 {
			return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: target %s binary SHA-256 mismatch", hub.ErrPluginDigestMismatch, platformKey)
		}
		if ensureBinExec {
			_ = os.Chmod(filepath.Join(dir, filepath.FromSlash(target.Path)), 0o700)
		}
	}

	var binarySHA string
	if hostTarget, ok := manifest.TargetFor(runtime.GOOS, runtime.GOARCH); ok {
		binarySHA = hostTarget.SHA256
	} else if (manifest.MCP != nil && manifest.MCP.UsePluginBinary) || (manifest.RightPanel != nil && manifest.RightPanel.Renderer == "declarative.v1") {
		return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: plugin has no binary target for %s-%s", hub.ErrInvalidPluginManifest, runtime.GOOS, runtime.GOARCH)
	}

	var skillSHA string
	if manifest.Skill != nil {
		got, ok := actualFiles[manifest.Skill.Path]
		if !ok {
			return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: declared skill file missing (%s)", hub.ErrInvalidPluginManifest, manifest.Skill.Path)
		}
		skillSHA = got.sha256
	}
	if manifest.Miniapp != nil {
		if _, ok := actualFiles[manifest.Miniapp.Entry]; !ok {
			return hub.PluginManifest{}, "", "", "", fmt.Errorf("%w: declared miniapp entry missing (%s)", hub.ErrInvalidPluginManifest, manifest.Miniapp.Entry)
		}
	}

	// Compute deterministic framed bundle SHA-256 over all files (including alva-plugin.json).
	keys := make([]string, 0, len(actualFiles))
	for k := range actualFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	_, _ = h.Write([]byte("alva.plugin.v1\x00"))
	for _, k := range keys {
		fd := actualFiles[k]
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00%s\n", k, fd.size, fd.sha256)
	}
	bundleSHA := hex.EncodeToString(h.Sum(nil))
	return manifest, bundleSHA, binarySHA, skillSHA, nil
}

type fileDigest struct {
	size   int64
	sha256 string
}

func walkRootDigests(ctx context.Context, root *os.Root, rel string, depth int, out map[string]fileDigest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > maxPluginDepth {
		return fmt.Errorf("%w: directory depth exceeds %d", hub.ErrInvalidPluginManifest, maxPluginDepth)
	}
	openName := "."
	if rel != "" {
		openName = rel
	}
	dirFile, err := root.Open(openName)
	if err != nil {
		return err
	}
	entries, err := dirFile.ReadDir(-1)
	dirFile.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		childRel := entry.Name()
		if rel != "" {
			childRel = rel + "/" + childRel
		}
		st, err := root.Lstat(childRel)
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink forbidden (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		if st.IsDir() {
			if err := walkRootDigests(ctx, root, childRel, depth+1, out); err != nil {
				return err
			}
			continue
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file forbidden (%s)", hub.ErrInvalidPluginManifest, childRel)
		}
		digest, size, err := hashRegularInRoot(ctx, root, childRel, maxPluginArchiveBytes)
		if err != nil {
			return err
		}
		out[childRel] = fileDigest{size: size, sha256: digest}
	}
	return nil
}

func readRegularInRoot(ctx context.Context, root *os.Root, rel string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 || st.Size() > limit {
		return nil, fmt.Errorf("%w: invalid regular file %s", hub.ErrInvalidPluginManifest, rel)
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: file %s exceeds limit", hub.ErrInvalidPluginManifest, rel)
	}
	return data, nil
}

func hashRegularInRoot(ctx context.Context, root *os.Root, rel string, limit int64) (string, int64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	st, err := root.Lstat(rel)
	if err != nil {
		return "", 0, err
	}
	if !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 || st.Size() > limit {
		return "", 0, fmt.Errorf("%w: invalid regular file %s", hub.ErrInvalidPluginManifest, rel)
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, limit+1))
	if err != nil {
		return "", 0, err
	}
	if n > limit {
		return "", 0, fmt.Errorf("%w: file %s exceeds limit", hub.ErrInvalidPluginManifest, rel)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
