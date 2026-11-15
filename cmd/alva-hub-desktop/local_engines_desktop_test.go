// INPUT: A data directory with a saved "使用本机账号" Codex choice, a fake executable and the real desktop startup path
// OUTPUT: Regression that the desktop opts into saved local engines, registers them cold, and lets --codex-command win
// POS: [L7 Hub product test] The desktop entry passes LocalEngines to the one bootstrap recipe; no CLI starts at startup
//go:build desktop && !smoke

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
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
