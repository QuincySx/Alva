package product

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// SessionActivity is a cold view of the selected session across its versions and
// its processes. A false Reported field denotes incomplete source coverage;
// its list can still contain observed rows.
type SessionActivity struct {
	SessionID                         string
	Root                              *SessionActivityRoot
	Agents                            []Subagent
	Processes                         []SessionProcess
	AgentsReported, ProcessesReported bool
	AgentProblem, ProcessProblem      string
}

// SessionActivityRoot identifies the actual current execution owner.
type SessionActivityRoot struct {
	ExecutionID, AttemptID, EngineID, NativeSessionID string
	Title, TurnID                                     string
	TurnSequence                                      uint64
	StartedAt                                         time.Time
}

// SessionProcess is already owned by the application. ChildSessionID is
// empty when the process belongs to the root of a branch.
type SessionProcess struct {
	ShellJob
	NativeSessionID, ChildSessionID, ChildTask string
	childPath                                  []ChildHop
}

// OutputTab retains only the route to an owned process. A child without a
// verified route cannot fall back to reading the root's output.
func (j SessionProcess) OutputTab() (hub.WorkspaceTab, bool) {
	tab := hub.WorkspaceTab{Kind: "command-output", Title: "进程输出", BranchID: j.BranchID, URI: j.Job.Status.Task.ID}
	if tab.URI == "" || tab.BranchID == "" || !j.Job.Background || len(j.childPath) > len(tab.ChildPath) ||
		(j.ChildSessionID != "") != (len(j.childPath) > 0) {
		return hub.WorkspaceTab{}, false
	}
	for i, hop := range j.childPath {
		tab.ChildPath[i] = hop.LinkSequence
	}
	return tab, true
}

type sessionAgentRow struct {
	Subagent
	intent        uint64
	statusAttempt string
	detached      bool
	hidden        bool
}

type sessionChildKey struct{ engine, parent, child string }
type sessionNativeActivityKey struct{ engine, native string }

// SessionActivity reads the selected session's activity independently of the
// transcript window. It preserves product branch identity and actual
// shell owner identities, including jobs from previous Turns.
func (s *HubService) SessionActivity(ctx context.Context, id string) (SessionActivity, error) {
	return s.readSessionActivity(ctx, id, &sessionActivityCache{})
}

