//go:build desktop && !smoke && unix

package main

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

func TestHostedHubReal(t *testing.T) {
	exe := os.Getenv("ALVA_HOST_BINARY")
	if exe == "" {
		t.Skip("requires built desktop and private hc")
	}
	p := hostProfile{Directory: filepath.Join(t.TempDir(), "data")}
	// Simulate the user's temp cleanup, never touch the machine's real TMPDIR.
	scratch := filepath.Join(t.TempDir(), "scratch")
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scratch)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	lost := func(e error) { t.Error(e) }
	start := func() *hosted {
		h, e := launchHost(ctx, p, exe, lost)
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	h := start()
	defer func() {
		if h != nil {
			if e := h.close(ctx); e != nil {
				t.Error(e)
			}
		}
	}()
	c := h.lease.Client
	if c.Preferences == nil || c.LocalEngines == nil {
		t.Fatal("missing capabilities")
	}
	if _, e := launchHost(ctx, p, exe, lost); e == nil {
		t.Fatal("duplicate desktop")
	}
	if err := os.RemoveAll(scratch); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	if err := h.reconnect(ctx); err != nil {
		t.Fatal("reconnect after temp cleanup", err)
	}
	project := t.TempDir()
	for _, name := range []string{"one.txt", "two.txt", "three.txt"} {
		if e := os.WriteFile(filepath.Join(project, name), []byte("source data"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	session, e := c.Create(ctx, "desktop IPC", project)
	if e != nil {
		t.Fatal(e)
	}
	detail, e := c.Workspace.Detail(ctx, session.ID)
	if e != nil || detail.Session.Title != "desktop IPC" {
		t.Fatal(e, detail.Session.Title)
	}
	if _, e = c.Workspace.Detail(ctx, "missing"); !errors.Is(e, hub.ErrNotFound) {
		t.Fatal("missing sentinel", e)
	}
	if _, e = c.Transcripts.Tail(ctx, session.ID); e != nil {
		t.Fatal(e)
	}
	first := 0
	listing, e := c.ListWorkspaceDirectoryProgress(ctx, session.ID, detail.Session.ActiveBranchID, ".", 1, func(chunk product.WorkspaceDirectoryListing) { first = len(chunk.Entries) })
	if e != nil || first != 1 || len(listing.Entries) != 3 {
		t.Fatal("directory", first, len(listing.Entries), e)
	}
	tab, e := c.WorkspaceFileTab(ctx, session.ID, "one.txt")
	if e != nil {
		t.Fatal(e)
	}
	if tab.File == nil {
		t.Fatal("missing file binding")
	}
	page, e := c.ReadWorkspaceFileBytes(ctx, session.ID, product.WorkspaceReferenceSelection(*tab.File), 0)
	if e != nil || string(page.Data) != "source data" {
		t.Fatal("preview", e, len(page.Data))
	}
	watch, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	changed := make(chan struct{}, 1)
	observed := make(chan error, 1)
	go func() {
		observed <- c.WatchWorkspaceFile(watch, session.ID, detail.Session.ActiveBranchID, "one.txt", func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	for watch.Err() == nil {
		select {
		case <-changed:
			stop()
		case err := <-observed:
			t.Fatal("watch stopped", err)
		case <-time.After(150 * time.Millisecond):
			if e = os.WriteFile(filepath.Join(project, "one.txt"), []byte("new data"), 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	if !errors.Is(watch.Err(), context.Canceled) {
		t.Fatal("file watch timeout")
	}
	if e = <-observed; e != nil && !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	t.Log("real file tree, incremental listing, text preview, modification event and cancellation")
	second, e := c.Create(ctx, "second", project)
	if e != nil {
		t.Fatal(e)
	}
	other, e := c.Create(ctx, "outside", t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Invitations.OpenWorkspace(ctx, []string{session.ID, other.ID}, nil, false); e == nil {
		t.Fatal("cross-directory invitation")
	}
	inv, e := c.Invitations.OpenWorkspace(ctx, []string{session.ID, second.ID}, nil, true)
	if e != nil {
		t.Fatal(e)
	}
	t.Log("real hc, private IPC, single owner, Hub session and invitation")
	keep := false
	if _, e = c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: c.Preferences.Snapshot().Revision, KeepTerminals: &keep}); e != nil {
		t.Fatal(e)
	}
	socket := h.core.Socket()
	before, e := os.Stat(socket)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.close(ctx); e != nil {
		t.Fatal(e)
	}
	h = nil
	resp, e := http.Get(strings.Split(inv.Link, "#")[0])
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	h = start()
	active, e := h.lease.Client.Invitations.Current(ctx)
	if e != nil || active != inv {
		t.Fatal("lost share", e)
	}
	if e = h.lease.Client.Invitations.Revoke(ctx, inv.ID); e != nil {
		t.Fatal(e)
	}
	t.Log("invitation survived desktop disconnect without terminal retention and was revoked after reattach")
	c = h.lease.Client
	keep = true
	if _, e = c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: c.Preferences.Snapshot().Revision, KeepTerminals: &keep}); e != nil {
		t.Fatal(e)
	}
	if e = h.close(ctx); e != nil {
		t.Fatal(e)
	}
	h = nil
	h = start()
	after, e := os.Stat(socket)
	if e != nil || !os.SameFile(before, after) {
		t.Fatal("replaced live Hub", e)
	}
	c = h.lease.Client
	if !c.Preferences.Snapshot().KeepTerminals {
		t.Fatal("lost preference")
	}
	if _, e = c.Workspace.Detail(ctx, session.ID); e != nil {
		t.Fatal(e)
	}
	t.Log("retained Hub reattached with same socket and session")
	keep = false
	if _, e = c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: c.Preferences.Snapshot().Revision, KeepTerminals: &keep}); e != nil {
		t.Fatal(e)
	}
	if e = h.close(ctx); e != nil {
		t.Fatal(e)
	}
	h = nil
	if _, e = os.Stat(socket); !os.IsNotExist(e) {
		t.Fatal("host still listening", e)
	}
	if _, err := os.Lstat(filepath.Dir(socket)); !os.IsNotExist(err) {
		t.Fatal("idle host left a runtime directory", err)
	}
	h = start()
	if _, e = h.lease.Client.Workspace.Detail(ctx, session.ID); e != nil {
		t.Fatal(e)
	}
	t.Log("default exit released data directory, cold reopen restored session")
}

func TestHostedCodexLive(t *testing.T) {
	exe := os.Getenv("ALVA_HOST_BINARY")
	if exe == "" || os.Getenv("ALVA_QUICK_CODEX_LIVE") != "1" {
		t.Skip("explicit hosted Codex QA")
	}
	path, e := exec.LookPath("codex")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := hostProfile{Directory: filepath.Join(t.TempDir(), "host")}
	start := func() *hosted {
		h, e := launchHost(ctx, p, exe, func(e error) { t.Error(e) })
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	h := start()
	defer func() {
		if h != nil {
			c := h.lease.Client
			keep := false
			if _, err := c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: c.Preferences.Snapshot().Revision, KeepTerminals: &keep}); err != nil {
				t.Error(err)
			}
			if e := h.close(ctx); e != nil {
				t.Error(e)
			}
		}
	}()
	c := h.lease.Client
	engines := c.LocalEngines
	if _, e = engines.ProbeExecutable(ctx, "codex", path); e != nil {
		t.Fatal(e)
	}
	if e = engines.Enable(ctx, engines.Snapshot().Revision, "codex"); e != nil {
		t.Fatal(e)
	}
	targets := engines.Targets()
	if len(targets) == 0 {
		t.Fatal("no route")
	}
	s, e := c.CreateWithRoute(ctx, "native Codex", t.TempDir(), targets[0])
	if e != nil {
		t.Fatal(e)
	}
	keep := true
	if _, e = c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: c.Preferences.Snapshot().Revision, KeepTerminals: &keep}); e != nil {
		t.Fatal(e)
	}
	if _, e = c.SubmitComposerFileDraft(ctx, s.ID, "Do not use tools. Reply only with the word formed by joining ALVA, a hyphen, and READY.", nil, nil, nil); e != nil {
		t.Fatal(e)
	}
	if !c.Turns.AnyActive() {
		t.Fatal("no running turn at disconnect")
	}
	t.Log("hosted Codex running, releasing desktop connection")
	if e = h.close(ctx); e != nil {
		t.Fatal(e)
	}
	h = nil
	time.Sleep(500 * time.Millisecond)
	h = start()
	c = h.lease.Client
	for c.Turns.AnyActive() && ctx.Err() == nil {
		time.Sleep(150 * time.Millisecond)
	}
	chunk, e := c.Transcripts.Tail(ctx, s.ID)
	if e != nil {
		t.Fatal(e)
	}
	window := product.NewTranscriptWindow(0)
	window.Reset(chunk)
	found := false
	for _, b := range window.Blocks() {
		if strings.Contains(b.Text, "ALVA-READY") {
			found = true
		}
		if b.Turn > 1 {
			t.Fatal("replayed turn")
		}
	}
	if !found {
		t.Fatal("missing answer", len(window.Blocks()))
	}
	t.Log("same session recovered, ALVA-READY, one turn")
}

