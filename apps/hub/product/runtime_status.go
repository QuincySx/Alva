// INPUT: context, errors, sort, strconv, strings, time, the Hub Runtime's cross-session owner list, per-session details/interactions/queue/sub-agents, the application shell owner, local engines, application MCP settings with their in-memory checks, the message index, savepoints, connection tests and the developer job
// OUTPUT: RuntimeSnapshot (bounded turns, sub-agents, shell jobs, engines, MCP servers and background work, with per-section read failures), RuntimeCount, RuntimeAction routed to the existing owners' stops and RuntimeTarget navigation, ErrRuntimeAction and ErrRuntimeItemGone
// POS: [L7 Hub product] The 运行状态 read model: observing never starts, keeps or stops anything; Stop goes to the owner that already holds the work and returns after its real cleanup
package product

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
)

// RuntimeSection names one section of the 运行状态 view.
type RuntimeSection string

const (
	RuntimeSectionTurns      RuntimeSection = "turns"
	RuntimeSectionSubagents  RuntimeSection = "subagents"
	RuntimeSectionShellJobs  RuntimeSection = "shell_jobs"
	RuntimeSectionEngines    RuntimeSection = "engines"
	RuntimeSectionMCP        RuntimeSection = "mcp"
	RuntimeSectionBackground RuntimeSection = "background"
)

// Row kinds and actions RuntimeAction routes. A row offers only the actions
// its owner really has: there is no restart anywhere.
const (
	RuntimeKindTurn         = "turn"
	RuntimeKindSubagent     = "subagent"
	RuntimeKindShellJob     = "shell_job"
	RuntimeKindEngine       = "engine"
	RuntimeKindMCP          = "mcp"
	RuntimeKindMessageIndex = "message_index"
	RuntimeKindSavepoints   = "savepoints"
	RuntimeKindCatalog      = "catalog"
	RuntimeKindDeveloper    = "developer"

	RuntimeActionStop     = "stop"
	RuntimeActionOpen     = "open"
	RuntimeActionSettings = "settings"
	RuntimeActionDisable  = "disable"
)

// ErrRuntimeAction refuses an action a row does not have.
var ErrRuntimeAction = errors.New("this item has no such action")

// ErrRuntimeItemGone reports a stop for work that already ended or was
// replaced by another owner: nothing was stopped and the view refreshes.
var ErrRuntimeItemGone = errors.New("this item is no longer running")

// Bounds of one snapshot. Sessions are already bounded by the Runtime's 64
// admitted runs and children by engine.MaxChildRuns per owner.
const (
	runtimeShellJobs      = 32 // running jobs first
	runtimeEndedShellJobs = 8  // then the newest ended ones
	runtimeWaitingBytes   = 160
)

// RuntimeTurnState is what a running Turn waits on, if anything.
type RuntimeTurnState string

const (
	RuntimeTurnWorking  RuntimeTurnState = "working"
	RuntimeTurnApproval RuntimeTurnState = "approval" // a permission request waits for the user
	RuntimeTurnQuestion RuntimeTurnState = "question" // a question waits for the user
)

// RuntimeTurn is one session's running execution owner.
type RuntimeTurn struct {
	// ID is the session; RuntimeAction(turn, ID, stop, ExecutionID) stops
	// exactly this owner. ExecutionID is empty while admission is not
	// committed yet, and such a row cannot be stopped from here.
	ID, ExecutionID  string
	Title, Workspace string
	// EngineID serves the current attempt; EngineName is its display name.
	// External engines run their own process per Turn.
	EngineID, EngineName, ModelID string
	External                      bool
	// StartedAt is the running Turn's creation, zero when unknown.
	StartedAt time.Time
	State     RuntimeTurnState
	// Waiting is the first pending request's short text.
	Waiting string
	// Queued counts the conversation's queued inputs; Subagents the owner's
	// sub-agents that have not ended.
	Queued, Subagents int
}

