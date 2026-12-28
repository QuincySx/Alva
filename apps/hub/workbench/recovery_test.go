package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func installFakeHC(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	hcPath := filepath.Join(dir, "hc")
	if err := os.WriteFile(hcPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	prev := resolveCorePath
	resolveCorePath = func() (string, error) { return hcPath, nil }
	t.Cleanup(func() { resolveCorePath = prev })
	return hcPath
}

func TestUnparkedRegistryAndCrashSweepPreservesParkedAndSharedTerminals(t *testing.T) {
	dataDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "hc.log")
	installFakeHC(t, "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+logPath+"'\nexit 0\n")

	var core Core
	if err := core.Bind(dataDir); err != nil {
		t.Fatal(err)
	}
	if err := core.prepare(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(core.dir) })

	// Place a sentinel inside the persistent bound runtime dir to prove
	// SweepUnparked never runs os.RemoveAll on it.
	sentinel := filepath.Join(core.dir, "bound-sentinel")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	unparkedA := "alva-aaaaaaaaaaaaaaaaaaaaaaaaaa"
	unparkedB := "alva-bbbbbbbbbbbbbbbbbbbbbbbbbb"
	parkedC := "alva-cccccccccccccccccccccccccc"

	core.mu.Lock()
	core.owned = map[string]bool{unparkedA: true, unparkedB: true, parkedC: true}
	for _, id := range []string{unparkedA, unparkedB, parkedC} {
		if err := core.recordUnparkedLocked(id); err != nil {
			core.mu.Unlock()
			t.Fatal(err)
		}
	}
	core.mu.Unlock()

	// Verify private 0700 directory and 0600 marker permissions.
	unparkedDir := filepath.Join(dataDir, "desktop-core", unparkedDirName)
	info, err := os.Stat(unparkedDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("unparked dir perm = %o, want 0700", info.Mode().Perm())
	}
	fileInfo, err := os.Stat(filepath.Join(unparkedDir, unparkedA))
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0600 {
		t.Fatalf("unparked file perm = %o, want 0600", fileInfo.Mode().Perm())
	}

	// Park parkedC: it must be removed from the unparked registry while A and B stay.
	core.Park(parkedC)

	// Drop invalid filename and symlink inside unparked/ to ensure they are ignored.
	if err := os.WriteFile(filepath.Join(unparkedDir, "not-a-valid-core-name"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	symlinkName := "alva-dddddddddddddddddddddddddd"
	if err := os.Symlink(filepath.Join(unparkedDir, unparkedA), filepath.Join(unparkedDir, symlinkName)); err != nil {
		t.Fatal(err)
	}

	got, err := core.Unparked()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{unparkedA, unparkedB}
	if !slices.Equal(got, want) {
		t.Fatalf("Unparked() = %v, want %v", got, want)
	}

	// Sweep simulates --internal-hub cleaning up after UI LeaseUnexpectedEOF when KeepTerminals==false.
	if err := SweepUnparked(t.Context(), dataDir); err != nil {
		t.Fatalf("SweepUnparked() = %v, want nil", err)
	}

	rawLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	wantCalls := []string{
		"kill " + unparkedA,
		"rm " + unparkedA,
		"kill " + unparkedB,
		"rm " + unparkedB,
	}
	if !slices.Equal(lines, wantCalls) {
		t.Fatalf("hc invocations = %q, want %q", lines, wantCalls)
	}
	for _, line := range lines {
		if strings.Contains(line, "server stop") || strings.Contains(line, parkedC) || strings.Contains(line, symlinkName) {
			t.Fatalf("unexpected hc command %q", line)
		}
	}

	// Persistent bound runtime dir must survive untouched.
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("bound runtime dir was modified or removed: %v", err)
	}

	// Swept markers must be cleared from unparked/.
	remaining, err := core.Unparked()
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("remaining unparked = %v, want empty", remaining)
	}
}