func (s *HubService) readSessionActivity(ctx context.Context, id string, cache *sessionActivityCache) (SessionActivity, error) {
	detail, err := s.Store.Detail(ctx, id)
	if err != nil {
		return SessionActivity{}, err
	}
	view := SessionActivity{SessionID: id, AgentsReported: true, ProcessesReported: s.Shells != nil}
	sources := make(map[string]*sessionActivityChildRead)
	includeEngine := func(engineID string) *sessionActivityChildRead {
		if engineID == "" {
			return nil
		}
		if source, seen := sources[engineID]; seen {
			return source
		}
		source := s.sessionActivityChildSource(id, engineID, cache)
		sources[engineID] = source
		if source == nil {
			view.AgentsReported = false
		}
		if engineID != applicationShellEngineID {
			view.ProcessesReported = false
		}
		return source
	}
	if source, ok := s.Store.(hub.SessionActivityStore); ok {
		if branches, err := source.SessionActivityBranches(ctx, id); err == nil {
			detail.Branches = branches
		} else {
			view.childIssue(err)
		}
	}
	branches := make(map[sessionNativeActivityKey]string)
	nativeByBranch := make(map[string]string, len(detail.Branches))
	for _, branch := range detail.Branches {
		nativeByBranch[branch.ID] = branch.NativeSessionID
		if branch.ID == detail.Session.ActiveBranchID || branch.NativeSessionID != "" {
			includeEngine(branch.Target.EngineID)
		}
		if branch.NativeSessionID != "" {
			branches[sessionNativeActivityKey{branch.Target.EngineID, branch.NativeSessionID}] = branch.ID
		}
	}

	var live hub.ChildRunsView
	if s.Runtime != nil {
		live, err = s.Runtime.ChildRuns(ctx, id)
		if err != nil && !errors.Is(err, hub.ErrSessionNotRunning) {
			view.agentIssue(err)
		}
		if err == nil || live.ExecutionID != "" {
			root := &SessionActivityRoot{ExecutionID: live.ExecutionID, AttemptID: live.AttemptID, EngineID: live.EngineID, NativeSessionID: live.NativeSessionID, Title: detail.Session.Title}
			if turn, readErr := s.Store.LatestTurn(ctx, id); readErr == nil && turn.ActiveAttemptID == live.AttemptID {
				root.TurnID, root.TurnSequence, root.StartedAt = turn.ID, turn.Sequence, activityTime(turn.CreatedAt)
			}
			view.Root = root
			includeEngine(root.EngineID)
		}
	}

	history := &cache.history
	for branch, oldNative := range history.unboundBranches {
		if native := nativeByBranch[branch]; native != "" && native != oldNative {
			// An attempt's previously unscoped Agent facts may now resolve
			// to its committed native identity. Replay once from storage;
			// a branch name alone cannot authorize binding earlier facts.
			history = &sessionAgentHistoryState{}
			break
		}
	}
	if err := s.sessionAgentHistory(ctx, id, history, nativeByBranch); err != nil {
		view.childIssue(err)
	} else if history != &cache.history {
		cache.history = *history
	}
	for engineID := range cache.history.engines {
		includeEngine(engineID)
	}
	var pending []Interaction
	if len(live.Runs) > 0 {
		pending, err = s.PendingInteractions(ctx, id)
		if err != nil {
			view.agentIssue(err)
		}
	}
	rows := mergeSessionLive(cache.history.rows, live, view.Root, pending)

	// Native roots whose calls did not yet report a child can still own a
	// committed causal link. Walk typed descendants only from proved links.
	owners := make(map[sessionNativeActivityKey]Subagent)
	for _, row := range rows {
		if row.hidden {
			continue
		}
		if row.detached && row.State == SubagentRunning && !row.Live && (view.Root == nil || row.statusAttempt != view.Root.AttemptID) {
			row.State = ""
		}
		children := includeEngine(row.EngineID)
		key := sessionNativeActivityKey{row.EngineID, row.ChildSessionID}
		if children != nil {
			if row.BranchID == "" {
				row.BranchID = branches[sessionNativeActivityKey{row.EngineID, row.ParentNativeID}]
			}
			bindSessionChild(ctx, &row, children, &view)
			if row.ChildSessionID == "" && row.State != SubagentRunning && row.State != SubagentWaiting {
				continue // the invocation ended before a child was observed
			}
			key.native = row.ChildSessionID
			if _, exists := owners[key]; exists {
				continue
			}
		}
		if children != nil && row.ChildLink != 0 && row.ChildSessionID != "" && row.ParentNativeID != "" && nativeByBranch[row.BranchID] == row.ParentNativeID {
			row.activityTarget = TraceTarget{SessionID: id, BranchID: row.BranchID, Turn: row.TurnSequence, Path: []ChildHop{{LinkSequence: row.ChildLink}}}
		}
		view.Agents = append(view.Agents, row.Subagent)
		if children != nil && row.ChildSessionID != "" && row.ChildLink != 0 {
			owners[key] = row.Subagent
			readSessionDescendants(ctx, children, row.Subagent, pending, owners, &view)
		}
	}
	// A typed link can arrive after the Hub observed its Tool call, or
	// without any matching Hub record. Include it from its verified root
	// without inventing an originating Turn.
	observedRoots := make(map[sessionNativeActivityKey]bool, len(branches))
	for _, branch := range detail.Branches {
		key := sessionNativeActivityKey{branch.Target.EngineID, branch.NativeSessionID}
		if key.native == "" || observedRoots[key] {
			continue
		}
		children := includeEngine(branch.Target.EngineID)
		if children == nil {
			continue
		}
		observedRoots[key] = true
		origin := Subagent{Key: "native-root:" + branch.Target.EngineID + "\x00" + branch.NativeSessionID, ChildSessionID: branch.NativeSessionID,
			EngineID: branch.Target.EngineID, BranchID: branch.ID, activityTarget: TraceTarget{SessionID: id, BranchID: branch.ID}}
		if view.Root != nil && view.Root.EngineID == origin.EngineID && view.Root.NativeSessionID == origin.ChildSessionID {
			origin.State, origin.Live = SubagentRunning, true
		}
		readSessionDescendants(ctx, children, origin, pending, owners, &view)
	}
	view.Processes = s.sessionProcesses(detail, owners)
	if err := ctx.Err(); err != nil {
		return SessionActivity{}, err
	}
	return view, nil
}

