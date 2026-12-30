package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type storedWorker struct {
	hub.Worker
	CompanionID       string `json:"companion_id,omitempty"`
	CompanionRevision uint64 `json:"companion_revision,omitempty"`
	CompanionName     string `json:"companion_name,omitempty"`
	CompanionRole     string `json:"companion_role,omitempty"`
}

type storedWorkerTask struct {
	hub.WorkerTask
	AssignedReports         int    `json:"assigned_reports,omitempty"`
	ExpectedRouteKey        string `json:"expected_route_key,omitempty"`
	ExpectedAuthFingerprint string `json:"expected_auth_fingerprint,omitempty"`
}

func teamRecord(ctx context.Context, tx *sql.Tx, lead, id string) (hub.TeamRun, error) {
	return read[hub.TeamRun](ctx, tx, `SELECT data FROM hub_teams WHERE id=? AND lead=?`, id, lead)
}
func workerRecord(ctx context.Context, tx *sql.Tx, team, id string) (hub.Worker, error) {
	return read[hub.Worker](ctx, tx, `SELECT data FROM hub_workers WHERE id=? AND team=?`, id, team)
}
func storedWorkerRecord(ctx context.Context, tx *sql.Tx, team, id string) (storedWorker, error) {
	return read[storedWorker](ctx, tx, `SELECT data FROM hub_workers WHERE id=? AND team=?`, id, team)
}
func writeWorker(ctx context.Context, tx *sql.Tx, w hub.Worker) error {
	existing, err := read[storedWorker](ctx, tx, `SELECT data FROM hub_workers WHERE id=? AND team=?`, w.ID, w.TeamID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	existing.Worker = w
	data, err := body(existing)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE hub_workers SET state=?,data=? WHERE id=? AND team=?`, w.Lifecycle, data, w.ID, w.TeamID)
	return err
}
func writeStoredTask(ctx context.Context, tx *sql.Tx, t storedWorkerTask) error {
	data, err := body(t)
	if err != nil {
		return err
	}
	var turn any
	if t.TurnID != "" {
		turn = t.TurnID
	}
	_, err = tx.ExecContext(ctx, `UPDATE hub_worker_tasks SET status=?,turn=?,data=? WHERE id=? AND worker=? AND team=?`, t.Status, turn, data, t.ID, t.WorkerID, t.TeamID)
	return err
}
func writeTask(ctx context.Context, tx *sql.Tx, t hub.WorkerTask) error {
	existing, err := read[storedWorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE id=? AND worker=? AND team=?`, t.ID, t.WorkerID, t.TeamID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	existing.WorkerTask = t
	return writeStoredTask(ctx, tx, existing)
}
func teamDetail(ctx context.Context, tx *sql.Tx, lead, id string) (hub.TeamDetail, error) {
	var d hub.TeamDetail
	var err error
	d.Team, err = teamRecord(ctx, tx, lead, id)
	if err != nil {
		return d, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT data FROM hub_workers WHERE team=? ORDER BY id LIMIT 17`, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var w hub.Worker
		if err = rows.Scan(&data); err != nil {
			return d, err
		}
		if len(data) > 128<<10 || json.Unmarshal(data, &w) != nil {
			return d, errors.New("worker record corrupt")
		}
		d.Workers = append(d.Workers, w)
	}
	if len(d.Workers) > 16 {
		return d, errors.New("team worker budget exceeded")
	}
	return d, rows.Err()
}
func (s *Store) CreateTeam(ctx context.Context, lead string) (providerResult0 hub.TeamDetail, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	var d hub.TeamDetail
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if _, err := read[hub.Session](ctx, tx, liveSessionQuery, lead); err != nil {
			return err
		}
		var worker int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_workers WHERE session=?`, lead).Scan(&worker); err != nil {
			return err
		}
		if worker != 0 {
			return errors.New("a Hub Worker cannot create a nested product team")
		}
		id, err := hub.NewID("team-")
		if err != nil {
			return err
		}
		d.Team = hub.TeamRun{ID: id, LeadSessionID: lead, Status: "active", CreatedAt: now()}
		data, err := body(d.Team)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO hub_teams VALUES(?,?,?,?)`, id, lead, "active", data)
		return err
	})
	return d, err
}
func (s *Store) Team(ctx context.Context, lead, id string) (providerResult0 hub.TeamDetail, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	var d hub.TeamDetail
	err := s.transaction(ctx, func(tx *sql.Tx) error { var err error; d, err = teamDetail(ctx, tx, lead, id); return err })
	return d, err
}
func (s *Store) TeamForLead(ctx context.Context, lead string) (providerResult0 hub.TeamDetail, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	var d hub.TeamDetail
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		var id string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM hub_teams WHERE lead=? ORDER BY rowid DESC LIMIT 1`, lead).Scan(&id); err != nil {
			return err
		}
		var err error
		d, err = teamDetail(ctx, tx, lead, id)
		return err
	})
	return d, err
}

const workerRunnableLeaseTTL = 2 * time.Second

type workerRunnableLease struct {
	explicit  bool
	taskID    string
	expiresAt time.Time
}

// SetWorkerRunnable marks whether a Worker currently has an active runnable
// execution pump in this process. Unresumed Workers never reserve resource
// claims and therefore cannot starve other Workers.
func (s *Store) SetWorkerRunnable(workerID string, runnable bool) {
	if workerID == "" {
		return
	}
	s.runnableMu.Lock()
	defer s.runnableMu.Unlock()
	if !runnable {
		delete(s.runnableHeads, workerID)
		return
	}
	if s.runnableHeads == nil {
		s.runnableHeads = make(map[string]workerRunnableLease)
	}
	s.runnableHeads[workerID] = workerRunnableLease{explicit: true}
}

