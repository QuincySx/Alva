package product

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// ErrWorkerRouteChanged pauses a Worker pump when the saved connection's
// endpoint, protocol, credential revision, or header set drifted after enqueue.
var ErrWorkerRouteChanged = errors.New("Worker connection endpoint, protocol, credentials, or headers changed since task was queued; review and re-enqueue")

type workerPump struct {
	blockedOn hub.WorkerBlockReason // protected by TeamCoordinator.mu
	cancel    context.CancelFunc
	exited    chan struct{}
	kick      chan struct{}
}
type WorkerPumpStatus struct {
	BlockedOn hub.WorkerBlockReason `json:"blocked_on,omitempty"`
	Active    bool                  `json:"active"`
	Error     string                `json:"error,omitempty"`
}
type TeamCoordinator struct {
	split          botSplitChat
	Store          hub.TeamStore
	runtime        *hub.Runtime
	verifyTaskAuth func(ctx context.Context, lead, team, worker string) (string, error)
	enqueuePinned  func(ctx context.Context, lead, team, worker, scope string, claims []hub.ResourceClaim) (hub.WorkerTask, error)
	onClose        func(ctx context.Context) error
	mu             sync.Mutex
	pumps          map[string]*workerPump
	problems       map[string]string
	stopping       map[string]bool
	digestSeq      map[string]uint64
	digestFP       map[string][sha256.Size]byte
	workerLastSeq  map[string]uint64
	closed         bool
}

func NewTeamCoordinator(store hub.TeamStore, runtime *hub.Runtime) *TeamCoordinator {
	return &TeamCoordinator{
		Store:         store,
		runtime:       runtime,
		pumps:         make(map[string]*workerPump),
		problems:      make(map[string]string),
		stopping:      make(map[string]bool),
		digestSeq:     make(map[string]uint64),
		digestFP:      make(map[string][sha256.Size]byte),
		workerLastSeq: make(map[string]uint64),
	}
}

// ObserveDigest advances a viewer's cursor when its visible state changes.
// Retain only a bounded fingerprint, never queue text or private details.
func (t *TeamCoordinator) ObserveDigest(viewerID, fingerprint string) uint64 {
	sum := sha256.Sum256([]byte(fingerprint))
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.digestSeq == nil {
		t.digestSeq = make(map[string]uint64)
		t.digestFP = make(map[string][sha256.Size]byte)
	}
	seq := t.digestSeq[viewerID]
	if seq == 0 || t.digestFP[viewerID] != sum {
		seq = max(seq+1, uint64(time.Now().UnixMilli()))
		t.digestSeq[viewerID] = seq
		t.digestFP[viewerID] = sum
	}
	return seq
}

func (t *TeamCoordinator) workerSeqHint(workerID string) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.workerLastSeq[workerID]
}

func (t *TeamCoordinator) setWorkerSeqHint(workerID string, seq uint64) {
	if seq == 0 {
		return
	}
	t.mu.Lock()
	if t.workerLastSeq == nil {
		t.workerLastSeq = make(map[string]uint64)
	}
	if seq > t.workerLastSeq[workerID] {
		t.workerLastSeq[workerID] = seq
	}
	t.mu.Unlock()
}

func (t *TeamCoordinator) latestTaskSummary(ctx context.Context, lead, teamID, workerID string) (hub.WorkerTask, bool, error) {
	if t == nil || t.Store == nil {
		return hub.WorkerTask{}, false, errors.New("team store unavailable")
	}
	hint := t.workerSeqHint(workerID)
	var after uint64
	if hint > 0 {
		after = hint - 1
	}
	var latest hub.WorkerTask
	found := false
	for range 16 {
		page, err := t.Store.WorkerTasks(ctx, lead, teamID, workerID, after, 32)
		if err != nil {
			return hub.WorkerTask{}, false, err
		}
		if len(page.Tasks) > 0 {
			latest = page.Tasks[len(page.Tasks)-1]
			found = true
			t.setWorkerSeqHint(workerID, latest.Sequence)
		}
		if !page.HasMore || page.Next <= after {
			break
		}
		after = page.Next
	}
	return latest, found, nil
}
func boundedProblem(err error) string {
	s := err.Error()
	if len(s) > 4096 {
		s = s[:4096]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}
func (t *TeamCoordinator) Status(worker string) WorkerPumpStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := WorkerPumpStatus{Error: t.problems[worker]}
	if p := t.pumps[worker]; p != nil {
		out.Active = true
		out.BlockedOn = p.blockedOn
	}
	return out
}

