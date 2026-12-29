package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

const catalogMaxBytes = 8 << 20

var ErrConnectionCatalogUnavailable = errors.New("model catalog unavailable; enter an explicit same-origin catalog URL or add model IDs manually")

// ConnectionCatalog contains candidates only. Fetching never saves or enables them.
type ConnectionCatalog struct {
	Models []hub.ConnectionModel `json:"models"`
}

// ConnectionTest and ConnectionKeyTest are the shared hub records: the actual
// validation scope (generation and Agent compatibility remain untested) with one
// result per tested key.
type (
	ConnectionTest    = hub.ConnectionTest
	ConnectionKeyTest = hub.ConnectionKeyTest
)

// TestConnection verifies access to the explicitly configured model catalog with
// a GET per key, in use order, each with its own latency. It deliberately never
// submits a generation request, even when no catalog is available.
//
// Per-key failures are results, not call failures: the returned ConnectionTest
// always lists every key that was tried. The error is nil when at least one key
// worked; when every key failed the result is still returned together with the
// last key's error. Setup failures and cancellation return a zero result.
//
// When the draft is the unchanged saved connection (same protocol, endpoint,
// catalog and auth, no credential or header edits) the result is also persisted
// against the saved revision; see LastTest.
func (s *ConnectionsService) TestConnection(ctx context.Context, draft hub.ConnectionUpdate) (ConnectionTest, error) {
	ctx, err := s.acquire(ctx)
	if err != nil {
		return ConnectionTest{}, err
	}
	defer s.release()
	c, secret, err := s.catalogDraft(ctx, draft)
	if err != nil {
		return ConnectionTest{}, err
	}
	if c.CatalogURL == "" {
		return ConnectionTest{}, ErrConnectionCatalogUnavailable
	}
	keys := secret.Keys()
	if len(keys) == 0 {
		keys = []string{""} // an unauthenticated connection is probed once without a credential
	}
	transport, err := connectionCatalogTransport(c.ProxyURL)
	if err != nil {
		return ConnectionTest{}, err
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	result := ConnectionTest{Scope: "model_catalog_access", At: time.Now().Unix()}
	var lastErr error
	succeeded := false
	for _, key := range keys {
		single := secret
		single.APIKey, single.APIKeys = key, nil
		probe, cancel := context.WithTimeout(ctx, 15*time.Second)
		started := time.Now()
		catalog, probeErr := fetchConnectionCatalog(probe, client, c, single)
		cancel()
		if ctx.Err() != nil {
			return ConnectionTest{}, ctx.Err()
		}
		entry := hub.ConnectionKeyTest{Hint: hub.KeyHint(key), OK: probeErr == nil, LatencyMS: time.Since(started).Milliseconds()}
		if probeErr != nil {
			lastErr = probeErr
			entry.Problem = probeProblem(probeErr)
		} else if !succeeded {
			succeeded, result.ModelCount, result.Catalog = true, len(catalog.Models), catalog.Models
		}
		result.Keys = append(result.Keys, entry)
	}
	if saved, ok := s.Connection(draft.ID); ok && unchangedTestDraft(draft, saved) {
		if store, ok := s.store.(hub.ConnectionTestStore); ok && !storage.Missing(store) {
			if err := store.SaveConnectionTest(ctx, saved.ID, saved.Revision, result); err != nil {
				return result, connectionError("save connection test", err)
			}
			s.mu.Lock()
			s.tests[saved.ID] = connectionTestRecord{result, saved.Revision}
			s.mu.Unlock()
		}
	}
	if !succeeded {
		return result, lastErr
	}
	return result, nil
}

// probeProblem is the sanitized classification of one key's catalog failure:
// the catalog errors never carry response bodies, URLs or keys.
func probeProblem(err error) string {
	text := err.Error()
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

// unchangedTestDraft reports whether a draft tests exactly the saved connection:
// the same revision, source and credentials, so the result describes it.
func unchangedTestDraft(draft hub.ConnectionUpdate, saved hub.ModelConnection) bool {
	if draft.ID == "" || draft.ExpectedRevision != saved.Revision || draft.Protocol != saved.Protocol || draft.Endpoint != saved.Endpoint ||
		draft.CatalogURL != saved.CatalogURL || strings.TrimSpace(draft.ProxyURL) != saved.ProxyURL || draft.Auth != saved.Auth || draft.APIKey != "" || draft.ClearAPIKey || draft.ReplaceHeaders {
		return false
	}
	if draft.ReplaceKeys {
		if len(draft.Keys) != len(saved.KeyHints) {
			return false
		}
		for i, edit := range draft.Keys {
			if edit.Keep != i {
				return false
			}
		}
	}
	return true
}

func connectionCatalogTransport(proxyURL string) (*http.Transport, error) {
	parsedProxy, err := hub.ValidateConnectionProxyURL(strings.TrimSpace(proxyURL))
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 32 << 10,
	}
	if parsedProxy != nil {
		transport.Proxy = http.ProxyURL(parsedProxy)
	}
	return transport, nil
}

func (s *ConnectionsService) FetchModels(ctx context.Context, draft hub.ConnectionUpdate) (ConnectionCatalog, error) {
	ctx, err := s.acquire(ctx)
	if err != nil {
		return ConnectionCatalog{}, err
	}
	defer s.release()
	c, secret, err := s.catalogDraft(ctx, draft)
	if err != nil {
		return ConnectionCatalog{}, err
	}
	if c.CatalogURL == "" {
		return ConnectionCatalog{}, ErrConnectionCatalogUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	transport, err := connectionCatalogTransport(c.ProxyURL)
	if err != nil {
		return ConnectionCatalog{}, err
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return fetchConnectionCatalog(ctx, client, c, secret)
}

func (s *ConnectionsService) catalogDraft(ctx context.Context, u hub.ConnectionUpdate) (hub.ModelConnection, hub.ConnectionSecrets, error) {
	current := hub.ModelConnection{ID: "catalog-draft"}
	var secret hub.ConnectionSecrets
	if u.ID != "" {
		var found bool
		current, found = s.Connection(u.ID)
		if !found {
			return hub.ModelConnection{}, secret, hub.ErrNotFound
		}
		if current.Revision != u.ExpectedRevision {
			return hub.ModelConnection{}, secret, hub.ErrConnectionConflict
		}
		// An edited source cannot silently borrow credentials from the saved source.
		changedSource := current.Protocol != u.Protocol || current.Endpoint != u.Endpoint || current.Auth != u.Auth
		if changedSource && ((current.HasAPIKey && u.APIKey == "" && !u.ClearAPIKey && !u.ReplaceKeys && u.Auth != "none") || len(current.HeaderNames) > 0 && !u.ReplaceHeaders) {
			return hub.ModelConnection{}, secret, errors.New("connection source changed; explicitly enter a key and replace saved headers before testing this source")
		}
		if !changedSource {
			var err error
			secret, err = s.store.ConnectionSecrets(ctx, u.ID, u.ExpectedRevision)
			if err != nil {
				return hub.ModelConnection{}, secret, connectionError("read", err)
			}
		}
	} else {
		if u.ExpectedRevision != 0 {
			return hub.ModelConnection{}, secret, hub.ErrConnectionConflict
		}
		u.ID = current.ID
	}
	checked, secret, err := current.Apply(u, secret)
	return checked, secret, err
}

func fetchConnectionCatalog(ctx context.Context, client *http.Client, c hub.ModelConnection, secret hub.ConnectionSecrets) (ConnectionCatalog, error) {
	var models []hub.ConnectionModel
	ids, cursors := map[string]bool{}, map[string]bool{}
	cursor := ""
	for page := 0; page < 8; page++ {
		address, _ := url.Parse(c.CatalogURL) // ModelConnection.Validate has already constrained the exact origin and URL.
		query := address.Query()
		switch c.Protocol {
		case "anthropic":
			query.Set("limit", "256")
			if cursor != "" {
				query.Set("after_id", cursor)
			}
		case "gemini":
			query.Set("pageSize", "256")
			if cursor != "" {
				query.Set("pageToken", cursor)
			}
		}
		address.RawQuery = query.Encode()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
		if err != nil {
			return ConnectionCatalog{}, errors.New("invalid model catalog request")
		}
		request.Header.Set("Accept", "application/json")
		if c.Protocol == "anthropic" {
			request.Header.Set("Anthropic-Version", "2023-06-01")
		}
		if c.Auth == "api_key" {
			switch c.Protocol {
			case "anthropic":
				request.Header.Set("X-Api-Key", secret.APIKey)
			case "gemini":
				request.Header.Set("X-Goog-Api-Key", secret.APIKey)
			default:
				request.Header.Set("Authorization", "Bearer "+secret.APIKey)
			}
		}
		for k, v := range secret.Headers {
			request.Header.Set(k, v)
		}
		response, err := client.Do(request)
		if err != nil {
			return ConnectionCatalog{}, catalogNetworkError(ctx, err)
		}
		// Error bodies, headers, URLs and transport errors can echo credentials. Never expose them.
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			if response.StatusCode == 404 || response.StatusCode == 405 || response.StatusCode == 501 {
				return ConnectionCatalog{}, ErrConnectionCatalogUnavailable
			}
			if response.StatusCode >= 300 && response.StatusCode < 400 {
				return ConnectionCatalog{}, errors.New("model catalog redirect refused; enter the exact same-origin catalog URL")
			}
			return ConnectionCatalog{}, fmt.Errorf("model catalog request failed (HTTP %d)", response.StatusCode)
		}
		data, readErr := io.ReadAll(io.LimitReader(response.Body, catalogMaxBytes+1))
		response.Body.Close()
		if readErr != nil {
			return ConnectionCatalog{}, catalogNetworkError(ctx, readErr)
		}
		if len(data) > catalogMaxBytes {
			return ConnectionCatalog{}, errors.New("model catalog response exceeds 8 MiB")
		}
		entries, next, err := decodeConnectionCatalogForOrigin(c.Protocol, c.Endpoint, data)
		if err != nil {
			return ConnectionCatalog{}, err
		}
		for _, entry := range entries {
			if catalogPrivateText(entry.ID+"\n"+entry.Name, secret) {
				return ConnectionCatalog{}, errors.New("model catalog returned private credential material")
			}
			if ids[entry.ID] {
				continue
			}
			ids[entry.ID] = true
			models = append(models, entry)
			if len(models) > 2048 {
				return ConnectionCatalog{}, errors.New("model catalog exceeds 2048 candidates")
			}
		}
		if next == "" {
			sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
			return ConnectionCatalog{Models: models}, nil
		}
		if len(next) > 2048 || !utf8.ValidString(next) || strings.ContainsAny(next, "\x00\r\n") || cursors[next] {
			return ConnectionCatalog{}, errors.New("model catalog returned an invalid pagination cursor")
		}
		cursors[next], cursor = true, next
	}
	return ConnectionCatalog{}, errors.New("model catalog exceeds eight pages; narrow the service catalog or add exact model IDs manually")
}
func catalogNetworkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return context.DeadlineExceeded
	}
	return errors.New("model catalog network request failed")
}
func catalogPrivateText(value string, secret hub.ConnectionSecrets) bool {
	if secret.APIKey != "" && strings.Contains(value, secret.APIKey) {
		return true
	}
	for _, private := range secret.Headers {
		if private != "" && strings.Contains(value, private) {
			return true
		}
	}
	return false
}
func decodeConnectionCatalog(protocol string, data []byte) ([]hub.ConnectionModel, string, error) {
	return decodeConnectionCatalogForOrigin(protocol, "", data)
}