// RuntimeSubagent is one running Turn's sub-agent that has not ended.
type RuntimeSubagent struct {
	// ID is "<session>/<child native session>"; RuntimeAction(subagent, ID,
	// stop, ExecutionID) stops only this child of that owner.
	ID, SessionID, ExecutionID, ParentTitle string
	Row                                     Subagent
}

// RuntimeShellJob is one background shell job the application owner holds.
type RuntimeShellJob struct {
	// ID is "<session>/<branch>/<job>"; CallID is the tool call that
	// started it. The command line is not part of the owner's status.
	ID, SessionID, BranchID, JobID, CallID string
	SessionTitle                           string
	State                                  agentabi.TaskStatus
	Running                                bool
	ExitCode                               *int
	StartedAt, EndedAt                     time.Time
	Frames                                 int
}

// RuntimeEngine is one enabled local engine. Its processes start and end
// with each Turn; Running counts the owners whose current attempt uses it.
type RuntimeEngine struct {
	Vendor, Name, State, Problem string
	// Version and Command are the saved executable, empty for engines
	// configured by startup options.
	Version, Command string
	Running          int
	// Revision is the local-engine settings revision Disable names.
	Revision uint64
}

// RuntimeMCPServer is one application-level MCP server. Whether it runs now
// is unknown: it starts inside a Turn and stops at its end.
type RuntimeMCPServer struct {
	ID, Name        string
	Remote, Enabled bool
	// Probe is the newest explicit check in this run, nil when none.
	Probe *MCPProbe
}

// RuntimeCatalogTest is the newest saved connection test.
type RuntimeCatalogTest struct {
	ConnectionID, Name string
	OK                 bool
	LatencyMS          int64
	Problem            string
	At                 time.Time
}

// RuntimeBackground is application-level background work: observed only.
type RuntimeBackground struct {
	// IndexAvailable reports the message index owner; Index its committed
	// progress and IndexProblem the error that paused it.
	IndexAvailable bool
	Index          hub.MessageIndexProgress
	IndexProblem   string
	// Savepoints is the savepoint switch (TurnChangesOn/Off/Startup/
	// Unsupported), "" without the owner.
	Savepoints string
	// CatalogAvailable reports the connections owner; Catalog its newest test.
	CatalogAvailable bool
	Catalog          *RuntimeCatalogTest
	// Developer is the developer job while it runs, nil otherwise.
	Developer *developer.Snapshot
}

// RuntimeSnapshot is one bounded observation of what Alva runs now.
type RuntimeSnapshot struct {
	TakenAt    time.Time
	Turns      []RuntimeTurn
	Subagents  []RuntimeSubagent
	ShellJobs  []RuntimeShellJob
	Engines    []RuntimeEngine
	MCP        []RuntimeMCPServer
	Background RuntimeBackground
	// Partial holds the first read failure per section: such a section shows
	// the failure, never an empty state.
	Partial map[RuntimeSection]string
}

// Count is the indicator's number: running Turns plus running shell jobs.
// Sub-agents and engine processes belong to their Turn and are not counted.
func (s RuntimeSnapshot) Count() int {
	n := len(s.Turns)
	for _, job := range s.ShellJobs {
		if job.Running {
			n++
		}
	}
	return n
}

// RuntimeTarget is where an open/settings action navigates: a conversation
// (optionally one sub-agent or the call that started a shell job) or a
// settings category ("models", "plugins", "data", "developer").
type RuntimeTarget struct {
	SessionID, ChildSessionID, CallID, Settings string
}

func shellJobRunning(status agentabi.TaskStatus) bool {
	return status == agentabi.TaskPending || status == agentabi.TaskRunning
}

// RuntimeCount reads the indicator's number from memory only: execution
// owners plus the application shell owner's running jobs. It reads no
// storage and is cheap enough for the existing observation cadence.
func (s *HubService) RuntimeCount() int {
	n := 0
	if s.Runtime != nil {
		n += len(s.Runtime.ActiveExecutions())
	}
	if s.Shells != nil {
		for _, owned := range s.Shells.Owned() {
			for _, job := range s.Shells.List(owned.Owner, owned.Native) {
				if shellJobRunning(job.Status.Task.Status) {
					n++
				}
			}
		}
	}
	return n
}

