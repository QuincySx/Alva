package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func resolveConnectionConfig(ctx context.Context, base Config, connections *product.ConnectionsService, target hub.Target, sessionID string) (Config, error) {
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
	applyProviderSessionHeaders(&resolved.Config, sessionID)
	base.Demo = false
	base.ProviderKind = resolved.Kind
	base.Provider = resolved.Config
	base.ImageCapable = resolved.ImageCapable
	base.audioCapable, base.videoCapable = resolved.AudioCapable, resolved.VideoCapable
	base.FallbackKeys = resolved.FallbackKeys
	return base, nil
}

func isOpenCodeEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "opencode.ai" || strings.HasSuffix(host, ".opencode.ai")
}

// applyProviderSessionHeaders attaches stable per-conversation routing headers
// required by gateways like OpenCode Go (x-opencode-session) without overwriting
// an explicit header configured by the user.
func applyProviderSessionHeaders(cfg *provider.Config, sessionID string) {
	if cfg == nil || !isOpenCodeEndpoint(cfg.Endpoint) {
		return
	}
	for k := range cfg.Headers {
		if http.CanonicalHeaderKey(k) == "X-Opencode-Session" {
			return
		}
	}
	token := strings.TrimSpace(sessionID)
	if token == "" {
		token = "alva"
	}
	token = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, token)
	if len(token) > 96 {
		token = token[:96]
	}
	if !strings.HasPrefix(token, "ses_") {
		token = "ses_" + token
	}
	headers := make(map[string]string, len(cfg.Headers)+1)
	for k, v := range cfg.Headers {
		headers[k] = v
	}
	headers["X-Opencode-Session"] = token
	cfg.Headers = headers
}

func isOfficialGeminiEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") || !strings.EqualFold(u.Hostname(), "generativelanguage.googleapis.com") {
		return false
	}
	if u.Port() != "" && u.Port() != "443" {
		return false
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	return cleanPath == "" || cleanPath == "/v1beta" || cleanPath == "/v1" || strings.HasPrefix(cleanPath, "/v1beta/models/") || strings.HasPrefix(cleanPath, "/v1/models/")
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
	if len(resolved.Config.Headers) > 0 {
		return nil, nil, errors.New("external CLI overlay cannot transmit custom connection headers; use Alva native engine or remove custom headers")
	}
	if len(resolved.Config.ExtraBody) > 0 {
		return nil, nil, errors.New("external CLI overlay cannot transmit custom provider routing options; use Alva native engine")
	}
	env := make(map[string]string, 2)
	var secrets []string
	key := strings.TrimSpace(resolved.Config.APIKey)
	if key != "" {
		secrets = append(secrets, key)
	}
	endpoint := strings.TrimRight(strings.TrimSpace(resolved.Config.Endpoint), "/")
	if endpoint != "" {
		u, parseErr := url.Parse(endpoint)
		if parseErr != nil || u.Scheme == "" || u.Host == "" {
			return nil, nil, errors.New("invalid connection endpoint for external CLI overlay")
		}
		if u.RawQuery != "" || u.Fragment != "" {
			return nil, nil, errors.New("external CLI overlay cannot represent connection endpoints with query parameters or fragments")
		}
	}
	switch string(resolved.Kind) {
	case "openai_responses", "openai_chat":
		base := strings.TrimSuffix(strings.TrimSuffix(endpoint, "/responses"), "/chat/completions")
		if endpoint != "" && base == "" {
			return nil, nil, errors.New("external CLI overlay cannot derive OpenAI base URL from connection endpoint")
		}
		if base != "" {
			env["OPENAI_BASE_URL"] = base
		}
		env["OPENAI_API_KEY"] = key
	case "anthropic":
		base := strings.TrimSuffix(strings.TrimSuffix(endpoint, "/v1/messages"), "/messages")
		if endpoint != "" && base == "" {
			return nil, nil, errors.New("external CLI overlay cannot derive Anthropic base URL from connection endpoint")
		}
		if base != "" {
			env["ANTHROPIC_BASE_URL"] = base
		}
		env["ANTHROPIC_API_KEY"] = key
		env["ANTHROPIC_AUTH_TOKEN"] = ""
		env["CLAUDE_CODE_USE_BEDROCK"] = ""
		env["CLAUDE_CODE_USE_VERTEX"] = ""
	case "gemini":
		if endpoint != "" && !isOfficialGeminiEndpoint(endpoint) {
			return nil, nil, errors.New("external CLI overlay cannot target a custom Gemini endpoint; use Alva native engine or the official Gemini endpoint")
		}
		env["GEMINI_API_KEY"] = key
		env["GOOGLE_GENAI_USE_VERTEXAI"] = ""
		env["GOOGLE_API_KEY"] = ""
	default:
		return nil, nil, errors.New("unsupported connection protocol for external engine")
	}
	return env, secrets, nil
}
