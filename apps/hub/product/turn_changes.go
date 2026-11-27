// INPUT: Optional Turn evidence store, bounded native snapshots and actual execution interval receipts
// OUTPUT: Shared recording/review/file pages, the live recording switch (SetRecording/Recording), skip-and-notify for out-of-bounds workspaces (TurnChangesSkippedNotice) and explicit revision-bound undo through the existing workspace owner
// POS: [L7 product service] Does not rewrite messages, restart an Agent or replay uncertain mutations
package product

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	"github.com/QuincySx/Alva/platform/storage"
)

type TurnChangesService struct {
	store      hub.TurnChangesStore
	files      *worktree.TurnSnapshots
	owner      concurrentOwner
	gate       chan struct{}
	recordings map[string]*turnChangeRecording
	// paused stops recording Turns that have no evidence yet. The zero value
	// records, which is the --turn-changes flag; settings switch it live.
	paused atomic.Bool
}

// SetRecording switches recording for Turns admitted from now on. A Turn that
// already has evidence keeps being recorded until it settles, so turning it off
// never strands a half-written record.
func (s *TurnChangesService) SetRecording(on bool) { s.paused.Store(!on) }

// Recording reports whether newly admitted Turns are recorded.
func (s *TurnChangesService) Recording() bool { return !s.paused.Load() }

// TurnChangesSkippedNotice is the one sentence a Turn shows when it ran
// without a savepoint (the record's Problem and its message-stream notice).
func TurnChangesSkippedNotice(reason string) string {
	return "本轮未记录改动保存点：" + reason
}

func NewTurnChangesService(store hub.TurnChangesStore, files *worktree.TurnSnapshots) (*TurnChangesService, error) {
	if storage.Missing(store) || files == nil {
		return nil, errors.New("Turn change store and snapshots required")
	}
	return &TurnChangesService{store: store, files: files, owner: newConcurrentOwner(errTurnChangesClosed), gate: make(chan struct{}, 1), recordings: map[string]*turnChangeRecording{}}, nil
}

func (s *TurnChangesService) checked(ctx context.Context, session, turn string) (hub.TurnChanges, error) {
	detail, err := s.store.Detail(ctx, session)
	if err != nil {
		return hub.TurnChanges{}, err
	}
	if detail.Session.ID != session || detail.Session.DeletedAt != 0 {
		return hub.TurnChanges{}, hub.ErrNotFound
	}
	v, err := s.store.ReadTurnChanges(ctx, session, turn)
	if err != nil {
		return v, err
	}
	if v.SessionID != session || v.TurnID != turn || v.Workspace != detail.Session.Workspace {
		return hub.TurnChanges{}, errors.New("Turn evidence owner/workspace receipt mismatch")
	}
	if v.Revision != 0 {
		if err = v.Validate(); err != nil {
			return hub.TurnChanges{}, err
		}
	}
	v.Files = append([]hub.TurnFileChange(nil), v.Files...)
	return v, nil
}

func (s *TurnChangesService) save(ctx context.Context, value hub.TurnChanges) (hub.TurnChanges, error) {
	got, err := s.store.SaveTurnChanges(ctx, value)
	if err != nil {
		return got, err
	}
	value.Revision++
	if !reflect.DeepEqual(got, value) {
		return hub.TurnChanges{}, errors.New("Turn change write receipt differs; reload before another action")
	}
	return got, got.Validate()
}

func (s *TurnChangesService) operation(ctx context.Context) (context.Context, func(), error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	select {
	case s.gate <- struct{}{}:
		return ctx, func() { <-s.gate; cancel(); end() }, nil
	case <-ctx.Done():
		cancel()
		end()
		return nil, nil, ctx.Err()
	}
}

