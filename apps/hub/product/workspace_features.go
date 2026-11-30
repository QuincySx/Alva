// INPUT: Application WorkspaceFeaturesStore, the committed snapshot bootstrap opened with, an injected Git detector and the live savepoint switch
// OUTPUT: WorkspaceFeaturesService (cold snapshot, Git detection, explicit Git enable/disable and savepoint switch with CAS) and the Git/savepoint row states and GitAccessDisclosure/TurnChangesDisclosure confirmation text
// POS: [L7 Hub product] Owns the settings counterpart of --git-executable/--git-host-approved and --turn-changes; wiring stays in bootstrap, detection in localcli
package product

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

// Git access row states for the settings UI. The approved Git owner is shared
// by Worker worktrees, repository navigation, conversation tabs and Git
// savepoints and is closed after the runtime, so it is never swapped while the
// application runs: every change applies on the next start.
const (
	GitAccessUndetected  = "undetected"  // not detected yet in this process
	GitAccessAvailable   = "available"   // a runnable Git was detected, not enabled
	GitAccessEnabled     = "enabled"     // approved and serving this process
	GitAccessRestart     = "restart"     // approved; takes effect after restart
	GitAccessStopping    = "stopping"    // disabled; this process keeps it until restart
	GitAccessFailed      = "failed"      // approved but unusable at start (Problem says why)
	GitAccessStartup     = "startup"     // configured by explicit startup flags; read-only here
	GitAccessNeedsTools  = "needs-tools" // only the macOS shim exists; nothing was run
	GitAccessUnavailable = "unavailable" // not found or `git --version` failed
)

// Savepoint switch states. Recording changes live: a Turn admitted after the
// switch follows it, and a Turn already being recorded finishes its record.
const (
	TurnChangesOff         = "off"
	TurnChangesOn          = "on"
	TurnChangesStartup     = "startup"     // --turn-changes keeps it on; read-only here
	TurnChangesUnsupported = "unsupported" // the selected product storage keeps no savepoints
)

type WorkspaceFeaturesView struct {
	Revision   uint64
	Saved      hub.WorkspaceFeatures
	Candidate  hub.GitCandidate
	Detected   bool
	Detecting  bool
	GitState   string
	GitProblem string
	// ActiveGit is the Git executable serving this process; empty means none.
	ActiveGit   string
	TurnChanges string
}

type WorkspaceFeaturesOptions struct {
	// DetectGit locates Git; only its path and `git --version` are consulted.
	DetectGit func(context.Context) hub.GitCandidate
	// GitStartup and TurnChangesStartup report explicit startup flags; they win.
	GitStartup         bool
	TurnChangesStartup bool
	// ActiveGit is the executable bootstrap gave the Git owner at start.
	ActiveGit string
	// GitProblem explains why the saved Git could not be used at start.
	GitProblem string
	// SetTurnChanges switches savepoint recording in this process; nil means
	// the selected product storage has no savepoint store.
	SetTurnChanges func(bool)
	Now            func() time.Time
}

type WorkspaceFeaturesService struct {
	store   hub.WorkspaceFeaturesStore
	options WorkspaceFeaturesOptions
	// opened is the saved executable this process tried at start; a start
	// failure stays on the row only while that same choice is saved.
	opened string

	mu        sync.Mutex
	saved     hub.WorkspaceFeatures
	candidate hub.GitCandidate
	detected  bool
	detecting bool
	owner     serialOwner
}

