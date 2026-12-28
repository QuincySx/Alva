package product

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

// BotTriggerCoordinatorDependencies explicitly supplies the narrow storage,
// authorization-fingerprint, dispatch and webhook-ingress ports required by
// Bot/group triggers without coupling the scheduler to HubService.
type BotTriggerCoordinatorDependencies struct {
	Store           hub.BotTriggerClaimStore
	AuthFingerprint func(context.Context, hub.BotTrigger) (string, error)
	Dispatch        func(context.Context, hub.BotTrigger, string) error
	AcceptWebhook   func(ctx context.Context, owner, triggerID, secret string, unixSec int64, nonce string, body []byte, signature string, nowTime time.Time) (hub.BotTrigger, error)
}

// BotTriggerCoordinator owns explicit scheduled-scan ticking and verified
// dispatch of Bot/group triggers into existing CompanionService/Runtime owners.
// Opening a HubService never starts a background timer automatically; the
// application owner calls Start() and Close(ctx) explicitly.
type BotTriggerCoordinator struct {
	Store           hub.BotTriggerClaimStore
	authFingerprint func(context.Context, hub.BotTrigger) (string, error)
	dispatch        func(context.Context, hub.BotTrigger, string) error
	acceptWebhook   func(ctx context.Context, owner, triggerID, secret string, unixSec int64, nonce string, body []byte, signature string, nowTime time.Time) (hub.BotTrigger, error)
	mu              sync.Mutex
	gate            chan struct{}
	owner           context.Context
	cancel          context.CancelFunc
	exited          chan struct{}
	closed          bool
	problem         bool
}

func NewBotTriggerCoordinator(deps BotTriggerCoordinatorDependencies) (*BotTriggerCoordinator, error) {
	if deps.Store == nil || deps.AuthFingerprint == nil || deps.Dispatch == nil {
		return nil, errors.New("bot trigger store, authorization fingerprint and dispatcher required")
	}
	owner, cancel := context.WithCancel(context.Background())
	return &BotTriggerCoordinator{
		Store:           deps.Store,
		authFingerprint: deps.AuthFingerprint,
		dispatch:        deps.Dispatch,
		acceptWebhook:   deps.AcceptWebhook,
		gate:            make(chan struct{}, 1),
		owner:           owner,
		cancel:          cancel,
	}, nil
}

func newBotTriggerCoordinator(service *HubService, store hub.BotTriggerClaimStore) *BotTriggerCoordinator {
	coord, err := NewBotTriggerCoordinator(BotTriggerCoordinatorDependencies{
		Store:           store,
		AuthFingerprint: service.botTriggerAuthFingerprint,
		Dispatch:        service.dispatchBotTrigger,
		AcceptWebhook:   service.AcceptAndDispatchWebhook,
	})
	if err != nil {
		panic(err)
	}
	return coord
}

func (c *BotTriggerCoordinator) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("bot trigger owner is closed")
	}
	if c.exited != nil {
		return nil
	}
	ctx := c.owner
	c.exited = make(chan struct{})
	go func() {
		defer close(c.exited)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				qctx, stop := context.WithTimeout(ctx, 10*time.Second)
				err := c.Tick(qctx, time.Now().UTC().UnixMilli())
				stop()
				if err != nil && ctx.Err() == nil {
					c.mu.Lock()
					c.problem = true
					c.mu.Unlock()
				}
			}
		}
	}()
	return nil
}

func (c *BotTriggerCoordinator) HasError() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.problem
}