// Simulate a UI process that disappears without sending the lease-close
// command. The retained Hub must still have the original listener.
func TestHostedDesktopCrash(t *testing.T) {
	exe := os.Getenv("ALVA_HOST_BINARY")
	if exe == "" {
		t.Skip("requires desktop executable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const key = "ALVA_TEST_UI_CRASH_PROFILE"
	dir := os.Getenv(key)
	child := dir != ""
	if !child {
		dir = filepath.Join(t.TempDir(), "profile")
	}
	p := hostProfile{Directory: dir}
	if child {
		h, err := launchHost(ctx, p, exe, func(e error) { panic(e) })
		if err != nil {
			t.Fatal(err)
		}
		c := h.lease.Client
		keep := true
		if _, err = c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: c.Preferences.Snapshot().Revision, KeepTerminals: &keep}); err != nil {
			t.Fatal(err)
		}
		os.Exit(42)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHostedDesktopCrash$")
	cmd.Env = append(os.Environ(), key+"="+dir)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 42 {
		t.Fatal(err, string(out))
	}
	core, err := NewHubCore(dir)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(core.Socket())
	if err != nil {
		t.Fatal(err)
	}
	h, err := launchHost(ctx, p, exe, func(e error) { t.Error(e) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.close(ctx); err != nil {
			t.Error(err)
		}
	}()
	c := h.lease.Client
	keep := false
	if _, err = c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: c.Preferences.Snapshot().Revision, KeepTerminals: &keep}); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(core.Socket())
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("host replaced", err)
	}
	t.Log("abrupt UI process exit retained original Hub")
}

func encodeHostProfile(t *testing.T, p hostProfile) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(p); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newPrivateHostTestSocket(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "alva-hc-test-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return filepath.Join(root, "hub.sock")
}

func preserveHostEnvForTest(t *testing.T) {
	t.Helper()
	saved := snapshotHostEnv()
	t.Cleanup(func() { restoreHostEnv(saved) })
}

