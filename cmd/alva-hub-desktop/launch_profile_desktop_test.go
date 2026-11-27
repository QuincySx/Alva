// INPUT: Isolated app bundle manifests, approved fixture CLI paths and temporary Go product stores
// OUTPUT: No-argument installed startup, explicit terminal override and app-data reuse, strict profile and source-admission regressions
// POS: [L7 Hub product] Verifies the actual cold bootstrap path without installed vendor processes, credentials, paid requests or windows
//go:build desktop && !smoke

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/system/process"
)

func installedDesktopFixture(t *testing.T, manifest []byte) string {
	t.Helper()
	return desktopBundleFixture(t, "Alva.app", manifest)
}

func desktopBundleFixture(t *testing.T, bundleName string, manifest []byte) string {
	t.Helper()
	contents := filepath.Join(t.TempDir(), bundleName, "Contents")
	for _, directory := range []string{"MacOS", "Resources"} {
		if err := os.MkdirAll(filepath.Join(contents, directory), 0700); err != nil {
			t.Fatal(err)
		}
	}
	executable := filepath.Join(contents, "MacOS", "alva-hub-desktop")
	if err := os.WriteFile(executable, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if manifest != nil {
		if err := os.WriteFile(filepath.Join(contents, "Resources", desktopLaunchProfileName), manifest, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return executable
}

func TestInstalledNoArgumentDesktopRegistersThreeColdEngines(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "product")
	codexConfig, piConfig := t.TempDir(), t.TempDir()
	path := filepath.Join(t.TempDir(), "node", "bin") + string(os.PathListSeparator) + process.SafePath
	launch := desktopLaunchProfile{Version: 1, Arguments: []string{"--data-dir", directory, "--demo", "--codex-command", "/explicit/not-started-codex", "--codex-config-dir", codexConfig, "--pi-command", "/explicit/not-started-pi", "--pi-config-dir", piConfig, "--pi-transport", "rpc", "--external-host-approved"}, ExternalEnvironment: map[string]desktopExternalEnvironment{"pi": {Path: path}}}
	data, err := json.Marshal(launch)
	if err != nil {
		t.Fatal(err)
	}
	executable := installedDesktopFixture(t, data)
	startup, err := prepareDesktopFromExecutable(t.Context(), executable, nil, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer startup.close(t.Context())
	for _, vendor := range []string{"alva", "codex", "pi"} {
		descriptor, ok := startup.application.Runtime.Descriptor(vendor)
		if !ok || vendor != "alva" && !descriptor.Runtime.Capabilities().PermissionCallback {
			t.Fatal("installed engine unavailable or not approval-capable", vendor)
		}
		found := false
		for _, target := range startup.application.Targets {
			found = found || target.EngineID == vendor
		}
		if !found {
			t.Fatal("registered engine has no selectable target", vendor)
		}
	}
	if startup.application.Runtime.HasActive() {
		t.Fatal("installed launch started engine work")
	}
	sessions, err := startup.application.Store.ListSessions(t.Context(), 8)
	if err != nil || len(sessions) != 0 {
		t.Fatal("installed launch created sessions", sessions, err)
	}
	snapshots := externalSnapshots("", "", "/explicit/not-started-pi", "", "", piConfig, "app-server", "workspace-write", "on-request", "rpc", true)
	if err = applyDesktopLaunchEnvironment(snapshots, launch.ExternalEnvironment); err != nil || snapshots[0].Env["PATH"] != path || snapshots[0].CLIConfigDirectory != piConfig || snapshots[0].Transport != "rpc" {
		t.Fatal("explicit Pi runtime/configuration source was lost", err)
	}
}

func TestInstalledProfileNeverOverridesExplicitTerminalFlags(t *testing.T) {
	executable := installedDesktopFixture(t, []byte("invalid installed JSON"))
	directory := filepath.Join(t.TempDir(), "explicit-product")
	startup, err := prepareDesktopFromExecutable(t.Context(), executable, []string{"--data-dir", directory, "--demo"}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer startup.close(t.Context())
	if startup.application.Runtime.HasActive() {
		t.Fatal("explicit terminal startup started work")
	}
	plainExecutable := filepath.Join(t.TempDir(), "alva-hub-desktop")
	if err = os.WriteFile(plainExecutable, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if startup, err = prepareDesktopFromExecutable(t.Context(), plainExecutable, nil, nil, io.Discard); err == nil || startup != nil || !strings.Contains(err.Error(), "--data-dir is required") {
		t.Fatal("ordinary CLI acquired implicit installed defaults", err)
	}
}

func TestInstalledProfileRejectsAmbiguityAndUnapprovedSourcesBeforeStorage(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "not-created")
	base := desktopLaunchProfile{Version: 1, Arguments: []string{"--data-dir", directory, "--demo"}}
	marshal := func(value desktopLaunchProfile) []byte {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	cases := [][]byte{[]byte(`{"version":1,"arguments":["--api-key-stdin"]}`), []byte(`{"version":1,"version":1,"arguments":["--demo"]}`), []byte(`{"Version":1,"arguments":["--demo"]}`), []byte(`{"version":2,"arguments":["--demo"]}`), []byte(`{"version":1,"arguments":["--demo"],"unexpected":true}`), []byte(`{"version":1,"arguments":["--demo"],"external_environment":{"pi":{"HOME":"/tmp"}}}`), []byte(strings.Repeat(" ", (64<<10)+1))}
	for _, environment := range []map[string]desktopExternalEnvironment{{"pi": {Path: process.SafePath}}, {"pi": {Path: "relative/bin"}}, {"pi": {Path: process.SafePath + string(os.PathListSeparator)}}} {
		launch := base
		launch.ExternalEnvironment = environment
		cases = append(cases, marshal(launch))
	}
	for _, args := range [][]string{{"--api-key-stdin"}, {"--startup-secrets-stdin=true"}, {"--pi-command", "/explicit/not-started-pi", "--pi-config-dir", t.TempDir()}, {"--pi-command", "/explicit/not-started-pi", "--pi-config-dir", filepath.Join(t.TempDir(), "missing"), "--external-host-approved"}} {
		launch := base
		launch.Arguments = append(append([]string(nil), base.Arguments...), args...)
		cases = append(cases, marshal(launch))
	}
	for i, manifest := range cases {
		executable := installedDesktopFixture(t, manifest)
		if startup, err := prepareDesktopFromExecutable(t.Context(), executable, nil, nil, io.Discard); err == nil || startup != nil {
			t.Fatalf("invalid installed profile %d accepted: %v", i, err)
		}
		if _, err := os.Stat(directory); !os.IsNotExist(err) {
			t.Fatalf("invalid installed profile %d created storage: %v", i, err)
		}
	}
}

func TestPiTransportFlagsRemainExplicitAndCold(t *testing.T) {
	for _, transport := range []string{"rpc", "exec"} {
		startup, err := prepareDesktop(t.Context(), []string{"--data-dir", filepath.Join(t.TempDir(), "product"), "--pi-command", "/explicit/not-started-pi", "--pi-transport", transport, "--external-host-approved"}, nil, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		descriptor, ok := startup.application.Runtime.Descriptor("pi")
		if !ok || descriptor.Runtime.Capabilities().PermissionCallback != (transport == "rpc") || startup.application.Runtime.HasActive() {
			t.Fatal("explicit Pi transport ignored or started work", transport)
		}
		if err := startup.close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, flags := range [][]string{{"--pi-transport", "rpc"}, {"--pi-command", "/explicit/not-started-pi", "--pi-transport", "unknown"}} {
		directory := filepath.Join(t.TempDir(), "not-created")
		if startup, err := prepareDesktop(t.Context(), append([]string{"--data-dir", directory}, flags...), nil, io.Discard); err == nil || startup != nil {
			t.Fatal("invalid Pi transport flags accepted", flags, err)
		}
		if _, err := os.Stat(directory); !os.IsNotExist(err) {
			t.Fatal("invalid Pi transport created storage", err)
		}
	}
}

func TestInstalledDefaultEngineCodexIsSelectedWithoutStartingIt(t *testing.T) {
	launch := desktopLaunchProfile{Version: 1, Arguments: []string{"--data-dir", filepath.Join(t.TempDir(), "data"), "--demo", "--default-engine", "codex", "--codex-command", "/explicit/not-started-codex", "--codex-config-dir", t.TempDir(), "--external-host-approved"}}
	data, err := json.Marshal(launch)
	if err != nil {
		t.Fatal(err)
	}
	startup, err := prepareDesktopFromExecutable(t.Context(), installedDesktopFixture(t, data), nil, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer startup.close(t.Context())
	if startup.application.Service.DefaultTarget.EngineID != "codex" || startup.application.Runtime.HasActive() {
		t.Fatal("installed default is still demo or started native CLI")
	}
}

func TestBundleDataDirectoryKeepsEarlierGoHubData(t *testing.T) {
	product := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "product"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "product", "product.sqlite"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(t.TempDir(), "Alva")
	if got := bundleDataDirectory(root); got != root {
		t.Fatal("fresh install must use the default root", got)
	}
	// Only a rust-era or empty go-hub directory: still the default root.
	if err := os.MkdirAll(filepath.Join(root, "go-hub"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := bundleDataDirectory(root); got != root {
		t.Fatal("go-hub without a product database must not be adopted", got)
	}
	product(filepath.Join(root, "go-hub"))
	if got := bundleDataDirectory(root); got != filepath.Join(root, "go-hub") {
		t.Fatal("earlier go-hub product data must stay visible", got)
	}
	// Once the default root has its own product, it always wins.
	product(root)
	if got := bundleDataDirectory(root); got != root {
		t.Fatal("default root product must win over go-hub", got)
	}
}

func TestInstalledBundleDefaultsToCurrentUserDataDirectory(t *testing.T) {
	home := filepath.Join(t.TempDir(), "Application Support")
	previous := userDataDirectory
	userDataDirectory = func() (string, error) { return filepath.Join(home, "Alva"), nil }
	t.Cleanup(func() { userDataDirectory = previous })
	allowDemoFixture = false
	t.Cleanup(func() { allowDemoFixture = true })
	// No profile, an empty-arguments profile and an arguments profile without --data-dir all start.
	for name, manifest := range map[string][]byte{"missing": nil, "empty": []byte(`{"version":1,"arguments":[]}`), "no-data-dir": []byte(`{"version":1,"arguments":["--turn-changes"]}`)} {
		executable := installedDesktopFixture(t, manifest)
		startup, err := prepareDesktopFromExecutable(t.Context(), executable, nil, nil, io.Discard)
		if err != nil {
			t.Fatal(name, err)
		}
		if startup.application.Service.Demo || startup.application.Runtime.HasActive() {
			t.Fatal(name, "bundle default started demo or work")
		}
		startup.close(t.Context())
		info, err := os.Stat(filepath.Join(home, "Alva"))
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal(name, "per-user data directory missing or not owner-only", err)
		}
	}
	// A plain CLI outside a bundle still needs an explicit directory.
	plain := filepath.Join(t.TempDir(), "alva-hub-desktop")
	if err := os.WriteFile(plain, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareDesktopFromExecutable(t.Context(), plain, nil, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "--data-dir is required") {
		t.Fatal("plain CLI acquired a default data directory", err)
	}
}

func TestTerminalAppDataReusesSavedConnectionSessionAndSettings(t *testing.T) {
	const fixtureKey = "synthetic-saved-connection-key"
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "Alva")
	dataDir := filepath.Join(root, "go-hub")
	previous := userDataDirectory
	userDataDirectory = func() (string, error) { return bundleDataDirectory(root), nil }
	t.Cleanup(func() { userDataDirectory = previous })
	allowDemoFixture = false
	t.Cleanup(func() { allowDemoFixture = true })

	// Create earlier Go data at the existing explicit path, then open it via
	// both the installed bundle default and the terminal opt-in in turn.
	seed, err := prepareDesktop(ctx, []string{"--data-dir", dataDir}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	service := seed.application.Service
	connection, err := service.Connections.Save(ctx, hub.ConnectionUpdate{
		Name: "Saved connection", Protocol: "openai_chat", Endpoint: "https://example.invalid/v1/chat/completions",
		Auth: "api_key", APIKey: fixtureKey, Enabled: true, Models: []hub.ConnectionModel{{ID: "saved-model", Enabled: true}},
	})
	if err != nil {
		seed.close(ctx)
		t.Fatal(err)
	}
	session, err := service.Create(ctx, "Saved session", t.TempDir())
	if err != nil {
		seed.close(ctx)
		t.Fatal(err)
	}
	if err := service.WorkspaceFeatures.SetTurnChanges(ctx, service.WorkspaceFeatures.Snapshot().Revision, true); err != nil {
		seed.close(ctx)
		t.Fatal(err)
	}
	if err := seed.close(ctx); err != nil {
		t.Fatal(err)
	}
	canonicalDataDir, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	for _, launch := range []struct {
		name     string
		manifest []byte
		args     []string
	}{
		{name: "bundle"},
		{name: "terminal", manifest: []byte("invalid installed JSON"), args: []string{"--use-app-data"}},
	} {
		t.Run(launch.name, func(t *testing.T) {
			startup, err := prepareDesktopFromExecutable(t.Context(), installedDesktopFixture(t, launch.manifest), launch.args, nil, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			defer startup.close(t.Context())
			service := startup.application.Service
			if service.DataDirectory != canonicalDataDir || service.Demo || startup.application.Runtime.HasActive() {
				t.Fatal("startup did not open the selected saved directory cold", service.DataDirectory)
			}
			if saved, found := service.Connections.Connection(connection.ID); !found || saved.Revision != connection.Revision {
				t.Fatal("saved connection is unavailable")
			}
			targets := service.AvailableTargets()
			if len(targets) != 1 || targets[0].ModelID != "saved-model" {
				t.Fatal("saved model is not the available route", targets)
			}
			if _, config, _, err := service.Connections.ResolveTarget(t.Context(), targets[0]); err != nil || config.APIKey != fixtureKey {
				t.Fatal("saved credential is unavailable to the selected model")
			}
			sessions, err := startup.application.Store.ListSessions(t.Context(), 8)
			if err != nil || len(sessions) != 1 || sessions[0].ID != session.ID {
				t.Fatal("saved session is unavailable", sessions, err)
			}
			if service.WorkspaceFeatures.Snapshot().TurnChanges != product.TurnChangesOn {
				t.Fatal("saved workspace setting is unavailable")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(root, "product")); !os.IsNotExist(err) {
		t.Fatal("startup wrote a new product instead of opening the earlier Go data in place", err)
	}
}

func TestTerminalAppDataRejectsExplicitDirectoryAndDemoBeforeResolution(t *testing.T) {
	previous := userDataDirectory
	userDataDirectory = func() (string, error) {
		t.Fatal("invalid startup resolved the app data directory")
		return "", nil
	}
	t.Cleanup(func() { userDataDirectory = previous })
	allowDemoFixture = false
	t.Cleanup(func() { allowDemoFixture = true })
	directory := filepath.Join(t.TempDir(), "not-created")
	for _, args := range [][]string{{"--use-app-data", "--data-dir", directory}, {"--data-dir=", "--use-app-data"}} {
		if startup, err := prepareDesktop(t.Context(), args, nil, io.Discard); startup != nil || err == nil || !strings.Contains(err.Error(), "choose --use-app-data or --data-dir") {
			t.Fatal("accepted two data directory choices", args, err)
		}
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("invalid startup created explicit storage", err)
	}
	allowDemoFixture = true
	if startup, err := prepareDesktop(t.Context(), []string{"--demo", "--use-app-data"}, nil, io.Discard); startup != nil || err == nil || !strings.Contains(err.Error(), "demo fixture requires an isolated data directory") {
		t.Fatal("demo was allowed to use app data", err)
	}
}