func (s *Store) noteWorkerBlocked(workerID, taskID string, nowTime time.Time) {
	if workerID == "" || taskID == "" {
		return
	}
	s.runnableMu.Lock()
	defer s.runnableMu.Unlock()
	if s.runnableHeads == nil {
		s.runnableHeads = make(map[string]workerRunnableLease)
	}
	existing := s.runnableHeads[workerID]
	s.runnableHeads[workerID] = workerRunnableLease{
		explicit:  existing.explicit,
		taskID:    taskID,
		expiresAt: nowTime.Add(workerRunnableLeaseTTL),
	}
}

func (s *Store) clearInferredWorkerRunnable(workerID string) {
	if workerID == "" {
		return
	}
	s.runnableMu.Lock()
	defer s.runnableMu.Unlock()
	lease, ok := s.runnableHeads[workerID]
	if !ok {
		return
	}
	if lease.explicit {
		lease.taskID = ""
		lease.expiresAt = time.Time{}
		s.runnableHeads[workerID] = lease
		return
	}
	delete(s.runnableHeads, workerID)
}

func (s *Store) isWorkerHeadRunnable(workerID, taskID string, nowTime time.Time) bool {
	s.runnableMu.Lock()
	defer s.runnableMu.Unlock()
	lease, ok := s.runnableHeads[workerID]
	if !ok {
		return false
	}
	if lease.explicit {
		return true
	}
	if !lease.expiresAt.After(nowTime) {
		delete(s.runnableHeads, workerID)
		return false
	}
	return lease.taskID == "" || lease.taskID == taskID
}

func (s *Store) AddWorker(ctx context.Context, lead, team, name string, target hub.Target) (hub.Worker, error) {
	return s.AddWorkerInWorkspace(ctx, lead, team, name, "", target)
}

// AddWorkerInWorkspace creates a Team Worker bound to an optional explicit
// absolute workspace, defaulting to the Lead session's workspace when empty.
func (s *Store) AddWorkerInWorkspace(ctx context.Context, lead, team, name, workspace string, target hub.Target) (hub.Worker, error) {
	return s.AddWorkerSeeded(ctx, lead, team, name, workspace, "", 0, "", "", target)
}

// AddWorkerSeeded creates a Team Worker with an optional explicit absolute
// workspace and an optional frozen CompanionProfile role snapshot.
func (s *Store) AddWorkerSeeded(ctx context.Context, lead, team, name, workspace, companionID string, companionRevision uint64, companionName, companionRole string, target hub.Target) (w hub.Worker, err error) {
	defer func() {
		err = normalizeStoreError(err)
	}()
	if err = target.Validate(); err != nil {
		return w, err
	}
	if strings.TrimSpace(name) == "" || len(name) > 80 || !utf8.ValidString(name) {
		return w, errors.New("worker name must be 1..80 bytes")
	}
	if workspace != "" {
		if len(workspace) > 4096 || !utf8.ValidString(workspace) || strings.ContainsRune(workspace, 0) || !filepath.IsAbs(workspace) {
			return w, errors.New("worker workspace must be a bounded absolute path")
		}
		workspace = filepath.Clean(workspace)
	}
	if companionID != "" || companionRole != "" {
		if companionID == "" || companionRevision == 0 || len(companionRole) > 16<<10 || !utf8.ValidString(companionRole) || !utf8.ValidString(companionName) {
			return w, errors.New("companion delegation seed requires valid id, revision, and bounded UTF-8 role")
		}
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		t, err := teamRecord(ctx, tx, lead, team)
		if err != nil {
			return err
		}
		if t.Status != "active" {
			return errors.New("team has ended")
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_workers WHERE team=?`, team).Scan(&count); err != nil {
			return err
		}
		if count >= 16 {
			return errors.New("team has reached 16 durable workers")
		}
		parent, err := read[hub.Session](ctx, tx, liveSessionQuery, lead)
		if err != nil {
			return err
		}
		workerWorkspace := parent.Workspace
		if workspace != "" {
			workerWorkspace = workspace
		}
		id, err := hub.NewID("worker-")
		if err != nil {
			return err
		}
		sid, err := hub.NewID("hub-")
		if err != nil {
			return err
		}
		bid, err := hub.NewID("branch-")
		if err != nil {
			return err
		}
		child := hub.Session{ID: sid, Title: name, Workspace: workerWorkspace, ActiveBranchID: bid, Status: engine.Succeeded, CreatedAt: now(), UpdatedAt: now()}
		data, err := body(child)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO hub_sessions(id,status,updated,data,session_kind,owner_module,navigation_scope) VALUES(?,?,?,?,'worker','team','managed')`, sid, child.Status, child.UpdatedAt, data); err != nil {
			return err
		}
		if err = insertBranch(ctx, tx, hub.Branch{ID: bid, SessionID: sid, Target: target}); err != nil {
			return err
		}
		w = hub.Worker{ID: id, TeamID: team, SessionID: sid, Name: name, Lifecycle: hub.WorkerActive, CreatedAt: now()}
		record := storedWorker{Worker: w}
		if companionID != "" {
			record.CompanionID = companionID
			record.CompanionRevision = companionRevision
			record.CompanionName = companionName
			record.CompanionRole = companionRole
		}
		data, err = body(record)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO hub_workers VALUES(?,?,?,?,?,?)`, id, team, sid, w.Lifecycle, name, data)
		return err
	})
	return w, err
}

// PinWorkerTaskAuth pins the expected route key and authorization fingerprint
// onto a queued Worker task so later connection endpoint/header drift is
// detected before execution.
func (s *Store) PinWorkerTaskAuth(ctx context.Context, lead, team, worker, taskID, routeKey, authFingerprint string) (err error) {
	defer func() {
		err = normalizeStoreError(err)
	}()
	if len(routeKey) > 2048 || len(authFingerprint) > 256 || !utf8.ValidString(routeKey) || !utf8.ValidString(authFingerprint) {
		return errors.New("worker task auth pin exceeds bounds")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		task, err := queuedTask(ctx, tx, lead, team, worker, taskID)
		if err != nil {
			return err
		}
		stored, err := read[storedWorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE id=? AND worker=? AND team=?`, task.ID, worker, team)
		if err != nil {
			return err
		}
		stored.ExpectedRouteKey = routeKey
		stored.ExpectedAuthFingerprint = authFingerprint
		return writeStoredTask(ctx, tx, stored)
	})
}