func TestSweepUnparkedKillFailureConfirmation(t *testing.T) {
	id := "alva-eeeeeeeeeeeeeeeeeeeeeeeeee"

	t.Run("kill fails and terminal is still live retains marker", func(t *testing.T) {
		dataDir := t.TempDir()
		installFakeHC(t, "#!/bin/sh\nif [ \"$1\" = \"kill\" ]; then exit 1; fi\nif [ \"$1\" = \"get\" ]; then printf '{\"name\":\"%s\",\"state\":\"live\"}\\n' \"$2\"; exit 0; fi\nexit 0\n")

		var core Core
		if err := core.Bind(dataDir); err != nil {
			t.Fatal(err)
		}
		if err := core.prepare(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(core.dir) })

		core.mu.Lock()
		if err := core.recordUnparkedLocked(id); err != nil {
			core.mu.Unlock()
			t.Fatal(err)
		}
		core.mu.Unlock()

		if err := SweepUnparked(t.Context(), dataDir); err == nil {
			t.Fatal("expected error when kill failed and terminal remained live")
		}
		remaining, err := core.Unparked()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(remaining, []string{id}) {
			t.Fatalf("marker was dropped despite live terminal: %v", remaining)
		}
	})

	t.Run("both kill and get fail ambiguously retains marker", func(t *testing.T) {
		dataDir := t.TempDir()
		installFakeHC(t, "#!/bin/sh\nif [ \"$1\" = \"kill\" ]; then echo 'daemon timeout' >&2; exit 1; fi\nif [ \"$1\" = \"get\" ]; then echo 'daemon unreachable' >&2; exit 1; fi\nexit 0\n")

		var core Core
		if err := core.Bind(dataDir); err != nil {
			t.Fatal(err)
		}
		if err := core.prepare(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(core.dir) })

		core.mu.Lock()
		if err := core.recordUnparkedLocked(id); err != nil {
			core.mu.Unlock()
			t.Fatal(err)
		}
		core.mu.Unlock()

		if err := SweepUnparked(t.Context(), dataDir); err == nil {
			t.Fatal("expected error when both kill and get failed ambiguously")
		}
		remaining, err := core.Unparked()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(remaining, []string{id}) {
			t.Fatalf("marker was dropped despite ambiguous kill+get failure: %v", remaining)
		}
	})

	t.Run("kill fails and get positively confirms absent removes marker", func(t *testing.T) {
		dataDir := t.TempDir()
		installFakeHC(t, "#!/bin/sh\nif [ \"$1\" = \"kill\" ]; then exit 3; fi\nif [ \"$1\" = \"get\" ]; then printf 'error: no terminal \"%s\"\\n' \"$2\" >&2; exit 3; fi\nexit 0\n")

		var core Core
		if err := core.Bind(dataDir); err != nil {
			t.Fatal(err)
		}
		if err := core.prepare(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(core.dir) })

		core.mu.Lock()
		if err := core.recordUnparkedLocked(id); err != nil {
			core.mu.Unlock()
			t.Fatal(err)
		}
		core.mu.Unlock()

		if err := SweepUnparked(t.Context(), dataDir); err != nil {
			t.Fatalf("SweepUnparked() = %v, want nil when get confirms absent", err)
		}
		remaining, err := core.Unparked()
		if err != nil {
			t.Fatal(err)
		}
		if len(remaining) != 0 {
			t.Fatalf("marker not removed after confirmed absence: %v", remaining)
		}
	})

	t.Run("kill fails and get positively confirms non-live removes marker", func(t *testing.T) {
		dataDir := t.TempDir()
		installFakeHC(t, "#!/bin/sh\nif [ \"$1\" = \"kill\" ]; then exit 1; fi\nif [ \"$1\" = \"get\" ]; then printf '{\"name\":\"%s\",\"state\":\"exited\"}\\n' \"$2\"; exit 0; fi\nexit 0\n")

		var core Core
		if err := core.Bind(dataDir); err != nil {
			t.Fatal(err)
		}
		if err := core.prepare(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(core.dir) })

		core.mu.Lock()
		if err := core.recordUnparkedLocked(id); err != nil {
			core.mu.Unlock()
			t.Fatal(err)
		}
		core.mu.Unlock()

		if err := SweepUnparked(t.Context(), dataDir); err != nil {
			t.Fatalf("SweepUnparked() = %v, want nil when get confirms exited", err)
		}
		remaining, err := core.Unparked()
		if err != nil {
			t.Fatal(err)
		}
		if len(remaining) != 0 {
			t.Fatalf("marker not removed after confirmed exited state: %v", remaining)
		}
	})
}

