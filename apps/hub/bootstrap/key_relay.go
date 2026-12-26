package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/llm/provider"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const statusOverloaded = 529

// keyRelayModel holds one provider model per saved key, in use order. Without
// a shared CooldownTracker every call starts at key 0 with no cross-call memory.
// With a CooldownTracker, calls rotate to the first non-cooling key and record
// 429/529 Retry-After windows per (connectionID, keyIndex) without ever storing
// raw API keys.
type keyRelayModel struct {
	models       []abi.LanguageModel
	connectionID string
	tracker      *product.CooldownTracker
}

// buildKeyRelay builds the primary model and one model per fallback key without
// shared cooldown tracking. With no fallback keys it returns the plain provider model.
func buildKeyRelay(kind provider.Kind, config provider.Config, fallbackKeys []string) (abi.LanguageModel, error) {
	return buildKeyRelayWithCooldown(kind, config, fallbackKeys, "", nil)
}

// buildKeyRelayWithCooldown builds the primary model and one model per fallback
// key, optionally wired to a shared CooldownTracker for connectionID.
func buildKeyRelayWithCooldown(kind provider.Kind, config provider.Config, fallbackKeys []string, connectionID string, tracker *product.CooldownTracker) (abi.LanguageModel, error) {
	first, err := provider.Build(kind, config)
	if err != nil {
		return nil, err
	}
	if len(fallbackKeys) == 0 && (tracker == nil || connectionID == "") {
		return first, nil
	}
	models := make([]abi.LanguageModel, 0, 1+len(fallbackKeys))
	models = append(models, first)
	for _, key := range fallbackKeys {
		next := config
		next.APIKey = key
		model, err := provider.Build(kind, next)
		if err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return &keyRelayModel{
		models:       models,
		connectionID: connectionID,
		tracker:      tracker,
	}, nil
}

func (m *keyRelayModel) ProviderID() string {
	if identity, ok := m.models[0].(abi.ModelIdentity); ok {
		return identity.ProviderID()
	}
	return ""
}

func (m *keyRelayModel) ModelID() string {
	if identity, ok := m.models[0].(abi.ModelIdentity); ok {
		return identity.ModelID()
	}
	return ""
}

func (m *keyRelayModel) candidateOrder() []int {
	n := len(m.models)
	if n == 0 {
		return nil
	}
	if m.tracker == nil || m.connectionID == "" {
		order := make([]int, n)
		for i := range order {
			order[i] = i
		}
		return order
	}
	start := m.tracker.PickKey(m.connectionID, n, 0)
	if m.tracker.IsCoolingDown(m.connectionID, start) {
		// Every key is cooling down: try only the soonest-expiring key once
		// rather than hammering all rate-limited keys in a loop.
		return []int{start}
	}
	order := make([]int, 0, n)
	for offset := 0; offset < n; offset++ {
		idx := (start + offset) % n
		if !m.tracker.IsCoolingDown(m.connectionID, idx) {
			order = append(order, idx)
		}
	}
	if len(order) == 0 {
		return []int{start}
	}
	return order
}

func (m *keyRelayModel) Stream(ctx context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	candidates := m.candidateOrder()
	for pos, keyIdx := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		delivered := false
		err := m.models[keyIdx].Stream(ctx, request, func(chunk wire.StreamChunk) error {
			delivered = true
			return emit(chunk)
		})
		if err != nil && m.tracker != nil && m.connectionID != "" {
			if retryAfter, isRateLimit := cooldownDurationForError(err); isRateLimit {
				m.tracker.RecordRateLimit(m.connectionID, keyIdx, retryAfter)
			}
		}
		if err == nil || delivered || ctx.Err() != nil || pos == len(candidates)-1 || !relayableKeyError(err) {
			return err
		}
	}
	return nil // unreachable: the last candidate always returns above
}

// cooldownDurationForError detects HTTP 429 (rate-limited) or HTTP 529
// (provider overloaded) errors and extracts any Retry-After duration.
func cooldownDurationForError(err error) (time.Duration, bool) {
	var failure *agentabi.ProviderError
	if !errors.As(err, &failure) {
		return 0, false
	}
	isRateLimit := failure.Kind == agentabi.ProviderRateLimited ||
		(failure.StatusCode != nil && (*failure.StatusCode == http.StatusTooManyRequests || *failure.StatusCode == statusOverloaded))
	if !isRateLimit {
		return 0, false
	}
	if failure.RetryAfter != nil && *failure.RetryAfter > 0 {
		return *failure.RetryAfter, true
	}
	return 0, true
}

// relayableKeyError is true only for a provider rejection that another key could
// cure: rate limit (429), overloaded (529), credential (401/403), or payment/quota (402).
func relayableKeyError(err error) bool {
	var failure *agentabi.ProviderError
	if !errors.As(err, &failure) {
		return false
	}
	if failure.Kind == agentabi.ProviderRateLimited || failure.Kind == agentabi.ProviderCredential {
		return true
	}
	return failure.StatusCode != nil && (*failure.StatusCode == http.StatusPaymentRequired || *failure.StatusCode == statusOverloaded)
}
