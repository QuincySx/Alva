// INPUT: An ordered saved key list, a provider constructor and typed provider errors from the first undelivered model call.
// OUTPUT: A LanguageModel that relays one call to the next saved key after a rate-limit, credential or payment rejection, never after output reached the caller.
// POS: [L7 composition] Product key-relay policy; integration/llm/provider stays free of retry/fallback decisions.
package bootstrap

import (
	"context"
	"errors"
	"net/http"

	"github.com/QuincySx/Alva/integration/llm/provider"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// keyRelayModel holds one provider model per saved key, in use order. Every call
// starts from the first key: no key is remembered across calls, nothing sleeps
// or backs off, and the same request is replayed unchanged.
type keyRelayModel struct{ models []abi.LanguageModel }

// buildKeyRelay builds the primary model and one model per fallback key. With no
// fallback keys it returns the plain provider model.
func buildKeyRelay(kind provider.Kind, config provider.Config, fallbackKeys []string) (abi.LanguageModel, error) {
	first, err := provider.Build(kind, config)
	if err != nil || len(fallbackKeys) == 0 {
		return first, err
	}
	models := []abi.LanguageModel{first}
	for _, key := range fallbackKeys {
		next := config
		next.APIKey = key
		model, err := provider.Build(kind, next)
		if err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return &keyRelayModel{models: models}, nil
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

func (m *keyRelayModel) Stream(ctx context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	for i, model := range m.models {
		if err := ctx.Err(); err != nil {
			return err
		}
		delivered := false
		err := model.Stream(ctx, request, func(chunk wire.StreamChunk) error {
			delivered = true
			return emit(chunk)
		})
		if err == nil || delivered || ctx.Err() != nil || i == len(m.models)-1 || !relayableKeyError(err) {
			return err
		}
	}
	return nil // unreachable: the last key always returns above
}

// relayableKeyError is true only for a provider rejection that another key could
// cure: rate limit, credential, or HTTP 402 (payment/quota).
func relayableKeyError(err error) bool {
	var failure *agentabi.ProviderError
	if !errors.As(err, &failure) {
		return false
	}
	if failure.Kind == agentabi.ProviderRateLimited || failure.Kind == agentabi.ProviderCredential {
		return true
	}
	return failure.StatusCode != nil && *failure.StatusCode == http.StatusPaymentRequired
}