// RuntimeSnapshot composes the 运行状态 view from the owners that already
// hold each fact. A failed source is recorded in Partial and the rest is
// still returned; only a cancelled context fails the whole read.
func (s *HubService) RuntimeSnapshot(ctx context.Context) (RuntimeSnapshot, error) {
	snapshot := RuntimeSnapshot{TakenAt: time.Now(), Partial: map[RuntimeSection]string{}}
	fail := func(section RuntimeSection, err error) {
		if _, ok := snapshot.Partial[section]; !ok {
			snapshot.Partial[section] = err.Error()
		}
	}
	var running []hub.ExecutionView
	if s.Runtime != nil {
		running = s.Runtime.ActiveExecutions()
	}
	engines := map[string]int{}
	for _, run := range running {
		if err := ctx.Err(); err != nil {
			return RuntimeSnapshot{}, err
		}
		turn, children, err := s.runtimeTurn(ctx, run, fail)
		if err != nil {
			fail(RuntimeSectionTurns, err)
			continue
		}
		if turn.EngineID != "" {
			engines[turn.EngineID]++
		}
		snapshot.Turns = append(snapshot.Turns, turn)
		snapshot.Subagents = append(snapshot.Subagents, children...)
	}
	sort.SliceStable(snapshot.Turns, func(i, j int) bool { return snapshot.Turns[i].StartedAt.Before(snapshot.Turns[j].StartedAt) })
	if err := s.runtimeShellJobs(ctx, &snapshot, fail); err != nil {
		return RuntimeSnapshot{}, err
	}
	s.runtimeEngines(&snapshot, engines)
	if s.Settings != nil {
		view, err := s.Settings.Load(ctx, SettingsScope{App: true})
		if err != nil {
			fail(RuntimeSectionMCP, err)
		}
		for _, server := range view.Capabilities.MCP {
			row := RuntimeMCPServer{ID: server.ID, Name: server.Name, Remote: server.Remote(), Enabled: server.Enabled}
			if probe, ok := s.Settings.latestApplicationProbe(server.ID); ok {
				row.Probe = &probe
			}
			snapshot.MCP = append(snapshot.MCP, row)
		}
	}
	s.runtimeBackground(&snapshot.Background)
	if err := ctx.Err(); err != nil {
		return RuntimeSnapshot{}, err
	}
	return snapshot, nil
}

func (s *HubService) runtimeTurn(ctx context.Context, run hub.ExecutionView, fail func(RuntimeSection, error)) (RuntimeTurn, []RuntimeSubagent, error) {
	detail, err := s.Store.Detail(ctx, run.SessionID)
	if err != nil {
		return RuntimeTurn{}, nil, err
	}
	turn := RuntimeTurn{ID: run.SessionID, ExecutionID: run.ExecutionID, Title: detail.Session.Title, Workspace: detail.Session.Workspace, EngineID: run.EngineID, State: RuntimeTurnWorking}
	for _, branch := range detail.Branches {
		if branch.ID != detail.Session.ActiveBranchID {
			continue
		}
		if turn.EngineID == "" {
			turn.EngineID = branch.Target.EngineID
		}
		if branch.Target.EngineID == turn.EngineID && branch.Target.ModelID != "engine-default" {
			turn.ModelID = branch.Target.ModelID
		}
	}
	turn.EngineName, turn.External = runtimeEngineName(turn.EngineID)
	if latest, err := s.Store.LatestTurn(ctx, run.SessionID); err == nil && latest.Status == hub.Running && latest.CreatedAt > 0 {
		turn.StartedAt = time.UnixMilli(latest.CreatedAt)
	} else if err != nil && !errors.Is(err, hub.ErrNotFound) {
		fail(RuntimeSectionTurns, err)
	}
	pending, err := s.PendingInteractions(ctx, run.SessionID)
	if err != nil {
		fail(RuntimeSectionTurns, err)
	}
	for _, item := range pending {
		if item.View.State != InteractionWaiting {
			continue
		}
		if item.View.Kind == InteractionKindQuestion {
			turn.State, turn.Waiting = RuntimeTurnQuestion, runtimeQuestionText(item.View)
		} else {
			turn.State, turn.Waiting = RuntimeTurnApproval, runtimeApprovalText(item.View)
		}
		break
	}
	if s.Turns != nil {
		queued, err := s.Turns.Queued(ctx, run.SessionID)
		if err != nil {
			fail(RuntimeSectionTurns, err)
		}
		turn.Queued = len(queued)
	}
	var children []RuntimeSubagent
	if s.Turns != nil {
		live, err := s.Turns.Subagents(ctx, run.SessionID)
		if err != nil {
			fail(RuntimeSectionSubagents, err)
		}
		// The owner's own children are the rows; no history is read.
		for _, row := range ProjectSubagents(nil, live, pending).Runs {
			if row.State != SubagentRunning && row.State != SubagentWaiting || row.ChildSessionID == "" {
				continue
			}
			children = append(children, RuntimeSubagent{ID: run.SessionID + "/" + row.ChildSessionID, SessionID: run.SessionID, ExecutionID: live.ExecutionID, ParentTitle: turn.Title, Row: row})
		}
		// Rows keep their place across reads: by start, then by the call.
		sort.SliceStable(children, func(i, j int) bool {
			a, b := children[i].Row, children[j].Row
			if !a.StartedAt.Equal(b.StartedAt) {
				return a.StartedAt.Before(b.StartedAt)
			}
			return a.CallID < b.CallID
		})
		turn.Subagents = len(children)
	}
	return turn, children, nil
}