// WorkerHeadAuthPin returns the queued head task's pinned route key and
// authorization fingerprint, or empty strings when the queue is empty or unpinned.
func (s *Store) WorkerHeadAuthPin(ctx context.Context, lead, team, worker string) (taskID, routeKey, authFingerprint string, err error) {
	defer func() {
		err = normalizeStoreError(err)
	}()
	err = s.readTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamRecord(ctx, tx, lead, team); err != nil {
			return err
		}
		if _, err := workerRecord(ctx, tx, team, worker); err != nil {
			return err
		}
		stored, err := read[storedWorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE worker=? AND team=? AND status=? ORDER BY seq LIMIT 1`, worker, team, hub.TaskQueued)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		taskID = stored.ID
		routeKey = stored.ExpectedRouteKey
		authFingerprint = stored.ExpectedAuthFingerprint
		return nil
	})
	return taskID, routeKey, authFingerprint, err
}
func (s *Store) SetWorkerLifecycle(ctx context.Context, lead, team, id string, state hub.WorkerLifecycle) (providerResult0 error) {
	defer func() {
		providerResult0 = normalizeStoreError(providerResult0)
	}()
	if state != hub.WorkerActive && state != hub.WorkerArchived && state != hub.WorkerHibernated {
		return errors.New("unknown worker lifecycle")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		t, err := teamRecord(ctx, tx, lead, team)
		if err != nil {
			return err
		}
		if t.Status != "active" {
			return errors.New("team has ended")
		}
		w, err := workerRecord(ctx, tx, team, id)
		if err != nil {
			return err
		}
		session, err := read[hub.Session](ctx, tx, liveSessionQuery, w.SessionID)
		if err != nil {
			return err
		}
		if hub.BlocksInput(session.Status) {
			return errors.New("stop actual Worker execution before changing visibility")
		}
		if state != hub.WorkerArchived && w.Worktree != nil && (w.Worktree.State == "removing" || w.Worktree.State == "removed" || w.Worktree.State == "removal_unknown") {
			return errors.New("removed/unknown worktree Worker is retired; create a new Worker without retargeting native history")
		}
		w.Lifecycle = state
		if err = writeWorker(ctx, tx, w); err != nil {
			return err
		}
		if state != hub.WorkerActive {
			s.SetWorkerRunnable(id, false)
		}
		return nil
	})
}
func (s *Store) EndTeam(ctx context.Context, lead, id string) (providerResult0 error) {
	defer func() {
		providerResult0 = normalizeStoreError(providerResult0)
		if providerResult0 == nil {
			s.mail.notify(lead, id, "", 0)
		}
	}()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		d, err := teamDetail(ctx, tx, lead, id)
		if err != nil {
			return err
		}
		if d.Team.Status != "active" {
			return errors.New("team already ended")
		}
		for _, w := range d.Workers {
			child, err := read[hub.Session](ctx, tx, liveSessionQuery, w.SessionID)
			if err != nil {
				return err
			}
			if hub.BlocksInput(child.Status) {
				return errors.New("stop all actual Workers before ending Team")
			}
			w.Lifecycle = hub.WorkerArchived
			if err = writeWorker(ctx, tx, w); err != nil {
				return err
			}
		}
		d.Team.Status = "ended"
		data, err := body(d.Team)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE hub_teams SET status=?,data=? WHERE id=? AND lead=?`, d.Team.Status, data, id, lead); err != nil {
			return err
		}
		for _, w := range d.Workers {
			s.SetWorkerRunnable(w.ID, false)
		}
		return nil
	})
}
func (s *Store) EnqueueWorker(ctx context.Context, lead, team, id, scope string, claims []hub.ResourceClaim) (providerResult0 hub.WorkerTask, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	return s.enqueueWorker(ctx, lead, team, id, "", hub.WorkerAssignment{Scope: scope, Claims: claims}, nil, "", "")
}

// EnqueueWorkerPinned atomically inserts a queued Worker task together with its
// expected route key and connection authorization fingerprint in one transaction.
func (s *Store) EnqueueWorkerPinned(ctx context.Context, lead, team, id, scope string, claims []hub.ResourceClaim, routeKey, authFingerprint string) (providerResult0 hub.WorkerTask, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	if len(routeKey) > 2048 || len(authFingerprint) > 256 || !utf8.ValidString(routeKey) || !utf8.ValidString(authFingerprint) {
		return hub.WorkerTask{}, errors.New("worker task auth pin exceeds bounds")
	}
	return s.enqueueWorker(ctx, lead, team, id, "", hub.WorkerAssignment{Scope: scope, Claims: claims}, nil, routeKey, authFingerprint)
}

// EnqueueWorkerWithDeps enqueues a Worker task with explicit upstream task ID
// dependencies (DAG) and optional auth pin atomically in one transaction.
func (s *Store) EnqueueWorkerWithDeps(ctx context.Context, lead, team, id, scope string, claims []hub.ResourceClaim, dependsOn []string, routeKey, authFingerprint string) (task hub.WorkerTask, err error) {
	return s.EnqueueWorkerAssignment(ctx, lead, team, id, hub.WorkerAssignment{Scope: scope, Claims: claims, DependsOn: dependsOn}, routeKey, authFingerprint)
}

