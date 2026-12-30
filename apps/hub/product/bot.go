package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// Per-HubService scheduler attachment table (keyed by *HubService and cleared on
// Application.Close via SetScheduler(nil), avoiding edits to service.go).
var (
	serviceSchedulersMu sync.RWMutex
	serviceSchedulers   = map[*HubService]*AdmissionScheduler{}
)

// SetScheduler attaches (or clears when nil) the AdmissionScheduler observed by
// HubService.SchedulerSnapshot and HubService.BotOverview.
func (s *HubService) SetScheduler(scheduler *AdmissionScheduler) {
	if s == nil {
		return
	}
	serviceSchedulersMu.Lock()
	defer serviceSchedulersMu.Unlock()
	if scheduler == nil {
		delete(serviceSchedulers, s)
		return
	}
	serviceSchedulers[s] = scheduler
}

func (s *HubService) scheduler() *AdmissionScheduler {
	if s == nil {
		return nil
	}
	serviceSchedulersMu.RLock()
	defer serviceSchedulersMu.RUnlock()
	return serviceSchedulers[s]
}

// SchedulerSnapshot returns a detached snapshot of the attached
// AdmissionScheduler, or the zero SchedulerSnapshot when none is wired.
func (s *HubService) SchedulerSnapshot(_ context.Context) SchedulerSnapshot {
	if sched := s.scheduler(); sched != nil {
		return sched.Snapshot()
	}
	return SchedulerSnapshot{}
}

// BotAutoWakeConfig describes opt-in Lead auto-wake settings.
type BotAutoWakeConfig struct {
	Enabled  bool `json:"enabled"`
	MaxWakes int  `json:"max_wakes"`
}

