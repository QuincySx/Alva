// Package pluginexec implements the standalone first-party broker for
// executing approved Hub plugin binaries against plugins/registry.sqlite.
// It deliberately avoids apps/hub/product, bootstrap, harness, and workbench
// so cmd/alva-plugin-exec stays tiny and independent.
package pluginexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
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

	"github.com/QuincySx/Alva/apps/hub"
	productsqlite "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/cmd/internal/cliutil"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

const (
	maxPluginFiles = 256
	maxPluginDepth = 16
	maxPluginBytes = 32 << 20
)

// Run executes an installed, enabled, approved Hub plugin binary with explicit
// --data-dir, --plugin, and --workspace flags. It opens only plugins/registry.sqlite
// (never product.sqlite or native session storage).
func Run(ctx context.Context, args []string, input io.Reader, output, diagnostic io.Writer) (retErr error) {
	flags := flag.NewFlagSet("alva-plugin-exec", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	dataDir := flags.String("data-dir", "", "explicit Hub data directory (or ALVA_HUB_DATA_DIR)")
	pluginID := flags.String("plugin", "", "installed plugin ID")
	workspace := flags.String("workspace", ".", "workspace directory path")
	if err := flags.Parse(args); err != nil {
		return cliutil.FlagError(err)
	}
	resolvedDataDir := strings.TrimSpace(*dataDir)
	if resolvedDataDir == "" {
		resolvedDataDir = strings.TrimSpace(os.Getenv("ALVA_HUB_DATA_DIR"))
	}
	if resolvedDataDir == "" {
		return errors.New("plugin-exec requires --data-dir (or ALVA_HUB_DATA_DIR)")
	}
	id := strings.TrimSpace(*pluginID)
	if id == "" {
		return errors.New("plugin-exec requires --plugin <id>")
	}
	absWS := normalizeWorkspace(*workspace)
	absDataDir, err := filepath.Abs(resolvedDataDir)
	if err != nil {
		return err
	}

	registry, err := productsqlite.OpenPluginRegistry(ctx, filepath.Join(absDataDir, "plugins"))
	if err != nil {
		return fmt.Errorf("open plugin registry: %w", err)
	}
	defer func() {
		retErr = errors.Join(retErr, registry.Close())
	}()

	locksDir, err := privatefs.EnsureDir(filepath.Join(absDataDir, "plugins", "locks"))
	if err != nil {
		return err
	}
	var (
		installed   hub.InstalledPlugin
		target      hub.PluginBinaryTarget
		releaseLock func()
	)
	for attempt := 0; attempt < 3; attempt++ {
		initial, readErr := registry.InstalledPlugin(ctx, id)
		if readErr != nil {
			return readErr
		}
		short := initial.BundleSHA256
		if len(short) > 16 {
			short = short[:16]
		}
		rl, lockErr := acquireSharedLock(filepath.Join(locksDir, initial.ID+"-"+short+".lock"))
		if lockErr != nil {
			return lockErr
		}
		// Re-read registry and approvals under LOCK_SH so concurrent upgrade/uninstall cannot race verification.
		current, curErr := registry.InstalledPlugin(ctx, id)
		if curErr != nil {
			rl()
			return curErr
		}
		if current.BundleSHA256 != initial.BundleSHA256 {
			rl()
			continue
		}
		if !current.Enabled {
			rl()
			return hub.ErrPluginNotEnabled
		}
		tgt, ok := current.Manifest.TargetFor(runtime.GOOS, runtime.GOARCH)
		if !ok || current.BinarySHA256 == "" {
			rl()
			return fmt.Errorf("%w: no native binary for %s-%s", hub.ErrInvalidPluginManifest, runtime.GOOS, runtime.GOARCH)
		}
		approvals, appErr := registry.ListPluginApprovals(ctx, id)
		if appErr != nil {
			rl()
			return appErr
		}
		approved := false
		for _, a := range approvals {
			if a.BundleSHA256 == current.BundleSHA256 && a.BinarySHA256 == current.BinarySHA256 &&
				a.Workspace != "" && a.Workspace == absWS {
				approved = true
				break
			}
		}
		if !approved {
			rl()
			return hub.ErrPluginApprovalRequired
		}
		installed = current
		target = tgt
		releaseLock = rl
		break
	}
	if releaseLock == nil {
		return fmt.Errorf("%w: plugin generation changed during acquire", hub.ErrPluginDigestMismatch)
	}
	defer releaseLock()

	verifiedManifest, actualBundleSHA, actualBinarySHA, err := verifyBundle(ctx, installed.PackageDir)
	if err != nil {
		return err
	}
	if actualBundleSHA != installed.BundleSHA256 || actualBinarySHA != installed.BinarySHA256 || actualBinarySHA != target.SHA256 ||
		verifiedManifest.ID != installed.ID || verifiedManifest.Version != installed.Version {
		return fmt.Errorf("%w: plugin bundle tampered on disk", hub.ErrPluginDigestMismatch)
	}

	pluginArgs := flags.Args()
	if len(pluginArgs) == 0 && installed.Manifest.MCP != nil && len(installed.Manifest.MCP.Args) > 0 {
		pluginArgs = installed.Manifest.MCP.Args
	} else if len(pluginArgs) == 1 && pluginArgs[0] == "mcp" && installed.Manifest.MCP != nil && len(installed.Manifest.MCP.Args) > 0 {
		pluginArgs = installed.Manifest.MCP.Args
	}
	finalArgs := make([]string, len(pluginArgs))
	for i, arg := range pluginArgs {
		finalArgs[i] = strings.ReplaceAll(arg, "${WORKSPACE_ROOT}", absWS)
	}

	binPath := filepath.Join(installed.PackageDir, filepath.FromSlash(target.Path))
	cmd := exec.CommandContext(ctx, binPath, finalArgs...)
	cmd.Dir = absWS
	cmd.Env = minimalPluginEnv()
	cmd.Stdin = input
	cmd.Stdout = output
	cmd.Stderr = diagnostic
	preparePluginCommand(cmd)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}

func normalizeWorkspace(raw string) string {
	ws := strings.TrimSpace(raw)
	if ws == "" {
		ws = "."
	}
	if abs, err := filepath.Abs(ws); err == nil {
		ws = filepath.Clean(abs)
	} else {
		ws = filepath.Clean(ws)
	}
	if resolved, err := filepath.EvalSymlinks(ws); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return ws
}

func minimalPluginEnv() []string {
	env := make([]string, 0, 6)
	for _, key := range []string{"PATH", "HOME", "TMPDIR", "USER", "LANG", "LC_ALL"} {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	return env
}

type fileDigest struct {
	size   int64
	sha256 string
}

func verifyBundle(ctx context.Context, dir string) (hub.PluginManifest, string, string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return hub.PluginManifest{}, "", "", err
	}
	defer root.Close()

	manifestBytes, err := readRegularInRoot(root, "alva-plugin.json", hub.MaxPluginManifestBytes)
	if err != nil {
		return hub.PluginManifest{}, "", "", fmt.Errorf("%w: read alva-plugin.json: %v", hub.ErrInvalidPluginManifest, err)
	}
	manifest, err := hub.ParsePluginManifest(manifestBytes)
	if err != nil {
		return hub.PluginManifest{}, "", "", err
	}

	actualFiles := make(map[string]fileDigest)
	if err := walkRootDigests(ctx, root, "", 0, actualFiles); err != nil {
		return hub.PluginManifest{}, "", "", err
	}
	if len(manifest.Files) == 0 {
		return hub.PluginManifest{}, "", "", fmt.Errorf("%w: manifest.files SHA-256 map is required", hub.ErrInvalidPluginManifest)
	}
	for rel, expectedSHA := range manifest.Files {
		got, ok := actualFiles[rel]
		if !ok {
			return hub.PluginManifest{}, "", "", fmt.Errorf("%w: declared file missing (%s)", hub.ErrPluginDigestMismatch, rel)
		}
		if got.sha256 != expectedSHA {
			return hub.PluginManifest{}, "", "", fmt.Errorf("%w: SHA-256 mismatch for %s", hub.ErrPluginDigestMismatch, rel)
		}
	}
	for rel := range actualFiles {
		if rel == "alva-plugin.json" {
			continue
		}
		if _, ok := manifest.Files[rel]; !ok {
			return hub.PluginManifest{}, "", "", fmt.Errorf("%w: undeclared file in plugin bundle (%s)", hub.ErrInvalidPluginManifest, rel)
		}
	}
	hostTarget, ok := manifest.TargetFor(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return hub.PluginManifest{}, "", "", fmt.Errorf("%w: plugin has no binary target for %s-%s", hub.ErrInvalidPluginManifest, runtime.GOOS, runtime.GOARCH)
	}
	gotBin, ok := actualFiles[hostTarget.Path]
	if !ok || gotBin.sha256 != hostTarget.SHA256 {
		return hub.PluginManifest{}, "", "", fmt.Errorf("%w: target binary SHA-256 mismatch", hub.ErrPluginDigestMismatch)
	}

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
	return manifest, hex.EncodeToString(h.Sum(nil)), hostTarget.SHA256, nil
}

func readRegularInRoot(root *os.Root, rel string, limit int64) ([]byte, error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", rel)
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
		return nil, fmt.Errorf("file exceeds limit: %s", rel)
	}
	return data, nil
}