func (s *Store) EnqueueWorkerAssignment(ctx context.Context, lead, team, id string, assignment hub.WorkerAssignment, routeKey, authFingerprint string) (task hub.WorkerTask, err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.enqueueWorker(ctx, lead, team, id, "", assignment, nil, routeKey, authFingerprint)
}
func (s *Store) EnqueueWorkerOnBranch(ctx context.Context, lead, team, id, branch, scope string, claims []hub.ResourceClaim) (providerResult0 hub.WorkerTask, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	if branch == "" {
		return hub.WorkerTask{}, errors.New("exact saved Worker draft branch required")
	}
	return s.enqueueWorker(ctx, lead, team, id, branch, hub.WorkerAssignment{Scope: scope, Claims: claims}, nil, "", "")
}
func (s *Store) EnqueueComposerWorkerOnBranch(ctx context.Context, lead, team, id, branch string, input hub.ComposerTurnInput, claims []hub.ResourceClaim) (task hub.WorkerTask, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if branch == "" {
		return task, errors.New("exact saved Worker draft branch required")
	}
	input.Files = engine.CloneInputFiles(input.Files)
	input.Skills = engine.CloneInputSkills(input.Skills)
	return s.enqueueWorker(ctx, lead, team, id, branch, hub.WorkerAssignment{Scope: input.UserText, Claims: claims}, &input, "", "")
}

func validateWorkerComposerInput(ctx context.Context, tx *sql.Tx, session string, input hub.ComposerTurnInput) error {
	if len(input.Prompt) > 64<<10 || !utf8.ValidString(input.Prompt) || !strings.HasPrefix(input.Prompt, input.UserText) {
		return errors.New("Worker composer prompt must preserve its original task prefix within 64 KiB")
	}
	if err := engine.ValidateInputFiles(input.Files); err != nil {
		return err
	}
	if err := engine.ValidateInputSkills(input.Skills); err != nil {
		return err
	}
	for _, input := range input.Files {
		file, err := composerFile(ctx, tx, input.ID)
		if err != nil {
			return err
		}
		if input.SHA256 != file.SHA256 || input.Name != file.Name || input.MediaType != file.MediaType || input.Bytes != file.Bytes || input.URI != "composer://"+file.ID {
			return hub.ErrComposerFileChanged
		}
		switch {
		case file.Text:
			if input.TextURI != input.URI || input.TextPath != input.Path || input.TextSHA256 != file.SHA256 || input.TextBytes != file.Bytes {
				return hub.ErrComposerFileChanged
			}
		case file.TextKey != "":
			if input.TextURI != input.URI+"/text" || input.TextSHA256 != file.TextSHA256 || input.TextBytes != file.TextBytes || input.TextPath == "" {
				return hub.ErrComposerFileChanged
			}
		default:
			if input.TextPath != "" {
				return hub.ErrComposerFileChanged
			}
		}
		if file.Scope.Kind == "session" {
			if file.Scope.ID != session {
				return hub.ErrComposerFileChanged
			}
		} else {
			allowed, err := composerFileSession(ctx, tx, session, file.ID, file.SHA256)
			if err != nil {
				return err
			}
			if !allowed {
				return hub.ErrComposerFileChanged
			}
		}
	}
	return nil
}

func (s *Store) enqueueWorker(ctx context.Context, lead, team, id, requiredBranch string, assignment hub.WorkerAssignment, composer *hub.ComposerTurnInput, expectedRouteKey, expectedAuthFP string) (hub.WorkerTask, error) {
	var task hub.WorkerTask
	pin := hub.WorkerRoutePin{RouteKey: expectedRouteKey, AuthFingerprint: expectedAuthFP}
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		var err error
		task, err = enqueueWorkerTx(ctx, tx, lead, team, id, requiredBranch, assignment, composer, pin)
		return err
	})
	return task, err
}