// BotCompanionSummary is a compact roster entry for an enabled CompanionProfile
// that a Bot Lead can delegate to.
type BotCompanionSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	RoleSummary string `json:"role_summary,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	EngineID    string `json:"engine_id,omitempty"`
	ModelID     string `json:"model_id,omitempty"`
}

// BotWorkerItem is one bounded Worker row shown in the Alva Bot control center.
type BotWorkerItem struct {
	ID               string                `json:"id"`
	Name             string                `json:"name"`
	SessionID        string                `json:"session_id"`
	Lifecycle        hub.WorkerLifecycle   `json:"lifecycle"`
	EngineID         string                `json:"engine_id,omitempty"`
	ModelID          string                `json:"model_id,omitempty"`
	Route            string                `json:"route,omitempty"`
	Workspace        string                `json:"workspace,omitempty"`
	WorkspaceBase    string                `json:"workspace_base,omitempty"`
	TaskID           string                `json:"task_id,omitempty"`
	TaskSeq          uint64                `json:"task_seq,omitempty"`
	Supervise        bool                  `json:"supervise,omitempty"`
	SupervisorTaskID string                `json:"supervisor_task_id,omitempty"`
	TaskStatus       engine.Outcome        `json:"task_status,omitempty"`
	WaitState        string                `json:"wait_state,omitempty"`
	BlockedOn        hub.WorkerBlockReason `json:"blocked_on,omitempty"`
	PumpActive       bool                  `json:"pump_active,omitempty"`
	Snippet          string                `json:"snippet,omitempty"`
	Error            string                `json:"error,omitempty"`
}

// BotOverviewSnapshot is the single bounded control-center view for Alva Bot:
// Lead state, child Workers, aggregated Worker approvals/questions/waits,
// auto-wake policy, AdmissionScheduler utilization, enabled Companions, and
// available model/engine routes.
type BotOverviewSnapshot struct {
	LeadSessionID       string                     `json:"lead_session_id,omitempty"`
	LeadTitle           string                     `json:"lead_title,omitempty"`
	LeadWorkspace       string                     `json:"lead_workspace,omitempty"`
	LeadStatus          engine.Outcome             `json:"lead_status,omitempty"`
	LeadExecutionID     string                     `json:"lead_execution_id,omitempty"`
	LeadActive          bool                       `json:"lead_active,omitempty"`
	LeadTarget          hub.Target                 `json:"lead_target,omitempty"`
	TeamID              string                     `json:"team_id,omitempty"`
	MessageSeq          uint64                     `json:"message_seq,omitempty"`
	Workers             []BotWorkerItem            `json:"workers,omitempty"`
	PendingInteractions []WorkerPendingInteraction `json:"pending_interactions,omitempty"`
	AutoWake            AutoWakeState              `json:"auto_wake"`
	Scheduler           SchedulerSnapshot          `json:"scheduler"`
	Companions          []BotCompanionSummary      `json:"companions,omitempty"`
	Routes              []hub.Target               `json:"routes,omitempty"`
}

// BotOverview returns one bounded snapshot of Alva Bot coordinator state
// without reading full session histories.
func (s *HubService) BotOverview(ctx context.Context, leadSessionID string) (BotOverviewSnapshot, error) {
	if s == nil {
		return BotOverviewSnapshot{}, errors.New("hub service unavailable")
	}
	snap := BotOverviewSnapshot{
		Scheduler: s.SchedulerSnapshot(ctx),
		Routes:    s.AvailableTargets(),
	}
	if s.Companions != nil {
		profiles, err := s.Companions.List(ctx, hub.LocalCompanionOwner)
		if err != nil {
			return BotOverviewSnapshot{}, err
		}
		for _, p := range profiles {
			if p.Deleted || !p.Enabled {
				continue
			}
			snap.Companions = append(snap.Companions, BotCompanionSummary{
				ID:          p.ID,
				Name:        p.Name,
				RoleSummary: shortText(strings.TrimSpace(p.Role), 96),
				Workspace:   p.Workspace,
				EngineID:    p.Target.EngineID,
				ModelID:     p.Target.ModelID,
			})
		}
	}

	leadID := strings.TrimSpace(leadSessionID)
	if leadID == "" {
		return snap, nil
	}
	detail, err := s.Store.Detail(ctx, leadID)
	if err != nil {
		return BotOverviewSnapshot{}, err
	}
	snap.LeadSessionID = detail.Session.ID
	snap.LeadTitle = detail.Session.Title
	snap.LeadWorkspace = detail.Session.Workspace
	snap.LeadStatus = detail.Session.Status
	if branch, bErr := ActiveBranch(detail); bErr == nil {
		snap.LeadTarget = branch.Target
	}
	if s.Runtime != nil {
		snap.LeadExecutionID, snap.LeadActive = s.Runtime.ActiveExecution(leadID)
	}
	if s.Delegation != nil {
		snap.AutoWake = s.Delegation.State(leadID)
	}
	if s.Teams != nil && s.Teams.Store != nil {
		team, tErr := s.leadChannel(ctx, leadID)
		if tErr != nil && !errors.Is(tErr, hub.ErrNotFound) {
			return BotOverviewSnapshot{}, tErr
		}
		if tErr == nil {
			snap.TeamID, snap.MessageSeq = team.Team.ID, team.MessageSeq
			snap.Workers = make([]BotWorkerItem, 0, len(team.Members))
			for _, w := range team.Members {
				item := BotWorkerItem{
					ID: w.ID, Name: w.Name, SessionID: w.SessionID, Lifecycle: w.Lifecycle,
					Workspace: w.Workspace, EngineID: w.EngineID, ModelID: w.ModelID,
					TaskID: w.TaskID, TaskSeq: w.TaskSeq, TaskStatus: w.TaskStatus,
					Supervise: w.Supervise, SupervisorTaskID: w.SupervisorTaskID,
					Snippet: shortText(w.Summary, 120),
				}
				if w.Workspace != "" {
					item.WorkspaceBase = filepath.Base(w.Workspace)
				}
				if w.EngineID != "" {
					item.Route = w.EngineID + "/" + w.ModelID
				}
				if w.Status == engine.Waiting || w.TaskStatus == engine.Waiting {
					item.WaitState = "waiting"
				} else {
					item.WaitState, _ = s.leadWorkerCheck(team, w)
				}
				pump := s.Teams.Status(w.ID)
				item.BlockedOn = pump.BlockedOn
				item.PumpActive = pump.Active
				item.Error = shortText(pump.Error, 120)
				if item.Error == "" && w.TaskStatus == engine.Failed {
					item.Error = item.Snippet
				}
				if item.Snippet == "" {
					item.Snippet = shortText(w.Scope, 120)
				}
				snap.Workers = append(snap.Workers, item)
			}
		}
		pending, pErr := s.channelPendingInteractions(ctx, team)
		if pErr != nil {
			return BotOverviewSnapshot{}, pErr
		}
		snap.PendingInteractions = pending
	}
	return snap, nil
}

// ConfigureBotAutoWake sets the opt-in Lead auto-wake policy for leadSessionID.
func (s *HubService) ConfigureBotAutoWake(ctx context.Context, leadSessionID string, enabled bool, maxWakes int) error {
	return s.ConfigureBotWakePolicy(ctx, leadSessionID, AutoWakePolicy{Enabled: enabled, MaxWakes: maxWakes})
}

// ConfigureBotWakePolicy changes which events can start an automatic turn.
func (s *HubService) ConfigureBotWakePolicy(ctx context.Context, leadSessionID string, policy AutoWakePolicy) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.Delegation == nil {
		return engine.ErrUnsupported
	}
	leadID := strings.TrimSpace(leadSessionID)
	if leadID == "" {
		return errors.New("lead session id is required")
	}
	s.Delegation.ConfigureAutoWake(leadID, policy)
	return nil
}

// StopBotWithChildren cancels the Lead Turn (if active) and every child Worker
// led by leadSessionID and joins all cancellations cleanly.
func (s *HubService) StopBotWithChildren(ctx context.Context, leadSessionID, executionID string) error {
	if s == nil || s.Turns == nil {
		return engine.ErrUnsupported
	}
	return s.Turns.StopWithChildren(ctx, leadSessionID, executionID)
}

type botReportMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type botReportCheck struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

type botReportArtifact struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	Title     string            `json:"title"`
	Summary   string            `json:"summary,omitempty"`
	UpdatedAt string            `json:"updated_at,omitempty"`
	Metrics   []botReportMetric `json:"metrics,omitempty"`
	Checks    []botReportCheck  `json:"checks,omitempty"`
}

// FormatBotReportArtifactJSON encodes overview as a valid .alva-deck/ "report"
// artifact JSON document (id="alva-bot-status") using pure stdlib JSON so
// apps/hub/product never imports apps/artideck.
func FormatBotReportArtifactJSON(overview BotOverviewSnapshot) ([]byte, error) {
	maxGlobal := overview.Scheduler.Caps.MaxGlobal
	if maxGlobal <= 0 {
		maxGlobal = DefaultSchedulerMaxGlobal
	}
	pendingCount := len(overview.PendingInteractions)
	coolingCount := len(overview.Scheduler.CoolingKeys)
	pendingTone := "success"
	if pendingCount > 0 {
		pendingTone = "warn"
	}
	coolingTone := "success"
	if coolingCount > 0 {
		coolingTone = "warn"
	}

	checks := make([]botReportCheck, 0, len(overview.Workers))
	seenCheckIDs := make(map[string]int, len(overview.Workers))
	for i, w := range overview.Workers {
		status := "pass"
		switch {
		case w.TaskStatus == engine.Failed || w.Error != "":
			status = "fail"
		case w.WaitState != "" || w.TaskStatus == engine.Waiting || w.TaskStatus == hub.Running || w.TaskStatus == hub.TaskQueued || w.PumpActive:
			status = "warn"
		}
		parts := []string{}
		if w.Route != "" {
			parts = append(parts, w.Route)
		}
		if w.WorkspaceBase != "" {
			parts = append(parts, w.WorkspaceBase)
		}
		if w.TaskStatus != "" {
			parts = append(parts, string(w.TaskStatus))
		} else if w.Lifecycle != "" {
			parts = append(parts, string(w.Lifecycle))
		}
		evidence := w.Snippet
		if w.Error != "" {
			evidence = w.Error
		}
		checkID := strings.TrimSpace(w.ID)
		if checkID == "" {
			checkID = fmt.Sprintf("worker-%d", i+1)
		}
		if n := seenCheckIDs[checkID]; n > 0 {
			seenCheckIDs[checkID] = n + 1
			checkID = fmt.Sprintf("%s-%d", checkID, n+1)
		} else {
			seenCheckIDs[checkID] = 1
		}
		checkName := strings.TrimSpace(w.Name)
		if checkName == "" {
			checkName = checkID
		}
		checks = append(checks, botReportCheck{
			ID:       checkID,
			Name:     checkName,
			Status:   status,
			Detail:   strings.Join(parts, " · "),
			Evidence: evidence,
		})
	}

	summary := fmt.Sprintf("Lead %s · %d Workers · %d 待处理 · 活跃 %d/%d",
		statusLabelForReport(overview.LeadStatus, overview.LeadActive),
		len(overview.Workers),
		pendingCount,
		overview.Scheduler.ActiveGlobal,
		maxGlobal,
	)

	doc := botReportArtifact{
		ID:        "alva-bot-status",
		Kind:      "report",
		Title:     "Alva Bot 协作进度",
		Summary:   summary,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Metrics: []botReportMetric{
			{Label: "活跃槽位", Value: fmt.Sprintf("%d/%d", overview.Scheduler.ActiveGlobal, maxGlobal)},
			{Label: "协作执行", Value: fmt.Sprintf("%d", len(overview.Workers))},
			{Label: "待处理审批", Value: fmt.Sprintf("%d", pendingCount), Tone: pendingTone},
			{Label: "429 冷却", Value: fmt.Sprintf("%d", coolingCount), Tone: coolingTone},
		},
		Checks: checks,
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func statusLabelForReport(status engine.Outcome, active bool) string {
	if active || status == hub.Running {
		return "运行中"
	}
	if status == engine.Waiting {
		return "等待确认"
	}
	if status == engine.Failed {
		return "失败"
	}
	if status == engine.Succeeded {
		return "已完成"
	}
	return "空闲"
}
