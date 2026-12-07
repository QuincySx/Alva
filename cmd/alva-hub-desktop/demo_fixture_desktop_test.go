//go:build desktop && !smoke

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func init() { allowDemoFixture = true }

func TestShippedDesktopHasNoDemoModel(t *testing.T) {
	allowDemoFixture = false
	t.Cleanup(func() { allowDemoFixture = true })
	if _, err := prepareDesktop(t.Context(), []string{"--demo", "--data-dir", filepath.Join(t.TempDir(), "data")}, nil, nil); err == nil || !strings.Contains(err.Error(), "demo") {
		t.Fatalf("shipped desktop accepted --demo: %v", err)
	}
	startup, err := prepareDesktop(t.Context(), []string{"--data-dir", filepath.Join(t.TempDir(), "data")}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer startup.close(t.Context())
	service := startup.application.Service
	if service.Demo || len(service.AvailableTargets()) != 0 {
		t.Fatalf("default launch offers a built-in model: demo=%v targets=%v", service.Demo, service.AvailableTargets())
	}
}
