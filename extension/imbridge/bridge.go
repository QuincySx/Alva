package imbridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Supported ChannelBinding.TargetKind values.
const (
	TargetKindBot       = "bot"
	TargetKindGroup     = "group"
	TargetKindFactory   = "factory"
	TargetKindWorkspace = "workspace"
)

var (
	// ErrBridgeDisabled is returned when the IM bridge router is OFF (default).
	ErrBridgeDisabled = errors.New("imbridge: bridge router is disabled")

	// ErrChatNotBound is returned when no ChannelBinding matches platform + chatID.
	ErrChatNotBound = errors.New("imbridge: chat is not bound")

	// ErrMentionRequired is returned when a group binding requires a bot mention
	// and the inbound message did not mention the bot.
	ErrMentionRequired = errors.New("imbridge: bot mention required")

	// ErrSenderUnauthorized is returned when the sender is missing or not
	// authorized by AllowedSenders (or OwnerID when AllowedSenders is empty).
	ErrSenderUnauthorized = errors.New("imbridge: sender is not authorized")
)

// ChannelBinding maps one external IM chat/group to a local Hub target
// (bot, group, factory, or workspace) and enforces Fail-Closed sender access.
type ChannelBinding struct {
	ConnectorID    string   `json:"connectorId,omitempty"`
	Platform       string   `json:"platform"` // telegram | feishu | discord | slack | weixin
	ChatID         string   `json:"chatId"`
	TargetKind     string   `json:"targetKind,omitempty"` // bot | group | factory | workspace
	TargetID       string   `json:"targetId,omitempty"`
	Workspace      string   `json:"workspace,omitempty"`
	CustomPrompt   string   `json:"customPrompt,omitempty"`
	OwnerID        string   `json:"ownerId,omitempty"`
	AllowedSenders []string `json:"allowedSenders,omitempty"` // empty => owner-only (Fail-Closed)
	ReplyOnMention bool     `json:"replyOnMention"`
	DraftOnly      bool     `json:"draftOnly"`
}

// Clone returns a defensive copy so callers cannot mutate internal slices.
func (b ChannelBinding) Clone() ChannelBinding {
	cp := b
	if b.AllowedSenders != nil {
		cp.AllowedSenders = slices.Clone(b.AllowedSenders)
	}
	return cp
}

// InboundMessage is one normalized message from an optional IM bridge plugin.
type InboundMessage struct {
	Platform  string
	ChatID    string
	SenderID  string
	Text      string
	Mentioned bool
}

// ChannelBridge is the optional L4 extension contract implemented by IM plugins.
// Disabled by default: zero network connections or context tokens when unmounted.
type ChannelBridge interface {
	Platform() string
	Send(ctx context.Context, chatID, text string) error
}

// Router dispatches inbound IM messages only when enabled, bound, authorized
// under Fail-Closed sender rules, and matching ReplyOnMention rules.
type Router struct {
	mu       sync.RWMutex
	enabled  bool
	bindings map[string]ChannelBinding
}

func NewRouter() *Router {
	return &Router{bindings: make(map[string]ChannelBinding)}
}

func bindingKey(platform, chatID string) string {
	return strings.ToLower(strings.TrimSpace(platform)) + ":" + strings.TrimSpace(chatID)
}

func normalizeBinding(b ChannelBinding) (ChannelBinding, error) {
	platform := strings.ToLower(strings.TrimSpace(b.Platform))
	chatID := strings.TrimSpace(b.ChatID)
	if platform == "" || chatID == "" {
		return ChannelBinding{}, errors.New("platform and chatId are required")
	}
	cp := b.Clone()
	cp.ConnectorID = strings.TrimSpace(cp.ConnectorID)
	cp.Platform = platform
	cp.ChatID = chatID
	cp.TargetKind = strings.ToLower(strings.TrimSpace(cp.TargetKind))
	cp.TargetID = strings.TrimSpace(cp.TargetID)
	cp.Workspace = strings.TrimSpace(cp.Workspace)
	cp.OwnerID = strings.TrimSpace(cp.OwnerID)
	if len(cp.AllowedSenders) > 0 {
		cleaned := make([]string, 0, len(cp.AllowedSenders))
		for _, id := range cp.AllowedSenders {
			if trimmed := strings.TrimSpace(id); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		cp.AllowedSenders = cleaned
	}
	return cp, nil
}

// IsEnabled reports whether the router has been explicitly enabled.
func (r *Router) IsEnabled() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	enabled := r.enabled
	r.mu.RUnlock()
	return enabled
}

