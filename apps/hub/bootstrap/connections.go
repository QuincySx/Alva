package bootstrap

import (
	"context"
	"errors"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
)

func resolveConnectionConfig(ctx context.Context, base Config, connections *product.ConnectionsService, target hub.Target) (Config, error) {
	if !product.IsConnectionTarget(target) {
		return base, nil
	}
	if connections == nil {
		return Config{}, errors.New("model connection service is unavailable")
	}
	resolved, err := connections.ResolveTargetKeys(ctx, target)
	if err != nil {
		return Config{}, err
	}
	base.Demo = false
	base.ProviderKind = resolved.Kind
	base.Provider = resolved.Config
	base.ImageCapable = resolved.ImageCapable
	base.FallbackKeys = resolved.FallbackKeys
	return base, nil
}

func resolveExternalConnectionEnv(ctx context.Context, connections *product.ConnectionsService, vendor string, req engine.Request) (map[string]string, []string, error) {
	if connections == nil {
		return nil, nil, errors.New("model connection service is unavailable")
	}
	target := hub.Target{
		EngineID:      vendor,
		ModelID:       req.Model,
		ProviderID:    req.Provider,
		AccountSource: req.AccountSource,
		BillingRoute:  req.BillingRoute,
	}
	resolved, err := connections.ResolveTargetKeys(ctx, target)
	if err != nil {
		return nil, nil, err
	}
	env := make(map[string]string, 2)
	var secrets []string
	key := strings.TrimSpace(resolved.Config.APIKey)
	if key != "" {
		secrets = append(secrets, key)
	}
	endpoint := strings.TrimRight(strings.TrimSpace(resolved.Config.Endpoint), "/")
	switch string(resolved.Kind) {
	case "openai_responses", "openai_chat":
		base := strings.TrimSuffix(strings.TrimSuffix(endpoint, "/responses"), "/chat/completions")
		if base != "" {
			env["OPENAI_BASE_URL"] = base
		}
		if key != "" {
			env["OPENAI_API_KEY"] = key
		}
	case "anthropic":
		base := strings.TrimSuffix(strings.TrimSuffix(endpoint, "/v1/messages"), "/messages")
		if base != "" {
			env["ANTHROPIC_BASE_URL"] = base
		}
		if key != "" {
			env["ANTHROPIC_API_KEY"] = key
		}
	case "gemini":
		if key != "" {
			env["GEMINI_API_KEY"] = key
		}
	default:
		return nil, nil, errors.New("unsupported connection protocol for external engine")
	}
	return env, secrets, nil
}