// Resume requires an explicit action after process restart. Queued tasks are
// durable, but merely opening a store or observing a Team never executes them.
func (t *TeamCoordinator) Resume(ctx context.Context, lead, team, worker string) error {
	detail, err := t.Store.Team(ctx, lead, team)
	if err != nil {
		return err
	}
	var found bool
	for _, w := range detail.Workers {
		if w.ID == worker && w.Lifecycle == hub.WorkerActive {
			found = true
		}
	}
	if !found || detail.Team.Status != "active" {
		return hub.ErrWorkerDormant
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errors.New("Team execution owner is closed")
	}
	if t.stopping[worker] {
		return errors.New("Worker stop is still awaiting its actual owner")
	}
	if p := t.pumps[worker]; p != nil {
		select {
		case p.kick <- struct{}{}:
		default:
		}
		return nil
	}
	if len(t.pumps) >= 32 {
		return errors.New("Team execution pump budget exhausted (32)")
	}
	owner, cancel := context.WithCancel(context.Background())
	pump := &workerPump{cancel: cancel, exited: make(chan struct{}), kick: make(chan struct{}, 1)}
	delete(t.problems, worker)
	t.pumps[worker] = pump
	go func() {
		defer func() {
			cancel()
			t.mu.Lock()
			if t.pumps[worker] == pump {
				delete(t.pumps, worker)
			}
			t.mu.Unlock()
			close(pump.exited)
		}()
		for {
			if owner.Err() != nil {
				return
			}
			t.mu.Lock()
			stopping := t.stopping[worker]
			t.mu.Unlock()
			if stopping {
				// An execution-bound Stop must validate its owner before it can
				// cancel this pump. Freeze the next claim until that review ends.
				select {
				case <-owner.Done():
					return
				case <-pump.kick:
				}
				continue
			}
			var expectedTaskID string
			if t.verifyTaskAuth != nil {
				var authErr error
				expectedTaskID, authErr = t.verifyTaskAuth(owner, lead, team, worker)
				if authErr != nil {
					t.mu.Lock()
					delete(t.pumps, worker)
					if len(t.problems) >= 64 {
						for id := range t.problems {
							delete(t.problems, id)
							break
						}
					}
					t.problems[worker] = boundedProblem(authErr)
					t.mu.Unlock()
					return
				}
			}
			task, done, err := t.runtime.StartWorkerTaskExpected(owner, lead, team, worker, expectedTaskID)
			var blocked hub.WorkerBlockReason
			switch {
			case errors.Is(err, hub.ErrWorkerDependencyBlocked):
				blocked = hub.WorkerBlockDependency
			case errors.Is(err, hub.ErrWorkerResourcesBlocked):
				blocked = hub.WorkerBlockResources
			}
			t.mu.Lock()
			pump.blockedOn = blocked
			t.mu.Unlock()
			if blocked != "" {
				timer := time.NewTimer(250 * time.Millisecond)
				select {
				case <-owner.Done():
					timer.Stop()
					return
				case <-pump.kick:
					timer.Stop()
				case <-timer.C:
				}
				continue
			}
			if err != nil {
				// Atomically resolve Resume's kick and remove the drained owner.
				t.mu.Lock()
				select {
				case <-pump.kick:
					t.mu.Unlock()
					continue
				default:
				}
				delete(t.pumps, worker)
				if !errors.Is(err, hub.ErrWorkerQueueEmpty) && !errors.Is(err, hub.ErrWorkerDormant) {
					if len(t.problems) >= 64 {
						for id := range t.problems {
							delete(t.problems, id)
							break
						}
					}
					t.problems[worker] = boundedProblem(err)
				}
				t.mu.Unlock()
				return
			}
			runErr := <-done
			if runErr != nil && task.SupervisorTaskID != "" {
				t.split.reportFailed(team, task.SupervisorTaskID, task.ID)
			}
			// Kick peer worker pumps in case a downstream task depended on this task.
			t.mu.Lock()
			for peerID, peerPump := range t.pumps {
				if peerID != worker {
					select {
					case peerPump.kick <- struct{}{}:
					default:
					}
				}
			}
			t.mu.Unlock()
			if runErr != nil {
				t.mu.Lock()
				if len(t.problems) < 64 {
					t.problems[worker] = boundedProblem(runErr)
				}
				select {
				case <-pump.kick:
					t.mu.Unlock()
					continue
				default:
				}
				delete(t.pumps, worker)
				t.mu.Unlock()
				return
			}
		}
	}()
	return nil
}
func (t *TeamCoordinator) Stop(ctx context.Context, lead, team, worker string) error {
	return t.stop(ctx, lead, team, worker, "")
}