func TestHostModeStartsAutomationsOnceAcrossReconnect(t *testing.T) {
	preserveHostEnvForTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	sock := newPrivateHostTestSocket(t)
	dataDir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	homeDir := t.TempDir()
	tempDir := t.TempDir()
	profile := hostProfile{
		Directory: dataDir,
		Home:      homeDir,
		Path:      "/usr/bin:/bin",
		Temp:      tempDir,
		Build:     12345,
	}

	defaults := defaultHostDeps()
	var openCalls, startCalls atomic.Int32
	deps := hostDeps{
		newHubCore: func(dir string) (string, error) {
			if dir != dataDir {
				return "", errors.New("unexpected directory")
			}
			return sock, nil
		},
		openApp: func(ctx context.Context, p hostProfile) (*bootstrap.Application, error) {
			openCalls.Add(1)
			return defaults.openApp(ctx, p)
		},
		startBackground: func(ctx context.Context, app *bootstrap.Application) error {
			startCalls.Add(1)
			if app == nil || app.Service == nil || app.Service.Automations == nil {
				return errors.New("expected Automations coordinator on managed host")
			}
			return defaults.startBackground(ctx, app)
		},
	}

	done := make(chan error, 1)
	go func() {
		done <- serveHostMode(ctx, sock, deps)
	}()

	var l1 *desktopapi.Lease
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		l1, err = desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
		if err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("first Connect failed: %v", err)
	}
	if startCalls.Load() != 1 || openCalls.Load() != 1 {
		t.Fatalf("after first connect: open=%d start=%d, want 1/1", openCalls.Load(), startCalls.Load())
	}

	keep := true
	if _, err := l1.Client.Preferences.Update(ctx, hub.PreferenceUpdate{
		ExpectedRevision: l1.Client.Preferences.Snapshot().Revision,
		KeepTerminals:    &keep,
	}); err != nil {
		t.Fatal(err)
	}
	retained, err := l1.Close(ctx)
	if err != nil || !retained {
		t.Fatalf("first Close() = (%v, %v), want (true, nil)", retained, err)
	}

	// Reconnect to the same retained host: neither bootstrap.Open nor Automations.Start runs again.
	l2, err := desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
	if err != nil {
		t.Fatalf("second Connect failed: %v", err)
	}
	if startCalls.Load() != 1 || openCalls.Load() != 1 {
		t.Fatalf("after reconnect: open=%d start=%d, want 1/1", openCalls.Load(), startCalls.Load())
	}

	// Setting SkipWorkspaceRestore clears retention and stops the host on Close.
	skip := true
	if _, err := l2.Client.Preferences.Update(ctx, hub.PreferenceUpdate{
		ExpectedRevision:     l2.Client.Preferences.Snapshot().Revision,
		SkipWorkspaceRestore: &skip,
	}); err != nil {
		t.Fatal(err)
	}
	retained, err = l2.Close(ctx)
	if err != nil || retained {
		t.Fatalf("second Close() = (%v, %v), want (false, nil)", retained, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("serveHostMode returned %v, want nil", err)
	}
}