// NewWorkspaceFeaturesService keeps the snapshot bootstrap read before it
// assembled the Git owner and the savepoint recorder; it reads nothing else.
func NewWorkspaceFeaturesService(store hub.WorkspaceFeaturesStore, saved hub.WorkspaceFeatures, options WorkspaceFeaturesOptions) (*WorkspaceFeaturesService, error) {
	if storage.Missing(store) {
		return nil, errors.New("application Git and savepoint storage required")
	}
	if options.DetectGit == nil {
		return nil, errors.New("Git and savepoint settings require explicit Git detection")
	}
	if err := saved.Validate(); err != nil {
		return nil, err
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	s := &WorkspaceFeaturesService{store: store, options: options, opened: saved.Git.Executable, saved: saved, owner: newSerialOwner(storage.ErrClosed)}
	return s, nil
}

// Snapshot is a cold read for the UI; it never detects or executes anything.
func (s *WorkspaceFeaturesService) Snapshot() WorkspaceFeaturesView {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.options
	view := WorkspaceFeaturesView{Revision: s.saved.Revision, Saved: s.saved, Candidate: s.candidate, Detected: s.detected, Detecting: s.detecting, ActiveGit: o.ActiveGit}
	saved := s.saved.Git
	switch {
	case o.GitStartup:
		view.GitState = GitAccessStartup
	case saved.Enabled() && saved.Executable == o.ActiveGit:
		view.GitState = GitAccessEnabled
	case saved.Enabled() && o.GitProblem != "" && saved.Executable == s.opened:
		view.GitState, view.GitProblem = GitAccessFailed, o.GitProblem
	case saved.Enabled():
		view.GitState = GitAccessRestart
	case o.ActiveGit != "":
		view.GitState = GitAccessStopping
	case !s.detected:
		view.GitState = GitAccessUndetected
	case s.candidate.Usable():
		view.GitState = GitAccessAvailable
	case s.candidate.NeedsCommandLineTools:
		view.GitState, view.GitProblem = GitAccessNeedsTools, s.candidate.Problem
	default:
		view.GitState, view.GitProblem = GitAccessUnavailable, s.candidate.Problem
	}
	switch {
	case o.TurnChangesStartup:
		view.TurnChanges = TurnChangesStartup
	case o.SetTurnChanges == nil:
		view.TurnChanges = TurnChangesUnsupported
	case s.saved.TurnChanges:
		view.TurnChanges = TurnChangesOn
	default:
		view.TurnChanges = TurnChangesOff
	}
	return view
}

// DetectGit locates Git. Only executable paths and `git --version` are
// consulted, and the macOS /usr/bin/git shim is never run.
func (s *WorkspaceFeaturesService) DetectGit(ctx context.Context) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	s.detecting = true
	s.mu.Unlock()
	found := s.options.DetectGit(owned)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detecting = false
	if owned.Err() != nil {
		return owned.Err()
	}
	s.candidate, s.detected = found, true
	return nil
}

// EnableGit is the user's explicit approval after the confirmation: it saves
// the detected executable at the expected revision. The Git owner is built at
// start, so the approval takes effect after restart.
func (s *WorkspaceFeaturesService) EnableGit(ctx context.Context, expected uint64) error {
	return s.save(ctx, expected, func(saved hub.WorkspaceFeatures, candidate hub.GitCandidate) (hub.WorkspaceFeatures, error) {
		if s.options.GitStartup {
			return saved, errors.New("Git is configured by startup options")
		}
		access, err := hub.GitAccessFromCandidate(candidate, s.options.Now().UnixMilli())
		saved.Git = access
		return saved, err
	}, nil)
}

// DisableGit withdraws the approval; this process keeps its Git owner until restart.
func (s *WorkspaceFeaturesService) DisableGit(ctx context.Context, expected uint64) error {
	return s.save(ctx, expected, func(saved hub.WorkspaceFeatures, _ hub.GitCandidate) (hub.WorkspaceFeatures, error) {
		if s.options.GitStartup {
			return saved, errors.New("Git is configured by startup options")
		}
		saved.Git = hub.GitAccess{}
		return saved, nil
	}, nil)
}

