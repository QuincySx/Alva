package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
)

// FrozenTurnContext captures the exact dynamic and memory blocks injected on a
// given turn so subsequent multi-turn replays restore identical bytes and never
// invalidate the upstream Prompt Prefix Cache.
type FrozenTurnContext struct {
	SessionID string `json:"sessionId"`
	TurnID    string `json:"turnId"`
	Memory    string `json:"memory,omitempty"`
	Dynamic   string `json:"dynamic,omitempty"`
	Digest    string `json:"digest"`
}

// TurnContextCache freezes per-turn dynamic context blocks in memory (and can
// be backed by a persistence callback when mounted in Hub).
type TurnContextCache struct {
	mu      sync.RWMutex
	entries map[string]FrozenTurnContext
}

func NewTurnContextCache() *TurnContextCache {
	return &TurnContextCache{entries: make(map[string]FrozenTurnContext)}
}

func turnContextKey(sessionID, turnID string) string {
	return strings.TrimSpace(sessionID) + "\x00" + strings.TrimSpace(turnID)
}

func digestTurnContext(memory, dynamic string) string {
	h := sha256.New()
	_, _ = h.Write([]byte("turn-ctx-v1\x00"))
	_, _ = h.Write([]byte(memory))
	_, _ = h.Write([]byte("\x00"))
	_, _ = h.Write([]byte(dynamic))
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// FreezeOnce stores the first context snapshot for (sessionID, turnID) and
// returns it. Subsequent calls for the same turn return the frozen original
// bytes without overwriting them, guaranteeing byte-stable historical replay.
func (c *TurnContextCache) FreezeOnce(sessionID, turnID, memory, dynamic string) FrozenTurnContext {
	key := turnContextKey(sessionID, turnID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.entries[key]; ok {
		return existing
	}
	frozen := FrozenTurnContext{
		SessionID: strings.TrimSpace(sessionID),
		TurnID:    strings.TrimSpace(turnID),
		Memory:    memory,
		Dynamic:   dynamic,
		Digest:    digestTurnContext(memory, dynamic),
	}
	c.entries[key] = frozen
	return frozen
}

// Get returns the previously frozen turn context if present.
func (c *TurnContextCache) Get(sessionID, turnID string) (FrozenTurnContext, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.entries[turnContextKey(sessionID, turnID)]
	return v, ok
}

// ClearSession drops cached turn contexts when a session is deleted or reset.
func (c *TurnContextCache) ClearSession(sessionID string) {
	prefix := strings.TrimSpace(sessionID) + "\x00"
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if strings.HasPrefix(k, prefix) {
			delete(c.entries, k)
		}
	}
}
