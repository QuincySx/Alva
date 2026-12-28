//go:build desktop && !smoke && unix

package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

func TestScheduledWorkOutlivesDesktopWithoutTerminals(t *testing.T) {
	preserveHostEnvForTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	socket := newPrivateHostTestSocket(t)
	deps := defaultHostDeps()
	deps.newHubCore = func(string) (string, error) { return socket, nil }
	apps := make(chan *bootstrap.Application, 2)
	deps.openApp = func(ctx context.Context, p hostProfile) (*bootstrap.Application, error) {
		a, err := bootstrap.Open(ctx, bootstrap.Config{OpenStores: bootstrap.LocalStores, DataDirectory: p.Directory, Demo: true})
		if err == nil {
			apps <- a
		}
		return a, err
	}
	done := make(chan error, 1)
	go func() { done <- serveHostMode(ctx, socket, deps) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	profile := encodeHostProfile(t, hostProfile{Directory: dir, Home: t.TempDir(), Temp: t.TempDir(), Path: "/usr/bin:/bin"})
	connect := func() *desktopapi.Lease {
		t.Helper()
		l, err := desktopapi.Connect(ctx, socket, profile, func(e error) { t.Error(e) })
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := connect()
	app := <-apps
	keep, skip := false, true
	if _, err = l.Client.Preferences.Update(ctx, hub.PreferenceUpdate{ExpectedRevision: l.Client.Preferences.Snapshot().Revision, KeepTerminals: &keep, SkipWorkspaceRestore: &skip}); err != nil {
		t.Fatal(err)
	}
	s, err := app.Service.Create(ctx, "idle", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.Store.CreateAutomation(ctx, s.ID, hub.AutomationDraft{Title: "schedule", Prompt: "later", IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	job, err = app.Store.SetAutomationEnabled(ctx, s.ID, job.ID, job.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if retained, err := l.Close(ctx); err != nil || !retained {
		t.Fatalf("scheduled Hub shut down: %v", err)
	}
	l = connect()
	if len(apps) != 0 {
		t.Fatal("desktop reconnect started another scheduler")
	}
	if _, err = app.Store.SetAutomationEnabled(ctx, s.ID, job.ID, job.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	if retained, err := l.Close(ctx); err != nil || retained {
		t.Fatalf("paused job held Hub: %v", err)
	}
}