func TestRemoveUnparkedRejectsSymlinkedDir(t *testing.T) {
	dataDir := t.TempDir()
	outsideDir := t.TempDir()
	id := "alva-hhhhhhhhhhhhhhhhhhhhhhhhhh"
	outsideFile := filepath.Join(outsideDir, id)
	if err := os.WriteFile(outsideFile, []byte("do-not-delete"), 0600); err != nil {
		t.Fatal(err)
	}

	var core Core
	if err := core.Bind(dataDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, core.unparkedDir()); err != nil {
		t.Fatal(err)
	}

	core.mu.Lock()
	err := core.removeUnparkedLocked(id)
	core.mu.Unlock()
	if err == nil {
		t.Fatal("removeUnparkedLocked accepted symlinked unparked directory")
	}
	if _, statErr := os.Stat(outsideFile); statErr != nil {
		t.Fatalf("file outside symlinked unparked dir was deleted: %v", statErr)
	}
}

func TestSweepStaleUnparkedSkipsCurrentPID(t *testing.T) {
	dataDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "hc.log")
	installFakeHC(t, "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+logPath+"'\nexit 0\n")

	var core Core
	if err := core.Bind(dataDir); err != nil {
		t.Fatal(err)
	}
	if err := core.prepare(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(core.dir) })

	currentID := "alva-ffffffffffffffffffffffffff"
	staleID := "alva-gggggggggggggggggggggggggg"
	reusedPIDID := "alva-iiiiiiiiiiiiiiiiiiiiiiiiii"

	core.mu.Lock()
	if err := core.recordUnparkedLocked(currentID); err != nil {
		core.mu.Unlock()
		t.Fatal(err)
	}
	core.mu.Unlock()

	staleBytes, err := json.Marshal(unparkedRecord{Name: staleID, PID: os.Getpid() + 100000, Token: "other-proc-token"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(core.unparkedDir(), staleID), staleBytes, 0600); err != nil {
		t.Fatal(err)
	}
	reusedPIDBytes, err := json.Marshal(unparkedRecord{Name: reusedPIDID, PID: os.Getpid(), Token: "reused-pid-old-token"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(core.unparkedDir(), reusedPIDID), reusedPIDBytes, 0600); err != nil {
		t.Fatal(err)
	}

	if !core.HasStaleUnparked() {
		t.Fatal("HasStaleUnparked() = false, want true")
	}
	if err := core.SweepStaleUnparked(t.Context()); err != nil {
		t.Fatalf("SweepStaleUnparked() = %v, want nil", err)
	}
	rawLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rawLog)
	if !strings.Contains(text, "kill "+staleID) || !strings.Contains(text, "kill "+reusedPIDID) || strings.Contains(text, currentID) {
		t.Fatalf("unexpected sweep log:\n%s", text)
	}
	remaining, err := core.Unparked()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(remaining, []string{currentID}) {
		t.Fatalf("remaining = %v, want [%s]", remaining, currentID)
	}
	if core.HasStaleUnparked() {
		t.Fatal("HasStaleUnparked() should be false after sweeping stale entry")
	}
}