// The same admission path is used for independent and jointly reviewed work.
// A caller can include several admissions in a single rollback boundary.
func enqueueWorkerTx(ctx context.Context, tx *sql.Tx, lead, team, id, requiredBranch string, assignment hub.WorkerAssignment, composer *hub.ComposerTurnInput, pin hub.WorkerRoutePin) (hub.WorkerTask, error) {
	expectedRouteKey, expectedAuthFP := pin.RouteKey, pin.AuthFingerprint
	var task hub.WorkerTask
	if len(expectedRouteKey) > 2048 || len(expectedAuthFP) > 256 || !utf8.ValidString(expectedRouteKey) || !utf8.ValidString(expectedAuthFP) {
		return task, errors.New("worker task auth pin exceeds bounds")
	}
	scope, claims, dependsOn := assignment.Scope, assignment.Claims, assignment.DependsOn
	if err := assignment.ValidateReview(); err != nil {
		return task, err
	}
	if len(claims) == 0 && !assignment.Supervise {
		claims = []hub.ResourceClaim{{Path: ".", Write: true}}
	}
	if err := hub.ValidateTask(scope, claims); err != nil {
		return task, err
	}
	if err := hub.ValidateTaskDependencies(dependsOn); err != nil {
		return task, err
	}
	t, err := teamRecord(ctx, tx, lead, team)
	if err != nil {
		return task, err
	}
	if t.Status != "active" {
		return task, errors.New("team has ended")
	}
	w, err := workerRecord(ctx, tx, team, id)
	if err != nil {
		return task, err
	}
	if w.Lifecycle == hub.WorkerArchived {
		return task, errors.New("archived Worker requires explicit restore")
	}
	if assignment.SupervisorTaskID != "" {
		st, e := supervisorStatus(ctx, tx, team, id, assignment.SupervisorTaskID)
		if e != nil {
			return task, e
		}
		if st != hub.TaskQueued && st != hub.Running {
			return task, errors.New("supervisor_task_id must identify another active or queued supervisor task in this team")
		}
		if e = adjustReportCount(ctx, tx, team, assignment.SupervisorTaskID, 1); e != nil {
			return task, e
		}
	}
	if requiredBranch != "" || assignment.RequiresReview() {
		current, err := read[hub.Session](ctx, tx, liveSessionQuery, w.SessionID)
		if err != nil {
			return task, err
		}
		if assignment.RequiresReview() {
			branch, e := read[hub.Branch](ctx, tx, `SELECT data FROM hub_branches WHERE session=? AND id=?`, w.SessionID, current.ActiveBranchID)
			if e != nil {
				return task, e
			}
			if branch.Target.EngineID != "alva" {
				return task, errors.New("worker checkpoints require an Alva worker")
			}
			if expectedRouteKey != "" && expectedRouteKey != hub.RouteKey(branch.Target) {
				return task, errors.New("review route changed before queue admission")
			}
			requiredBranch = current.ActiveBranchID
		}
		if current.ActiveBranchID != requiredBranch {
			return task, errors.New("Worker draft branch changed before queue admission; draft retained")
		}
	}
	if composer != nil {
		if err = validateWorkerComposerInput(ctx, tx, w.SessionID, *composer); err != nil {
			return task, err
		}
	}
	var local, global int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_worker_tasks WHERE worker=? AND status=?`, id, hub.TaskQueued).Scan(&local); err != nil {
		return task, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_worker_tasks WHERE status=?`, hub.TaskQueued).Scan(&global); err != nil {
		return task, err
	}
	if local >= 32 || global >= 256 {
		return task, errors.New("queued task budget reached: 32 per Worker, 256 globally")
	}
	for _, depID := range dependsOn {
		var depCount int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_worker_tasks WHERE team=? AND id=?`, team, depID).Scan(&depCount); err != nil {
			return task, err
		}
		if depCount == 0 {
			return task, errors.New("dependency task does not exist in this team: " + depID)
		}
	}
	tid, err := hub.NewID("task-")
	if err != nil {
		return task, err
	}
	task = hub.WorkerTask{ID: tid, TeamID: team, WorkerID: id, Scope: scope, Checkpoint: assignment.Checkpoint, BriefPattern: assignment.BriefPattern, Supervise: assignment.Supervise, ReviewCount: assignment.ReviewCount, SupervisorTaskID: assignment.SupervisorTaskID, Claims: append([]hub.ResourceClaim(nil), claims...), Status: hub.TaskQueued, CreatedAt: now(), RequiredBranchID: requiredBranch, ComposerInput: composer, DependsOn: append([]string(nil), dependsOn...)}
	data, err := body(task)
	if err != nil {
		return task, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO hub_worker_tasks(id,team,worker,status,data) VALUES(?,?,?,?,?)`, tid, team, id, task.Status, data)
	if err != nil {
		return task, err
	}
	seq, err := result.LastInsertId()
	if err != nil {
		return task, err
	}
	task.Sequence = uint64(seq)
	if expectedRouteKey != "" || expectedAuthFP != "" {
		if err = writeStoredTask(ctx, tx, storedWorkerTask{
			WorkerTask:              task,
			ExpectedRouteKey:        expectedRouteKey,
			ExpectedAuthFingerprint: expectedAuthFP,
		}); err != nil {
			return task, err
		}
	} else if err = writeTask(ctx, tx, task); err != nil {
		return task, err
	}
	w.Lifecycle = hub.WorkerActive
	return task, writeWorker(ctx, tx, w)
}

// Only a lead can attach an assignment, and only to a different worker's
// already existing communication-only task. No mutable names or role prompts
// select the reviewer. Recheck on claim so an old task cannot be retargeted.
func supervisorStatus(ctx context.Context, tx *sql.Tx, team, worker, id string) (engine.Outcome, error) {
	var st engine.Outcome
	err := tx.QueryRowContext(ctx, `SELECT t.status FROM hub_worker_tasks t JOIN hub_workers w ON w.team=t.team AND w.id=t.worker
	WHERE t.team=? AND t.id=? AND t.worker<>? AND w.state=? AND json_extract(t.data,'$.supervise')=1`, team, id, worker, hub.WorkerActive).Scan(&st)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return st, err
}

