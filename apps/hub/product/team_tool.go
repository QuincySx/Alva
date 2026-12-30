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
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	strictjson "github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type TeamTool struct {
	Service             *HubService
	ProductID, NativeID string
	Guard               *security.Guard
	routesOnce          sync.Once
	routes              []hub.Target
}

// Route indices stay immutable for this actual Tool instance. A later connection
// edit must never change the account described by an already approved index.
func (t *TeamTool) configuredTargets() []hub.Target {
	t.routesOnce.Do(func() {
		if t.Service != nil {
			t.routes = t.Service.AvailableTargets()
		}
	})
	return t.routes
}

func (*TeamTool) Name() string { return "hub_team" }
func (*TeamTool) Description() string {
	return "Manage visible independent product Workers (not native subagents). digest returns all workers (up to 16) with latest task/pump status in one <8KiB response; wait blocks up to 20s (after_seq, timeout_ms) until digest advances. From digest or list, copy team.id into team_id and workers[].id into worker_id. Both are required for resume, stop, tasks and read. For read use the task sequence from tasks, not task_id alone. routes pages exact configured route identities with absolute target_index for add. create/add/enqueue/edit/cancel/resume/stop/lifecycle require approval. Enqueue persists only; Resume explicitly starts FIFO. No startup replay, automatic bypass, hidden credentials, implicit changed-file/test evidence or parent native-log grants."
}
func (*TeamTool) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"enum":["list","digest","wait","routes","create","add","tasks","read","enqueue","edit","cancel","resume","stop","active","hibernated","archived","end","send_message","messages"]},"team_id":{"type":"string","maxLength":128},"worker_id":{"type":"string","maxLength":128},"from_worker_id":{"type":"string","maxLength":128},"to_worker_id":{"type":"string","maxLength":128},"name":{"type":"string","maxLength":80},"target_index":{"type":"integer","minimum":0,"maximum":16387},"workspace":{"type":"string","maxLength":4096},"companion_id":{"type":"string","maxLength":128},"task_id":{"type":"string","maxLength":128},"scope":{"type":"string","maxLength":16384},"claims":{"type":"array","maxItems":16,"items":{"type":"object","properties":{"path":{"type":"string","maxLength":1024},"write":{"type":"boolean"}},"required":["path","write"],"additionalProperties":false}},"depends_on":{"type":"array","maxItems":16,"items":{"type":"string","maxLength":128}},"topic":{"type":"string","maxLength":120},"body":{"type":"string","maxLength":4096},"after":{"type":"integer","minimum":0},"after_seq":{"type":"integer","minimum":0},"timeout_ms":{"type":"integer","minimum":0,"maximum":20000},"sequence":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}},"required":["action"],"additionalProperties":false}`)
}

type teamArgs struct {
	Action       string              `json:"action"`
	TeamID       string              `json:"team_id"`
	WorkerID     string              `json:"worker_id"`
	FromWorkerID string              `json:"from_worker_id"`
	ToWorkerID   string              `json:"to_worker_id"`
	Name         string              `json:"name"`
	TargetIndex  int                 `json:"target_index"`
	Workspace    string              `json:"workspace"`
	CompanionID  string              `json:"companion_id"`
	TaskID       string              `json:"task_id"`
	Scope        string              `json:"scope"`
	Claims       []hub.ResourceClaim `json:"claims"`
	DependsOn    []string            `json:"depends_on"`
	Topic        string              `json:"topic"`
	Body         string              `json:"body"`
	After        uint64              `json:"after"`
	AfterSeq     uint64              `json:"after_seq"`
	TimeoutMS    *int                `json:"timeout_ms"`
	Sequence     uint64              `json:"sequence"`
	Offset       int                 `json:"offset"`
}

// An approval binds the exact tool arguments. Ask for a decision only once
// the model has identified its target. Ownership is still checked at use.
func (a teamArgs) validateTarget() error {
	switch a.Action {
	case "list", "digest", "wait", "routes", "create":
		return nil
	case "add", "end", "send_message", "messages":
		if strings.TrimSpace(a.TeamID) == "" {
			return errors.New("team_id is required: use team.id from digest or list")
		}
	case "tasks", "read", "enqueue", "edit", "cancel", "resume", "stop", "active", "hibernated", "archived":
		if strings.TrimSpace(a.TeamID) == "" || strings.TrimSpace(a.WorkerID) == "" {
			return errors.New("team_id and worker_id are required: copy team.id and the intended workers[].id from digest or list")
		}
		if (a.Action == "edit" || a.Action == "cancel") && strings.TrimSpace(a.TaskID) == "" {
			return errors.New("task_id is required: select the queued task from tasks")
		}
	default:
		return errors.New("unknown Team action")
	}
	return nil
}

func teamReadOnly(call wire.ToolCall) bool {
	var a teamArgs
	if json.Unmarshal(call.Arguments, &a) != nil {
		return false
	}
	return a.Action == "list" || a.Action == "digest" || a.Action == "wait" || a.Action == "routes" || a.Action == "tasks" || a.Action == "read" || a.Action == "messages"
}

// Only exact account/billing identity fields belong in this small index. Other
// Target metadata can be unbounded; the absolute index still selects the full
// immutable configured Target, which AddWorker rechecks against current routes.
type teamRouteIndex struct {
	TargetIndex   int    `json:"target_index"`
	EngineID      string `json:"engine_id"`
	ModelID       string `json:"model_id"`
	ProviderID    string `json:"provider_id"`
	AccountSource string `json:"account_source"`
	BillingRoute  string `json:"billing_route"`
}
type teamRoutePage struct {
	Routes  []teamRouteIndex `json:"configured_routes"`
	Start   int              `json:"route_start"`
	Next    int              `json:"next_index"`
	HasMore bool             `json:"has_more"`
	Total   int              `json:"total"`
}

func (t *TeamTool) routePage(after uint64) (teamRoutePage, error) {
	routes := t.configuredTargets()
	if after > uint64(len(routes)) {
		return teamRoutePage{}, errors.New("route index exceeds configured routes")
	}
	first := int(after)
	page := teamRoutePage{Routes: make([]teamRouteIndex, 0, 4), Start: first, Next: first, HasMore: first < len(routes), Total: len(routes)}
	for i := first; i < len(routes) && i < first+4; i++ {
		r := routes[i]
		page.Routes = append(page.Routes, teamRouteIndex{i, r.EngineID, r.ModelID, r.ProviderID, r.AccountSource, r.BillingRoute})
		page.Next, page.HasMore = i+1, i+1 < len(routes)
		encoded, err := json.Marshal(page)
		if err != nil {
			return teamRoutePage{}, err
		}
		if len(encoded) > 8<<10 {
			page.Routes = page.Routes[:len(page.Routes)-1]
			page.Next, page.HasMore = i, true
			if len(page.Routes) == 0 {
				return teamRoutePage{}, errors.New("configured route identity exceeds 8 KiB index budget")
			}
			break
		}
	}
	return page, nil
}
func (t *TeamTool) DescribeEffect(call wire.ToolCall) abi.Effect {
	if teamReadOnly(call) {
		return abi.Effect{Kind: abi.EffectRead, Description: "Read bounded Team/Worker task metadata for the claimed Lead only"}
	}
	description := "Mutate this Lead's durable Worker queues or actual execution; account/billing and full task arguments require consent"
	var a teamArgs
	if json.Unmarshal(call.Arguments, &a) == nil && a.Action == "add" && t.Service != nil {
		extra := ""
		if a.Workspace != "" {
			extra += " workspace=" + a.Workspace
		}
		if a.CompanionID != "" {
			extra += " companion=" + a.CompanionID
			description = fmt.Sprintf("Create a durable Worker seeded from Companion %s%s; separate permissions, no implicit autonomy", a.CompanionID, extra)
		} else if a.TargetIndex >= 0 && a.TargetIndex < len(t.configuredTargets()) {
			r := t.configuredTargets()[a.TargetIndex]
			description = fmt.Sprintf("Create a durable Worker: engine=%s model=%s provider=%s account=%s billing=%s%s; separate permissions, no implicit autonomy", r.EngineID, r.ModelID, r.ProviderID, r.AccountSource, r.BillingRoute, extra)
		}
	}
	return abi.Effect{Kind: abi.EffectUnknown, Description: description, Billable: true}
}
func (*TeamTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ConcurrentSafe: false, ExecutionMode: abi.Coordinator}
}
func (*TeamTool) IsReadOnly(call wire.ToolCall) bool { return teamReadOnly(call) }
func (t *TeamTool) Execute(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	if t == nil || t.Service == nil || t.Service.Teams == nil || t.Guard == nil || e.SessionID != t.NativeID || t.NativeID == "" || t.ProductID == "" || call.Name != t.Name() || e.ActualTool != t || call.ID == "" || e.CallID != call.ID {
		return wire.ToolResult{}, errors.New("Team execution binding denied")
	}
	detail, err := t.Service.Store.Detail(ctx, t.ProductID)
	if err != nil {
		return wire.ToolResult{}, err
	}
	owned := false
	for _, b := range detail.Branches {
		owned = owned || b.NativeSessionID == t.NativeID
	}
	if !owned {
		return wire.ToolResult{}, errors.New("native session is not this product's claimed branch")
	}
	if len(call.Arguments) > 24<<10 {
		return wire.ToolResult{}, errors.New("Team arguments exceed 24 KiB")
	}
	var a teamArgs
	if err = strictjson.ValidateObject(call.Arguments, &a); err != nil {
		return wire.ToolResult{}, err
	}
	if err = json.Unmarshal(call.Arguments, &a); err != nil {
		return wire.ToolResult{}, err
	}
	if err = a.validateTarget(); err != nil {
		// No approval was requested and no tool ran. Let the model supply
		// the missing fields without repeating any successful action.
		return wire.ToolResult{}, &abi.ToolFailedError{Reason: err.Error()}
	}
	if err = t.Guard.Authorize(ctx, e, call, t.DescribeEffect(call)); err != nil {
		return wire.ToolResult{}, err
	}
	store := t.Service.Teams.Store
	var payload any
	switch a.Action {
	case "list":
		team, e := store.TeamForLead(ctx, t.ProductID)
		if e != nil && !errors.Is(e, hub.ErrNotFound) {
			return wire.ToolResult{}, e
		}
		if a.After > uint64(len(team.Workers)) {
			return wire.ToolResult{}, errors.New("worker index exceeds bounded Team")
		}
		first := int(a.After)
		end := first + 4
		if end > len(team.Workers) {
			end = len(team.Workers)
		}
		payload = struct {
			Team       hub.TeamRun  `json:"team"`
			Workers    []hub.Worker `json:"workers"`
			Next       int          `json:"next_index"`
			HasMore    bool         `json:"has_more"`
			RouteCount int          `json:"configured_route_count"`
		}{team.Team, team.Workers[first:end], end, end < len(team.Workers), len(t.configuredTargets())}
	case "digest":
		payload, err = t.teamDigest(ctx, store)
	case "wait":
		timeoutMS := 15000
		if a.TimeoutMS != nil {
			timeoutMS = *a.TimeoutMS
		}
		if timeoutMS < 0 {
			timeoutMS = 0
		}
		if timeoutMS > 20000 {
			timeoutMS = 20000
		}
		payload, err = t.teamWait(ctx, store, a.AfterSeq, timeoutMS)
	case "routes":
		payload, err = t.routePage(a.After)

	case "create":
		payload, err = store.CreateTeam(ctx, t.ProductID)
	case "add":
		if a.CompanionID != "" {
			payload, err = t.Service.AddWorkerWithOptions(ctx, t.ProductID, a.TeamID, a.Name, WorkerAddOptions{
				Workspace:                 a.Workspace,
				CompanionID:               a.CompanionID,
				AccountAndBillingApproved: true,
			})
		} else {
			if a.TargetIndex < 0 || a.TargetIndex >= len(t.configuredTargets()) {
				return wire.ToolResult{}, errors.New("unknown configured route index")
			}
			payload, err = t.Service.AddWorkerWithOptions(ctx, t.ProductID, a.TeamID, a.Name, WorkerAddOptions{
				Target:                    t.configuredTargets()[a.TargetIndex],
				Workspace:                 a.Workspace,
				AccountAndBillingApproved: true,
			})
		}
	case "tasks":
		page, e := store.WorkerTasks(ctx, t.ProductID, a.TeamID, a.WorkerID, a.After, 8)
		err = e
		type index struct {
			ID               string         `json:"id"`
			Sequence         uint64         `json:"sequence"`
			Status           engine.Outcome `json:"status"`
			TurnID           string         `json:"turn_id"`
			Excerpt          string         `json:"excerpt"`
			HasOutcome       bool           `json:"has_outcome"`
			RequiredBranchID string         `json:"required_branch_id,omitempty"`
		}
		var entries []index
		for _, task := range page.Tasks {
			entries = append(entries, index{task.ID, task.Sequence, task.Status, task.TurnID, shortText(task.Scope, 160), task.Outcome != nil, task.RequiredBranchID})
		}
		payload = struct {
			Entries []index          `json:"entries"`
			Next    uint64           `json:"next"`
			HasMore bool             `json:"has_more"`
			Pump    WorkerPumpStatus `json:"pump"`
		}{entries, page.Next, page.HasMore, t.Service.Teams.Status(a.WorkerID)}
	case "read":
		if a.Sequence == 0 || a.Offset < 0 {
			return wire.ToolResult{}, &abi.ToolFailedError{Reason: "read requires a positive sequence from tasks and a nonnegative UTF-8 offset"}
		}
		page, e := store.WorkerTasks(ctx, t.ProductID, a.TeamID, a.WorkerID, a.Sequence-1, 1)
		if e != nil {
			return wire.ToolResult{}, e
		}
		if len(page.Tasks) != 1 || page.Tasks[0].Sequence != a.Sequence {
			return wire.ToolResult{}, errors.New("owned task not found")
		}
		data, e := json.Marshal(page.Tasks[0])
		if e != nil {
			return wire.ToolResult{}, e
		}
		if a.Offset > len(data) || (a.Offset < len(data) && !utf8.RuneStart(data[a.Offset])) {
			return wire.ToolResult{}, errors.New("offset is not a UTF-8 boundary")
		}
		end := a.Offset + 2048
		if end > len(data) {
			end = len(data)
		}
		for end > a.Offset && end < len(data) && !utf8.RuneStart(data[end]) {
			end--
		}
		payload = struct {
			Text       string `json:"text"`
			Next       int    `json:"next"`
			Total      int    `json:"total"`
			Processing string `json:"processing"`
		}{string(data[a.Offset:end]), end, len(data), "Selected committed product task byte range only; terminal outcome is actual, absent changed-file/verification claims are not success evidence."}
	case "enqueue":
		task, e := t.Service.EnqueueWorkerWithDepsAuthPin(ctx, t.ProductID, a.TeamID, a.WorkerID, a.Scope, a.Claims, a.DependsOn)
		err = e
		payload = map[string]any{"task_id": task.ID, "sequence": task.Sequence, "status": task.Status, "depends_on": task.DependsOn, "processing": "Queued only; call resume explicitly after consent. Do not resend on observation failure."}
	case "send_message":
		mb, ok := store.(hub.TeamMailboxStore)
		if !ok {
			return wire.ToolResult{}, errors.New("team peer mailbox unavailable")
		}
		from := a.FromWorkerID
		if from == "" {
			from = a.WorkerID
		}
		msg, e := mb.PostTeamMessage(ctx, t.ProductID, a.TeamID, from, a.ToWorkerID, a.Topic, a.Body)
		err = e
		payload = msg
	case "messages":
		mb, ok := store.(hub.TeamMailboxStore)
		if !ok {
			return wire.ToolResult{}, errors.New("team peer mailbox unavailable")
		}
		msgs, e := mb.TeamMessages(ctx, t.ProductID, a.TeamID, a.ToWorkerID, a.After, 32)
		err = e
		payload = map[string]any{"messages": msgs}
	case "edit":
		err = store.EditQueuedTask(ctx, t.ProductID, a.TeamID, a.WorkerID, a.TaskID, a.Scope, a.Claims)
	case "cancel":
		err = store.CancelQueuedTask(ctx, t.ProductID, a.TeamID, a.WorkerID, a.TaskID)
	case "resume":
		err = t.Service.Teams.Resume(ctx, t.ProductID, a.TeamID, a.WorkerID)
	case "stop":
		err = t.Service.Teams.Stop(ctx, t.ProductID, a.TeamID, a.WorkerID)
	case "active", "hibernated", "archived":
		err = store.SetWorkerLifecycle(ctx, t.ProductID, a.TeamID, a.WorkerID, hub.WorkerLifecycle(a.Action))
	case "end":
		err = store.EndTeam(ctx, t.ProductID, a.TeamID)
	default:
		return wire.ToolResult{}, errors.New("unknown Team action")
	}
	if err != nil {
		return wire.ToolResult{}, err
	}
	if payload == nil {
		payload = map[string]string{"processing": "Action admitted; observe actual durable task/Turn outcome. No fabricated completion."}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return wire.ToolResult{}, err
	}
	if len(encoded) > 8<<10 {
		return wire.ToolResult{}, errors.New("Team result exceeds 8 KiB index budget; narrow the request")
	}
	return wire.ToolResult{CallID: call.ID, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(encoded)}}}, nil
}

type teamDigestWorker struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	SessionID     string         `json:"session_id"`
	Lifecycle     string         `json:"lifecycle"`
	WorkspaceBase string         `json:"workspace_base,omitempty"`
	Route         string         `json:"route,omitempty"`
	TaskSeq       uint64         `json:"task_seq,omitempty"`
	TaskStatus    engine.Outcome `json:"task_status,omitempty"`
	WaitState     string         `json:"wait_state,omitempty"`
	PumpActive    bool           `json:"pump_active,omitempty"`
	Snippet       string         `json:"snippet,omitempty"`
	Error         string         `json:"error,omitempty"`
}

type teamDigestPayload struct {
	Team      hub.TeamRun        `json:"team"`
	LatestSeq uint64             `json:"latest_seq"`
	Workers   []teamDigestWorker `json:"workers"`
}

func (t *TeamTool) latestWorkerTask(ctx context.Context, store hub.TeamStore, teamID, workerID string) (hub.WorkerTask, bool) {
	hint := t.Service.Teams.workerSeqHint(workerID)
	var after uint64
	if hint > 0 {
		after = hint - 1
	}
	var latest hub.WorkerTask
	found := false
	for range 16 {
		page, err := store.WorkerTasks(ctx, t.ProductID, teamID, workerID, after, 32)
		if err != nil {
			return latest, found
		}
		if len(page.Tasks) > 0 {
			latest = page.Tasks[len(page.Tasks)-1]
			found = true
			t.Service.Teams.setWorkerSeqHint(workerID, latest.Sequence)
		}
		if !page.HasMore || page.Next <= after {
			break
		}
		after = page.Next
	}
	return latest, found
}

func (t *TeamTool) teamDigest(ctx context.Context, store hub.TeamStore) (teamDigestPayload, error) {
	team, err := store.TeamForLead(ctx, t.ProductID)
	if err != nil && !errors.Is(err, hub.ErrNotFound) {
		return teamDigestPayload{}, err
	}
	workers := make([]teamDigestWorker, 0, len(team.Workers))
	var fp strings.Builder
	fp.WriteString(team.Team.ID)
	fp.WriteByte('|')
	fp.WriteString(team.Team.Status)
	for _, w := range team.Workers {
		if len(workers) >= 16 {
			break
		}
		dw := teamDigestWorker{
			ID:        w.ID,
			Name:      shortText(w.Name, 48),
			SessionID: w.SessionID,
			Lifecycle: string(w.Lifecycle),
		}
		if w.Worktree != nil && w.Worktree.Binding.Path != "" {
			dw.WorkspaceBase = filepath.Base(w.Worktree.Binding.Path)
		}
		if w.SessionID != "" {
			if wd, dErr := t.Service.Store.Detail(ctx, w.SessionID); dErr == nil {
				if dw.WorkspaceBase == "" && wd.Session.Workspace != "" {
					dw.WorkspaceBase = filepath.Base(wd.Session.Workspace)
				}
				if b, bErr := ActiveBranch(wd); bErr == nil {
					dw.Route = b.Target.EngineID + "/" + b.Target.ModelID
				}
			}
		}
		pump := t.Service.Teams.Status(w.ID)
		dw.PumpActive = pump.Active
		if pump.Error != "" {
			dw.Error = shortText(pump.Error, 160)
		}
		if latest, ok := t.latestWorkerTask(ctx, store, team.Team.ID, w.ID); ok {
			dw.TaskSeq = latest.Sequence
			dw.TaskStatus = latest.Status
			if latest.Status == "waiting" {
				dw.WaitState = "waiting"
			}
			if latest.Outcome != nil && latest.Outcome.Summary != "" {
				dw.Snippet = shortText(latest.Outcome.Summary, 160)
			} else if latest.Scope != "" {
				dw.Snippet = shortText(latest.Scope, 120)
			}
		}
		fmt.Fprintf(&fp, ";%s|%s|%d|%s|%t|%s|%s", dw.ID, dw.Lifecycle, dw.TaskSeq, dw.TaskStatus, dw.PumpActive, dw.WaitState, dw.Error)
		workers = append(workers, dw)
	}
	seq := t.Service.Teams.ObserveDigest(team.Team.ID, fp.String())
	out := teamDigestPayload{Team: team.Team, LatestSeq: seq, Workers: workers}
	// Guarantee the batch digest always fits strictly within the 8 KiB tool budget.
	if encoded, err := json.Marshal(out); err == nil && len(encoded) > 8<<10 {
		for i := range out.Workers {
			out.Workers[i].Snippet = shortText(out.Workers[i].Snippet, 48)
			out.Workers[i].Error = shortText(out.Workers[i].Error, 64)
		}
	}
	if encoded, err := json.Marshal(out); err == nil && len(encoded) > 8<<10 {
		for i := range out.Workers {
			out.Workers[i].Snippet = ""
			out.Workers[i].Error = ""
		}
	}
	return out, nil
}

func (t *TeamTool) teamWait(ctx context.Context, store hub.TeamStore, afterSeq uint64, timeoutMS int) (map[string]any, error) {
	digest, err := t.teamDigest(ctx, store)
	if err != nil {
		return nil, err
	}
	if digest.LatestSeq > afterSeq {
		return map[string]any{"status": "changed", "latest_seq": digest.LatestSeq, "digest": digest}, nil
	}
	if timeoutMS == 0 {
		return map[string]any{"status": "timeout", "latest_seq": digest.LatestSeq, "digest": digest}, nil
	}
	deadline := time.NewTimer(time.Duration(timeoutMS) * time.Millisecond)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			d, dErr := t.teamDigest(ctx, store)
			if dErr != nil {
				return nil, dErr
			}
			status := "timeout"
			if d.LatestSeq > afterSeq {
				status = "changed"
			}
			return map[string]any{"status": status, "latest_seq": d.LatestSeq, "digest": d}, nil
		case <-ticker.C:
			d, dErr := t.teamDigest(ctx, store)
			if dErr != nil {
				return nil, dErr
			}
			if d.LatestSeq > afterSeq {
				return map[string]any{"status": "changed", "latest_seq": d.LatestSeq, "digest": d}, nil
			}
		}
	}
}

func shortText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = text[:limit]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text + " [excerpt]"
}

type TeamPlugin struct{ Tool *TeamTool }

func (TeamPlugin) Name() string { return "hub-team" }
func (p TeamPlugin) Register(_ context.Context, r *core.Registrar) error {
	if p.Tool == nil {
		return errors.New("bound product Team tool required")
	}
	if err := r.Tool(p.Tool); err != nil {
		return err
	}
	return r.SystemPrompt("hub_team coordinates visible independent Hub Worker sessions, never native SDK children. digest returns all workers (up to 16) with latest task/pump status in one <8KiB response; wait blocks up to 20s (after_seq, timeout_ms) until digest advances. list pages the roster; routes pages configured account/billing identities and absolute target_index for add. Route indices remain fixed for this Tool instance; changed connections may invalidate them. Read only selected task ranges. Creating/queuing does not start workers; explicit resume owns FIFO execution. Actual terminal status is separate from changed-file/test evidence, which may be unreported. No automatic bypass or inheritance of parent logs.")
}