func decodeConnectionCatalogForOrigin(protocol, originEndpoint string, data []byte) ([]hub.ConnectionModel, string, error) {
	var envelope struct {
		Data          json.RawMessage `json:"data"`
		Models        json.RawMessage `json:"models"`
		HasMore       bool            `json:"has_more"`
		LastID        string          `json:"last_id"`
		NextPageToken string          `json:"nextPageToken"`
	}
	invalid := errors.New("model catalog returned a malformed response")
	if json.Unmarshal(data, &envelope) != nil {
		return nil, "", invalid
	}
	raw := envelope.Data
	if protocol == "gemini" {
		raw = envelope.Models
	}
	if len(raw) == 0 || raw[0] != '[' {
		return nil, "", invalid
	}
	var items []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		DisplayName   string `json:"displayName"`
		AnthropicName string `json:"display_name"`
		// Explicit context lengths in documented catalog shapes: Gemini
		// inputTokenLimit; gateways' context_length (OpenRouter, Together),
		// max_model_len (vLLM), or limit.context (OpenCode Go).
		InputTokenLimit json.RawMessage `json:"inputTokenLimit"`
		ContextLength   json.RawMessage `json:"context_length"`
		MaxModelLength  json.RawMessage `json:"max_model_len"`
		Limit           *struct {
			Context json.RawMessage `json:"context"`
		} `json:"limit"`
		Pricing *struct {
			Prompt     json.RawMessage `json:"prompt"`
			Completion json.RawMessage `json:"completion"`
		} `json:"pricing"`
		Cost *struct {
			Text *struct {
				Input *struct {
					Price json.RawMessage `json:"price"`
				} `json:"input"`
				Output *struct {
					Price json.RawMessage `json:"price"`
				} `json:"output"`
			} `json:"text"`
		} `json:"cost"`
		Architecture *struct {
			InputModalities []string `json:"input_modalities"`
		} `json:"architecture"`
		Modalities *struct {
			Input []string `json:"input"`
		} `json:"modalities"`
		RecommendedAPI string `json:"recommended_api"`
		API            map[string]struct {
			BaseURL string `json:"base_url"`
		} `json:"api"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return nil, "", invalid
	}
	models := make([]hub.ConnectionModel, 0, len(items))
	for _, item := range items {
		id, name := item.ID, item.AnthropicName
		if protocol == "gemini" {
			if !strings.HasPrefix(item.Name, "models/") {
				return nil, "", invalid
			}
			id, name = strings.TrimPrefix(item.Name, "models/"), item.DisplayName
		} else if name == "" && item.Name != "" && item.Name != item.ID {
			name = item.Name
		}
		if strings.TrimSpace(id) == "" || len(id) > 256 || !utf8.ValidString(id) || strings.ContainsAny(id, "\x00\r\n") || len(name) > 512 || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\r\n") {
			return nil, "", invalid
		}
		// Display names are optional presentation. Preserve exact IDs and fit the shared editor's bound.
		for len(name) > 120 {
			_, size := utf8.DecodeLastRuneInString(name)
			name = name[:len(name)-size]
		}
		var limitContext json.RawMessage
		if item.Limit != nil {
			limitContext = item.Limit.Context
		}
		window := catalogContextWindow(item.ContextLength, item.MaxModelLength, limitContext)
		if protocol == "gemini" {
			window = catalogContextWindow(item.InputTokenLimit)
		}
		var inputs []string
		if item.Architecture != nil {
			inputs = append(inputs, item.Architecture.InputModalities...)
		}
		if item.Modalities != nil {
			inputs = append(inputs, item.Modalities.Input...)
		}
		var promptPrice, completionPrice float64
		if item.Pricing != nil {
			promptPrice = parseCatalogPricePer1M(item.Pricing.Prompt)
			completionPrice = parseCatalogPricePer1M(item.Pricing.Completion)
		} else if item.Cost != nil && item.Cost.Text != nil {
			if item.Cost.Text.Input != nil {
				promptPrice = parseCatalogPriceAlreadyPer1M(item.Cost.Text.Input.Price)
			}
			if item.Cost.Text.Output != nil {
				completionPrice = parseCatalogPriceAlreadyPer1M(item.Cost.Text.Output.Price)
			}
		}
		modelProto, modelEndpoint := parseCatalogModelRoute(protocol, originEndpoint, item.RecommendedAPI, item.API)
		models = append(models, hub.ConnectionModel{
			ID:                   id,
			Name:                 name,
			ImageCapable:         catalogAccepts(inputs, "image"),
			AudioCapable:         catalogAccepts(inputs, "audio"),
			VideoCapable:         catalogAccepts(inputs, "video"),
			CatalogContextWindow: window,
			PromptPricePer1M:     promptPrice,
			CompletionPricePer1M: completionPrice,
			Protocol:             modelProto,
			Endpoint:             modelEndpoint,
		})
	}
	next := ""
	if protocol == "anthropic" && envelope.HasMore {
		next = envelope.LastID
		if next == "" || len(items) == 0 {
			return nil, "", invalid
		}
	}
	if protocol == "gemini" {
		next = envelope.NextPageToken
	}
	return models, next, nil
}

func catalogAccepts(inputs []string, kind string) bool {
	for _, input := range inputs {
		m := strings.ToLower(strings.TrimSpace(input))
		if m == kind || strings.HasPrefix(m, kind+"/") {
			return true
		}
	}
	return false
}

func parseCatalogPriceAlreadyPer1M(raw json.RawMessage) float64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unquoted string
		if json.Unmarshal(raw, &unquoted) != nil {
			return 0
		}
		s = strings.TrimSpace(unquoted)
	}
	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0
	}
	return math.Round(val*10000) / 10000
}

// parseCatalogModelRoute extracts an optional per-model protocol and same-origin
// endpoint from catalogs that explicitly declare API families (such as OpenCode Go).
func parseCatalogModelRoute(defaultProtocol, originEndpoint, recommended string, apis map[string]struct {
	BaseURL string `json:"base_url"`
}) (string, string) {
	if len(apis) == 0 {
		return "", ""
	}
	family := strings.TrimSpace(recommended)
	if family == "interactions" {
		if _, ok := apis["generate-content"]; ok {
			family = "generate-content"
		}
	}
	var proto, suffix string
	switch family {
	case "chat-completions":
		proto, suffix = "openai_chat", "/chat/completions"
	case "responses":
		proto, suffix = "openai_responses", "/responses"
	case "messages":
		proto, suffix = "anthropic", "/messages"
	case "generate-content":
		proto, suffix = "gemini", "/models/{model}:generateContent"
	default:
		return "", ""
	}
	entry, ok := apis[family]
	base := strings.TrimRight(strings.TrimSpace(entry.BaseURL), "/")
	endpoint := ""
	if ok && base != "" && catalogSameOrigin(originEndpoint, base) {
		candidate := base + suffix
		if len(candidate) <= 256 && !strings.ContainsAny(candidate, "\x00\r\n") {
			endpoint = candidate
		}
	}
	if proto == defaultProtocol {
		proto = ""
	}
	return proto, endpoint
}

func catalogSameOrigin(originEndpoint, candidate string) bool {
	if strings.TrimSpace(originEndpoint) == "" {
		return false
	}
	a, errA := url.Parse(originEndpoint)
	b, errB := url.Parse(candidate)
	return errA == nil && errB == nil && a.Host != "" && b.Host != "" &&
		(b.Scheme == "https" || b.Scheme == "http") && a.Scheme == b.Scheme &&
		strings.EqualFold(a.Host, b.Host) && b.User == nil && b.RawQuery == "" && b.Fragment == ""
}

// catalogContextWindow returns the first explicit integer token count within
// the accepted bounds; anything else leaves the window undeclared.
func catalogContextWindow(values ...json.RawMessage) int {
	for _, value := range values {
		if len(value) == 0 || string(value) == "null" {
			continue
		}
		tokens, err := strconv.ParseInt(string(value), 10, 64)
		if err == nil && tokens >= hub.MinContextWindow && tokens <= hub.MaxContextWindow {
			return int(tokens)
		}
		return 0
	}
	return 0
}

// parseCatalogPricePer1M parses an explicit per-token USD price (string or JSON
// number, as returned by OpenRouter) and converts it to USD per 1M tokens.
// Negative, malformed, or non-finite values return 0.
func parseCatalogPricePer1M(raw json.RawMessage) float64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unquoted string
		if json.Unmarshal(raw, &unquoted) != nil {
			return 0
		}
		s = strings.TrimSpace(unquoted)
	}
	perToken, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(perToken) || math.IsInf(perToken, 0) || perToken < 0 {
		return 0
	}
	per1M := math.Round(perToken*1e6*10000) / 10000
	if math.IsNaN(per1M) || math.IsInf(per1M, 0) || per1M < 0 {
		return 0
	}
	return per1M
}
