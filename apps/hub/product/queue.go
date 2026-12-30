package product

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// ErrPendingConflict reports that a queued message changed before an edit or dispatch completed.
var ErrPendingConflict = errors.New("queued input changed; reload before editing")

// ErrPendingRouteChanged reports that the session's route or connection
// authorization changed after a message was queued.
var ErrPendingRouteChanged = errors.New("queued input route or authorization changed")

type pendingRoutePinStore interface {
	PinPendingRoute(ctx context.Context, sessionID, inputID, routeKey, authFingerprint string) error
	PendingRoutePin(ctx context.Context, sessionID, inputID string) (routeKey, authFingerprint string, ok bool, err error)
}

type pendingUncertainStore interface {
	MarkPendingUncertain(ctx context.Context, id, inputID, reason string) error
}

func isInterjectUncertain(err error) bool {
	var u interface{ InterjectUncertain() bool }
	return errors.As(err, &u) && u.InterjectUncertain()
}

var queueEditLocks struct {
	mu sync.Mutex
	by map[string]*sync.Mutex
}

func lockSessionQueue(sessionID string) func() {
	queueEditLocks.mu.Lock()
	if queueEditLocks.by == nil {
		queueEditLocks.by = make(map[string]*sync.Mutex)
	}
	m, ok := queueEditLocks.by[sessionID]
	if !ok {
		m = &sync.Mutex{}
		queueEditLocks.by[sessionID] = m
	}
	queueEditLocks.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// InterjectMode says what became of an interjection.
type InterjectMode string

const (
	// InterjectSent: the message was handed to the running engine. It is
	// shown in the conversation once the engine reports the delivery receipt.
	InterjectSent InterjectMode = "sent"
	// InterjectQueued: the engine cannot take it now; it waits in the queue.
	InterjectQueued InterjectMode = "queued"
	// InterjectUncertain: the steer timed out after transmission; it is never auto-requeued.
	InterjectUncertain InterjectMode = "uncertain"
)

// InterjectResult is the outcome of Interject.
type InterjectResult struct {
	Mode  InterjectMode
	Input hub.PendingInput
	// Notice explains a downgrade to the queue, for an inline hint.
	Notice string
}

// TurnCapabilities is what the session's active engine can do while running.
type TurnCapabilities struct {
	// Interject: a running Turn takes a message at its next model request.
	Interject bool
	// Fork: a version or fork continues the engine's own native context.
	Fork bool
}

// Capabilities reports the active engine's conversation operations. The UI
// shows the interject shortcut only when Interject is true.
func (t *TurnService) Capabilities(ctx context.Context, id string) (TurnCapabilities, error) {
	detail, err := t.service.Store.Detail(ctx, id)
	if err != nil {
		return TurnCapabilities{}, err
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		return TurnCapabilities{}, err
	}
	return t.EngineCapabilities(branch.Target.EngineID), nil
}

// EngineCapabilities is Capabilities for an engine the caller already knows
// (the open session's active route); it reads nothing.
func (t *TurnService) EngineCapabilities(engineID string) TurnCapabilities {
	descriptor, ok := t.service.Runtime.Descriptor(engineID)
	if !ok || descriptor.Runtime == nil {
		return TurnCapabilities{}
	}
	caps := descriptor.Runtime.Capabilities()
	_, interjector := descriptor.Runtime.(engine.Interjector)
	return TurnCapabilities{Interject: caps.Interjection && interjector, Fork: caps.Fork}
}

// Queue appends a message to the conversation's durable queue. While a Turn
// runs it waits there. An idle conversation whose last Turn succeeded has
// nothing to wait for, so the head starts at once; one that is paused (the last
// Turn failed or was stopped, or older messages already wait) keeps the message
// queued until the user resumes it with SendQueued.
func (t *TurnService) capturePendingPin(ctx context.Context, id string) (routeKey, authFP string, ok bool, err error) {
	detail, err := t.service.Store.Detail(ctx, id)
	if err != nil {
		return "", "", false, err
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		return "", "", false, err
	}
	routeKey = hub.RouteKey(branch.Target)
	if t.service.Connections != nil && IsConnectionTarget(branch.Target) {
		authFP, err = t.service.Connections.AuthorizationFingerprint(ctx, branch.Target)
		if err != nil {
			return "", "", false, err
		}
	}
	return routeKey, authFP, true, nil
}

func (t *TurnService) Queue(ctx context.Context, id, text string) (hub.PendingInput, error) {
	pinner, hasPinner := t.service.Store.(pendingRoutePinStore)
	var (
		pinRoute  string
		pinAuthFP string
		pinned    bool
	)
	if hasPinner {
		var pinErr error
		pinRoute, pinAuthFP, pinned, pinErr = t.capturePendingPin(ctx, id)
		if pinErr != nil {
			return hub.PendingInput{}, pinErr
		}
	}
	item, err := t.service.Store.QueueInput(ctx, id, text, hub.PendingQueued)
	if err != nil {
		return item, err
	}
	if hasPinner && pinned {
		if pinErr := pinner.PinPendingRoute(ctx, id, item.ID, pinRoute, pinAuthFP); pinErr != nil {
			_ = t.service.Store.CancelPendingInput(context.WithoutCancel(ctx), id, item.ID)
			return hub.PendingInput{}, pinErr
		}
	}
	if _, active := t.service.Runtime.ActiveExecution(id); active {
		return item, nil
	}
	if latest, latestErr := t.service.Store.LatestTurn(ctx, id); latestErr == nil && latest.Status != engine.Succeeded {
		return item, nil // paused
	} else if latestErr != nil && !errors.Is(latestErr, hub.ErrNotFound) {
		return item, nil
	}
	items, err := t.service.Store.PendingInputs(ctx, id)
	if err != nil || len(items) == 0 || items[0].ID != item.ID {
		return item, nil
	}
	if _, err = t.dispatch(ctx, id, item); err != nil && !errors.Is(err, hub.ErrPendingGone) && !errors.Is(err, hub.ErrSessionBusy) {
		_ = t.service.Store.NotePendingError(ctx, id, item.ID, "未能发送："+err.Error())
	}
	return item, nil
}

// Queued lists the queue in dispatch order.
func (t *TurnService) Queued(ctx context.Context, id string) ([]hub.PendingInput, error) {
	return t.service.Store.PendingInputs(ctx, id)
}

// EditQueued replaces a still-queued message's text, serialized with in-process
// queue dispatch for the same session to avoid lost updates.
func (t *TurnService) EditQueued(ctx context.Context, id, inputID, text string) (hub.PendingInput, error) {
	unlock := lockSessionQueue(id)
	defer unlock()
	return t.service.Store.EditPendingInput(ctx, id, inputID, text)
}

// EditQueuedIfMatch replaces a still-queued message's text only if its current
// stored text still equals expectedText; otherwise returns ErrPendingConflict.
func (t *TurnService) EditQueuedIfMatch(ctx context.Context, id, inputID, expectedText, text string) (hub.PendingInput, error) {
	unlock := lockSessionQueue(id)
	defer unlock()
	items, err := t.service.Store.PendingInputs(ctx, id)
	if err != nil {
		return hub.PendingInput{}, err
	}
	found := false
	for _, it := range items {
		if it.ID != inputID {
			continue
		}
		found = true
		if it.State != hub.PendingQueued {
			return hub.PendingInput{}, hub.ErrPendingGone
		}
		if it.Text != expectedText {
			return hub.PendingInput{}, ErrPendingConflict
		}
		break
	}
	if !found {
		return hub.PendingInput{}, hub.ErrPendingGone
	}
	return t.service.Store.EditPendingInput(ctx, id, inputID, text)
}

// CancelQueued removes a message that is not with the engine.
func (t *TurnService) CancelQueued(ctx context.Context, id, inputID string) error {
	return t.service.Store.CancelPendingInput(ctx, id, inputID)
}

// SendQueued starts a Turn from the queue head, or from the named queued
// message when inputID is not empty. It is the explicit resume of a queue that
// paused after a failure, a stop or a crash, and it refuses while the session
// still runs.
func (t *TurnService) SendQueued(ctx context.Context, id, inputID string) (TurnStart, error) {
	if _, active := t.service.Runtime.ActiveExecution(id); active {
		return TurnStart{}, hub.ErrSessionBusy
	}
	items, err := t.service.Store.PendingInputs(ctx, id)
	if err != nil {
		return TurnStart{}, err
	}
	for _, item := range items {
		if item.State != hub.PendingQueued && item.State != hub.PendingUncertain {
			continue
		}
		if inputID != "" && item.ID != inputID {
			continue
		}
		return t.dispatch(ctx, id, item)
	}
	return TurnStart{}, hub.ErrPendingGone
}

// dispatch admits one queued message as an ordinary Turn. The message leaves
// the queue in the admission transaction. It re-reads the queued row under the
// per-session queue lock so a concurrent EditQueued cannot lose its update.
func (t *TurnService) dispatch(ctx context.Context, id string, item hub.PendingInput) (TurnStart, error) {
	unlock := lockSessionQueue(id)
	defer unlock()
	items, err := t.service.Store.PendingInputs(ctx, id)
	if err != nil {
		return TurnStart{}, err
	}
	found := false
	for _, cur := range items {
		if cur.ID != item.ID {
			continue
		}
		if cur.State != hub.PendingQueued && cur.State != hub.PendingUncertain {
			return TurnStart{}, hub.ErrPendingGone
		}
		if cur.Text != item.Text {
			return TurnStart{}, ErrPendingConflict
		}
		found = true
		break
	}
	if !found {
		return TurnStart{}, hub.ErrPendingGone
	}
	if pinner, ok := t.service.Store.(pendingRoutePinStore); ok {
		pinRoute, pinAuthFP, pinned, pErr := pinner.PendingRoutePin(ctx, id, item.ID)
		if pErr != nil {
			return TurnStart{}, pErr
		}
		if pinned && pinRoute != "" {
			detail, dErr := t.service.Store.Detail(ctx, id)
			if dErr != nil {
				return TurnStart{}, dErr
			}
			branch, bErr := ActiveBranch(detail)
			if bErr != nil {
				return TurnStart{}, bErr
			}
			currentRoute := hub.RouteKey(branch.Target)
			currentAuthFP := ""
			if pinAuthFP != "" && t.service.Connections != nil && IsConnectionTarget(branch.Target) {
				var fpErr error
				currentAuthFP, fpErr = t.service.Connections.AuthorizationFingerprint(ctx, branch.Target)
				if fpErr != nil {
					_ = t.service.Store.NotePendingError(ctx, id, item.ID, "连接授权校验失败，已暂停自动发送")
					return TurnStart{}, errors.Join(ErrPendingRouteChanged, fpErr)
				}
			}
			if currentRoute != pinRoute || (pinAuthFP != "" && currentAuthFP != pinAuthFP) {
				_ = t.service.Store.NotePendingError(ctx, id, item.ID, "会话模型或连接授权已变更，已暂停自动发送")
				return TurnStart{}, ErrPendingRouteChanged
			}
		}
	}
	// An uncertain message (it may have reached the model before a crash) goes
	// the same way as a queued one: the admission transaction deletes it, so a
	// failed admission keeps its row, its mark and its place.
	return t.service.admitWith(ctx, context.Background(), id, item.Text, nil, nil, nil, item.Text, "", nil, item.ID)
}

// Interject hands a message to the running Turn, executionID being the
// identity the caller observed. An engine that cannot take it (or a run that
// has no native conversation yet) gets the message queued instead, with a
// notice. The message is durable either way: with the engine it is
// "interjecting" until the delivery receipt deletes it, and the end of the
// Turn without one returns it to the queue head.
func (t *TurnService) Interject(ctx context.Context, id, executionID, text string) (InterjectResult, error) {
	if err := hub.ValidPendingText(text); err != nil {
		return InterjectResult{}, err
	}
	active, running := t.service.Runtime.ActiveExecution(id)
	if !running || executionID != "" && active != executionID {
		return InterjectResult{}, hub.ErrSessionNotRunning
	}
	identity, can := t.service.Runtime.CanInterject(id)
	if !can {
		item, err := t.Queue(ctx, id, text)
		if err != nil {
			return InterjectResult{}, err
		}
		notice := "当前引擎不支持运行中插话，已加入队列"
		if capabilities, capErr := t.Capabilities(ctx, id); capErr == nil && capabilities.Interject {
			notice = "这一轮还没有开始，已加入队列"
		}
		return InterjectResult{Mode: InterjectQueued, Input: item, Notice: notice}, nil
	}
	pinner, hasPinner := t.service.Store.(pendingRoutePinStore)
	var (
		pinRoute  string
		pinAuthFP string
		pinned    bool
	)
	if hasPinner {
		var pinErr error
		pinRoute, pinAuthFP, pinned, pinErr = t.capturePendingPin(ctx, id)
		if pinErr != nil {
			return InterjectResult{}, pinErr
		}
	}
	item, err := t.service.Store.QueueInput(ctx, id, text, hub.PendingInterjecting)
	if err != nil {
		return InterjectResult{}, err
	}
	if hasPinner && pinned {
		if pinErr := pinner.PinPendingRoute(ctx, id, item.ID, pinRoute, pinAuthFP); pinErr != nil {
			_ = t.service.Store.CancelPendingInput(context.WithoutCancel(ctx), id, item.ID)
			return InterjectResult{}, pinErr
		}
	}
	err = t.service.Runtime.Interject(ctx, id, identity, engine.Interjection{ID: item.ID, Text: text})
	if err == nil {
		return InterjectResult{Mode: InterjectSent, Input: item}, nil
	}
	if isInterjectUncertain(err) {
		const reason = "插话超时，可能已送达模型，不会自动重发"
		if marker, ok := t.service.Store.(pendingUncertainStore); ok {
			if markErr := marker.MarkPendingUncertain(context.WithoutCancel(ctx), id, item.ID, reason); markErr != nil {
				return InterjectResult{}, errors.Join(err, markErr)
			}
		} else {
			_ = t.service.Store.NotePendingError(context.WithoutCancel(ctx), id, item.ID, reason)
		}
		item.State = hub.PendingUncertain
		item.Error = reason
		return InterjectResult{Mode: InterjectUncertain, Input: item, Notice: reason}, err
	}
	if requeueErr := t.service.Store.RequeuePendingInput(context.WithoutCancel(ctx), id, item.ID, "插话未能送达，已转为排队"); requeueErr != nil {
		return InterjectResult{}, errors.Join(err, requeueErr)
	}
	item.State = hub.PendingQueued
	return InterjectResult{Mode: InterjectQueued, Input: item, Notice: "插话未能送达，已加入队列"}, nil
}

// dispatchAfterExit is the Runtime's exit observer. The queue head starts
// only after a Turn that succeeded: a failure, a stop or a wait leaves the
// queue paused for the user to resume. The Turn must still be the
// conversation's newest, so a manual send that already replaced it wins.
func (s *HubService) dispatchAfterExit(exit hub.ExecutionExit) {
	if s.Turns == nil || exit.SessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Capture the candidate before checking its predecessor. A delayed
	// exit must not pick up a message queued after a newer turn failed.
	items, err := s.Store.PendingInputs(ctx, exit.SessionID)
	if err != nil || len(items) == 0 || items[0].State != hub.PendingQueued {
		return
	}
	latest, err := s.Store.LatestTurn(ctx, exit.SessionID)
	if err != nil || latest.ID != exit.TurnID || latest.Status != engine.Succeeded {
		return
	}
	if _, err = s.Turns.dispatch(ctx, exit.SessionID, items[0]); err != nil && !errors.Is(err, hub.ErrPendingGone) && !errors.Is(err, hub.ErrSessionBusy) {
		// The queue pauses on the head, which says why.
		_ = s.Store.NotePendingError(ctx, exit.SessionID, items[0].ID, "未能发送："+err.Error())
	}
}