func workspaceOverlap(a, b string) bool {
	r, e := filepath.Rel(a, b)
	if e == nil && (r == "." || filepath.IsLocal(r)) {
		return true
	}
	r, e = filepath.Rel(b, a)
	return e == nil && (r == "." || filepath.IsLocal(r))
}
func changeProblem(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if len(text) > 2048 {
		text = text[:2048]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return text
}

type turnChangeRecording struct {
	s                        *TurnChangesService
	session, turn, workspace string
}

func (s *TurnChangesService) BeginTurnChanges(ctx context.Context, claim hub.Claim) (hub.TurnChangeRecording, error) {
	ctx, end, err := s.operation(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	v, err := s.checked(ctx, claim.Session.ID, claim.Turn.ID)
	if err != nil {
		return nil, err
	}
	if v.SessionID != claim.Session.ID || v.TurnID != claim.Turn.ID || v.Workspace != claim.Session.Workspace {
		return nil, errors.New("Turn snapshot owner receipt mismatch")
	}
	if v.Revision == 0 && (s.paused.Load() || claim.WaitRevision != 0) {
		// Not recorded from its start: recording is off, or it was switched on
		// while this Turn waited. A snapshot taken now would claim only part of
		// the Turn, so the Turn runs without one (the Runtime skips Finish).
		return nil, nil
	}
	if v.State == "skipped" {
		// Skipped when it began: its continuation runs without one too.
		return nil, nil
	}
	if v.State == "undone" || v.State == "undoing" {
		return nil, errors.New("Turn snapshot has already entered undo; continuation refused")
	}
	var skip *hub.TurnChangesSkip
	if v.Before == "" {
		v.Before, v.Scope, err = s.files.Capture(ctx, v.Workspace, v.SessionID, v.TurnID, "before")
		if errors.As(err, &skip) {
			// The workspace is outside the savepoint bounds (or storage is
			// full): run the Turn without a savepoint and say why on it.
			// Review and undo stay unavailable for this Turn.
			skipped := hub.TurnChanges{Revision: v.Revision, SessionID: v.SessionID, TurnID: v.TurnID, Workspace: v.Workspace, State: "skipped", Problem: changeProblem(errors.New(TurnChangesSkippedNotice(skip.Reason)))}
			if _, err = s.save(ctx, skipped); err != nil {
				return nil, err
			}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	} else if v.After != "" && v.State != "unknown" {
		current, scope, e := s.files.Capture(ctx, v.Workspace, v.SessionID, v.TurnID, "check")
		if errors.As(e, &skip) {
			v.State = "unknown"
			v.Problem = changeProblem(errors.New("继续前无法核对工作区（" + skip.Reason + "），原始快照仅供检查，不可撤销。"))
		} else if e != nil {
			return nil, e
		} else if current != v.After || scope != v.Scope {
			v.State = "unknown"
			v.Problem = "暂停或重试期间工作区已有其他改动，原始快照仅供检查，不可撤销。"
		}
	}
	unsafe := v.State == "unknown"
	for turn, other := range s.recordings {
		if !workspaceOverlap(other.workspace, v.Workspace) {
			continue
		}
		unsafe = true
		previous, e := s.checked(ctx, other.session, turn)
		if e != nil {
			return nil, e
		}
		previous.State = "unknown"
		previous.Problem = "同一工作区存在重叠执行，快照无法归因；仅供检查，不可撤销。"
		if _, e = s.save(ctx, previous); e != nil {
			return nil, e
		}
	}
	v.State = "recording"
	if unsafe {
		v.State = "unknown"
		if v.Problem == "" {
			v.Problem = "同一工作区存在重叠执行，快照无法归因；仅供检查，不可撤销。"
		}
	}
	if _, err = s.save(ctx, v); err != nil {
		return nil, err
	}
	recording := &turnChangeRecording{s: s, session: v.SessionID, turn: v.TurnID, workspace: v.Workspace}
	s.recordings[v.TurnID] = recording
	return recording, nil
}

func (r *turnChangeRecording) FinishTurnChanges(ctx context.Context, settled, waiting bool) error {
	s := r.s
	ctx, end, err := s.operation(ctx)
	if err != nil {
		return err
	}
	defer end()
	if s.recordings[r.turn] != r {
		return errors.New("Turn recording owner already released")
	}
	defer delete(s.recordings, r.turn)
	v, err := s.checked(ctx, r.session, r.turn)
	if err != nil {
		return err
	}
	unsafe := v.State == "unknown"
	if !settled {
		v.State = "unknown"
		v.Problem = "存在重叠执行或后台资源尚未证明完成；保留原始快照，不开放撤销。"
		_, err = s.save(ctx, v)
		return err
	}
	after, _, err := s.files.Capture(ctx, v.Workspace, v.SessionID, v.TurnID, "after")
	var skip *hub.TurnChangesSkip
	if errors.As(err, &skip) {
		// The Turn itself finished; only its result is outside the savepoint
		// bounds now. Keep the earlier snapshots for inspection, never offer
		// undo, and do not fail the Turn for it.
		v.State = "unknown"
		v.Problem = changeProblem(errors.New("本轮结束时无法记录改动（" + skip.Reason + "），原始快照仅供检查，不可撤销。"))
		_, err = s.save(ctx, v)
		return err
	}
	v.After = after
	if err == nil {
		v.Files, err = s.files.Difference(v.Workspace, v.Before, v.After)
	}
	if err != nil {
		v.State = "unknown"
		v.Problem = changeProblem(err)
		_, saveErr := s.save(ctx, v)
		return errors.Join(err, saveErr)
	}
	v.State = "ready"
	if waiting {
		v.State = "waiting"
	}
	if unsafe {
		v.State = "unknown"
	}
	_, err = s.save(ctx, v)
	return err
}

func (s *TurnChangesService) Review(ctx context.Context, session, turn string) (hub.TurnChanges, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.TurnChanges{}, err
	}
	defer end()
	v, err := s.checked(ctx, session, turn)
	if err != nil {
		return v, err
	}
	if v.SessionID != session || v.TurnID != turn {
		return v, errors.New("Turn evidence belongs to another owner")
	}
	if v.Revision == 0 {
		return v, nil
	}
	return v, v.Validate()
}

type TurnChangeFilePage struct {
	Text   string
	Size   int64
	Next   int
	More   bool
	Binary bool
}

func (s *TurnChangesService) File(ctx context.Context, session, turn string, revision uint64, path, side string, offset int) (TurnChangeFilePage, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return TurnChangeFilePage{}, err
	}
	defer end()
	v, err := s.checked(ctx, session, turn)
	if err != nil {
		return TurnChangeFilePage{}, err
	}
	if v.Revision != revision || revision == 0 {
		return TurnChangeFilePage{}, errors.New("Turn evidence changed; review again")
	}
	found := false
	for _, f := range v.Files {
		if f.Path == path {
			found = true
			break
		}
	}
	if !found {
		return TurnChangeFilePage{}, errors.New("file is not in the reviewed Turn change set")
	}
	data, size, err := s.files.ReadFile(v, path, side, offset)
	if err != nil {
		return TurnChangeFilePage{}, err
	}
	page := TurnChangeFilePage{Size: size, Next: offset + len(data), More: int64(offset+len(data)) < size}
	page.Binary = strings.IndexByte(string(data), 0) >= 0 || !utf8.Valid(data)
	if !page.Binary {
		page.Text = string(data)
	}
	return page, ctx.Err()
}

// UndoChanges waits outside the recording gate so active Turns can finish and
// release their real leases. The shared Runtime owns cancellation and joining.
func (t *TurnService) UndoChanges(ctx context.Context, session, turn string, revision uint64) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	s := t.service.Changes
	if s == nil {
		return errors.New("Turn snapshots are not enabled")
	}
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	v, err := s.checked(ctx, session, turn)
	if err != nil {
		return err
	}
	if v.Revision != revision || v.State != "ready" || len(v.Files) == 0 {
		return errors.New("review current completed Turn changes before undo")
	}
	if _, active := t.service.Runtime.ActiveExecution(session); active {
		return hub.ErrSessionBusy
	}
	return t.service.Runtime.WithExclusiveWorkspaces(ctx, []string{v.Workspace}, func(ctx context.Context) error {
		ctx, done, err := s.operation(ctx)
		if err != nil {
			return err
		}
		defer done()
		current, err := s.checked(ctx, session, turn)
		if err != nil {
			return err
		}
		if current.Revision != revision || current.State != "ready" {
			return errors.New("Turn evidence changed; review again")
		}
		if err = s.files.Restore(ctx, current, false); err != nil {
			return err
		}
		current.State = "undoing"
		current, err = s.save(ctx, current)
		if err != nil {
			return err
		}
		applyErr := s.files.Restore(ctx, current, true)
		current.State = "undone"
		if applyErr != nil {
			current.State = "unknown"
			current.Problem = changeProblem(applyErr)
		}
		_, saveErr := s.save(context.WithoutCancel(ctx), current)
		return errors.Join(applyErr, saveErr)
	})
}

func (s *TurnChangesService) Close(ctx context.Context) error { return s.owner.close(ctx) }
