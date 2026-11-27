// INPUT: Isolated app bundle fixtures, temporary data directories and the real cold startup path.
// OUTPUT: Default data sharing and exclusive ownership, private directory checks, and Chinese startup alert regressions.
// POS: [L7 Hub product tests] Verifies that installed launches explain directory and ownership refusals.
//go:build desktop && !smoke

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/platform/storage/sqlite"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

func TestInstalledReleaseAndDebugShareDataAndRespectItsOwner(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "Application Support"))
	t.Setenv("AppData", filepath.Join(home, "Application Support"))
	allowDemoFixture = false
	t.Cleanup(func() { allowDemoFixture = true })
	releaseExecutable := installedDesktopFixture(t, nil)
	debugExecutable := desktopBundleFixture(t, "Alva Debug.app", nil)
	if !launchedAsBundle(debugExecutable, nil) {
		t.Fatal("Debug bundle with a space was not recognized")
	}
	ctx := t.Context()
	release, err := prepareDesktopFromExecutable(ctx, releaseExecutable, nil, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer release.close(ctx)

	debug, err := prepareDesktopFromExecutable(ctx, debugExecutable, nil, nil, io.Discard)
	if debug != nil {
		debug.close(ctx)
		t.Fatal("Debug acquired the data while release still owned it")
	}
	if !errors.Is(err, sqlite.ErrLocked) {
		t.Fatal("Debug launch did not report data ownership", err)
	}
	message, detail := startupFailureText(err)
	if message != "另一个 Alva 实例正在使用这套数据" || !strings.Contains(detail, "先退出") || !strings.Contains(detail, "再打开") {
		t.Fatal("ownership alert did not explain how to switch versions", message, detail)
	}
	session, err := release.application.Service.Create(ctx, "Saved by release", t.TempDir())
	if err != nil {
		t.Fatal("release could not save after Debug was refused", err)
	}
	dataDirectory := release.application.Service.DataDirectory
	if err := release.close(ctx); err != nil {
		t.Fatal(err)
	}
	debug, err = prepareDesktopFromExecutable(ctx, debugExecutable, nil, nil, io.Discard)
	if err != nil {
		t.Fatal("Debug could not open after release exited", err)
	}
	defer debug.close(ctx)
	if debug.application.Service.DataDirectory != dataDirectory {
		t.Fatal("Debug opened a different data directory", debug.application.Service.DataDirectory)
	}
	if sessions, err := debug.application.Store.ListSessions(ctx, 8); err != nil || len(sessions) != 1 || sessions[0].ID != session.ID {
		t.Fatal("Debug did not see the session saved by release", sessions, err)
	}
}

func TestBundleDefaultDataDirectoryIsKeptOwnerOnly(t *testing.T) {
	home := filepath.Join(t.TempDir(), "Application Support")
	dataDir := filepath.Join(home, "Alva")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Another tool (or a copy) left the bundle's own default directory 755.
	if err := os.Chmod(dataDir, 0755); err != nil {
		t.Fatal(err)
	}
	previous := userDataDirectory
	userDataDirectory = func() (string, error) { return dataDir, nil }
	t.Cleanup(func() { userDataDirectory = previous })
	allowDemoFixture = false
	t.Cleanup(func() { allowDemoFixture = true })
	executable := installedDesktopFixture(t, nil)
	if !launchedAsBundle(executable, nil) || launchedAsBundle(executable, []string{"--data-dir", dataDir}) {
		t.Fatal("bundle launch detection ignored the no-argument rule")
	}
	startup, err := prepareDesktopFromExecutable(t.Context(), executable, nil, nil, io.Discard)
	if err != nil {
		t.Fatal("bundle default directory was not kept owner-only", err)
	}
	startup.close(t.Context())
	info, err := os.Stat(dataDir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("bundle default directory is not 0700", err)
	}
}

func TestExplicitSharedDataDirectoryIsRefusedAndExplained(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "shared data")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0755); err != nil {
		t.Fatal(err)
	}
	_, err := prepareDesktop(t.Context(), []string{"--data-dir", directory}, nil, io.Discard)
	if !errors.Is(err, privatefs.ErrSharedDirectory) {
		t.Fatal("a 755 data directory was not refused", err)
	}
	// The security check is not weakened: an explicit directory is never tightened.
	if info, statErr := os.Stat(directory); statErr != nil || info.Mode().Perm() != 0755 {
		t.Fatal("explicit data directory was changed", statErr)
	}
	message, detail := startupFailureText(err)
	if message != "数据目录权限过宽，Alva 无法启动" || !strings.Contains(detail, "「"+directory+"」") ||
		!strings.Contains(detail, "chmod 700 '"+directory+"'") || !strings.Contains(detail, "重新打开 Alva") {
		t.Fatal("alert did not name the directory and the fix", message, detail)
	}
	if !strings.Contains(err.Error(), directory) {
		t.Fatal("stderr reason does not name the data directory", err)
	}
	if message, detail := startupFailureText(errors.New("disk on fire")); message != "Alva 无法启动" || !strings.Contains(detail, "disk on fire") {
		t.Fatal("other failures lost their reason", message, detail)
	}
	if got := shellQuote("/a/it's here"); got != `'/a/it'\''s here'` {
		t.Fatal("path quoting is unsafe", got)
	}
}