func (r *Router) SetEnabled(on bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.enabled = on
	r.mu.Unlock()
}

func (r *Router) Bind(b ChannelBinding) error {
	if r == nil {
		return ErrBridgeDisabled
	}
	normalized, err := normalizeBinding(b)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.bindings == nil {
		r.bindings = make(map[string]ChannelBinding)
	}
	r.bindings[bindingKey(normalized.Platform, normalized.ChatID)] = normalized
	r.mu.Unlock()
	return nil
}

// Unbind removes a single platform/chat binding.
func (r *Router) Unbind(platform, chatID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.bindings, bindingKey(platform, chatID))
	r.mu.Unlock()
}

// ReplaceBindings atomically replaces the router's binding table after
// validating every candidate binding.
func (r *Router) ReplaceBindings(bindings []ChannelBinding) error {
	if r == nil {
		return ErrBridgeDisabled
	}
	next := make(map[string]ChannelBinding, len(bindings))
	for _, b := range bindings {
		normalized, err := normalizeBinding(b)
		if err != nil {
			return err
		}
		key := bindingKey(normalized.Platform, normalized.ChatID)
		if _, dup := next[key]; dup {
			return fmt.Errorf("imbridge: duplicate channel binding for %s", key)
		}
		next[key] = normalized
	}
	r.mu.Lock()
	r.bindings = next
	r.mu.Unlock()
	return nil
}

// Bindings returns a deterministic defensive snapshot of all bound channels.
func (r *Router) Bindings() []ChannelBinding {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.bindings) == 0 {
		return nil
	}
	keys := make([]string, 0, len(r.bindings))
	for k := range r.bindings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]ChannelBinding, 0, len(keys))
	for _, k := range keys {
		out = append(out, r.bindings[k].Clone())
	}
	return out
}

func senderAuthorized(b ChannelBinding, senderID string) bool {
	sender := strings.TrimSpace(senderID)
	if sender == "" {
		return false
	}
	hasAllowlist := false
	for _, id := range b.AllowedSenders {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		hasAllowlist = true
		if trimmed == sender {
			return true
		}
	}
	if hasAllowlist {
		return false
	}
	owner := strings.TrimSpace(b.OwnerID)
	return owner != "" && owner == sender
}

// Route validates an inbound message against the router's enabled flag,
// chat binding, group mention gate, and Fail-Closed sender access rules.
// When AllowedSenders is empty, only an explicit OwnerID match is permitted.
func (r *Router) Route(msg InboundMessage) (ChannelBinding, error) {
	if r == nil {
		return ChannelBinding{}, ErrBridgeDisabled
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabled {
		return ChannelBinding{}, ErrBridgeDisabled
	}
	b, ok := r.bindings[bindingKey(msg.Platform, msg.ChatID)]
	if !ok {
		return ChannelBinding{}, ErrChatNotBound
	}
	if b.ReplyOnMention && !msg.Mentioned {
		return ChannelBinding{}, ErrMentionRequired
	}
	if !senderAuthorized(b, msg.SenderID) {
		return ChannelBinding{}, ErrSenderUnauthorized
	}
	return b.Clone(), nil
}

// Admit checks whether an inbound message should be forwarded into Alva under
// the same Fail-Closed rules as Route.
func (r *Router) Admit(msg InboundMessage) (ChannelBinding, bool) {
	b, err := r.Route(msg)
	if err != nil {
		return ChannelBinding{}, false
	}
	return b, true
}