func (c *BotTriggerCoordinator) Close(ctx context.Context) error {
	c.mu.Lock()
	c.closed = true
	if c.cancel != nil {
		c.cancel()
	}
	exited := c.exited
	c.mu.Unlock()
	if exited != nil {
		select {
		case <-exited:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case c.gate <- struct{}{}:
		<-c.gate
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Tick checks bounded due schedule triggers, verifies route fingerprints,
// atomically claims each run (so concurrent ticks never double-fire), and
// dispatches to the target companion or group. Missed intervals are never
// caught up in a storm: next_run_at always advances from at.
func (c *BotTriggerCoordinator) Tick(ctx context.Context, at int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	admission, cancel := context.WithCancel(c.owner)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	ctx = admission

	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errors.New("bot trigger owner is closed")
	}

	due, err := c.Store.DueBotTriggers(ctx, at, 16)
	if err != nil {
		return err
	}
	for _, trig := range due {
		if err := ctx.Err(); err != nil {
			return err
		}
		curFP, fpErr := c.authFingerprint(ctx, trig)
		if fpErr != nil || trig.AuthFingerprint == "" || curFP != trig.AuthFingerprint {
			_ = c.Store.RecordBotTriggerOutcome(ctx, trig.OwnerID, trig.ID, at, 0, "route_changed", "target route or group changed; review and re-enable", true)
			continue
		}
		nextRunAt := at + trig.IntervalMinutes*60*1000
		claimed, claimErr := c.Store.ClaimBotTriggerRun(ctx, trig.OwnerID, trig.ID, trig.Revision, at, nextRunAt)
		if claimErr != nil {
			return claimErr
		}
		if !claimed {
			continue
		}
		dispErr := c.dispatch(ctx, trig, trig.Prompt)
		switch {
		case dispErr == nil:
			_ = c.Store.RecordBotTriggerOutcome(ctx, trig.OwnerID, trig.ID, at, nextRunAt, "dispatched", "", false)
		case errors.Is(dispErr, hub.ErrSessionBusy) || errors.Is(dispErr, hub.ErrRuntimeCapacity):
			_ = c.Store.RecordBotTriggerOutcome(ctx, trig.OwnerID, trig.ID, at, nextRunAt, "busy_skipped", dispErr.Error(), false)
		case errors.Is(dispErr, hub.ErrCompanionDisabled) || errors.Is(dispErr, hub.ErrNotFound):
			_ = c.Store.RecordBotTriggerOutcome(ctx, trig.OwnerID, trig.ID, at, 0, "route_changed", dispErr.Error(), true)
		default:
			_ = c.Store.RecordBotTriggerOutcome(ctx, trig.OwnerID, trig.ID, at, nextRunAt, "error", shortText(dispErr.Error(), 240), false)
		}
	}
	return nil
}

// dispatchBotTrigger delivers prompt through the existing HubService owner.
// Scheduled/webhook triggers only run after explicit user arming locked the
// target companion/group fingerprint.
func (s *HubService) dispatchBotTrigger(ctx context.Context, trig hub.BotTrigger, prompt string) error {
	if s == nil || s.Companions == nil {
		return errors.New("companion service unavailable")
	}
	switch trig.TargetKind {
	case hub.BotTriggerTargetCompanion:
		_, err := s.SubmitCompanion(ctx, trig.OwnerID, trig.TargetID, prompt, true)
		return err
	case hub.BotTriggerTargetGroup:
		g, err := s.Companions.readGroup(ctx, trig.OwnerID, trig.TargetID)
		if err != nil {
			return err
		}
		if !g.Enabled || g.Deleted {
			return hub.ErrCompanionDisabled
		}
		if len(g.Members) == 0 {
			return errors.New("target group has no members")
		}
		var mentions []string
		if g.ReplyMode != "all" {
			limit := g.ReplyLimit
			if limit <= 0 || limit > len(g.Members) {
				limit = len(g.Members)
			}
			mentions = g.Members[:limit]
		}
		_, err = s.RunCompanionGroup(ctx, trig.OwnerID, trig.TargetID, g.Revision, prompt, mentions, true)
		return err
	default:
		return errors.New("unsupported trigger target_kind")
	}
}

// AcceptAndDispatchWebhook verifies all webhook security gates and dispatches
// the fenced prompt into the target companion or group.
func (s *HubService) AcceptAndDispatchWebhook(ctx context.Context, owner, triggerID, secret string, unixSec int64, nonce string, body []byte, signature string, nowTime time.Time) (hub.BotTrigger, error) {
	trig, prompt, err := s.VerifyAndAcceptWebhook(ctx, owner, triggerID, secret, unixSec, nonce, body, signature, nowTime)
	if err != nil {
		return hub.BotTrigger{}, err
	}
	ts, _ := s.botTriggerStore()
	dispErr := s.dispatchBotTrigger(ctx, trig, prompt)
	switch {
	case dispErr == nil:
		if ts != nil {
			_ = ts.RecordBotTriggerOutcome(ctx, owner, triggerID, nowTime.UnixMilli(), 0, "dispatched", "", false)
		}
		return trig, nil
	case errors.Is(dispErr, hub.ErrSessionBusy) || errors.Is(dispErr, hub.ErrRuntimeCapacity):
		if ts != nil {
			_ = ts.RecordBotTriggerOutcome(ctx, owner, triggerID, nowTime.UnixMilli(), 0, "busy_skipped", dispErr.Error(), false)
		}
		return trig, dispErr
	default:
		if ts != nil {
			_ = ts.RecordBotTriggerOutcome(ctx, owner, triggerID, nowTime.UnixMilli(), 0, "error", shortText(dispErr.Error(), 240), false)
		}
		return trig, dispErr
	}
}

// WebhookHTTPHandler exposes a fail-closed POST-only ingress endpoint for
// HMAC-authenticated webhook triggers owned by owner.
func (c *BotTriggerCoordinator) WebhookHTTPHandler(owner string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		triggerID := strings.TrimSpace(r.Header.Get("X-Alva-Trigger-Id"))
		secret := r.Header.Get("X-Alva-Webhook-Secret")
		tsRaw := strings.TrimSpace(r.Header.Get("X-Alva-Webhook-Timestamp"))
		nonce := strings.TrimSpace(r.Header.Get("X-Alva-Webhook-Nonce"))
		sig := strings.TrimSpace(r.Header.Get("X-Alva-Webhook-Signature"))
		if triggerID == "" || secret == "" || tsRaw == "" || nonce == "" || sig == "" {
			http.Error(w, "missing required webhook headers", http.StatusUnauthorized)
			return
		}
		unixSec, err := strconv.ParseInt(tsRaw, 10, 64)
		if err != nil {
			http.Error(w, "invalid webhook timestamp", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, hub.MaxBotWebhookPayloadBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, "webhook payload too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "failed reading body", http.StatusBadRequest)
			return
		}
		if c.acceptWebhook == nil {
			http.Error(w, "webhook handler unavailable", http.StatusServiceUnavailable)
			return
		}
		_, dispErr := c.acceptWebhook(r.Context(), owner, triggerID, secret, unixSec, nonce, body, sig, time.Now().UTC())
		switch {
		case dispErr == nil:
			w.WriteHeader(http.StatusAccepted)
		case errors.Is(dispErr, ErrWebhookUnauthorized):
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		case errors.Is(dispErr, ErrWebhookDisabled):
			http.Error(w, "trigger disabled", http.StatusForbidden)
		case errors.Is(dispErr, hub.ErrNotFound):
			http.Error(w, "trigger not found", http.StatusNotFound)
		case errors.Is(dispErr, ErrWebhookReplay):
			http.Error(w, "replay rejected", http.StatusConflict)
		case errors.Is(dispErr, ErrWebhookPayloadLarge):
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		case errors.Is(dispErr, hub.ErrAutomationRouteChanged):
			http.Error(w, "route changed; review and re-enable", http.StatusPreconditionFailed)
		case errors.Is(dispErr, hub.ErrSessionBusy) || errors.Is(dispErr, hub.ErrRuntimeCapacity):
			http.Error(w, "target busy", http.StatusTooManyRequests)
		default:
			http.Error(w, "dispatch failed", http.StatusBadGateway)
		}
	})
}

type botEventChainDepthKey struct{}

func botEventChainDepth(ctx context.Context) int {
	if v, ok := ctx.Value(botEventChainDepthKey{}).(int); ok {
		return v
	}
	return 0
}

func (s *HubService) botEventChainStore() (hub.BotEventChainStore, error) {
	if s == nil {
		return nil, errors.New("hub service unavailable")
	}
	if s.BotTriggers != nil {
		if ecs, ok := s.BotTriggers.Store.(hub.BotEventChainStore); ok {
			return ecs, nil
		}
	}
	if !s.explicitOptionalModules && s.Store != nil {
		if ecs, ok := s.Store.(hub.BotEventChainStore); ok {
			return ecs, nil
		}
	}
	return nil, errors.New("bot event chain store unavailable")
}

func (s *HubService) CreateBotEventRule(ctx context.Context, rule hub.BotEventRule) (hub.BotEventRule, error) {
	ecs, err := s.botEventChainStore()
	if err != nil {
		return hub.BotEventRule{}, err
	}
	return ecs.CreateBotEventRule(ctx, rule)
}

func (s *HubService) ListBotEventRules(ctx context.Context, owner string) ([]hub.BotEventRule, error) {
	ecs, err := s.botEventChainStore()
	if err != nil {
		return nil, err
	}
	return ecs.ListBotEventRules(ctx, owner)
}

func (s *HubService) SetBotEventRuleEnabled(ctx context.Context, owner, id string, expectedRev uint64, enabled, approved bool) (hub.BotEventRule, error) {
	ecs, err := s.botEventChainStore()
	if err != nil {
		return hub.BotEventRule{}, err
	}
	if enabled && !approved {
		return hub.BotEventRule{}, errors.New("enabling a bot event chain rule requires explicit approval")
	}
	rules, err := ecs.ListBotEventRules(ctx, owner)
	if err != nil {
		return hub.BotEventRule{}, err
	}
	var cur *hub.BotEventRule
	for i := range rules {
		if rules[i].ID == id {
			cur = &rules[i]
			break
		}
	}
	if cur == nil {
		return hub.BotEventRule{}, hub.ErrNotFound
	}
	authFP := ""
	if enabled {
		fp, err := s.botTriggerAuthFingerprint(ctx, hub.BotTrigger{
			OwnerID:    owner,
			TargetKind: cur.TargetKind,
			TargetID:   cur.TargetID,
		})
		if err != nil {
			return hub.BotEventRule{}, err
		}
		authFP = fp
	}
	return ecs.SetBotEventRuleEnabled(ctx, owner, id, expectedRev, enabled, authFP)
}

func (s *HubService) DeleteBotEventRule(ctx context.Context, owner, id string, expectedRev uint64) error {
	ecs, err := s.botEventChainStore()
	if err != nil {
		return err
	}
	return ecs.DeleteBotEventRule(ctx, owner, id, expectedRev)
}

// OnSourceEvent evaluates enabled BotEventRules matching an upstream companion
// or group terminal status, enforcing MaxBotEventChainDepth and target route
// fingerprint pinning before dispatching fenced downstream prompts.
func (c *BotTriggerCoordinator) OnSourceEvent(ctx context.Context, owner string, sourceKind hub.BotTriggerTargetKind, sourceID, status, summary string) int {
	if c == nil || c.authFingerprint == nil || c.dispatch == nil {
		return 0
	}
	depth := botEventChainDepth(ctx)
	if depth >= hub.MaxBotEventChainDepth {
		return 0
	}
	ecs, ok := c.Store.(hub.BotEventChainStore)
	if !ok {
		return 0
	}
	rules, err := ecs.MatchingBotEventRules(ctx, owner, sourceKind, sourceID, status)
	if err != nil || len(rules) == 0 {
		return 0
	}
	dispatched := 0
	at := time.Now().UTC().UnixMilli()
	childCtx := context.WithValue(ctx, botEventChainDepthKey{}, depth+1)
	for _, rule := range rules {
		if childCtx.Err() != nil {
			break
		}
		trig := hub.BotTrigger{
			ID:              rule.ID,
			OwnerID:         rule.OwnerID,
			TargetKind:      rule.TargetKind,
			TargetID:        rule.TargetID,
			Title:           rule.Title,
			Prompt:          rule.Prompt,
			AuthFingerprint: rule.AuthFingerprint,
		}
		curFP, fpErr := c.authFingerprint(childCtx, trig)
		if fpErr != nil || rule.AuthFingerprint == "" || curFP != rule.AuthFingerprint {
			_ = ecs.RecordBotEventRuleOutcome(context.WithoutCancel(childCtx), rule.OwnerID, rule.ID, at, "route_changed", "target route or group changed; review and re-enable", true)
			continue
		}
		prompt := rule.Prompt
		if strings.TrimSpace(summary) != "" {
			fenced := FenceWebhookPayload("event:"+string(sourceKind)+":"+sourceID+" ("+status+")", []byte(summary))
			prompt = strings.TrimSpace(prompt) + "\n\n" + fenced
		}
		dispErr := c.dispatch(childCtx, trig, prompt)
		switch {
		case dispErr == nil:
			dispatched++
			_ = ecs.RecordBotEventRuleOutcome(context.WithoutCancel(childCtx), rule.OwnerID, rule.ID, at, "dispatched", "", false)
		case errors.Is(dispErr, hub.ErrSessionBusy) || errors.Is(dispErr, hub.ErrRuntimeCapacity):
			_ = ecs.RecordBotEventRuleOutcome(context.WithoutCancel(childCtx), rule.OwnerID, rule.ID, at, "busy_skipped", dispErr.Error(), false)
		default:
			_ = ecs.RecordBotEventRuleOutcome(context.WithoutCancel(childCtx), rule.OwnerID, rule.ID, at, "error", shortText(dispErr.Error(), 240), false)
		}
	}
	return dispatched
}
