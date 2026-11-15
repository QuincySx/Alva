// INPUT: Temporary product storage with saved local engines, fake CLI executables that record any non-version run and stubbed detection
// OUTPUT: Saved-choice registration at Open, live enable/disable/re-enable, restart on a changed snapshot, flags winning and missing executables
// POS: [L7 Hub product test] Saved "使用本机账号" choices register exactly like the flags and never start a CLI
package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
)

// fakeLocalCLI answers only `--version`; any other run leaves a marker.
func fakeLocalCLI(t *testing.T, dir, marker string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "codex")
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'codex-cli 0.0.1'; exit 0; fi\ntouch '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func saveLocalEngines(t *testing.T, directory string, engines ...hub.LocalEngine) {
	t.Helper()
	store, err := productstore.Open(t.Context(), filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	current, err := store.LocalEngines(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveLocalEngines(t.Context(), current.Revision, engines); err != nil {
		t.Fatal(err)
	}
}

func localTarget(service *product.HubService, vendor string) (hub.Target, int) {
	var found hub.Target
	count := 0
	for _, target := range service.AvailableTargets() {
		if target.EngineID == vendor {
			found, count = target, count+1
		}
	}
	return found, count
}

func localRowState(t *testing.T, service *product.HubService, vendor string) product.LocalEngineRow {
	t.Helper()
	for _, row := range service.LocalEngines.Snapshot().Rows {
		if row.Vendor == vendor {
			return row
		}
	}
	t.Fatalf("no %s row", vendor)
	return product.LocalEngineRow{}
}

func TestSavedLocalEngineRegistersAtOpenLikeFlagsWithoutStartingIt(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "data")
	marker := filepath.Join(root, "started")
	command := fakeLocalCLI(t, filepath.Join(root, "bin"), marker)
	account, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saveLocalEngines(t, directory, hub.LocalEngine{Vendor: "codex", Command: command, Version: "codex-cli 0.0.1", Path: filepath.Dir(command) + ":/usr/bin:/bin",
		ConfigDirectory: account, Transport: "app-server", CodexSandbox: "workspaceWrite", CodexApprovalPolicy: "onRequest", EnabledAt: 1})
	config := Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: directory, LocalEngines: true}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	target, count := localTarget(a.Service, "codex")
	digest := sha256.Sum256([]byte(account))
	if count != 1 || target.AccountSource != "explicit CLI configuration sha256:"+hex.EncodeToString(digest[:]) || target.ModelID != "engine-default" {
		t.Fatalf("saved choice did not register the same route as --codex-command/--codex-config-dir: %+v (%d)", target, count)
	}
	if err = a.Service.ValidateTarget(target); err != nil {
		t.Fatal("saved route not selectable", err)
	}
	if _, ok := a.Runtime.Descriptor("codex"); !ok {
		t.Fatal("saved choice did not register the engine")
	}
	if row := localRowState(t, a.Service, "codex"); row.State != product.LocalEngineEnabled {
		t.Fatalf("row: %+v", row)
	}
	closeApp(t, a)
	// Without the explicit program opt-in the same data registers nothing.
	config.LocalEngines = false
	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	if _, count = localTarget(a.Service, "codex"); count != 0 || a.Service.LocalEngines != nil {
		t.Fatal("saved local engines registered without the program opting in")
	}
	closeApp(t, a)
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("assembly started the CLI", err)
	}
}

func TestLocalEngineLiveEnableDisableReenableAndRestart(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "started")
	first := fakeLocalCLI(t, filepath.Join(root, "first"), marker)
	second := fakeLocalCLI(t, filepath.Join(root, "second"), marker)
	known := []string{filepath.Dir(first)}
	detection := &localcli.Environment{Home: home, ProcessPath: "/usr/bin:/bin", LoginPath: func(context.Context) (string, error) { return "", errors.New("none") },
		KnownDirectories: func(string) []string { return known }}
	a, err := Open(t.Context(), Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: filepath.Join(root, "data"), LocalEngines: true, DetectLocalEngines: detection})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	engines := a.Service.LocalEngines
	if _, count := localTarget(a.Service, "codex"); count != 0 {
		t.Fatal("nothing enabled yet")
	}
	if err = engines.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	row := localRowState(t, a.Service, "codex")
	if row.State != product.LocalEngineAvailable || row.Candidate.Command != first || row.Candidate.ConfigDirectory != filepath.Join(home, ".codex") {
		t.Fatalf("detected: %+v", row)
	}
	if err = engines.Enable(t.Context(), 1, "codex"); err != nil {
		t.Fatal(err)
	}
	target, count := localTarget(a.Service, "codex")
	if count != 1 || localRowState(t, a.Service, "codex").State != product.LocalEngineEnabled {
		t.Fatalf("live enable did not publish the route: %+v", a.Service.AvailableTargets())
	}
	if err = engines.Disable(t.Context(), 2, "codex"); err != nil {
		t.Fatal(err)
	}
	if a.Service.ValidateTarget(target) == nil {
		t.Fatal("disabled route still accepted for Send")
	}
	// Re-enabling the same snapshot reuses the registered adapter live.
	if err = engines.Enable(t.Context(), 3, "codex"); err != nil {
		t.Fatal(err)
	}
	if again, count := localTarget(a.Service, "codex"); count != 1 || hub.RouteKey(again) != hub.RouteKey(target) {
		t.Fatalf("re-enable changed the route: %+v", again)
	}
	// A different executable cannot replace a registered engine in-process.
	known[0] = filepath.Dir(second)
	if err = engines.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = engines.Enable(t.Context(), 4, "codex"); err != nil {
		t.Fatal(err)
	}
	if row = localRowState(t, a.Service, "codex"); row.State != product.LocalEngineRestart || row.Saved.Command != second {
		t.Fatalf("changed snapshot must wait for restart: %+v", row)
	}
	if _, count = localTarget(a.Service, "codex"); count != 0 {
		t.Fatal("restart-pending choice still offered the old route")
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("detection or enablement ran more than --version", err)
	}
}

func TestLocalEngineFlagsWinAndMissingExecutableDoesNotBlockOpen(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "data")
	marker := filepath.Join(root, "started")
	command := fakeLocalCLI(t, filepath.Join(root, "bin"), marker)
	saveLocalEngines(t, directory, hub.LocalEngine{Vendor: "codex", Command: filepath.Join(root, "uninstalled", "codex"), Path: "/usr/bin:/bin", Transport: "app-server", CodexSandbox: "workspaceWrite", CodexApprovalPolicy: "onRequest"})
	a, err := Open(t.Context(), Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: directory, LocalEngines: true})
	if err != nil {
		t.Fatal("a missing saved CLI must not block the application", err)
	}
	if row := localRowState(t, a.Service, "codex"); row.State != product.LocalEngineFailed || row.Problem == "" {
		t.Fatalf("missing executable row: %+v", row)
	}
	if _, count := localTarget(a.Service, "codex"); count != 0 {
		t.Fatal("missing executable offered a route")
	}
	closeApp(t, a)
	a, err = Open(t.Context(), Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: directory, LocalEngines: true,
		External: []ExternalEngine{{Vendor: "codex", Command: command, ApprovedHostAccess: true, Transport: "exec"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	if row := localRowState(t, a.Service, "codex"); row.State != product.LocalEngineStartup {
		t.Fatalf("flag-configured vendor: %+v", row)
	}
	if target, count := localTarget(a.Service, "codex"); count != 1 || target.AccountSource != "explicit executable; private HOME" {
		t.Fatalf("flags must win over the saved choice: %+v (%d)", target, count)
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("assembly started the CLI", err)
	}
}