// runtimeEngineName is the display name of an engine and whether it is one of
// the local Agent CLIs, which start their own process for every Turn. Any
// other engine runs in this process; its ID is shown capitalized.
func runtimeEngineName(id string) (string, bool) {
	if name := hub.LocalEngineName(id); name != id {
		return name, true
	}
	if id == "" {
		return "", false
	}
	return strings.ToUpper(id[:1]) + id[1:], false
}

func runtimeClip(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	clipped, cut := clipText(text, runtimeWaitingBytes)
	if cut {
		return clipped + "…"
	}
	return clipped
}

// runtimeApprovalText names what a permission request asks for: its declared
// effect and the reason or input summary (the activity name without one).
func runtimeApprovalText(view InteractionView) string {
	subject := view.Detail
	if subject == "" {
		subject = view.Name
	}
	verb := "请求"
	switch view.Effect {
	case engine.EffectWrite:
		verb = "请求写入"
	case engine.EffectExecute:
		verb = "请求运行"
	case engine.EffectNetwork:
		verb = "请求联网"
	case engine.EffectRead:
		verb = "请求读取"
	}
	if subject == "" {
		return verb
	}
	return runtimeClip(verb + " " + subject)
}

func runtimeQuestionText(view InteractionView) string {
	for _, question := range view.Questions {
		if question.Text != "" {
			return runtimeClip(question.Text)
		}
	}
	return ""
}