func (s *HubService) sessionActivityChildSource(owner, engineID string, cache *sessionActivityCache) *sessionActivityChildRead {
	if s.Runtime == nil {
		return nil
	}
	descriptor, ok := s.Runtime.Descriptor(engineID)
	if !ok {
		return nil
	}
	inspector, ok := descriptor.Inspector.(engine.ChildFactInspector)
	if !ok {
		return nil
	}
	if cache.native == nil {
		cache.native = make(map[string]*sessionActivityNative)
	}
	if cache.native[engineID] == nil {
		cache.native[engineID] = &sessionActivityNative{}
	}
	return &sessionActivityChildRead{cache: cache.native[engineID], owner: owner, inspector: inspector}
}

func (v *SessionActivity) agentIssue(err error) {
	v.AgentsReported = false
	if v.AgentProblem == "" {
		v.AgentProblem = err.Error()
	}
}

func (v *SessionActivity) childIssue(err error) {
	v.agentIssue(err)
	v.ProcessesReported = false
	if v.ProcessProblem == "" {
		v.ProcessProblem = err.Error()
	}
}

func activityTime(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func (s *HubService) sessionAgentHistory(ctx context.Context, id string, state *sessionAgentHistoryState, nativeByBranch map[string]string) error {
	history, ok := s.Store.(hub.SessionActivityStore)
	if !ok {
		return errors.New("this session store does not report Agent history")
	}
	const pageSize = 128
	if state.byKey == nil {
		state.byKey = make(map[string]int)
		state.byAttempt = make(map[string][]int)
		state.waiting = make(map[string][]int)
		state.byChild = make(map[sessionChildKey]int)
		state.engines = make(map[string]bool)
	}
	for {
		records, err := history.SessionAgentEvents(ctx, id, state.after, pageSize)
		if err != nil {
			return err
		}
		after := state.after
		for _, item := range records {
			if item.Sequence <= after || item.SessionID != id {
				return errors.New("invalid session Agent history cursor or scope")
			}
			after = item.Sequence
		}
		for _, item := range records {
			state.engines[item.EngineID] = true
			event := item.Event
			if item.Timeline != nil {
				for _, index := range state.waiting[item.TurnID] {
					if item.Timeline.Kind == hub.TimelineWaitAbandoned {
						state.rows[index].State = SubagentStopped
					} else {
						state.rows[index].State = ""
					}
				}
				delete(state.waiting, item.TurnID)
			}
			if event.Kind == engine.Completed {
				for _, index := range state.byAttempt[item.AttemptID] {
					if state.rows[index].State == SubagentRunning {
						state.rows[index].State = ""
					}
				}
				if event.Wait != nil {
					for _, call := range event.Wait.Calls {
						if index, ok := state.byKey[item.AttemptID+"/"+call]; ok {
							state.rows[index].State = SubagentWaiting
							state.waiting[item.TurnID] = append(state.waiting[item.TurnID], index)
						}
					}
				}
				delete(state.byAttempt, item.AttemptID)
			}
			if event.Display == nil {
				continue
			}
			if event.SessionID == "" && item.BranchID != "" {
				if state.unboundBranches == nil {
					state.unboundBranches = make(map[string]string)
				}
				state.unboundBranches[item.BranchID] = nativeByBranch[item.BranchID]
			}
			for _, update := range event.Display.ChildUpdates {
				if event.SessionID == "" {
					continue
				}
				key := sessionChildKey{item.EngineID, event.SessionID, update.SessionID}
				if index, found := state.byChild[key]; found {
					state.rows[index].State, state.rows[index].statusAttempt = reportedChildState(string(update.State)), item.AttemptID
				}
			}
			if event.Display.Kind != engine.ToolSubagent || event.ID == "" {
				continue
			}
			key := item.AttemptID + "/" + event.ID
			index, known := state.byKey[key]
			if !known {
				index, state.byKey[key] = len(state.rows), len(state.rows)
				state.rows = append(state.rows, sessionAgentRow{Subagent: Subagent{Key: key, BlockID: key, CallID: event.ID, ParentNativeID: event.SessionID,
					EngineID: item.EngineID, BranchID: item.BranchID, AttemptID: item.AttemptID, TurnID: item.TurnID, TurnSequence: item.TurnSequence}})
				state.byAttempt[item.AttemptID] = append(state.byAttempt[item.AttemptID], index)
			}
			row := &state.rows[index]
			if row.ParentNativeID == "" {
				row.ParentNativeID = event.SessionID
			}
			if d := event.Display; d.Task != "" {
				row.Task = firstSubagentLine(d.Task)
			}
			if child := event.Display.ChildSessionID; child != "" {
				row.ChildSessionID = child
			}
			row.detached = row.detached || event.Display.DetachedChild
			if row.detached {
				// A launch receipt does not settle a detached child.
				if child := row.ChildSessionID; child != "" {
					if state := reportedChildState(event.Display.Status); state != "" {
						row.State, row.statusAttempt = state, item.AttemptID
					}
					if row.ParentNativeID == "" {
						continue
					}
					childKey := sessionChildKey{item.EngineID, row.ParentNativeID, child}
					if prior, found := state.byChild[childKey]; found && prior != index {
						row.hidden = true
						if row.State != "" {
							state.rows[prior].State, state.rows[prior].statusAttempt = row.State, item.AttemptID
						}
					} else {
						state.byChild[childKey] = index
					}
				}
				continue
			}
			switch event.Kind {
			case engine.ToolStart:
				row.State = SubagentRunning
				row.statusAttempt = item.AttemptID
				if event.Reference != nil {
					row.intent = event.Reference.Sequence
				}
			case engine.ToolEnd:
				status := BlockStatusCompleted
				if event.IsError {
					status = BlockStatusFailed
				}
				row.State = blockSubagentState(Block{Status: status, Tool: &ToolView{ToolDisplay: *event.Display}})
			}
		}
		state.after = after
		if len(records) < pageSize {
			return nil
		}
	}
}

func reportedChildState(status string) SubagentState {
	switch status {
	case "running":
		return SubagentRunning
	case "completed":
		return SubagentCompleted
	case "failed":
		return SubagentFailed
	case "cancelled":
		return SubagentStopped
	default:
		return ""
	}
}

func mergeSessionLive(rows []sessionAgentRow, live hub.ChildRunsView, root *SessionActivityRoot, pending []Interaction) []sessionAgentRow {
	if root == nil || len(live.Runs) == 0 {
		return rows
	}
	rows = slices.Clone(rows)
	byCall := make(map[string]int, len(live.Runs))
	for i := range rows {
		row := &rows[i]
		if row.AttemptID == live.AttemptID && (row.ParentNativeID == "" || row.ParentNativeID == live.NativeSessionID) {
			row.ParentNativeID = live.NativeSessionID
			byCall[row.CallID] = i
		}
	}
	observation := LiveSubagents{ExecutionID: live.ExecutionID, Controllable: live.Controllable, ObservedAt: time.Now()}
	for _, child := range live.Runs {
		index, ok := byCall[child.CallID]
		if !ok {
			index = len(rows)
			rows = append(rows, sessionAgentRow{Subagent: Subagent{Key: live.AttemptID + "/" + child.CallID, CallID: child.CallID,
				ParentNativeID: live.NativeSessionID, EngineID: live.EngineID, AttemptID: live.AttemptID, TurnID: root.TurnID, TurnSequence: root.TurnSequence}})
		}
		row := &rows[index].Subagent
		applyLiveSubagent(row, child, observation)
		addSessionPending(row, pending)
	}
	return rows
}

func addSessionPending(row *Subagent, pending []Interaction) {
	for _, item := range pending {
		if row.ChildSessionID != "" && item.NativeSessionID == row.ChildSessionID && item.View.State == InteractionWaiting {
			row.Pending = append(row.Pending, item)
		}
	}
	if len(row.Pending) > 0 && row.State == SubagentRunning {
		row.State = SubagentWaiting
	}
}

func bindSessionChild(ctx context.Context, row *sessionAgentRow, children *sessionActivityChildRead, view *SessionActivity) {
	// A display or live observation alone does not authorize a child read.
	rowLink := row.ChildLink
	row.ChildLink = 0
	if row.ParentNativeID == "" || row.ChildSessionID == "" && row.intent == 0 {
		return
	}
	state, err := children.facts(ctx, row.ParentNativeID)
	if err != nil {
		view.childIssue(err)
	}
	var index int
	var found bool
	if row.ChildSessionID == "" {
		index, found = state.byIntent[sessionChildIntent{sequence: row.intent, callID: row.CallID}]
	} else {
		index, found = state.byChild[row.ChildSessionID]
	}
	if !found {
		return
	}
	fact := state.facts[index]
	if fact.CallID != row.CallID || row.intent != 0 && fact.Intent != row.intent || rowLink != 0 && fact.Child.Link.Sequence != rowLink {
		view.childIssue(errors.New("child fact does not match the observed Agent invocation"))
		return
	}
	row.ChildSessionID, row.ChildLink = fact.Child.ChildID, fact.Child.Link.Sequence
	if row.State == "" {
		applySessionChildFact(&row.Subagent, fact, false)
	}
}

func readSessionDescendants(ctx context.Context, children *sessionActivityChildRead, root Subagent, pending []Interaction, owners map[sessionNativeActivityKey]Subagent, view *SessionActivity) {
	queue := []Subagent{root}
	for len(queue) != 0 {
		parent := queue[0]
		queue = queue[1:]
		state, err := children.facts(ctx, parent.ChildSessionID)
		if err != nil {
			view.childIssue(err)
		}
		for _, fact := range state.facts {
			child := fact.Child.ChildID
			key := sessionNativeActivityKey{parent.EngineID, child}
			if _, known := owners[key]; known {
				continue
			}
			row := Subagent{Key: parent.Key + "/child:" + child, CallID: fact.CallID, ParentNativeID: parent.ChildSessionID, ChildSessionID: child,
				ChildLink: fact.Child.Link.Sequence, EngineID: parent.EngineID, BranchID: parent.BranchID, TurnID: parent.TurnID,
				AttemptID: parent.AttemptID, TurnSequence: parent.TurnSequence}
			if parent.activityTarget.SessionID != "" {
				row.activityTarget, _ = parent.activityTarget.childLink(row.ChildLink, parent.TurnSequence)
			}
			running := parent.State == SubagentRunning || parent.State == SubagentWaiting
			applySessionChildFact(&row, fact, parent.Live && running)
			addSessionPending(&row, pending)
			owners[key] = row
			view.Agents = append(view.Agents, row)
			queue = append(queue, row)
		}
	}
}

func applySessionChildFact(row *Subagent, fact engine.ChildFact, attached bool) {
	if row.Task == "" {
		row.Task = firstSubagentLine(fact.Task)
	}
	row.StartedAt, row.EndedAt = fact.StartedAt, fact.EndedAt
	if fact.State != "" && (fact.State != engine.ChildRunning || attached) {
		row.State = liveSubagentState(fact.State)
		row.Live = fact.State == engine.ChildRunning
	}
}

func (s *HubService) sessionProcesses(detail hub.Detail, children map[sessionNativeActivityKey]Subagent) []SessionProcess {
	if s.Shells == nil {
		return nil
	}
	var processes []SessionProcess
	seen := make(map[string]bool)
	for _, branch := range detail.Branches {
		if branch.Target.EngineID == applicationShellEngineID && branch.NativeSessionID != "" && !seen[branch.NativeSessionID] {
			seen[branch.NativeSessionID] = true
			for _, job := range s.Shells.List(detail.Session.ID, branch.NativeSessionID) {
				if job.Background {
					processes = append(processes, SessionProcess{ShellJob: ShellJob{BranchID: branch.ID, Job: job}, NativeSessionID: branch.NativeSessionID})
				}
			}
		}
	}
	for key, child := range children {
		if key.engine != applicationShellEngineID || seen[key.native] {
			continue
		}
		target, _ := child.ActivityTarget()
		for _, job := range s.Shells.List(detail.Session.ID, key.native) {
			if job.Background {
				processes = append(processes, SessionProcess{ShellJob: ShellJob{BranchID: child.BranchID, Job: job},
					NativeSessionID: key.native, ChildSessionID: key.native, ChildTask: child.Task, childPath: target.Path})
			}
		}
	}
	sort.Slice(processes, func(i, j int) bool {
		a, b := processes[i], processes[j]
		if a.NativeSessionID != b.NativeSessionID {
			return a.NativeSessionID < b.NativeSessionID
		}
		return a.Job.Status.Task.ID < b.Job.Status.Task.ID
	})
	return processes
}
