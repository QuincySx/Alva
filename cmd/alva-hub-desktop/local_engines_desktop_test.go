// INPUT: A data directory with saved "使用本机账号" Codex/Claude Code/Pi choices, fake executables, an unreadable fake HOME profile and the real desktop startup path
// OUTPUT: Regression that the desktop opts into saved local engines, registers them cold (Claude on its native profile, Pi on its agent directory), and lets the --*-command flags win
// POS: [L7 Hub product test] The desktop entry passes LocalEngines to the one bootstrap recipe; no CLI starts at startup
//go:build desktop && !smoke

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
)

func TestDesktopRegistersSavedLocalEngineColdAndFlagsWin(t *testing.T) {
	root := t.TempDir()
	data, marker := filepath.Join(root, "data"), filepath.Join(root, "started")
	command := filepath.Join(root, "bin", "codex")
	if err := os.MkdirAll(filepath.Dir(command), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(command, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := productstore.Open(t.Context(), filepath.Join(data, "product"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveLocalEngines(t.Context(), 1, []hub.LocalEngine{{Vendor: "codex", Command: command, Path: filepath.Dir(command) + ":/usr/bin:/bin", ConfigDirectory: root,
		Transport: "app-server", CodexSandbox: "workspaceWrite", CodexApprovalPolicy: "onRequest"}}); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--data-dir", data}, {"--data-dir", data, "--codex-command", command, "--external-host-approved", "--codex-transport", "exec"}} {
		startup, err := prepareDesktop(t.Context(), args, nil, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		service := startup.application.Service
		want := product.LocalEngineEnabled
		if len(args) > 2 {
			want = product.LocalEngineStartup
		}
		if service.LocalEngines == nil || service.LocalEngines.Snapshot().Rows[0].State != want {
			t.Fatalf("%v: desktop did not install saved local engines: %+v", args, service.LocalEngines)
		}
		codex := 0
		for _, target := range service.AvailableTargets() {
			if target.EngineID == "codex" {
				codex++
			}
		}
		if _, ok := startup.application.Runtime.Descriptor("codex"); !ok || codex != 1 || startup.application.Runtime.HasActive() {
			t.Fatalf("%v: expected exactly one cold codex route, got %d", args, codex)
		}
		if err = startup.close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("startup ran the CLI", err)
	}
}

func TestDesktopRegistersSavedClaudeAndPiAccountsColdAndClaudeFlagWins(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	claudeProfile, piProfile := filepath.Join(home, ".claude"), filepath.Join(home, ".pi", "agent")
	for _, dir := range []string{claudeProfile, piProfile} {
		if err = os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		// Unreadable for the whole startup: Alva only checks that it exists.
		if err = os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}
	t.Setenv("HOME", home)
	data, marker := filepath.Join(root, "data"), filepath.Join(root, "started")
	commands := map[string]string{}
	for _, vendor := range []string{"claude", "pi"} {
		commands[vendor] = filepath.Join(root, "bin", vendor)
		if err = os.MkdirAll(filepath.Dir(commands[vendor]), 0o755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(commands[vendor], []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	store, err := productstore.Open(t.Context(), filepath.Join(data, "product"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "bin") + ":/usr/bin:/bin"
	if _, err = store.SaveLocalEngines(t.Context(), 1, []hub.LocalEngine{
		{Vendor: "claude", Command: commands["claude"], Path: path, ConfigDirectory: claudeProfile, Transport: "stream-json"},
		{Vendor: "pi", Command: commands["pi"], Path: path, ConfigDirectory: piProfile, Transport: "rpc"},
	}); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--data-dir", data}, {"--data-dir", data, "--claude-command", commands["claude"], "--external-host-approved"}} {
		startup, err := prepareDesktop(t.Context(), args, nil, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		service := startup.application.Service
		states := map[string]string{}
		for _, row := range service.LocalEngines.Snapshot().Rows {
			states[row.Vendor] = row.State
		}
		sources := map[string]string{}
		for _, target := range service.AvailableTargets() {
			if target.EngineID == "claude" || target.EngineID == "pi" {
				if _, dup := sources[target.EngineID]; dup {
					t.Fatalf("%v: duplicate %s route", args, target.EngineID)
				}
				sources[target.EngineID] = target.AccountSource
			}
		}
		wantClaude, wantSource := product.LocalEngineEnabled, "native HOME Claude profile sha256:"
		if len(args) > 2 {
			// The explicit flag keeps its private HOME; the saved choice is shown as startup-configured.
			wantClaude, wantSource = product.LocalEngineStartup, "explicit executable; private HOME"
		}
		if states["claude"] != wantClaude || states["pi"] != product.LocalEngineEnabled || !strings.HasPrefix(sources["claude"], wantSource) ||
			!strings.HasPrefix(sources["pi"], "explicit CLI configuration sha256:") || startup.application.Runtime.HasActive() {
			t.Fatalf("%v: rows %+v routes %+v", args, states, sources)
		}
		if err = startup.close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("startup ran a local CLI", err)
	}
}