// runtimeShellJobs reads every session the application shell owner holds
// jobs for; each session's detail maps its native sessions to branches.
func (s *HubService) runtimeShellJobs(ctx context.Context, snapshot *RuntimeSnapshot, fail func(RuntimeSection, error)) error {
	if s.Shells == nil {
		return nil
	}
	seen := map[string]bool{}
	var running, ended []RuntimeShellJob
	for _, owned := range s.Shells.Owned() {
		if seen[owned.Owner] {
			continue
		}
		seen[owned.Owner] = true
		if err := ctx.Err(); err != nil {
			return err
		}
		detail, err := s.Store.Detail(ctx, owned.Owner)
		if err != nil {
			fail(RuntimeSectionShellJobs, err)
			continue
		}
		for _, item := range s.shellJobsOf(detail) {
			task := item.Job.Status.Task
			row := RuntimeShellJob{ID: detail.Session.ID + "/" + item.BranchID + "/" + task.ID, SessionID: detail.Session.ID, BranchID: item.BranchID, JobID: task.ID, CallID: task.ToolUseID,
				SessionTitle: detail.Session.Title, State: task.Status, Running: shellJobRunning(task.Status), ExitCode: item.Job.Status.ExitCode, Frames: item.Job.Frames}
			if task.StartedAt != nil {
				row.StartedAt = *task.StartedAt
			}
			if task.EndedAt != nil {
				row.EndedAt = *task.EndedAt
			}
			if row.Running {
				running = append(running, row)
			} else {
				ended = append(ended, row)
			}
		}
	}
	sort.SliceStable(running, func(i, j int) bool { return running[i].StartedAt.Before(running[j].StartedAt) })
	sort.SliceStable(ended, func(i, j int) bool { return ended[i].EndedAt.After(ended[j].EndedAt) })
	if len(running) > runtimeShellJobs {
		running = running[:runtimeShellJobs]
	}
	if len(ended) > runtimeEndedShellJobs {
		ended = ended[:runtimeEndedShellJobs]
	}
	if room := runtimeShellJobs - len(running); len(ended) > room {
		ended = ended[:room]
	}
	snapshot.ShellJobs = append(running, ended...)
	return nil
}

// runtimeEngines lists enabled, pending-restart, failed and startup engines;
// detected but never enabled CLIs are not running anything.
func (s *HubService) runtimeEngines(snapshot *RuntimeSnapshot, running map[string]int) {
	if s.LocalEngines == nil {
		return
	}
	view := s.LocalEngines.Snapshot()
	for _, row := range view.Rows {
		switch row.State {
		case LocalEngineEnabled, LocalEngineRestart, LocalEngineFailed, LocalEngineStartup:
		default:
			continue
		}
		item := RuntimeEngine{Vendor: row.Vendor, Name: row.Name, State: row.State, Problem: row.Problem, Running: running[row.Vendor], Revision: view.Revision}
		if row.Saved != nil && row.State != LocalEngineStartup {
			item.Version, item.Command = row.Saved.Version, row.Saved.Command
		}
		snapshot.Engines = append(snapshot.Engines, item)
	}
}

func (s *HubService) runtimeBackground(background *RuntimeBackground) {
	if s.Search != nil {
		background.IndexAvailable = true
		background.Index, background.IndexProblem = s.Search.Progress()
	}
	if s.WorkspaceFeatures != nil {
		background.Savepoints = s.WorkspaceFeatures.Snapshot().TurnChanges
	}
	if s.Connections != nil {
		background.CatalogAvailable = true
		for _, connection := range s.Connections.Snapshot() {
			test, _, ok := s.Connections.LastTest(connection.ID)
			if !ok || background.Catalog != nil && background.Catalog.At.Unix() >= test.At {
				continue
			}
			result := &RuntimeCatalogTest{ConnectionID: connection.ID, Name: connection.Name, At: time.Unix(test.At, 0)}
			for _, key := range test.Keys {
				if key.OK {
					result.OK, result.LatencyMS, result.Problem = true, key.LatencyMS, ""
					break
				}
				if result.Problem == "" {
					result.Problem = key.Problem
				}
			}
			background.Catalog = result
		}
	}
	if s.Developer != nil {
		if job := s.Developer.Snapshot(); job.State == "running" {
			background.Developer = &job
		}
	}
}

// latestApplicationProbe is the newest explicit check of an application-level
// server in this run, from any task the settings page checked it for.
func (s *SettingsService) latestApplicationProbe(serverID string) (MCPProbe, bool) {
	s.mcp.mu.Lock()
	defer s.mcp.mu.Unlock()
	var latest MCPProbe
	found := false
	for key, probe := range s.mcp.probes {
		if !strings.HasPrefix(key, "app:") || !strings.HasSuffix(key, "\x00"+serverID) {
			continue
		}
		if !found || probe.CheckedAt > latest.CheckedAt {
			latest, found = probe, true
		}
	}
	return latest, found
}

