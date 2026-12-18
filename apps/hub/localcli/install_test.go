package localcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestDetectInstallersAndInstallRunsMiseAndNPMWithoutShell(t *testing.T) {
	root := t.TempDir()
	home, bin := filepath.Join(root, "home"), filepath.Join(root, "bin")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(root, "install.log")
	writeExecutable(t, filepath.Join(bin, "mise"), "#!/bin/sh\nprintf 'mise:%s\\n' \"$*\" >> '"+logFile+"'\n")
	writeExecutable(t, filepath.Join(bin, "npm"), "#!/bin/sh\nprintf 'npm:%s\\n' \"$*\" >> '"+logFile+"'\n")

	env := fixedEnvironment(home, bin)
	methods := DetectInstallers(t.Context(), env)
	if !slices.Equal(methods, []string{hub.LocalInstallMise, hub.LocalInstallNPM}) {
		t.Fatalf("expected mise and npm installers, got %v", methods)
	}
	var codexACP hub.EngineSpec
	for _, spec := range hub.BuiltinEngineSpecs() {
		if spec.ID == "codex-acp" {
			codexACP = spec
		}
	}
	if err := Install(t.Context(), env, codexACP, hub.LocalInstallMise); err != nil {
		t.Fatalf("mise install failed: %v", err)
	}
	if err := Install(t.Context(), env, codexACP, hub.LocalInstallNPM); err != nil {
		t.Fatalf("npm install failed: %v", err)
	}
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.TrimSpace(string(raw))
	want := "mise:use -g npm:@agentclientprotocol/codex-acp\nnpm:install -g @agentclientprotocol/codex-acp"
	if got != want {
		t.Fatalf("unexpected installer invocations:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if err := Install(t.Context(), env, hub.EngineSpec{ID: "antigravity", Name: "Antigravity ACP", Transports: []string{"acp"}}, hub.LocalInstallNPM); err == nil {
		t.Fatal("expected engine without npm package to be rejected")
	}
}