// SetTurnChanges saves the savepoint choice and applies it to the next
// admitted Turn in this process.
func (s *WorkspaceFeaturesService) SetTurnChanges(ctx context.Context, expected uint64, on bool) error {
	return s.save(ctx, expected, func(saved hub.WorkspaceFeatures, _ hub.GitCandidate) (hub.WorkspaceFeatures, error) {
		if s.options.TurnChangesStartup {
			return saved, errors.New("savepoints are configured by startup options")
		}
		if s.options.SetTurnChanges == nil {
			return saved, errors.New("the selected storage keeps no savepoints")
		}
		saved.TurnChanges = on
		return saved, nil
	}, func(committed hub.WorkspaceFeatures) { s.options.SetTurnChanges(committed.TurnChanges) })
}

func (s *WorkspaceFeaturesService) save(ctx context.Context, expected uint64, change func(hub.WorkspaceFeatures, hub.GitCandidate) (hub.WorkspaceFeatures, error), apply func(hub.WorkspaceFeatures)) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	saved, candidate := s.saved, s.candidate
	s.mu.Unlock()
	if saved.Revision != expected {
		return hub.ErrWorkspaceFeaturesConflict
	}
	next, err := change(saved, candidate)
	if err != nil {
		return err
	}
	committed, err := s.store.SaveWorkspaceFeatures(owned, expected, next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.saved = committed
	s.mu.Unlock()
	if apply != nil {
		apply(committed)
	}
	return nil
}

func (s *WorkspaceFeaturesService) acquire(ctx context.Context) (context.Context, error) {
	return s.owner.acquire(ctx)
}

func (s *WorkspaceFeaturesService) release() { s.owner.release() }

// Close stops admission, cancels the in-flight detection or save and waits for
// it; a deadline leaves the operation owned for a later Close retry.
func (s *WorkspaceFeaturesService) Close(ctx context.Context) error { return s.owner.close(ctx) }

// GitAccessDisclosure is the truthful body of the "启用 Git 访问" confirmation:
// it describes the Git access used by the desktop.
func GitAccessDisclosure(candidate hub.GitCandidate) []string {
	return []string{
		"可执行文件：" + candidate.Command + "（" + candidate.Version + "）",
		"用途：读取 Git 仓库与已有工作树的信息；在你选择隔离时为 Worker 新建 Alva 私有工作树和对应分支；比较改动，并在你确认采纳后把改动按原字节写回项目。",
		"每一次隔离、采纳和移除都需要你单独操作并确认；启用本身不会对任何仓库执行操作。",
		"Alva 不会自动提交、合并、推送或重置；不运行仓库的 hooks 和 clean/smudge 过滤器，不读取凭据，也不联网。",
		"「项目文件」、文件标签和「Git 改动」通过 Git 只读查看文件状态与差异。查询读取你的全局 Git 配置以应用忽略规则。",
		"开启改动保存点时，Git 仓库里的快照会写入 Alva 私有引用 refs/alva/turns 与对象，不改动分支、暂存区和 HEAD。",
	}
}

// TurnChangesDisclosure explains what a savepoint is, its bounds and where it
// lives (apps/hub/worktree TurnSnapshots and product.TurnChangesService).
func TurnChangesDisclosure(dataDirectory string) []string {
	location := "Alva 数据目录下的 turn-changes"
	if dataDirectory != "" {
		location = filepath.Join(dataDirectory, "turn-changes")
	}
	return []string{
		"发送被接受后、这一轮开始前记录工作区文件快照，结束后记录改动；可在消息上「查看改动」并撤销。",
		"有上限：每轮最多 4096 个文件、单个文件 20 MiB、合计 128 MiB，不支持符号链接；Git 仓库只记录未被忽略的文件，且需要 Git 访问。超出上限时这一轮照常运行，只是不记录保存点，并在这一轮上提示原因。",
		"保存位置：" + location + "（Git 仓库另写入私有引用）。保存点不会自动删除；累计达到 1024 个快照或 1 GiB 后不再记录新的保存点，发送不受影响。",
		"撤销前会核对文件：自那以后被改过就拒绝撤销。不会撤销对话记录、Git 提交或工作区之外的操作。",
	}
}
