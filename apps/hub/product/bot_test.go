package product

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestBotOverviewConfigureAutoWakeSchedulerAndReportArtifactJSON(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, lead, team, worker, eng := workerSequenceFixture(t)

	// Without an attached scheduler, SchedulerSnapshot returns zero cleanly.
	if empty := s.SchedulerSnapshot(ctx); empty.ActiveGlobal != 0 || empty.Caps.MaxGlobal != 0 {
		t.Fatalf("unattached SchedulerSnapshot = %+v, want zero", empty)
	}

	sched := NewAdmissionScheduler(SchedulerConfig{
		MaxGlobal:          16,
		InteractiveReserve: 2,
		PerConnectionLimit: 3,
		PerEngineLimit:     3,
	})
	s.SetScheduler(sched)
	defer s.SetScheduler(nil)

	permit, err := sched.Acquire(ctx, AdmissionRequest{ConnectionID: "conn-bot", EngineID: "codex", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	defer permit.Release()
	sched.Cooldown().RecordRateLimit("conn-bot", 0, 15*time.Second)

	// Enable an Alva Companion profile to verify roster projection.
	if store, ok := s.Store.(hub.CompanionStore); ok {
		cs, err := NewCompanionService(store)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cs.Close(context.Background()) }()
		s.Companions = cs
		if _, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{
			OwnerID: hub.LocalCompanionOwner,
			Name:    "代码审查伙伴",
			Role:    "负责静态审查与回归验证",
			Enabled: true,
			Target:  s.DefaultTarget,
		}, 0); err != nil {
			t.Fatal(err)
		}
		// Disabled profile must be excluded from BotOverview.Companions.
		if _, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{
			OwnerID: hub.LocalCompanionOwner,
			Name:    "停用伙伴",
			Role:    "不应出现",
			Enabled: false,
			Target:  s.DefaultTarget,
		}, 0); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.ConfigureBotAutoWake(ctx, lead.ID, true, 6); err != nil {
		t.Fatalf("ConfigureBotAutoWake: %v", err)
	}

	overview, err := s.BotOverview(ctx, lead.ID)
	if err != nil {
		t.Fatalf("BotOverview: %v", err)
	}
	if overview.LeadSessionID != lead.ID || overview.TeamID != team.Team.ID {
		t.Fatalf("overview identity mismatch: lead=%q team=%q", overview.LeadSessionID, overview.TeamID)
	}
	if !overview.AutoWake.Enabled || overview.AutoWake.MaxWakes != 6 {
		t.Fatalf("AutoWake mismatch: %+v", overview.AutoWake)
	}
	if overview.Scheduler.ActiveGlobal != 1 || overview.Scheduler.ActiveBackground != 1 || overview.Scheduler.Caps.MaxGlobal != 16 || len(overview.Scheduler.CoolingKeys) != 1 {
		t.Fatalf("Scheduler snapshot mismatch: %+v", overview.Scheduler)
	}
	if len(overview.Workers) != 1 || overview.Workers[0].ID != worker.ID || overview.Workers[0].Route == "" {
		t.Fatalf("Workers mismatch: %+v", overview.Workers)
	}
	if len(overview.Companions) != 1 || overview.Companions[0].Name != "代码审查伙伴" {
		t.Fatalf("Companions roster mismatch: %+v", overview.Companions)
	}
	if len(overview.Routes) == 0 {
		t.Fatal("expected non-empty available Routes")
	}

	// Empty leadSessionID still returns Scheduler, Companions, and Routes cleanly.
	globalOverview, err := s.BotOverview(ctx, "")
	if err != nil || globalOverview.LeadSessionID != "" || globalOverview.Scheduler.ActiveGlobal != 1 || len(globalOverview.Companions) != 1 {
		t.Fatalf("empty-lead BotOverview mismatch: %+v err=%v", globalOverview, err)
	}

	// FormatBotReportArtifactJSON produces valid .alva-deck/ "report" schema JSON.
	rawReport, err := FormatBotReportArtifactJSON(overview)
	if err != nil {
		t.Fatalf("FormatBotReportArtifactJSON: %v", err)
	}
	var parsed struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Title   string `json:"title"`
		Summary string `json:"summary"`
		Metrics []struct {
			Label string `json:"label"`
			Value string `json:"value"`
			Tone  string `json:"tone"`
		} `json:"metrics"`
		Checks []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
			Detail string `json:"detail"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(rawReport, &parsed); err != nil {
		t.Fatalf("report JSON unmarshal failed: %v\n%s", err, string(rawReport))
	}
	if parsed.ID != "alva-bot-status" || parsed.Kind != "report" || parsed.Title == "" || len(parsed.Metrics) != 4 || len(parsed.Checks) != 1 {
		t.Fatalf("unexpected report artifact shape: %+v", parsed)
	}
	if parsed.Checks[0].ID != worker.ID || !strings.Contains(parsed.Summary, "1 Workers") {
		t.Fatalf("unexpected worker check or summary: %+v", parsed)
	}

	// Start worker pump and verify StopBotWithChildren cancels active Worker cleanly.
	if err := s.Teams.Resume(ctx, lead.ID, team.Team.ID, worker.ID); err != nil {
		t.Fatal(err)
	}
	var call workerSequenceCall
	select {
	case call = <-eng.calls:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	stopDone := make(chan error, 1)
	go func() {
		stopDone <- s.StopBotWithChildren(ctx, lead.ID, "")
	}()
	select {
	case <-eng.cancels:
		call.finish()
	case <-time.After(3 * time.Second):
		t.Fatal("StopBotWithChildren did not cancel active worker")
	}
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("StopBotWithChildren failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("StopBotWithChildren did not join stopped worker")
	}
	if s.Runtime.SessionActive(worker.SessionID) {
		t.Fatal("worker remained active after StopBotWithChildren")
	}

	// Disabled Delegation returns engine.ErrUnsupported on ConfigureBotAutoWake.
	if err := (&HubService{}).ConfigureBotAutoWake(ctx, lead.ID, true, 4); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported when Delegation is nil, got %v", err)
	}
}