// StopExecution preserves a UI observation of the physical owner across the
// Team read and pump coordination; stale actions cannot cancel its successor.
func (t *TeamCoordinator) StopExecution(ctx context.Context, lead, team, worker, executionID string) error {
	if executionID == "" {
		return errors.New("Worker execution identity required")
	}
	return t.stop(ctx, lead, team, worker, executionID)
}

func (t *TeamCoordinator) stop(ctx context.Context, lead, team, worker, executionID string) error {
	detail, err := t.Store.Team(ctx, lead, team)
	if err != nil {
		return err
	}
	var sid string
	for _, w := range detail.Workers {
		if w.ID == worker {
			sid = w.SessionID
		}
	}
	if sid == "" {
		return errors.New("Worker is not owned by this Team")
	}
	t.mu.Lock()
	if t.stopping[worker] {
		t.mu.Unlock()
		return errors.New("Worker stop already in progress")
	}
	t.stopping[worker] = true
	pump := t.pumps[worker]
	defer func() {
		t.mu.Lock()
		delete(t.stopping, worker)
		if pump != nil {
			select {
			case pump.kick <- struct{}{}:
			default:
			}
		}
		t.mu.Unlock()
	}()
	if pump != nil && executionID == "" {
		pump.cancel()
	}
	t.mu.Unlock()
	// Cancel only this actual Worker owner. A missing active generation is not
	// a fabricated cancelled outcome; the durable Turn remains authoritative.
	var cancelErr error
	if executionID == "" {
		cancelErr = t.runtime.CancelAndWait(ctx, sid)
	} else {
		cancelErr = t.runtime.CancelExecutionAndWait(ctx, sid, executionID)
		if errors.Is(cancelErr, hub.ErrSessionNotRunning) {
			return cancelErr
		}
		if pump != nil {
			pump.cancel()
		}
	}
	if pump != nil {
		select {
		case <-pump.exited:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if errors.Is(cancelErr, hub.ErrSessionNotRunning) {
		return nil
	}
	return cancelErr
}
func (t *TeamCoordinator) Close(ctx context.Context) error {
	t.mu.Lock()
	t.closed = true
	pumps := make([]*workerPump, 0, len(t.pumps))
	for _, p := range t.pumps {
		p.cancel()
		pumps = append(pumps, p)
	}
	t.mu.Unlock()
	t.split.close()
	for _, p := range pumps {
		select {
		case <-p.exited:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if t.onClose != nil {
		return t.onClose(ctx)
	}
	return nil
}

// WorkerAddOptions configures optional cross-workspace and CompanionProfile
// delegation when creating a Team Worker.
type WorkerAddOptions struct {
	Target                    hub.Target
	Workspace                 string
	CompanionID               string
	AccountAndBillingApproved bool
}

type workerWorkspaceStore interface {
	AddWorkerInWorkspace(ctx context.Context, lead, team, name, workspace string, target hub.Target) (hub.Worker, error)
}

type workerSeededStore interface {
	AddWorkerSeeded(ctx context.Context, lead, team, name, workspace, companionID string, companionRevision uint64, companionName, companionRole string, target hub.Target) (hub.Worker, error)
}

type workerTaskAuthPinStore interface {
	PinWorkerTaskAuth(ctx context.Context, lead, team, worker, taskID, routeKey, authFingerprint string) error
	WorkerHeadAuthPin(ctx context.Context, lead, team, worker string) (taskID, routeKey, authFingerprint string, err error)
}

type workerPinnedEnqueueStore interface {
	EnqueueWorkerPinned(ctx context.Context, lead, team, worker, scope string, claims []hub.ResourceClaim, routeKey, authFingerprint string) (hub.WorkerTask, error)
}

func (s *HubService) AddWorker(ctx context.Context, lead, team, name string, target hub.Target, accountAndBillingApproved bool) (hub.Worker, error) {
	return s.AddWorkerWithOptions(ctx, lead, team, name, WorkerAddOptions{
		Target:                    target,
		AccountAndBillingApproved: accountAndBillingApproved,
	})
}

// AddWorkerWithOptions creates a durable Worker, optionally targeting an
// explicitly approved project workspace and/or seeding its role/workspace/target
// snapshot from a saved enabled CompanionProfile.
func (s *HubService) AddWorkerWithOptions(ctx context.Context, lead, team, name string, opts WorkerAddOptions) (hub.Worker, error) {
	if s.Teams == nil {
		return hub.Worker{}, errors.New("durable Team service unavailable")
	}
	if !opts.AccountAndBillingApproved {
		return hub.Worker{}, errors.New("Worker account/billing route requires explicit approval")
	}

	target := opts.Target
	workspace := strings.TrimSpace(opts.Workspace)
	var companionProfile *hub.CompanionProfile
	var allowedCompanionWorkspace string

	if opts.CompanionID != "" {
		if s.Companions == nil {
			return hub.Worker{}, errors.New("companion service unavailable")
		}
		profile, err := s.Companions.Read(ctx, hub.LocalCompanionOwner, opts.CompanionID)
		if err != nil {
			return hub.Worker{}, err
		}
		if !profile.Enabled || profile.Deleted {
			return hub.Worker{}, hub.ErrCompanionDisabled
		}
		companionProfile = &profile
		target = profile.Target
		if strings.TrimSpace(name) == "" {
			name = profile.Name
		}
		if profile.Workspace != "" {
			if canonical, cErr := canonicalExistingDir(profile.Workspace); cErr == nil {
				allowedCompanionWorkspace = canonical
			}
		}
		if workspace == "" && allowedCompanionWorkspace != "" {
			workspace = allowedCompanionWorkspace
		}
	}

	if s.ValidateTarget(target) != nil {
		return hub.Worker{}, errors.New("Worker target is not one of the actually configured engine routes")
	}

	if workspace != "" {
		canonical, err := s.validateApprovedWorkerWorkspace(ctx, lead, workspace, allowedCompanionWorkspace)
		if err != nil {
			return hub.Worker{}, err
		}
		workspace = canonical
	}

	var (
		worker hub.Worker
		err    error
	)
	switch {
	case companionProfile != nil:
		seededStore, ok := s.Teams.Store.(workerSeededStore)
		if !ok {
			return hub.Worker{}, errors.New("durable store does not support companion-seeded Workers")
		}
		worker, err = seededStore.AddWorkerSeeded(ctx, lead, team, name, workspace, companionProfile.ID, companionProfile.Revision, companionProfile.Name, companionProfile.Role, target)
	case workspace != "":
		wsStore, ok := s.Teams.Store.(workerWorkspaceStore)
		if !ok {
			return hub.Worker{}, errors.New("durable store does not support explicit Worker workspaces")
		}
		worker, err = wsStore.AddWorkerInWorkspace(ctx, lead, team, name, workspace, target)
	default:
		worker, err = s.Teams.Store.AddWorker(ctx, lead, team, name, target)
	}
	if err != nil {
		return hub.Worker{}, err
	}
	if companionProfile != nil && target.EngineID == "alva" {
		if err = s.Store.SetPermissionPolicy(ctx, worker.SessionID, companionProfile.PermissionPolicy, false); err != nil {
			return hub.Worker{}, err
		}
	}
	return worker, nil
}

func canonicalExistingDir(raw string) (string, error) {
	if raw == "" || len(raw) > 4096 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) || !filepath.IsAbs(raw) {
		return "", errors.New("worker workspace must be a bounded absolute directory path")
	}
	clean := filepath.Clean(raw)
	canonical, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", errors.New("worker workspace must be an existing directory")
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return "", errors.New("worker workspace must be an existing directory")
	}
	return canonical, nil
}

func (s *HubService) validateApprovedWorkerWorkspace(ctx context.Context, lead, rawWorkspace, allowedCompanionWorkspace string) (string, error) {
	canonical, err := canonicalExistingDir(rawWorkspace)
	if err != nil {
		return "", err
	}
	if allowedCompanionWorkspace != "" && canonical == allowedCompanionWorkspace {
		return canonical, nil
	}
	if leadDetail, err := s.Store.Detail(ctx, lead); err == nil && leadDetail.Session.Workspace != "" {
		if leadCanonical, cErr := canonicalExistingDir(leadDetail.Session.Workspace); cErr == nil && leadCanonical == canonical {
			return canonical, nil
		} else if filepath.Clean(leadDetail.Session.Workspace) == canonical {
			return canonical, nil
		}
	}
	if s.DeveloperWorkspaces != nil {
		if repos, rErr := s.DeveloperWorkspaces.Repositories(ctx); rErr == nil {
			for _, repo := range repos {
				if repo.Path == canonical {
					return canonical, nil
				}
				if wts, wErr := s.DeveloperWorkspaces.Worktrees(ctx, repo.ID); wErr == nil {
					for _, wt := range wts {
						if wt.Path == canonical {
							return canonical, nil
						}
					}
				}
			}
		}
	} else if repoStore, ok := s.Store.(hub.DeveloperRepositoryStore); ok {
		if repos, rErr := repoStore.ListDeveloperRepositories(ctx); rErr == nil {
			for _, repo := range repos {
				if repo.Path == canonical {
					return canonical, nil
				}
			}
		}
	}
	if s.Settings != nil {
		if approvals, aErr := s.Settings.WorkspaceApprovals(ctx); aErr == nil {
			for _, approval := range approvals {
				if approval.Workspace == canonical {
					return canonical, nil
				}
			}
		}
	}
	return "", errors.New("worker workspace must be the Lead workspace, a registered repository/worktree, or an explicitly approved workspace")
}

// EnqueueWorkerAssignment preserves the same route, billing and dependency
// pins for an optional checkpoint. Unsupported stores never lose the review.
func (s *HubService) EnqueueWorkerAssignment(ctx context.Context, lead, team, worker string, a hub.WorkerAssignment) (hub.WorkerTask, error) {
	if !a.RequiresReview() {
		return s.EnqueueWorkerWithDepsAuthPin(ctx, lead, team, worker, a.Scope, a.Claims, a.DependsOn)
	}
	if s.Teams == nil {
		return hub.WorkerTask{}, engine.ErrUnsupported
	}
	store, ok := s.Teams.Store.(hub.TeamCheckpointStore)
	if !ok {
		return hub.WorkerTask{}, engine.ErrUnsupported
	}
	if err := a.ValidateReview(); err != nil {
		return hub.WorkerTask{}, err
	}
	route, fp, err := s.workerCurrentAuthPin(ctx, lead, team, worker)
	if err != nil {
		return hub.WorkerTask{}, err
	}
	return store.EnqueueWorkerAssignment(ctx, lead, team, worker, a, route, fp)
}

// ActiveWorkerReview reads the current assignment once at assembly time.
func (s *HubService) ActiveWorkerReview(ctx context.Context, sessionID string) (hub.WorkerReview, error) {
	if s == nil || s.Teams == nil {
		return hub.WorkerReview{}, nil
	}
	if store, ok := s.Teams.Store.(hub.TeamCheckpointStore); ok {
		return store.ActiveWorkerReview(ctx, sessionID)
	}
	return hub.WorkerReview{}, nil
}

// EnqueueWorkerWithDepsAuthPin enqueues a dependency-aware Worker task (DAG)
// with the same route/auth pin invariant as EnqueueWorkerWithAuthPin.
func (s *HubService) EnqueueWorkerWithDepsAuthPin(ctx context.Context, lead, team, worker, scope string, claims []hub.ResourceClaim, dependsOn []string) (hub.WorkerTask, error) {
	if len(dependsOn) == 0 {
		return s.EnqueueWorkerWithAuthPin(ctx, lead, team, worker, scope, claims)
	}
	if s.Teams == nil {
		return hub.WorkerTask{}, errors.New("durable Team service unavailable")
	}
	dagStore, ok := s.Teams.Store.(hub.TeamDAGStore)
	if !ok {
		return hub.WorkerTask{}, errors.New("team store does not support task dependencies")
	}
	routeKey, authFP, err := s.workerCurrentAuthPin(ctx, lead, team, worker)
	if err != nil {
		return hub.WorkerTask{}, err
	}
	return dagStore.EnqueueWorkerWithDeps(ctx, lead, team, worker, scope, claims, dependsOn, routeKey, authFP)
}

// EnqueueWorkerWithAuthPin enqueues a Worker task and pins the Worker's active
// branch RouteKey and current connection AuthorizationFingerprint atomically
// (when supported by the store) so later endpoint/header drift is refused before claiming.
func (s *HubService) EnqueueWorkerWithAuthPin(ctx context.Context, lead, team, worker, scope string, claims []hub.ResourceClaim) (hub.WorkerTask, error) {
	if s.Teams == nil {
		return hub.WorkerTask{}, errors.New("durable Team service unavailable")
	}
	routeKey, authFP, err := s.workerCurrentAuthPin(ctx, lead, team, worker)
	if err != nil {
		return hub.WorkerTask{}, err
	}
	if pinnedStore, ok := s.Teams.Store.(workerPinnedEnqueueStore); ok {
		return pinnedStore.EnqueueWorkerPinned(ctx, lead, team, worker, scope, claims, routeKey, authFP)
	}
	task, err := s.Teams.Store.EnqueueWorker(ctx, lead, team, worker, scope, claims)
	if err != nil {
		return hub.WorkerTask{}, err
	}
	if pinStore, ok := s.Teams.Store.(workerTaskAuthPinStore); ok && (routeKey != "" || authFP != "") {
		if err = pinStore.PinWorkerTaskAuth(ctx, lead, team, worker, task.ID, routeKey, authFP); err != nil {
			return hub.WorkerTask{}, err
		}
	}
	return task, nil
}

// EnqueueReview binds each participant to its own account. Never fall back to
// independent enqueues: after a partial admission a retry could duplicate work.
func (s *HubService) EnqueueReview(ctx context.Context, lead, team string, plan hub.ReviewPlan) ([]hub.WorkerTask, error) {
	if s.Teams == nil {
		return nil, engine.ErrUnsupported
	}
	store, ok := s.Teams.Store.(hub.TeamReviewPlanStore)
	if !ok {
		return nil, engine.ErrUnsupported
	}
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	detail, err := s.Teams.Store.Team(ctx, lead, team)
	if err != nil {
		return nil, err
	}
	pins := make(map[string]hub.WorkerRoutePin, 1+len(plan.Reports))
	pin := func(id string) error {
		route, fp, e := s.workerAuthPin(ctx, detail, id)
		if e != nil {
			return e
		}
		pins[id] = hub.WorkerRoutePin{RouteKey: route, AuthFingerprint: fp}
		return nil
	}
	if err = pin(plan.SupervisorID); err != nil {
		return nil, err
	}
	for _, r := range plan.Reports {
		if err = pin(r.WorkerID); err != nil {
			return nil, err
		}
	}
	return store.EnqueueReview(ctx, lead, team, plan, pins)
}

func (s *HubService) workerCurrentAuthPin(ctx context.Context, lead, team, worker string) (routeKey, authFP string, err error) {
	detail, err := s.Teams.Store.Team(ctx, lead, team)
	if err != nil {
		return "", "", err
	}
	return s.workerAuthPin(ctx, detail, worker)
}

func (s *HubService) workerAuthPin(ctx context.Context, detail hub.TeamDetail, worker string) (routeKey, authFP string, err error) {
	var sessionID string
	for _, w := range detail.Workers {
		if w.ID == worker {
			sessionID = w.SessionID
			break
		}
	}
	if sessionID == "" {
		return "", "", errors.New("Worker is not owned by this Team")
	}
	wd, err := s.Store.Detail(ctx, sessionID)
	if err != nil {
		return "", "", err
	}
	branch, err := ActiveBranch(wd)
	if err != nil {
		return "", "", err
	}
	routeKey = hub.RouteKey(branch.Target)
	if s.Connections != nil {
		authFP, err = s.Connections.AuthorizationFingerprint(ctx, branch.Target)
		if err != nil {
			return "", "", err
		}
	}
	return routeKey, authFP, nil
}

func (s *HubService) verifyWorkerHeadAuth(ctx context.Context, lead, team, worker string) (string, error) {
	pinStore, ok := s.Teams.Store.(workerTaskAuthPinStore)
	if !ok {
		return "", nil
	}
	taskID, expectedRoute, expectedFP, err := pinStore.WorkerHeadAuthPin(ctx, lead, team, worker)
	if err != nil || taskID == "" || (expectedRoute == "" && expectedFP == "") {
		return taskID, err
	}
	currentRoute, currentFP, err := s.workerCurrentAuthPin(ctx, lead, team, worker)
	if err != nil {
		return "", errors.Join(ErrWorkerRouteChanged, err)
	}
	if expectedRoute != "" && currentRoute != expectedRoute {
		return "", ErrWorkerRouteChanged
	}
	if expectedFP != "" && currentFP != expectedFP {
		return "", ErrWorkerRouteChanged
	}
	return taskID, nil
}