// Keep the admission count on the supervisor row. This is independent
// of elapsed history and updated in the report's queue transaction.
func adjustReportCount(ctx context.Context, tx *sql.Tx, team, id string, delta int) error {
	parent, err := read[storedWorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE team=? AND id=?`, team, id)
	if err != nil || parent.ReviewCount == 0 {
		return err
	}
	parent.AssignedReports += delta
	if parent.AssignedReports < 0 || parent.AssignedReports > parent.ReviewCount {
		return errors.New("supervisor review_count reached")
	}
	return writeStoredTask(ctx, tx, parent)
}

func queuedTask(ctx context.Context, tx *sql.Tx, lead, team, worker, id string) (hub.WorkerTask, error) {
	if _, err := teamRecord(ctx, tx, lead, team); err != nil {
		return hub.WorkerTask{}, err
	}
	if _, err := workerRecord(ctx, tx, team, worker); err != nil {
		return hub.WorkerTask{}, err
	}
	task, err := read[hub.WorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE id=? AND worker=? AND team=?`, id, worker, team)
	if err != nil {
		return task, err
	}
	if task.Status != hub.TaskQueued {
		return task, errors.New("only an unconsumed queued task can be edited/cancelled")
	}
	return task, nil
}
func (s *Store) EditQueuedTask(ctx context.Context, lead, team, worker, id, scope string, claims []hub.ResourceClaim) (providerResult0 error) {
	defer func() {
		providerResult0 = normalizeStoreError(providerResult0)
	}()
	explicitClaims := len(claims) > 0
	if !explicitClaims {
		claims = []hub.ResourceClaim{{Path: ".", Write: true}}
	}
	if err := hub.ValidateTask(scope, claims); err != nil {
		return err
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		task, err := queuedTask(ctx, tx, lead, team, worker, id)
		if err != nil {
			return err
		}
		if task.ComposerInput != nil && task.ComposerInput.UserText != task.Scope {
			return errors.New("queued Worker composer task identity is corrupt")
		}
		task.Scope = scope
		if task.Supervise {
			if explicitClaims {
				return errors.New("a supervisor cannot take file claims")
			}
			claims = nil
		}
		task.Claims = append([]hub.ResourceClaim(nil), claims...)
		if task.ComposerInput != nil {
			input := task.ComposerInput
			if !strings.HasPrefix(input.Prompt, input.UserText) {
				return errors.New("queued Worker composer prefix is corrupt")
			}
			input.Prompt = scope + strings.TrimPrefix(input.Prompt, input.UserText)
			input.UserText = scope
			if len(input.Prompt) > 64<<10 {
				return errors.New("edited Worker composer prompt exceeds 64 KiB")
			}
		}
		return writeTask(ctx, tx, task)
	})
}
func (s *Store) CancelQueuedTask(ctx context.Context, lead, team, worker, id string) (providerResult0 error) {
	defer func() {
		providerResult0 = normalizeStoreError(providerResult0)
	}()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		task, err := queuedTask(ctx, tx, lead, team, worker, id)
		if err != nil {
			return err
		}
		if task.SupervisorTaskID != "" {
			if err = adjustReportCount(ctx, tx, team, task.SupervisorTaskID, -1); err != nil {
				return err
			}
		}
		task.Status = engine.Cancelled
		task.EndedAt = now()
		if err = writeTask(ctx, tx, task); err != nil {
			return err
		}
		s.clearInferredWorkerRunnable(worker)
		return nil
	})
}
func (s *Store) WorkerTasks(ctx context.Context, lead, team, worker string, after uint64, limit int) (providerResult0 hub.WorkerTaskPage, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	var page hub.WorkerTaskPage
	if limit < 1 || limit > 32 {
		return page, errors.New("task page must be 1..32")
	}
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamRecord(ctx, tx, lead, team); err != nil {
			return err
		}
		if _, err := workerRecord(ctx, tx, team, worker); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT data FROM hub_worker_tasks WHERE team=? AND worker=? AND seq>? ORDER BY seq LIMIT ?`, team, worker, after, limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var data []byte
			if err = rows.Scan(&data); err != nil {
				return err
			}
			if len(page.Tasks) == limit {
				page.HasMore = true
				break
			}
			var task hub.WorkerTask
			if len(data) > 128<<10 || json.Unmarshal(data, &task) != nil {
				return errors.New("task record corrupt")
			}
			page.Tasks = append(page.Tasks, task)
			page.Next = task.Sequence
		}
		return rows.Err()
	})
	return page, err
}
func absoluteClaims(workspace string, claims []hub.ResourceClaim) []hub.ResourceClaim {
	out := make([]hub.ResourceClaim, 0, len(claims))
	for _, claim := range claims {
		out = append(out, hub.ResourceClaim{Path: filepath.Join(workspace, claim.Path), Write: claim.Write})
	}
	return out
}
func taskClaimsConflict(wa string, a []hub.ResourceClaim, wb string, b []hub.ResourceClaim) bool {
	for _, l := range absoluteClaims(wa, a) {
		for _, r := range absoluteClaims(wb, b) {
			if !(l.Write || r.Write) {
				continue
			}
			rel, err := filepath.Rel(l.Path, r.Path)
			if err == nil && (rel == "." || filepath.IsLocal(rel)) {
				return true
			}
			rel, err = filepath.Rel(r.Path, l.Path)
			if err == nil && (rel == "." || filepath.IsLocal(rel)) {
				return true
			}
		}
	}
	return false
}
func (s *Store) ClaimWorkerTask(ctx context.Context, lead, team, worker string) (providerResult0 hub.WorkerClaim, providerResult1 error) {
	return s.claimWorkerTask(ctx, lead, team, worker, "")
}

// ClaimWorkerTaskExpected claims the queued head task only if its ID matches
// expectedTaskID (when non-empty), closing the verify-to-claim race window.
func (s *Store) ClaimWorkerTaskExpected(ctx context.Context, lead, team, worker, expectedTaskID string) (providerResult0 hub.WorkerClaim, providerResult1 error) {
	return s.claimWorkerTask(ctx, lead, team, worker, expectedTaskID)
}

func (s *Store) claimWorkerTask(ctx context.Context, lead, team, worker, expectedTaskID string) (providerResult0 hub.WorkerClaim, providerResult1 error) {
	defer func() {
		providerResult1 = normalizeStoreError(providerResult1)
	}()
	var result hub.WorkerClaim
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		t, err := teamRecord(ctx, tx, lead, team)
		if err != nil {
			return err
		}
		wRecord, err := storedWorkerRecord(ctx, tx, team, worker)
		if err != nil {
			return err
		}
		w := wRecord.Worker
		if t.Status != "active" || w.Lifecycle != hub.WorkerActive {
			s.SetWorkerRunnable(worker, false)
			result.Dormant = true
			return nil
		}
		task, err := read[hub.WorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE worker=? AND team=? AND status=? ORDER BY seq LIMIT 1`, worker, team, hub.TaskQueued)
		if errors.Is(err, sql.ErrNoRows) {
			s.clearInferredWorkerRunnable(worker)
			return nil
		}
		if err != nil {
			return err
		}
		if expectedTaskID != "" && task.ID != expectedTaskID {
			return errors.New("queued Worker head task changed before claim")
		}
		result.Task = task
		current, err := read[hub.Session](ctx, tx, liveSessionQuery, w.SessionID)
		if err != nil {
			return err
		}
		if hub.BlocksInput(current.Status) {
			return errors.New("Worker already has actual execution")
		}
		if task.RequiredBranchID != "" && task.RequiredBranchID != current.ActiveBranchID {
			return errors.New("queued Worker draft belongs to a parked branch; return to its saved branch or explicitly cancel/requeue the task, no attachment replay on another route")
		}
		// A report and its supervisor must overlap. The supervisor is not
		// a prerequisite that should have finished.
		if task.SupervisorTaskID != "" {
			status, e := supervisorStatus(ctx, tx, team, worker, task.SupervisorTaskID)
			if e != nil {
				return e
			}
			switch status {
			case hub.Running:
			case hub.TaskQueued:
				result.BlockedBy = append(result.BlockedBy, task.SupervisorTaskID)
			default:
				result.BlockedOn = hub.WorkerDependencyFailed
				result.BlockedBy = append(result.BlockedBy, "supervisor:"+task.SupervisorTaskID)
			}
		}
		// Enforce task DAG dependencies before acquiring resource claims.
		for _, depID := range task.DependsOn {
			var depStatus string
			depErr := tx.QueryRowContext(ctx, `SELECT status FROM hub_worker_tasks WHERE team=? AND id=?`, team, depID).Scan(&depStatus)
			if depErr != nil {
				if !errors.Is(depErr, sql.ErrNoRows) {
					return depErr
				}
				result.BlockedOn = hub.WorkerDependencyFailed
				result.BlockedBy = append(result.BlockedBy, "missing:"+depID)
				continue
			}
			if engine.Outcome(depStatus) != engine.Succeeded {
				switch engine.Outcome(depStatus) {
				case engine.Failed, engine.Cancelled, engine.Interrupted:
					result.BlockedOn = hub.WorkerDependencyFailed
					result.BlockedBy = append(result.BlockedBy, "failed:"+depID)
				default:
					result.BlockedBy = append(result.BlockedBy, depID)
				}
			}
		}
		if len(result.BlockedBy) > 0 {
			if result.BlockedOn == "" {
				result.BlockedOn = hub.WorkerBlockDependency
			}
			s.noteWorkerBlocked(worker, task.ID, time.Now())
			return nil
		}
		// Running and waiting tasks always hold their path claims. An older
		// queued head reserves path claims only while its Worker is resumed and
		// runnable; an enqueue-only unresumed Worker never starves another.
		rows, err := tx.QueryContext(ctx, `SELECT t.data,s.data FROM hub_worker_tasks t JOIN hub_workers w ON w.id=t.worker JOIN hub_teams g ON g.id=t.team JOIN hub_sessions s ON s.id=w.session WHERE t.id<>? AND (t.status IN (?,?) OR (t.status=? AND t.seq<? AND w.state=? AND g.status='active' AND (coalesce(json_extract(t.data,'$.required_branch_id'),'')='' OR json_extract(t.data,'$.required_branch_id')=json_extract(s.data,'$.active_branch_id')) AND NOT EXISTS(SELECT 1 FROM hub_worker_tasks h WHERE h.worker=t.worker AND h.status=? AND h.seq<t.seq))) ORDER BY t.seq LIMIT 321`, task.ID, hub.Running, engine.Waiting, hub.TaskQueued, task.Sequence, hub.WorkerActive, hub.TaskQueued)
		if err != nil {
			return err
		}
		nowTime := time.Now()
		count := 0
		for rows.Next() {
			count++
			var td, sd []byte
			var other hub.WorkerTask
			var session hub.Session
			if err = rows.Scan(&td, &sd); err != nil {
				break
			}
			if len(td) > 128<<10 || len(sd) > 128<<10 || json.Unmarshal(td, &other) != nil || json.Unmarshal(sd, &session) != nil {
				err = errors.New("claim metadata corrupt")
				break
			}
			if other.Status == hub.TaskQueued && !s.isWorkerHeadRunnable(other.WorkerID, other.ID, nowTime) {
				continue
			}
			if taskClaimsConflict(current.Workspace, task.Claims, session.Workspace, other.Claims) {
				result.BlockedBy = append(result.BlockedBy, other.ID)
			}
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return err
		}
		if count > 320 {
			return errors.New("resource reservation budget exceeded")
		}
		if len(result.BlockedBy) > 0 {
			result.BlockedOn = hub.WorkerBlockResources
			s.noteWorkerBlocked(worker, task.ID, nowTime)
			return nil
		}
		input := hub.ComposerTurnInput{Prompt: task.Scope, UserText: task.Scope}
		if task.ComposerInput != nil {
			input = *task.ComposerInput
			if input.UserText != task.Scope {
				return errors.New("queued Worker composer task identity is corrupt")
			}
			if err = validateWorkerComposerInput(ctx, tx, w.SessionID, input); err != nil {
				return err
			}
		}
		if task.ReviewCount > 0 {
			input.Prompt += "\n\n[Supervisor assignment. " + strconv.Itoa(task.ReviewCount) + " report tasks. Samples arrive automatically. Handle only open checks. Coordinate with peers as needed before your final guide. Use check_in only for unresolved decisions. Your last guide ends supervision.]"
		} else if task.Supervise {
			input.Prompt += "\n\n[Supervisor assignment. Only team communications. Check your direct reports during work. Use review(timeout_ms=20000) to wait for samples. Correct locally via guide. Escalate only decisions beyond your remit via check_in. Do not forward private details.]"
		}
		if task.SupervisorTaskID != "" {
			input.Prompt += "\n\n[Your check_in goes only to the supervisor assigned to this task.]"
		}
		if task.Checkpoint != "" || task.BriefPattern != "" {
			if _, err = hub.ParseWorkerCheckpoint(task.Checkpoint, task.BriefPattern); err != nil {
				return err
			}
			input.Prompt += "\n\n[Required worker checkpoint before changes or delivery. If the requested sample is already available, call hub_team check_in alone now. Otherwise read only the missing evidence first. Do not search history or use a shell to reconfirm supplied facts. Wait for guidance. This requirement grants no permissions.]\n" + task.Checkpoint
			if task.BriefPattern != "" {
				input.Prompt += "\nEvery check_in body must match this entire RE2 pattern. Send only the matching sample without commentary, quotes or source records: " + task.BriefPattern
			}
		}
		if wRecord.CompanionRole != "" {
			prefix := "[Delegated Companion Profile: " + wRecord.CompanionName + "; revision " + strconv.FormatUint(wRecord.CompanionRevision, 10) + ". This role text grants no tools, files or permissions.]\n" + wRecord.CompanionRole + "\n\n"
			if len(prefix)+len(input.Prompt) <= 64<<10 {
				input.Prompt = prefix + input.Prompt
			}
		}
		claim, err := beginComposerTurn(ctx, tx, w.SessionID, input)
		if err != nil {
			return err
		}
		task.Status = hub.Running
		task.TurnID = claim.Turn.ID
		if err = writeTask(ctx, tx, task); err != nil {
			return err
		}
		if err = refreshWorkerHandoff(ctx, tx, &claim); err != nil {
			return err
		}
		s.clearInferredWorkerRunnable(worker)
		result.Task = task
		result.Claim = &claim
		return nil
	})
	return result, err
}