func walkRootDigests(ctx context.Context, root *os.Root, relDir string, depth int, out map[string]fileDigest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > maxPluginDepth {
		return fmt.Errorf("%w: bundle nesting exceeds %d", hub.ErrInvalidPluginManifest, maxPluginDepth)
	}
	openPath := "."
	if relDir != "" {
		openPath = relDir
	}
	d, err := root.Open(openPath)
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if len(out) >= maxPluginFiles {
			return fmt.Errorf("%w: bundle file count exceeds %d", hub.ErrInvalidPluginManifest, maxPluginFiles)
		}
		name := entry.Name()
		rel := name
		if relDir != "" {
			rel = path.Join(relDir, name)
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink forbidden in bundle (%s)", hub.ErrInvalidPluginManifest, rel)
		}
		if entry.IsDir() {
			if err := walkRootDigests(ctx, root, rel, depth+1, out); err != nil {
				return err
			}
			continue
		}
		info, err := root.Lstat(rel)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular entry forbidden (%s)", hub.ErrInvalidPluginManifest, rel)
		}
		f, err := root.Open(rel)
		if err != nil {
			return err
		}
		h := sha256.New()
		n, copyErr := io.Copy(h, io.LimitReader(f, maxPluginBytes+1))
		_ = f.Close()
		if copyErr != nil {
			return copyErr
		}
		if n > maxPluginBytes {
			return fmt.Errorf("%w: file exceeds %d bytes (%s)", hub.ErrInvalidPluginManifest, maxPluginBytes, rel)
		}
		out[rel] = fileDigest{size: n, sha256: hex.EncodeToString(h.Sum(nil))}
	}
	return nil
}