func TestHostModeRejectedHandshakeDoesNotMutateEnv(t *testing.T) {
	assertEnv := func(t *testing.T, want map[string]string, wantUnset []string) {
		t.Helper()
		for k, v := range want {
			got, ok := os.LookupEnv(k)
			if !ok || got != v {
				t.Fatalf("env %s = (%q, %v), want (%q, true)", k, got, ok, v)
			}
		}
		for _, k := range wantUnset {
			if got, ok := os.LookupEnv(k); ok {
				t.Fatalf("env %s = %q, want unset", k, got)
			}
		}
	}

	t.Run("socket mismatch rejects before env mutation", func(t *testing.T) {
		preserveHostEnvForTest(t)
		origHome := t.TempDir()
		origPath := "/orig/bin"
		origTemp := t.TempDir()
		origXDG := t.TempDir()
		t.Setenv("HOME", origHome)
		t.Setenv("PATH", origPath)
		t.Setenv("TMPDIR", origTemp)
		t.Setenv("XDG_CONFIG_HOME", origXDG)
		t.Setenv("XDG_DATA_HOME", origXDG)
		_ = os.Unsetenv("XDG_STATE_HOME")
		_ = os.Unsetenv("XDG_RUNTIME_DIR")

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		sock := newPrivateHostTestSocket(t)
		var envSeenInCore string
		var openCalled atomic.Bool
		done := make(chan error, 1)
		go func() {
			done <- serveHostMode(ctx, sock, hostDeps{
				newHubCore: func(string) (string, error) {
					envSeenInCore = os.Getenv("HOME")
					return filepath.Join(filepath.Dir(sock), "other.sock"), nil
				},
				openApp: func(context.Context, hostProfile) (*bootstrap.Application, error) {
					openCalled.Store(true)
					return nil, errors.New("must not open")
				},
				startBackground: func(context.Context, *bootstrap.Application) error { return nil },
			})
		}()

		profile := hostProfile{
			Directory: t.TempDir(),
			Home:      t.TempDir(),
			Path:      "/mutated/bin",
			Temp:      t.TempDir(),
		}
		var err error
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			_, err = desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
			if err != nil && !strings.Contains(err.Error(), "no such file") && !strings.Contains(err.Error(), "connection refused") {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err == nil || !strings.Contains(err.Error(), "Hub profile mismatch") {
			t.Fatalf("Connect error = %v, want Hub profile mismatch", err)
		}
		if err := <-done; err != nil {
			t.Fatalf("serveHostMode error = %v, want nil", err)
		}
		if openCalled.Load() {
			t.Fatal("openApp should not be called on socket mismatch")
		}
		if envSeenInCore != origHome {
			t.Fatalf("newHubCore observed HOME=%q, want original %q before env mutation", envSeenInCore, origHome)
		}
		assertEnv(t, map[string]string{
			"HOME":            origHome,
			"PATH":            origPath,
			"TMPDIR":          origTemp,
			"XDG_CONFIG_HOME": origXDG,
			"XDG_DATA_HOME":   origXDG,
		}, []string{"XDG_STATE_HOME", "XDG_RUNTIME_DIR"})
	})

	t.Run("NewHubCore failure restores env even when profile differs", func(t *testing.T) {
		preserveHostEnvForTest(t)
		origHome := t.TempDir()
		origPath := "/orig/bin"
		origTemp := t.TempDir()
		origXDG := t.TempDir()
		t.Setenv("HOME", origHome)
		t.Setenv("PATH", origPath)
		t.Setenv("TMPDIR", origTemp)
		t.Setenv("XDG_CONFIG_HOME", origXDG)
		_ = os.Unsetenv("XDG_DATA_HOME")
		_ = os.Unsetenv("XDG_STATE_HOME")
		_ = os.Unsetenv("XDG_RUNTIME_DIR")

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		sock := newPrivateHostTestSocket(t)
		done := make(chan error, 1)
		go func() {
			done <- serveHostMode(ctx, sock, hostDeps{
				newHubCore: func(string) (string, error) {
					return "", errors.New("hc unavailable")
				},
				openApp: func(context.Context, hostProfile) (*bootstrap.Application, error) {
					return nil, errors.New("must not open")
				},
				startBackground: func(context.Context, *bootstrap.Application) error { return nil },
			})
		}()

		profile := hostProfile{
			Directory: t.TempDir(),
			Home:      t.TempDir(),
			Path:      "/mutated/bin",
			Temp:      t.TempDir(),
		}
		var err error
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			_, err = desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
			if err != nil && !strings.Contains(err.Error(), "no such file") && !strings.Contains(err.Error(), "connection refused") {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err == nil || !strings.Contains(err.Error(), "Hub profile mismatch") || !strings.Contains(err.Error(), "hc unavailable") {
			t.Fatalf("Connect error = %v, want Hub profile mismatch wrapping hc unavailable", err)
		}
		if err := <-done; err != nil {
			t.Fatalf("serveHostMode error = %v, want nil", err)
		}
		assertEnv(t, map[string]string{
			"HOME":            origHome,
			"PATH":            origPath,
			"TMPDIR":          origTemp,
			"XDG_CONFIG_HOME": origXDG,
		}, []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"})
	})

	t.Run("isolated hc HOME resolves under restored profile env", func(t *testing.T) {
		preserveHostEnvForTest(t)
		isolatedHome := t.TempDir()
		userHome := t.TempDir()
		userTemp := t.TempDir()
		t.Setenv("HOME", isolatedHome)
		t.Setenv("PATH", "/usr/bin:/bin")
		t.Setenv("TMPDIR", isolatedHome)
		t.Setenv("XDG_CONFIG_HOME", isolatedHome)

		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		sock := newPrivateHostTestSocket(t)
		dataDir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		defaults := defaultHostDeps()
		var coreCalls atomic.Int32
		var openHome, openXDG string
		done := make(chan error, 1)
		go func() {
			done <- serveHostMode(ctx, sock, hostDeps{
				newHubCore: func(string) (string, error) {
					coreCalls.Add(1)
					if os.Getenv("HOME") != userHome {
						return "", errors.New("hc not in isolated HOME")
					}
					return sock, nil
				},
				openApp: func(ctx context.Context, p hostProfile) (*bootstrap.Application, error) {
					openHome = os.Getenv("HOME")
					openXDG = os.Getenv("XDG_CONFIG_HOME")
					return defaults.openApp(ctx, p)
				},
				startBackground: defaults.startBackground,
			})
		}()

		profile := hostProfile{
			Directory: dataDir,
			Home:      userHome,
			Path:      "/custom/bin:/usr/bin:/bin",
			Temp:      userTemp,
		}
		var lease *desktopapi.Lease
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			lease, err = desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
			if err == nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("Connect failed: %v", err)
		}
		if coreCalls.Load() != 2 {
			t.Fatalf("coreCalls = %d, want 2 (isolated miss + restored hit)", coreCalls.Load())
		}
		if openHome != userHome || openXDG != "" {
			t.Fatalf("openApp saw HOME=%q XDG_CONFIG_HOME=%q, want %q and empty", openHome, openXDG, userHome)
		}
		keep, err := lease.Close(ctx)
		if err != nil || keep {
			t.Fatalf("Close() = (%v, %v), want (false, nil)", keep, err)
		}
		if err := <-done; err != nil {
			t.Fatalf("serveHostMode error = %v, want nil", err)
		}
	})
}

func TestHostModeStartAutomationsErrorClosesAppAndRestoresEnv(t *testing.T) {
	preserveHostEnvForTest(t)
	origHome := t.TempDir()
	t.Setenv("HOME", origHome)
	t.Setenv("PATH", "/orig/bin")
	t.Setenv("TMPDIR", origHome)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	sock := newPrivateHostTestSocket(t)
	dataDir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defaults := defaultHostDeps()
	done := make(chan error, 1)
	go func() {
		done <- serveHostMode(ctx, sock, hostDeps{
			newHubCore:       func(string) (string, error) { return sock, nil },
			openApp:          defaults.openApp,
			startBackground: func(context.Context, *bootstrap.Application) error { return errors.New("automation boom") },
		})
	}()

	profile := hostProfile{
		Directory: dataDir,
		Home:      t.TempDir(),
		Path:      "/usr/bin:/bin",
		Temp:      t.TempDir(),
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		_, err = desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
		if err != nil && !strings.Contains(err.Error(), "no such file") && !strings.Contains(err.Error(), "connection refused") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err == nil || !strings.Contains(err.Error(), "automation boom") {
		t.Fatalf("Connect error = %v, want automation boom", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("serveHostMode error = %v, want nil", err)
	}
	if got := os.Getenv("HOME"); got != origHome {
		t.Fatalf("HOME = %q, want restored %q", got, origHome)
	}
}

func TestHostModeCrashSweepHelper(t *testing.T) {
	sock := os.Getenv("ALVA_TEST_SWEEP_SOCK")
	if sock == "" {
		t.Skip("helper process for TestHostModeCrashSweepOnlyWhenNotRetaining")
	}
	profilePath := os.Getenv("ALVA_TEST_SWEEP_PROFILE")
	raw, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var lease *desktopapi.Lease
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		lease, err = desktopapi.Connect(ctx, sock, raw, func(e error) {})
		if err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	keep := os.Getenv("ALVA_TEST_SWEEP_KEEP") == "1"
	skip := os.Getenv("ALVA_TEST_SWEEP_SKIP") == "1"
	if _, err := lease.Client.Preferences.Update(ctx, hub.PreferenceUpdate{
		ExpectedRevision:     lease.Client.Preferences.Snapshot().Revision,
		KeepTerminals:        &keep,
		SkipWorkspaceRestore: &skip,
	}); err != nil {
		t.Fatal(err)
	}
	// Exit abruptly without sending LeaseClose so the OS closes the control
	// socket and triggers LeaseUnexpectedEOF on serveHostMode.
	os.Exit(0)
}

func TestHostModeCrashSweepOnlyWhenNotRetaining(t *testing.T) {
	runCrash := func(t *testing.T, sock string, profile hostProfile, keep, skip bool) {
		t.Helper()
		profilePath := filepath.Join(t.TempDir(), "profile.gob")
		if err := os.WriteFile(profilePath, encodeHostProfile(t, profile), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHostModeCrashSweepHelper$")
		keepVal, skipVal := "0", "0"
		if keep {
			keepVal = "1"
		}
		if skip {
			skipVal = "1"
		}
		cmd.Env = append(os.Environ(),
			"ALVA_TEST_SWEEP_SOCK="+sock,
			"ALVA_TEST_SWEEP_PROFILE="+profilePath,
			"ALVA_TEST_SWEEP_KEEP="+keepVal,
			"ALVA_TEST_SWEEP_SKIP="+skipVal,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("crash helper failed: %v\n%s", err, string(out))
		}
	}

	t.Run("crash with KeepTerminals=false sweeps unparked terminals and stops host", func(t *testing.T) {
		preserveHostEnvForTest(t)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		sock := newPrivateHostTestSocket(t)
		dataDir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		defaults := defaultHostDeps()
		swept := make(chan string, 1)
		done := make(chan error, 1)
		go func() {
			done <- serveHostMode(ctx, sock, hostDeps{
				newHubCore:       func(string) (string, error) { return sock, nil },
				openApp:          defaults.openApp,
				startBackground: defaults.startBackground,
				sweepUnparked: func(_ context.Context, dir string) error {
					swept <- dir
					return nil
				},
			})
		}()
		profile := hostProfile{Directory: dataDir, Home: t.TempDir(), Path: "/usr/bin:/bin", Temp: t.TempDir()}
		runCrash(t, sock, profile, false, false)
		if err := <-done; err != nil {
			t.Fatalf("serveHostMode returned %v, want nil", err)
		}
		select {
		case got := <-swept:
			if got != dataDir {
				t.Fatalf("swept dir = %q, want %q", got, dataDir)
			}
		default:
			t.Fatal("expected sweepUnparked to run on crash with KeepTerminals=false")
		}
	})

	t.Run("crash with KeepTerminals=true and SkipWorkspaceRestore=true sweeps unparked terminals", func(t *testing.T) {
		preserveHostEnvForTest(t)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		sock := newPrivateHostTestSocket(t)
		dataDir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		defaults := defaultHostDeps()
		swept := make(chan string, 1)
		done := make(chan error, 1)
		go func() {
			done <- serveHostMode(ctx, sock, hostDeps{
				newHubCore:       func(string) (string, error) { return sock, nil },
				openApp:          defaults.openApp,
				startBackground: defaults.startBackground,
				sweepUnparked: func(_ context.Context, dir string) error {
					swept <- dir
					return nil
				},
			})
		}()
		profile := hostProfile{Directory: dataDir, Home: t.TempDir(), Path: "/usr/bin:/bin", Temp: t.TempDir()}
		runCrash(t, sock, profile, true, true)
		if err := <-done; err != nil {
			t.Fatalf("serveHostMode returned %v, want nil", err)
		}
		select {
		case got := <-swept:
			if got != dataDir {
				t.Fatalf("swept dir = %q, want %q", got, dataDir)
			}
		default:
			t.Fatal("expected sweepUnparked to run on crash with SkipWorkspaceRestore=true")
		}
	})

	t.Run("crash with KeepTerminals=true and SkipWorkspaceRestore=false retains host without sweeping", func(t *testing.T) {
		preserveHostEnvForTest(t)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		sock := newPrivateHostTestSocket(t)
		dataDir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		defaults := defaultHostDeps()
		var sweepCalls atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- serveHostMode(ctx, sock, hostDeps{
				newHubCore:       func(string) (string, error) { return sock, nil },
				openApp:          defaults.openApp,
				startBackground: defaults.startBackground,
				sweepUnparked: func(_ context.Context, _ string) error {
					sweepCalls.Add(1)
					return nil
				},
			})
		}()
		profile := hostProfile{Directory: dataDir, Home: t.TempDir(), Path: "/usr/bin:/bin", Temp: t.TempDir()}
		runCrash(t, sock, profile, true, false)

		// Reattach to retained host, then perform an acknowledged Restart (still not a crash -> no sweep).
		var lease *desktopapi.Lease
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			lease, err = desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
			if err == nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("reattach after retained crash failed: %v", err)
		}
		if err := lease.Client.RestartHost(ctx); err != nil {
			t.Fatalf("RestartHost() = %v, want nil", err)
		}
		if err := <-done; err != nil {
			t.Fatalf("serveHostMode returned %v, want nil", err)
		}
		if sweepCalls.Load() != 0 {
			t.Fatalf("sweepUnparked called %d times, want 0", sweepCalls.Load())
		}
	})
}

func TestHostModeRetainedGitPendingRestartAndDrainedRestart(t *testing.T) {
	preserveHostEnvForTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()

	// Create a runnable fake git script in a temp bin dir so DetectGit + bootstrap.Open succeed.
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	if err := os.WriteFile(fakeGit, []byte("#!/bin/sh\necho 'git version 2.47.0'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	dataDir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	profile := hostProfile{
		Directory: dataDir,
		Home:      t.TempDir(),
		Path:      binDir + ":/usr/bin:/bin",
		Temp:      t.TempDir(),
	}

	startServe := func(sock string) chan error {
		defaults := defaultHostDeps()
		done := make(chan error, 1)
		go func() {
			done <- serveHostMode(ctx, sock, hostDeps{
				newHubCore:       func(string) (string, error) { return sock, nil },
				openApp:          defaults.openApp,
				startBackground: defaults.startBackground,
			})
		}()
		return done
	}
	connect := func(sock string) *desktopapi.Lease {
		var lease *desktopapi.Lease
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			lease, err = desktopapi.Connect(ctx, sock, encodeHostProfile(t, profile), func(e error) { t.Error(e) })
			if err == nil {
				return lease
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("Connect failed: %v", err)
		return nil
	}

	// Host instance 1: Git starts disabled. Enable KeepTerminals, approve Git -> PendingRestart=true.
	sock1 := newPrivateHostTestSocket(t)
	done1 := startServe(sock1)
	l1 := connect(sock1)
	keep := true
	if _, err := l1.Client.Preferences.Update(ctx, hub.PreferenceUpdate{
		ExpectedRevision: l1.Client.Preferences.Snapshot().Revision,
		KeepTerminals:    &keep,
	}); err != nil {
		t.Fatal(err)
	}
	if err := l1.Client.WorkspaceFeatures.DetectGit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := l1.Client.WorkspaceFeatures.EnableGit(ctx, l1.Client.WorkspaceFeatures.Snapshot().Revision); err != nil {
		t.Fatal(err)
	}
	view := l1.Client.WorkspaceFeatures.Snapshot()
	if !view.PendingRestart || view.GitState != product.GitAccessRestart || l1.Client.HasWorktrees() || l1.Client.GitReview != nil {
		t.Fatalf("expected PendingRestart without runtime Git: view=%+v hasWorktrees=%v gitReview=%v", view, l1.Client.HasWorktrees(), l1.Client.GitReview != nil)
	}

	// Normal close retains the host because KeepTerminals=true.
	retained, err := l1.Close(ctx)
	if err != nil || !retained {
		t.Fatalf("Close() = (%v, %v), want (true, nil)", retained, err)
	}

	// Reattaching to the retained host still reports PendingRestart=true and no active Git runtime.
	l2 := connect(sock1)
	view = l2.Client.WorkspaceFeatures.Snapshot()
	if !view.PendingRestart || view.GitState != product.GitAccessRestart || l2.Client.HasWorktrees() || l2.Client.GitReview != nil {
		t.Fatalf("reattached retained host must still report PendingRestart: view=%+v hasWorktrees=%v gitReview=%v", view, l2.Client.HasWorktrees(), l2.Client.GitReview != nil)
	}

	// Explicit drained restart stops the retained host despite KeepTerminals=true.
	if err := l2.Client.RestartHost(ctx); err != nil {
		t.Fatalf("RestartHost() = %v, want nil", err)
	}
	if err := <-done1; err != nil {
		t.Fatalf("first serveHostMode returned %v, want nil", err)
	}

	// Next host start opens with saved Git enabled -> active runtime capability, PendingRestart=false.
	sock2 := newPrivateHostTestSocket(t)
	done2 := startServe(sock2)
	l3 := connect(sock2)
	view = l3.Client.WorkspaceFeatures.Snapshot()
	if view.PendingRestart || view.GitState != product.GitAccessEnabled || !l3.Client.HasWorktrees() || l3.Client.GitReview == nil {
		t.Fatalf("restarted host did not activate Git: view=%+v hasWorktrees=%v gitReview=%v", view, l3.Client.HasWorktrees(), l3.Client.GitReview != nil)
	}
	if err := l3.Client.RestartHost(ctx); err != nil {
		t.Fatalf("final RestartHost() = %v, want nil", err)
	}
	if err := <-done2; err != nil {
		t.Fatalf("second serveHostMode returned %v, want nil", err)
	}
}

func TestLaunchHostControlledMissingHC(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dataDir := filepath.Join(t.TempDir(), "data")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	missingErr := errors.New("未找到 herdr-core (hc)，请先安装")
	h, err := launchHostWith(ctx, hostProfile{Directory: dataDir}, exe, func(error) {}, func(string) (*HubCore, error) {
		return nil, missingErr
	})
	if h != nil || !errors.Is(err, missingErr) {
		t.Fatalf("launchHostWith(missing hc) = (%v, %v), want (nil, %v)", h, err, missingErr)
	}
	if _, statErr := os.Stat(filepath.Join(dataDir, "hub-host", "desktop.lock")); !os.IsNotExist(statErr) {
		t.Fatalf("desktop.lock should not be created when hc is missing: %v", statErr)
	}
}

func TestHostedUpgrade(t *testing.T) {
	exe := os.Getenv("ALVA_HOST_BINARY")
	if exe == "" {
		t.Skip("requires desktop and hc")
	}
	p := hostProfile{Directory: filepath.Join(t.TempDir(), "data")}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	launch := func() (*hosted, error) { return launchHost(ctx, p, exe, func(e error) { t.Error(e) }) }
	h, e := launch()
	if e != nil {
		t.Fatal(e)
	}
	defer h.core.Stop()
	c := h.lease.Client
	if c.Presentation == nil {
		t.Fatal("no batch reader")
	}
	before, err := os.Stat(h.core.Socket())
	if err != nil {
		t.Fatal(err)
	}
	prefs, e := c.Presentation.Read(ctx, desktopapi.PresentationQuery{})
	if e != nil {
		t.Fatal(e)
	}
	keep := true
	_, e = c.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: prefs.Preferences.Revision, KeepTerminals: &keep})
	if e != nil {
		t.Fatal(e)
	}
	session, e := c.Create(ctx, "upgrade", t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	inv, e := c.Invitations.Open(ctx, session.ID, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.close(ctx); e != nil {
		t.Fatal(e)
	}
	// The launcher is a private copy with a different mtime.
	data, e := os.ReadFile(exe)
	if e != nil {
		t.Fatal(e)
	}
	exe = filepath.Join(t.TempDir(), "updated")
	if e = os.WriteFile(exe, data, 0700); e != nil {
		t.Fatal(e)
	}
	p.Changes = true
	if n, e := launch(); n != nil || e == nil || !strings.Contains(e.Error(), "任务或分享") {
		if n != nil {
			n.restart(ctx)
		}
		t.Fatal("live invitation interrupted", e)
	}
	p.Changes = false
	h, e = launch()
	if e != nil {
		t.Fatal(e)
	}
	after, e := os.Stat(h.core.Socket())
	if e != nil || !os.SameFile(before, after) {
		t.Fatal("compatible upgrade replaced host", e)
	}
	t.Log("replacement executable attached to original retained host, active share preserved")
	if e = h.lease.Client.Invitations.Revoke(ctx, inv.ID); e != nil {
		t.Fatal(e)
	}
	if e = h.close(ctx); e != nil {
		t.Fatal(e)
	}
	p.Changes = true
	h, e = launch()
	if e != nil {
		t.Fatal("idle retirement", e)
	}
	defer func() {
		if e := h.restart(ctx); e != nil {
			t.Error(e)
		}
	}()
	if _, e = h.lease.Client.Workspace.Detail(ctx, session.ID); e != nil {
		t.Fatal(e)
	}
	t.Log("idle incompatible host drained and relaunched, session restored")
}

type busyHostTurns struct{ desktopapi.TurnsPort }

func (busyHostTurns) AnyActive() bool { return true }

func TestHostedActiveRefusalKeepsLock(t *testing.T) {
	path := newPrivateHostTestSocket(t)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- desktopapi.Serve(ctx, ln, func(context.Context, []byte) (*desktopapi.Owner, error) {
			return &desktopapi.Owner{Client: &desktopapi.Client{Operations: &product.HubService{}, Turns: busyHostTurns{}}, Close: func(context.Context) error { return nil }}, nil
		})
	}()
	l, err := desktopapi.Connect(ctx, path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.CreateTemp(t.TempDir(), "lock")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	h := hosted{lease: l, lock: lock}
	if h.restart(ctx) == nil || !l.Client.Turns.AnyActive() {
		t.Fatal("restart destroyed lease")
	}
	if _, err := lock.Stat(); err != nil {
		t.Fatal(err)
	}
	// A nil core also ensures neither refusal nor retained close invokes Stop.
	if err := h.close(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHostForwardAndRollback(t *testing.T) {
	preserveHostEnvForTest(t)
	for _, key := range hostForwardKeys {
		t.Setenv(key, "desktop-"+key)
	}
	p := hostProfile{Directory: t.TempDir(), Home: t.TempDir(), Forward: launcherEnv()}
	for _, key := range hostForwardKeys {
		t.Setenv(key, "ambient")
	}
	boom := errors.New("open failed")
	for _, present := range []bool{true, false} {
		if !present {
			p.Forward = nil
		}
		opener := hostOpener("socket", hostDeps{
			newHubCore: func(string) (string, error) {
				if os.Getenv("SSH_AUTH_SOCK") != "ambient" {
					t.Fatal("env changed before verification")
				}
				return "socket", nil
			},
			openApp: func(context.Context, hostProfile) (*bootstrap.Application, error) {
				for _, key := range hostForwardKeys {
					if v, ok := os.LookupEnv(key); ok != present || present && v != "desktop-"+key {
						t.Errorf("wrong forwarding for %s", key)
					}
				}
				return nil, boom
			},
		})
		if _, err := opener(t.Context(), encodeHostProfile(t, p)); !errors.Is(err, boom) {
			t.Fatal(err)
		}
		for _, key := range hostForwardKeys {
			if os.Getenv(key) != "ambient" {
				t.Errorf("rollback %s", key)
			}
		}
	}
}

type retryCore struct {
	path  string
	start func() error
}

func (c retryCore) Socket() string                      { return c.path }
func (c retryCore) Start(context.Context, string) error { return c.start() }
func (c retryCore) Stop() error                         { return nil }

type retryPresentation struct {
	desktopapi.PresentationPort
	name string
	err  error
}

func (p retryPresentation) Read(context.Context, desktopapi.PresentationQuery) (desktopapi.PresentationData, error) {
	return desktopapi.PresentationData{SelectedID: p.name}, p.err
}

func TestHostRetrySpawnFailure(t *testing.T) {
	lock, err := lockDesktop(filepath.Join(t.TempDir(), "desktop.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	boom := errors.New("spawn failed")
	core := retryCore{filepath.Join(t.TempDir(), "hub.sock"), func() error { return boom }}
	h := &hosted{lock: lock, lease: &desktopapi.Lease{Client: &desktopapi.Client{Presentation: retryPresentation{err: net.ErrClosed}}}}
	h.attach = func(ctx context.Context) (*desktopapi.Lease, error) {
		return attachHost(ctx, hostProfile{}, "", nil, core, lock)
	}
	if err := h.reconnect(t.Context()); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	h.lease.Client.Presentation = retryPresentation{}
	if err := h.reconnect(t.Context()); err != nil {
		t.Fatal("live owner restarted", err)
	}
}

type retryOps struct{ desktopapi.Operations }

func TestHostRetryRespawn(t *testing.T) {
	path := newPrivateHostTestSocket(t)
	lock, err := lockDesktop(filepath.Join(filepath.Dir(path), "desktop.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	var stop func()
	starts := 0
	core := retryCore{path, func() error {
		ln, err := net.Listen("unix", path)
		if err != nil {
			return err
		}
		starts++
		name := "first"
		if starts == 2 {
			name = "second"
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- desktopapi.Serve(ctx, ln, func(context.Context, []byte) (*desktopapi.Owner, error) {
				return &desktopapi.Owner{Client: &desktopapi.Client{Operations: retryOps{}, Presentation: retryPresentation{name: name}}, Close: func(context.Context) error { return nil }}, nil
			})
		}()
		stop = func() {
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		return nil
	}}
	h := &hosted{lock: lock}
	h.attach = func(ctx context.Context) (*desktopapi.Lease, error) {
		return attachHost(ctx, hostProfile{}, "", nil, core, lock)
	}
	h.lease, err = h.attach(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	port := h.lease.Client.Presentation
	stop()
	if err = h.reconnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer stop()
	defer h.lease.Close(t.Context())
	if data, err := port.Read(t.Context(), desktopapi.PresentationQuery{}); err != nil || data.SelectedID != "second" || starts != 2 {
		t.Fatal("respawn failed", err)
	}
}

// A pre-upgrade hc can still own its lock after macOS moves the whole temp
// directory to the Trash. Keep it alive and unreachable throughout startup.
func TestHostedHubAfterTempCleanupReal(t *testing.T) {
	exe := os.Getenv("ALVA_HOST_BINARY")
	if exe == "" {
		t.Skip("requires desktop and hc")
	}
	profile := hostProfile{Directory: filepath.Join(t.TempDir(), "data")}
	state, err := privatefs.EnsureDir(filepath.Join(profile.Directory, "hub-host", "desktop-core"))
	if err != nil {
		t.Fatal(err)
	}
	runtimeDir, err := os.MkdirTemp("/tmp", "alva-hc-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(runtimeDir)
	core, err := NewHubCore(profile.Directory)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	legacy := func(cmd string) error {
		child := exec.CommandContext(ctx, core.executable, "server", cmd)
		child.Dir = runtimeDir
		child.Env = []string{"HOME=" + state, "XDG_CONFIG_HOME=" + state, "XDG_DATA_HOME=" + state, "XDG_STATE_HOME=" + state, "XDG_RUNTIME_DIR=" + runtimeDir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/sh"}
		return child.Run()
	}
	if err := legacy("start"); err != nil {
		t.Fatal("start isolated old core", err)
	}
	defer func() {
		if err := legacy("stop"); err != nil {
			t.Error("stop isolated old core", err)
		}
	}()
	moved := runtimeDir + "-moved"
	if err := os.Rename(runtimeDir, moved); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(moved, runtimeDir); err != nil {
			t.Error(err)
		}
	}()
	h, err := launchHost(ctx, profile, exe, func(e error) { t.Error(e) })
	if err != nil {
		t.Fatal("reopen with stranded old core", err)
	}
	if err := h.close(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestProtocolRevisionMismatchBidirectionalAndInFlightProtection verifies that
// old and current desktop/Hub builds never dispatch business RPCs across
// mismatched wire revisions: idle owners with the matching launcher retire
// cleanly, mismatched launchers return ErrIncompatible, and active shares/turns
// refuse retirement until idle.
func TestProtocolRevisionMismatchBidirectionalAndInFlightProtection(t *testing.T) {
	cases := []struct {
		name        string
		ownerBuild  int64
		clientBuild int64
		sameLaunch  bool
		activeShare bool
		wantRetired bool
		wantIncomp  bool
		wantBusy    bool
	}{
		{
			name:        "current desktop cleanly retires idle old Hub (-1) with same launcher",
			ownerBuild:  -1,
			clientBuild: desktopapi.ProtocolRevision,
			sameLaunch:  true,
			wantRetired: true,
		},
		{
			name:        "old desktop (-1) cleanly retires idle current Hub with same launcher",
			ownerBuild:  desktopapi.ProtocolRevision,
			clientBuild: -1,
			sameLaunch:  true,
			wantRetired: true,
		},
		{
			name:        "current desktop refuses to interrupt busy old Hub (-1) with active share",
			ownerBuild:  -1,
			clientBuild: desktopapi.ProtocolRevision,
			sameLaunch:  true,
			activeShare: true,
			wantBusy:    true,
		},
		{
			name:        "old desktop (-1) refuses to interrupt busy current Hub with active share",
			ownerBuild:  desktopapi.ProtocolRevision,
			clientBuild: -1,
			sameLaunch:  true,
			activeShare: true,
			wantBusy:    true,
		},
		{
			name:        "previous desktop cannot dispatch to a current Hub with media fields",
			ownerBuild:  desktopapi.ProtocolRevision,
			clientBuild: -4,
			wantIncomp:  true,
		},
		{
			name:        "current desktop refuses to interrupt an active pre-media Hub",
			ownerBuild:  -4,
			clientBuild: desktopapi.ProtocolRevision,
			sameLaunch:  true,
			activeShare: true,
			wantBusy:    true,
		},
		{
			name:        "mismatched launcher returns ErrIncompatible before any RPC",
			ownerBuild:  -1,
			clientBuild: desktopapi.ProtocolRevision,
			sameLaunch:  false,
			wantIncomp:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			preserveHostEnvForTest(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			dir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
			if err != nil {
				t.Fatal(err)
			}
			socket := newPrivateHostTestSocket(t)
			var startCalls atomic.Int32
			deps := defaultHostDeps()
			deps.newHubCore = func(string) (string, error) { return socket, nil }
			deps.openApp = func(ctx context.Context, p hostProfile) (*bootstrap.Application, error) {
				return bootstrap.Open(ctx, bootstrap.Config{
					OpenStores:    bootstrap.LocalStores,
					DataDirectory: p.Directory,
					Demo:          true,
				})
			}
			deps.startBackground = func(ctx context.Context, app *bootstrap.Application) error {
				startCalls.Add(1)
				return app.StartBackground(ctx)
			}
			ln, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			serveDone := make(chan error, 1)
			go func() { serveDone <- desktopapi.Serve(ctx, ln, hostOpener(socket, deps)) }()
			defer func() {
				cancel()
				if err := <-serveDone; err != nil {
					t.Error(err)
				}
			}()

			ownerLauncher := [32]byte{1, 2, 3, 4}
			base := hostProfile{
				Directory: dir,
				Home:      t.TempDir(),
				Temp:      t.TempDir(),
				Path:      "/usr/bin:/bin",
				Build:     tc.ownerBuild,
				Launcher:  ownerLauncher,
			}
			ownerLease, err := desktopapi.Connect(ctx, socket, encodeHostProfile(t, base), func(e error) { t.Error(e) })
			if err != nil {
				t.Fatalf("initial owner connect: %v", err)
			}
			// Keep the owner retained after detach so the mismatched client hits an active Hub.
			keep, skip := true, false
			if _, err := ownerLease.Client.Preferences.Update(ctx, hub.PreferenceUpdate{
				ExpectedRevision:     ownerLease.Client.Preferences.Snapshot().Revision,
				KeepTerminals:        &keep,
				SkipWorkspaceRestore: &skip,
			}); err != nil {
				t.Fatal(err)
			}
			if tc.activeShare {
				sess, err := ownerLease.Client.Create(ctx, "shared-session", t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				if _, err := ownerLease.Client.Invitations.Open(ctx, sess.ID, false); err != nil {
					t.Fatal(err)
				}
			}
			if retained, err := ownerLease.Close(ctx); err != nil || !retained {
				t.Fatalf("expected owner to stay retained: retained=%v err=%v", retained, err)
			}

			nextProfile := base
			nextProfile.Build = tc.clientBuild
			if !tc.sameLaunch {
				nextProfile.Launcher = [32]byte{9, 8, 7, 6}
			}
			mismatchedLease, err := desktopapi.Connect(ctx, socket, encodeHostProfile(t, nextProfile), func(e error) { t.Error(e) })
			if mismatchedLease != nil {
				_, _ = mismatchedLease.Close(ctx)
				t.Fatal("mismatched build unexpectedly connected without rejection")
			}
			switch {
			case tc.wantRetired:
				if !errors.Is(err, desktopapi.ErrRetired) {
					t.Fatalf("expected ErrRetired, got %v", err)
				}
			case tc.wantIncomp:
				if !errors.Is(err, desktopapi.ErrIncompatible) {
					t.Fatalf("expected ErrIncompatible, got %v", err)
				}
			case tc.wantBusy:
				if err == nil || !strings.Contains(err.Error(), "后台仍有任务或分享") {
					t.Fatalf("expected active-work protection error, got %v", err)
				}
				// Reattaching with the original matching build still recovers the session and starts schedulers only once.
				reattached, rErr := desktopapi.Connect(ctx, socket, encodeHostProfile(t, base), func(e error) { t.Error(e) })
				if rErr != nil {
					t.Fatalf("original build failed to reattach after busy refusal: %v", rErr)
				}
				if inv, iErr := reattached.Client.Invitations.Current(ctx); iErr != nil || inv.ID == "" {
					t.Fatalf("active share lost after mismatched refusal: %+v err=%v", inv, iErr)
				}
				if startCalls.Load() != 1 {
					t.Fatalf("background schedulers started %d times, want 1", startCalls.Load())
				}
				_, _ = reattached.Close(ctx)
			}
		})
	}
}
