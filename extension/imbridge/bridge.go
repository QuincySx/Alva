package imbridge

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// ChannelBinding maps one external IM chat/group to a local workspace and an
// optional per-chat system prompt, enforcing an explicit sender allowlist.
type ChannelBinding struct {
	Platform       string   `json:"platform"` // telegram | feishu | discord | slack | weixin
	ChatID         string   `json:"chatId"`
	Workspace      string   `json:"workspace,omitempty"`
	CustomPrompt   string   `json:"customPrompt,omitempty"`
	AllowedSenders []string `json:"allowedSenders,omitempty"` // empty => owner-only or explicitly configured
	ReplyOnMention bool     `json:"replyOnMention"`
	DraftOnly      bool     `json:"draftOnly"`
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

// Router dispatches inbound IM messages only when enabled, authorized by
// AllowedSenders, and matching ReplyOnMention rules.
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

func (r *Router) SetEnabled(on bool) {
	r.mu.Lock()
	r.enabled = on
	r.mu.Unlock()
}

func (r *Router) Bind(b ChannelBinding) error {
	if strings.TrimSpace(b.Platform) == "" || strings.TrimSpace(b.ChatID) == "" {
		return errors.New("platform and chatId are required")
	}
	r.mu.Lock()
	r.bindings[bindingKey(b.Platform, b.ChatID)] = b
	r.mu.Unlock()
	return nil
}

// Admit checks whether an inbound message should be forwarded into Alva.
func (r *Router) Admit(msg InboundMessage) (ChannelBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabled {
		return ChannelBinding{}, false
	}
	b, ok := r.bindings[bindingKey(msg.Platform, msg.ChatID)]
	if !ok {
		return ChannelBinding{}, false
	}
	if b.ReplyOnMention && !msg.Mentioned {
		return ChannelBinding{}, false
	}
	if len(b.AllowedSenders) > 0 {
		allowed := false
		for _, id := range b.AllowedSenders {
			if strings.TrimSpace(id) == strings.TrimSpace(msg.SenderID) {
				allowed = true
				break
			}
		}
		if !allowed {
			return ChannelBinding{}, false
		}
	}
	return b, true
}