func TestMissingHCCausesExplicitErrorWithoutFallback(t *testing.T) {
	missingErr := errors.New("未找到 herdr-core (hc)，请先安装")
	prev := resolveCorePath
	resolveCorePath = func() (string, error) { return "", missingErr }
	t.Cleanup(func() { resolveCorePath = prev })

	dataDir := t.TempDir()
	if _, _, err := NewManagedCore(filepath.Join(dataDir, "hub-host")); !errors.Is(err, missingErr) {
		t.Fatalf("NewManagedCore() error = %v, want %v", err, missingErr)
	}

	var core Core
	if err := core.Bind(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := core.Open(dataDir, CLILaunch{}); !errors.Is(err, missingErr) {
		t.Fatalf("Core.Open() error = %v, want %v", err, missingErr)
	}
	if _, err := core.Workspace(t.Context(), nil); !errors.Is(err, missingErr) {
		t.Fatalf("Core.Workspace() error = %v, want %v", err, missingErr)
	}
	if _, _, err := SharedTabs(t.Context(), dataDir, []string{"alva-aaaaaaaaaaaaaaaaaaaaaaaaaa"}); !errors.Is(err, missingErr) {
		t.Fatalf("SharedTabs() error = %v, want %v", err, missingErr)
	}
	// Empty unparked registry does not need hc.
	if err := SweepUnparked(t.Context(), dataDir); err != nil {
		t.Fatalf("SweepUnparked(empty) = %v, want nil", err)
	}
	// Non-empty unparked registry fails explicitly and retains the marker.
	id := "alva-aaaaaaaaaaaaaaaaaaaaaaaaaa"
	core.mu.Lock()
	if err := core.recordUnparkedLocked(id); err != nil {
		core.mu.Unlock()
		t.Fatal(err)
	}
	core.mu.Unlock()
	if err := SweepUnparked(t.Context(), dataDir); !errors.Is(err, missingErr) {
		t.Fatalf("SweepUnparked(non-empty) error = %v, want %v", err, missingErr)
	}
	if remaining, err := core.Unparked(); err != nil || !slices.Equal(remaining, []string{id}) {
		t.Fatalf("unparked marker lost on missing hc: %v %v", remaining, err)
	}
}

func TestAmbiguousTerminalStatus(t *testing.T) {
	for _, cmd := range []string{`echo "socket not found" >&2;exit 1`, `echo "hc: not found" >&2;exit 1`, `echo '{"name":"one","state":"starting"}'`} {
		if confirmTerminalGone(func(ctx context.Context, _ ...string) *exec.Cmd { return exec.CommandContext(ctx, "sh", "-c", cmd) }, "one") {
			t.Fatal(cmd)
		}
	}
}

func TestBoundCoreRuntimeSurvivesTemporaryDirectoryCleanup(t *testing.T) {
	data := filepath.Join(t.TempDir(), strings.Repeat("x", 120))
	prepare := func(dir string) string {
		t.Helper()
		var h Core
		if err := h.Bind(dir); err != nil {
			t.Fatal(err)
		}
		if err := h.prepare(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(h.dir) })
		if !slices.Contains(h.environment(), "XDG_RUNTIME_DIR="+h.dir) {
			t.Fatal("core and host disagree on runtime")
		}
		return h.dir
	}
	dir := prepare(data)
	if dir != prepare(data) || dir == prepare(filepath.Join(data, "hub-host")) {
		t.Fatal("runtime namespace is unstable or shared")
	}
	for _, root := range []string{"/tmp", os.TempDir()} {
		if root, err := filepath.EvalSymlinks(root); err == nil && strings.HasPrefix(dir, root+string(os.PathSeparator)) {
			t.Fatalf("live sockets under removable temp directory: %s", dir)
		}
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("non-private runtime", err)
	}
}

func TestStopIdleReclaimsOnlyOwnEmptyRuntime(t *testing.T) {
	installFakeHC(t, "#!/bin/sh\nexit 0\n")
	start := func(t *testing.T) (*Core, string) {
		t.Helper()
		core, _, err := NewManagedCore(filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		dir := core.Dir()
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		if err := os.Mkdir(filepath.Join(dir, "herdr-core"), 0700); err != nil {
			t.Fatal(err)
		}
		return core, dir
	}
	other, sibling := start(t)
	h, dir := start(t)
	if err := h.StopIdle(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("empty runtime remained after shutdown", dir, err)
	}
	if _, err := os.Stat(filepath.Join(sibling, "herdr-core")); err != nil {
		t.Fatal("touched another profile", err)
	}
	if err := h.StopIdle(); err != nil {
		t.Fatal("second shutdown", err)
	}
	if err := h.prepare(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil || h.Dir() != dir {
		t.Fatal("restart lost the original address", err)
	}
	if err := h.StopIdle(); err != nil {
		t.Fatal(err)
	}
	if err := other.StopIdle(); err != nil {
		t.Fatal(err)
	}

	for _, test := range []string{"parked", "attached", "file", "child", "symlink", "stop failure"} {
		t.Run(test, func(t *testing.T) {
			h, dir := start(t)
			check := filepath.Join(dir, "herdr-core")
			switch test {
			case "parked":
				h.Park("alva-aaaaaaaaaaaaaaaaaaaaaaaaaa")
			case "attached":
				h.count = 1
			case "file":
				check = filepath.Join(dir, "hub.sock")
				if err := os.WriteFile(check, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			case "child":
				check = filepath.Join(check, "state")
				if err := os.WriteFile(check, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Remove(check); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(t.TempDir(), check); err != nil {
					t.Fatal(err)
				}
			case "stop failure":
				installFakeHC(t, "#!/bin/sh\nexit 1\n")
			}
			if err := h.StopIdle(); (err != nil) != (test == "stop failure") {
				t.Fatal("unexpected stop result", err)
			}
			if _, err := os.Lstat(check); err != nil {
				t.Fatal("removed a live or nonempty entry", err)
			}
		})
	}
}