// resumeWorkerTask transitions a waiting Worker task back to running inside
// BeginWaitResume so resumed turns report running status until they settle.
func resumeWorkerTask(ctx context.Context, tx *sql.Tx, turnID string) error {
	task, err := read[hub.WorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE turn=?`, turnID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if task.Status == engine.Waiting {
		task.Status = hub.Running
		return writeTask(ctx, tx, task)
	}
	return nil
}

// settleWorkerTask runs in the same transaction as the authoritative Turn edge.
// It does not infer changed files, tests or successful tool effects from prose.
func settleWorkerTask(ctx context.Context, tx *sql.Tx, turn hub.Turn) error {
	task, err := read[hub.WorkerTask](ctx, tx, `SELECT data FROM hub_worker_tasks WHERE turn=?`, turn.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if turn.Status == engine.Waiting {
		if task.Status != hub.Running && task.Status != engine.Waiting {
			return errors.New("worker task settlement is stale")
		}
		if task.Status == engine.Waiting {
			return nil
		}
		task.Status = engine.Waiting
		if err = writeTask(ctx, tx, task); err != nil {
			return err
		}
		team, err := read[hub.TeamRun](ctx, tx, `SELECT data FROM hub_teams WHERE id=?`, task.TeamID)
		if err != nil {
			return err
		}
		data, err := body(hub.HistoryEntry{SessionID: team.LeadSessionID, Time: now(), Timeline: &hub.TimelineEvent{Kind: "worker_waiting", Text: "Worker " + task.WorkerID + " task " + task.ID + " → waiting; actual Turn " + turn.ID + ". Review Worker approval or wait checkpoint."}})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO hub_events(session,data) VALUES(?,?)`, team.LeadSessionID, data)
		return err
	}
	if task.Status != hub.Running && task.Status != engine.Waiting {
		return errors.New("worker task settlement is stale")
	}
	task.Status = turn.Status
	task.EndedAt = now()
	task.Outcome = &hub.WorkerOutcome{Status: turn.Status, TurnID: turn.ID, Summary: "Actual product Turn reached " + string(turn.Status), Processing: "Real terminal status only. Changed files and verification were not independently reported; no success evidence inferred from chat."}
	// Select only a genuine completed assistant message from this terminal
	// attempt. Reasoning, tool I/O, prior attempts and prose about tests are not
	// promoted into result or verification facts. The durable sequence retains
	// an exact route back to the original product evidence.
	rows, err := tx.QueryContext(ctx, `SELECT seq,data FROM hub_events WHERE turn=? AND attempt=? ORDER BY seq DESC LIMIT 64`, turn.ID, turn.ActiveAttemptID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var sequence uint64
		var data []byte
		var entry hub.HistoryEntry
		if err = rows.Scan(&sequence, &data); err != nil {
			break
		}
		if len(data) > 128<<10 || json.Unmarshal(data, &entry) != nil {
			err = errors.New("Worker outcome history corrupt")
			break
		}
		if entry.Event.Kind == engine.Message && entry.Event.Text != "" {
			text := entry.Event.Text
			if len(text) > 4096 {
				text = text[:4096]
				for !utf8.ValidString(text) {
					text = text[:len(text)-1]
				}
				text += " [excerpt; retrieve result_sequence]"
			}
			task.Outcome.Summary = text
			task.Outcome.ResultSequence = sequence
			task.Outcome.Processing = "Selected actual terminal-attempt assistant answer, up to 4 KiB. Changed files and verification are not independently reported or inferred from this prose."
			break
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = writeTask(ctx, tx, task); err != nil {
		return err
	}
	team, err := read[hub.TeamRun](ctx, tx, `SELECT data FROM hub_teams WHERE id=?`, task.TeamID)
	if err != nil {
		return err
	}
	data, err := body(hub.HistoryEntry{SessionID: team.LeadSessionID, Time: now(), Timeline: &hub.TimelineEvent{Kind: "worker_outcome", Text: "Worker " + task.WorkerID + " task " + task.ID + " → " + string(task.Status) + "; actual Turn " + turn.ID + ". Inspect Worker evidence explicitly."}})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO hub_events(session,data) VALUES(?,?)`, team.LeadSessionID, data)
	return err
}

var _ hub.TeamStore = (*Store)(nil)
var _ hub.ComposerWorkerDraftStore = (*Store)(nil)