// RuntimeAction routes one row action. Stop goes to the owner that holds the
// work and returns after that owner's real cleanup (Turn: the execution
// exited; sub-agent: the child joined; shell job: the process was reaped).
// Open and settings only resolve where to navigate. expected is the
// execution identity a stop names (the local-engine revision for disable),
// so a late click never stops a replacement.
func (s *HubService) RuntimeAction(ctx context.Context, kind, id, action, expected string) (RuntimeTarget, error) {
	switch kind + "/" + action {
	case RuntimeKindTurn + "/" + RuntimeActionStop:
		if id == "" || expected == "" || s.Turns == nil {
			return RuntimeTarget{}, ErrRuntimeAction
		}
		err := s.Turns.StopAndWait(ctx, id, expected)
		if errors.Is(err, hub.ErrSessionNotRunning) {
			return RuntimeTarget{}, errors.Join(ErrRuntimeItemGone, err)
		}
		return RuntimeTarget{}, err
	case RuntimeKindTurn + "/" + RuntimeActionOpen:
		if id == "" {
			return RuntimeTarget{}, ErrRuntimeAction
		}
		return RuntimeTarget{SessionID: id}, nil
	case RuntimeKindSubagent + "/" + RuntimeActionStop:
		session, child, ok := strings.Cut(id, "/")
		if !ok || session == "" || child == "" || expected == "" || s.Turns == nil {
			return RuntimeTarget{}, ErrRuntimeAction
		}
		err := s.Turns.StopSubagent(ctx, session, expected, child)
		if errors.Is(err, ErrSubagentNotRunning) {
			return RuntimeTarget{}, errors.Join(ErrRuntimeItemGone, err)
		}
		return RuntimeTarget{}, err
	case RuntimeKindSubagent + "/" + RuntimeActionOpen:
		session, child, ok := strings.Cut(id, "/")
		if !ok || session == "" || child == "" {
			return RuntimeTarget{}, ErrRuntimeAction
		}
		return RuntimeTarget{SessionID: session, ChildSessionID: child}, nil
	case RuntimeKindShellJob + "/" + RuntimeActionStop:
		session, branch, job, ok := runtimeShellID(id)
		if !ok {
			return RuntimeTarget{}, ErrRuntimeAction
		}
		return RuntimeTarget{}, s.StopShellJob(ctx, session, branch, job)
	case RuntimeKindShellJob + "/" + RuntimeActionOpen:
		session, branch, job, ok := runtimeShellID(id)
		if !ok {
			return RuntimeTarget{}, ErrRuntimeAction
		}
		target := RuntimeTarget{SessionID: session}
		detail, err := s.Store.Detail(ctx, session)
		if err != nil {
			return RuntimeTarget{}, err
		}
		for _, item := range s.shellJobsOf(detail) {
			if item.BranchID == branch && item.Job.Status.Task.ID == job {
				target.CallID = item.Job.Status.Task.ToolUseID
			}
		}
		return target, nil
	case RuntimeKindEngine + "/" + RuntimeActionDisable:
		revision, err := strconv.ParseUint(expected, 10, 64)
		if id == "" || err != nil || s.LocalEngines == nil {
			return RuntimeTarget{}, ErrRuntimeAction
		}
		return RuntimeTarget{}, s.LocalEngines.Disable(ctx, revision, id)
	case RuntimeKindEngine + "/" + RuntimeActionSettings, RuntimeKindCatalog + "/" + RuntimeActionOpen:
		return RuntimeTarget{Settings: "models"}, nil
	case RuntimeKindMCP + "/" + RuntimeActionSettings:
		return RuntimeTarget{Settings: "plugins"}, nil
	case RuntimeKindSavepoints + "/" + RuntimeActionSettings:
		return RuntimeTarget{Settings: "data"}, nil
	case RuntimeKindDeveloper + "/" + RuntimeActionOpen:
		return RuntimeTarget{Settings: "developer"}, nil
	}
	return RuntimeTarget{}, ErrRuntimeAction
}

// runtimeShellID splits "<session>/<branch>/<job>"; Hub session and branch
// identities never contain a slash.
func runtimeShellID(id string) (session, branch, job string, ok bool) {
	parts := strings.SplitN(id, "/", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}
