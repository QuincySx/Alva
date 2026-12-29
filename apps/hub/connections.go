package hub

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

var ErrConnectionConflict = errors.New("model connection changed; reload before saving")
var ErrConnectionCreationConflict = errors.New("connection creation changed or its connection was edited or deleted; resolve the original request")

// ModelConnection is safe for lists and editors: credential/header values are never returned.
type ModelConnection struct {
	ID         string `json:"id"`
	Revision   uint64 `json:"revision"`
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Endpoint   string `json:"endpoint"`
	CatalogURL string `json:"catalog_url,omitempty"`
	ProxyURL   string `json:"proxy_url,omitempty"`
	Auth       string `json:"auth"`
	Enabled    bool   `json:"enabled"`
	HasAPIKey  bool   `json:"has_api_key"`
	// KeyHints is the redacted tail of each saved key in use order: the last 4
	// characters, or "" when the key is shorter than 12. Never more of a key.
	KeyHints        []string          `json:"key_hints,omitempty"`
	HeaderNames     []string          `json:"header_names,omitempty"`
	Models          []ConnectionModel `json:"models"`
	ProviderOptions ProviderOptions   `json:"provider_options,omitempty"`
	CreatedAt       int64             `json:"created_at"`
	UpdatedAt       int64             `json:"updated_at"`
}

// ProviderOptions holds optional provider-specific routing and privacy settings.
type ProviderOptions struct {
	OpenRouter *OpenRouterOptions `json:"openrouter,omitempty"`
}

// OpenRouterOptions configures OpenRouter's `provider` request routing object.
type OpenRouterOptions struct {
	ZeroDataRetention bool     `json:"zdr,omitempty"`
	AllowFallbacks    *bool    `json:"allow_fallbacks,omitempty"`
	Sort              string   `json:"sort,omitempty"`
	Order             []string `json:"order,omitempty"`
	Only              []string `json:"only,omitempty"`
	Ignore            []string `json:"ignore,omitempty"`
}

func (o ProviderOptions) Clone() ProviderOptions {
	if o.OpenRouter == nil {
		return ProviderOptions{}
	}
	cp := *o.OpenRouter
	if o.OpenRouter.AllowFallbacks != nil {
		v := *o.OpenRouter.AllowFallbacks
		cp.AllowFallbacks = &v
	}
	cp.Order = append([]string(nil), o.OpenRouter.Order...)
	cp.Only = append([]string(nil), o.OpenRouter.Only...)
	cp.Ignore = append([]string(nil), o.OpenRouter.Ignore...)
	return ProviderOptions{OpenRouter: &cp}
}

func (o ProviderOptions) Equal(other ProviderOptions) bool {
	return o.OpenRouter.equal(other.OpenRouter)
}

func (o *OpenRouterOptions) isZero() bool {
	if o == nil {
		return true
	}
	return !o.ZeroDataRetention && o.AllowFallbacks == nil && strings.TrimSpace(o.Sort) == "" &&
		len(o.Order) == 0 && len(o.Only) == 0 && len(o.Ignore) == 0
}

func (o *OpenRouterOptions) equal(other *OpenRouterOptions) bool {
	if o.isZero() && other.isZero() {
		return true
	}
	if o == nil || other == nil {
		return false
	}
	if o.ZeroDataRetention != other.ZeroDataRetention || o.Sort != other.Sort {
		return false
	}
	if (o.AllowFallbacks == nil) != (other.AllowFallbacks == nil) {
		return false
	}
	if o.AllowFallbacks != nil && *o.AllowFallbacks != *other.AllowFallbacks {
		return false
	}
	return slices.Equal(o.Order, other.Order) && slices.Equal(o.Only, other.Only) && slices.Equal(o.Ignore, other.Ignore)
}

func (o ProviderOptions) Validate() error {
	if o.OpenRouter == nil {
		return nil
	}
	or := o.OpenRouter
	switch or.Sort {
	case "", "price", "throughput", "latency":
	default:
		return errors.New("unsupported OpenRouter provider sort order")
	}
	for _, list := range [][]string{or.Order, or.Only, or.Ignore} {
		if len(list) > 32 {
			return errors.New("OpenRouter provider list exceeds 32 entries")
		}
		for _, slug := range list {
			if !connectionText(slug, 64) {
				return errors.New("OpenRouter provider name must be non-empty and bounded")
			}
		}
	}
	return nil
}

// OpenRouterRequestProvider returns the JSON object to attach under the
// top-level `provider` key for OpenRouter requests, or nil when unset.
func (o ProviderOptions) OpenRouterRequestProvider() map[string]any {
	if o.OpenRouter.isZero() {
		return nil
	}
	or := o.OpenRouter
	out := make(map[string]any)
	if or.ZeroDataRetention {
		out["zdr"] = true
	}
	if or.AllowFallbacks != nil {
		out["allow_fallbacks"] = *or.AllowFallbacks
	}
	if or.Sort != "" {
		out["sort"] = or.Sort
	}
	if len(or.Order) > 0 {
		out["order"] = append([]string(nil), or.Order...)
	}
	if len(or.Only) > 0 {
		out["only"] = append([]string(nil), or.Only...)
	}
	if len(or.Ignore) > 0 {
		out["ignore"] = append([]string(nil), or.Ignore...)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (o ProviderOptions) Normalized() ProviderOptions {
	if o.OpenRouter.isZero() {
		return ProviderOptions{}
	}
	cp := o.Clone()
	cp.OpenRouter.Sort = strings.TrimSpace(cp.OpenRouter.Sort)
	cp.OpenRouter.Order = cleanProviderSlugs(cp.OpenRouter.Order)
	cp.OpenRouter.Only = cleanProviderSlugs(cp.OpenRouter.Only)
	cp.OpenRouter.Ignore = cleanProviderSlugs(cp.OpenRouter.Ignore)
	if cp.OpenRouter.isZero() {
		return ProviderOptions{}
	}
	return cp
}

func cleanProviderSlugs(values []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

type ConnectionModel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// ImageCapable is an explicit operator declaration, never inferred from a model name.
	ImageCapable bool `json:"image_capable"`
	AudioCapable bool `json:"audio_capable,omitempty"`
	VideoCapable bool `json:"video_capable,omitempty"`
	// CatalogContextWindow is the context length the provider's model catalog
	// explicitly stated for this model; ContextWindow is the operator's entry.
	// Both count tokens and 0 means undeclared; neither is guessed from a name.
	CatalogContextWindow int     `json:"catalog_context_window,omitempty"`
	ContextWindow        int     `json:"context_window,omitempty"`
	PromptPricePer1M     float64 `json:"prompt_price_per_1m,omitempty"`
	CompletionPricePer1M float64 `json:"completion_price_per_1m,omitempty"`
	// Protocol optionally overrides ModelConnection.Protocol for this model
	// (e.g. an Anthropic or Responses route on a multi-protocol gateway).
	Protocol string `json:"protocol,omitempty"`
	// Endpoint optionally overrides the derived request endpoint for this model.
	Endpoint string `json:"endpoint,omitempty"`
}

// Context windows are accepted from 1 Ki to 100 Mi tokens.
const (
	MinContextWindow = 1 << 10
	MaxContextWindow = 100 << 20
)

// DeclaredContextWindow prefers the catalog's explicit statement over the
// operator's entry; 0 means the window is undeclared.
func (m ConnectionModel) DeclaredContextWindow() int {
	if m.CatalogContextWindow > 0 {
		return m.CatalogContextWindow
	}
	return m.ContextWindow
}

func validContextWindow(tokens int) bool {
	return tokens == 0 || tokens >= MinContextWindow && tokens <= MaxContextWindow
}

type ConnectionUpdate struct {
	ID               string            `json:"id"`
	ExpectedRevision uint64            `json:"expected_revision"`
	Name             string            `json:"name"`
	Protocol         string            `json:"protocol"`
	Endpoint         string            `json:"endpoint"`
	CatalogURL       string            `json:"catalog_url,omitempty"`
	ProxyURL         string            `json:"proxy_url,omitempty"`
	Auth             string            `json:"auth"`
	Enabled          bool              `json:"enabled"`
	Models           []ConnectionModel `json:"models"`
	ProviderOptions  ProviderOptions   `json:"provider_options,omitempty"`
	// Empty APIKey preserves the saved keys; a value replaces the first key.
	// ClearAPIKey explicitly removes every key.
	APIKey      string `json:"-"`
	ClearAPIKey bool   `json:"clear_api_key"`
	// ReplaceKeys states the complete new ordered key list in Keys (at most
	// MaxConnectionKeys). It cannot be combined with APIKey or ClearAPIKey.
	ReplaceKeys    bool                `json:"replace_keys"`
	Keys           []ConnectionKeyEdit `json:"-"`
	Headers        map[string]string   `json:"-"`
	ReplaceHeaders bool                `json:"replace_headers"`
}

// ConnectionSecrets is an explicit assembly-only capability; never a list/editor DTO.
// The selected provider owns protection at rest; this contract promises no encryption.
type ConnectionSecrets struct {
	// APIKey mirrors APIKeys[0] ("" when there is no key); APIKeys is the full
	// ordered list. A value carrying only APIKey is read as a single key.
	APIKey  string            `json:"-"`
	APIKeys []string          `json:"-"`
	Headers map[string]string `json:"-"`
}

// MaxConnectionKeys bounds the ordered key list of one connection.
const MaxConnectionKeys = 8

// ConnectionKeyEdit is one entry of a complete replacement key list. Keep>=0
// reuses the saved key at that index (the original never leaves storage);
// Keep<0 enters Value as a new key.
type ConnectionKeyEdit struct {
	Keep  int
	Value string
}

func (ConnectionKeyEdit) String() string   { return "[private model key edit]" }
func (ConnectionKeyEdit) GoString() string { return "[private model key edit]" }

// Keys returns the ordered keys, reading a legacy single APIKey as one key.
func (s ConnectionSecrets) Keys() []string {
	if len(s.APIKeys) > 0 {
		return append([]string(nil), s.APIKeys...)
	}
	if s.APIKey != "" {
		return []string{s.APIKey}
	}
	return nil
}

// KeyHint is the redacted display tail of one key: its last 4 characters, or
// "" for a key shorter than 12 characters.
func KeyHint(key string) string {
	runes := []rune(key)
	if len(runes) < 12 {
		return ""
	}
	return string(runes[len(runes)-4:])
}

func keyHints(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	hints := make([]string, len(keys))
	for i, key := range keys {
		hints[i] = KeyHint(key)
	}
	return hints
}

func (ConnectionSecrets) String() string   { return "[private model credentials]" }
func (ConnectionSecrets) GoString() string { return "[private model credentials]" }
func (ConnectionUpdate) String() string    { return "[private model connection edit]" }
func (ConnectionUpdate) GoString() string  { return "[private model connection edit]" }

type ConnectionsStore interface {
	ModelPreferencesStore
	Connections(context.Context) ([]ModelConnection, error)
	SaveConnection(context.Context, ConnectionUpdate) (ModelConnection, error)
	DeleteConnection(context.Context, string, uint64) error
	ConnectionSecrets(context.Context, string, uint64) (ConnectionSecrets, error)
}

// ConnectionKeyTest is one key's catalog-access result. Hint is the redacted
// key tail ("" when short or when the connection sends no key); Problem is a
// sanitized classification, never a response body, URL or key.
type ConnectionKeyTest struct {
	Hint      string `json:"hint"`
	OK        bool   `json:"ok"`
	Problem   string `json:"problem,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
}

// ConnectionTest identifies the actual validation scope (generation and Agent
// compatibility remain untested). Keys holds one result per tested key in use
// order; At is the Unix time of the test.
type ConnectionTest struct {
	Scope      string              `json:"scope"`
	ModelCount int                 `json:"model_count"`
	At         int64               `json:"at"`
	Keys       []ConnectionKeyTest `json:"keys,omitempty"`
	// Catalog carries the parsed candidate models from the probe in memory so
	// callers do not need a second identical GET /models roundtrip.
	Catalog []ConnectionModel `json:"-"`
}

// ConnectionTestStore is an optional capability keeping the last catalog test of
// a saved connection, bound to the revision it was run against. Deleting the
// connection deletes its record. Save fails with ErrConnectionConflict when the
// connection is not at exactly that revision.
type ConnectionTestStore interface {
	SaveConnectionTest(ctx context.Context, id string, revision uint64, test ConnectionTest) error
	// LoadConnectionTest reports ok=false when no record exists.
	LoadConnectionTest(ctx context.Context, id string) (test ConnectionTest, revision uint64, ok bool, err error)
}

// ConnectionCreate freezes one explicit creation identity. Its secrets retain
// ConnectionUpdate's private serialization and are never receipt metadata.
type ConnectionCreate struct {
	RequestID string           `json:"request_id"`
	Update    ConnectionUpdate `json:"update"`
}

func (r ConnectionCreate) Validate() error {
	if !connectionText(r.RequestID, 128) || r.Update.ID != "" || r.Update.ExpectedRevision != 0 || r.Update.ClearAPIKey ||
		r.Update.Auth == "none" && r.Update.APIKey != "" || !r.Update.ReplaceHeaders && len(r.Update.Headers) != 0 {
		return errors.New("connection creation requires an explicit request identity and new configuration without ignored credential edits")
	}
	check := r.Update
	check.ID = "connection-validation"
	_, _, err := (ModelConnection{ID: check.ID}).Apply(check, ConnectionSecrets{})
	return err
}

// Created is the immutable redacted save receipt. Current is nil after explicit
// deletion; an edited connection retains its identity and newer revision.
type ConnectionCreationReceipt struct {
	RequestID string           `json:"request_id"`
	Created   ModelConnection  `json:"created"`
	Current   *ModelConnection `json:"current,omitempty"`
}

func (r ConnectionCreationReceipt) Validate() error {
	if !connectionText(r.RequestID, 128) || r.Created.Revision != 1 || r.Created.Validate() != nil ||
		r.Current != nil && (r.Current.ID != r.Created.ID || r.Current.Revision < r.Created.Revision || r.Current.Validate() != nil ||
			r.Current.Revision == r.Created.Revision && !r.Current.SameConfiguration(r.Created)) {
		return errors.New("invalid connection creation receipt")
	}
	return nil
}

func (r ConnectionCreationReceipt) Clone() ConnectionCreationReceipt {
	r.Created = r.Created.Clone()
	if r.Current != nil {
		current := r.Current.Clone()
		r.Current = &current
	}
	return r
}

// ConnectionCreationStore is an optional configuration capability, independent
// of execution. Create atomically commits a RequestID and the actual connection;
// only an identical, still-unchanged creation may replay the original receipt.
// Resolve remains available after edit/delete and never recreates a connection.
type ConnectionCreationStore interface {
	CreateConnection(context.Context, ConnectionCreate) (ModelConnection, error)
	ConnectionCreation(context.Context, string) (ConnectionCreationReceipt, error)
}

func (c ModelConnection) Clone() ModelConnection {
	c.Models = append([]ConnectionModel(nil), c.Models...)
	c.HeaderNames = append([]string(nil), c.HeaderNames...)
	c.KeyHints = append([]string(nil), c.KeyHints...)
	c.ProviderOptions = c.ProviderOptions.Clone()
	return c
}

// SameConfiguration compares submitted configuration, excluding storage-owned
// identity, revision and timestamps. Secret values remain a separate capability.
func (c ModelConnection) SameConfiguration(other ModelConnection) bool {
	return c.Name == other.Name && c.Protocol == other.Protocol && c.Endpoint == other.Endpoint && c.CatalogURL == other.CatalogURL &&
		c.ProxyURL == other.ProxyURL && c.Auth == other.Auth && c.Enabled == other.Enabled && c.HasAPIKey == other.HasAPIKey &&
		slices.Equal(c.Models, other.Models) && slices.Equal(c.HeaderNames, other.HeaderNames) &&
		c.ProviderOptions.Equal(other.ProviderOptions)
}
func connectionText(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= max && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}
func validConnectionProtocol(protocol string) bool {
	switch protocol {
	case "openai_chat", "openai_responses", "anthropic", "gemini":
		return true
	default:
		return false
	}
}

func validateConnectionEndpoint(raw, protocol string) (*url.URL, error) {
	if strings.ContainsAny(raw, "\x00\r\n") {
		return nil, errors.New("complete HTTP(S) request endpoint without credentials, query or fragment required (maximum 256 bytes)")
	}
	endpoint, err := url.Parse(raw)
	if err != nil || len(raw) > 256 || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.Path == "" || strings.HasSuffix(endpoint.Path, "/") {
		return nil, errors.New("complete HTTP(S) request endpoint without credentials, query or fragment required (maximum 256 bytes)")
	}
	// Plain HTTP is allowed for any host by product decision (2026-11-07), for
	// LAN and self-hosted gateways; it carries the API key unencrypted.
	if strings.Contains(raw, "{") || strings.Contains(raw, "}") {
		if protocol != "gemini" || strings.Count(raw, "{model}") != 1 || strings.ContainsAny(strings.ReplaceAll(raw, "{model}", ""), "{}") {
			return nil, errors.New("only Gemini supports an explicit {model} endpoint placeholder")
		}
	}
	return endpoint, nil
}

// ValidateConnectionProxyURL validates an optional explicit proxy URL for a
// model connection. Only HTTP(S) and SOCKS5(h) proxy origins without embedded
// credentials, query, or fragment are accepted.
func ValidateConnectionProxyURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 256 || strings.ContainsAny(raw, "\x00\r\n ") {
		return nil, errors.New("proxy URL must be a valid HTTP(S) or SOCKS5 URL without credentials, query or fragment (maximum 256 bytes)")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("proxy URL must be a valid HTTP(S) or SOCKS5 URL without credentials, query or fragment (maximum 256 bytes)")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return parsed, nil
	default:
		return nil, errors.New("proxy URL scheme must be http, https, socks5, or socks5h")
	}
}

func (c ModelConnection) Validate() error {
	if !connectionText(c.ID, 80) || c.Revision == 0 || !connectionText(c.Name, 120) {
		return errors.New("connection requires an identity, revision and bounded name")
	}
	if !validConnectionProtocol(c.Protocol) {
		return errors.New("unsupported model protocol")
	}
	if c.Auth != "none" && c.Auth != "api_key" {
		return errors.New("choose no authentication or an explicit API key")
	}
	if c.Auth == "api_key" && !c.HasAPIKey {
		return errors.New("API key required for the selected authentication")
	}
	endpoint, err := validateConnectionEndpoint(c.Endpoint, c.Protocol)
	if err != nil {
		return err
	}
	if c.CatalogURL != "" {
		catalog, err := url.Parse(c.CatalogURL)
		if err != nil || len(c.CatalogURL) > 256 || catalog.Scheme != endpoint.Scheme || !strings.EqualFold(catalog.Host, endpoint.Host) || catalog.User != nil || catalog.RawQuery != "" || catalog.Fragment != "" || catalog.Path == "" || strings.ContainsAny(c.CatalogURL, "{}\r\n\x00") {
			return errors.New("catalog URL must be an explicit same-origin HTTP(S) URL without credentials, query, fragment or model placeholder")
		}
	}
	if _, err := ValidateConnectionProxyURL(c.ProxyURL); err != nil {
		return err
	}
	if len(c.Models) > 128 || len(c.HeaderNames) > 64 {
		return errors.New("connection exceeds model/header limits")
	}
	if err := c.ProviderOptions.Validate(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, m := range c.Models {
		if !connectionText(m.ID, 256) || len(m.Name) > 120 || !utf8.ValidString(m.Name) || strings.ContainsAny(m.Name, "\x00\r\n") || seen[m.ID] {
			return errors.New("models require unique exact bounded IDs and bounded display names")
		}
		seen[m.ID] = true
		if m.Protocol != "" && !validConnectionProtocol(m.Protocol) {
			return errors.New("unsupported model protocol")
		}
		if m.Endpoint != "" {
			if _, err := validateConnectionEndpoint(m.Endpoint, c.EffectiveProtocol(m)); err != nil {
				return err
			}
		}
		if !validContextWindow(m.CatalogContextWindow) || !validContextWindow(m.ContextWindow) {
			return fmt.Errorf("model context window must be empty or %d–%d tokens", MinContextWindow, MaxContextWindow)
		}
		if math.IsNaN(m.PromptPricePer1M) || math.IsInf(m.PromptPricePer1M, 0) || m.PromptPricePer1M < 0 ||
			math.IsNaN(m.CompletionPricePer1M) || math.IsInf(m.CompletionPricePer1M, 0) || m.CompletionPricePer1M < 0 {
			return errors.New("model prices must be non-negative finite numbers")
		}
		if err := c.Target(m).Validate(); err != nil {
			return errors.New("resolved model route exceeds identity/endpoint limits")
		}
	}
	return nil
}

func isBaseURLPath(path string) bool {
	return path == "/v1" || strings.HasSuffix(path, "/v1") ||
		path == "/v1beta" || strings.HasSuffix(path, "/v1beta") ||
		path == "/v1alpha" || strings.HasSuffix(path, "/v1alpha")
}

func isBaseURL(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Host != "" && isBaseURLPath(u.Path)
}

// DefaultCatalogURL derives the conventional same-origin model catalog from a
// request endpoint or versioned base URL: ".../chat/completions",
// ".../completions", ".../responses", ".../messages", ".../v1" and ".../v1beta"
// become ".../models", and a Gemini ".../models/{model}:..." endpoint keeps its
// ".../models" prefix. It returns "" when the endpoint has no recognised shape,
// because guessing a catalog would only move the failure.
func DefaultCatalogURL(endpoint string) string {
	address, err := url.Parse(endpoint)
	if err != nil || address.Host == "" || (address.Scheme != "https" && address.Scheme != "http") || address.User != nil || address.RawQuery != "" || address.Fragment != "" {
		return ""
	}
	path := address.Path
	if index := strings.Index(path, "/models/"); index >= 0 {
		path = path[:index] + "/models"
	} else {
		found := false
		for _, suffix := range []string{"/chat/completions", "/completions", "/responses", "/messages"} {
			if strings.HasSuffix(path, suffix) {
				path, found = strings.TrimSuffix(path, suffix)+"/models", true
				break
			}
		}
		if !found && isBaseURLPath(path) {
			path, found = path+"/models", true
		}
		if !found {
			return ""
		}
	}
	return address.Scheme + "://" + address.Host + path
}

// Apply is the only connection edit policy, reused inside the provider transaction.
func (c ModelConnection) Apply(u ConnectionUpdate, secret ConnectionSecrets) (ModelConnection, ConnectionSecrets, error) {
	if u.ID != c.ID || u.ExpectedRevision != c.Revision {
		return ModelConnection{}, ConnectionSecrets{}, ErrConnectionConflict
	}
	if u.ClearAPIKey && u.APIKey != "" {
		return ModelConnection{}, ConnectionSecrets{}, errors.New("cannot replace and clear an API key together")
	}
	if u.ReplaceKeys && (u.APIKey != "" || u.ClearAPIKey) {
		return ModelConnection{}, ConnectionSecrets{}, errors.New("cannot combine a full key list with a single key edit")
	}
	hadKey := c.HasAPIKey
	keys := secret.Keys()
	clearing := u.ClearAPIKey
	switch {
	case u.ReplaceKeys:
		if len(u.Keys) > MaxConnectionKeys {
			return ModelConnection{}, ConnectionSecrets{}, fmt.Errorf("at most %d API keys", MaxConnectionKeys)
		}
		next := make([]string, 0, len(u.Keys))
		for _, edit := range u.Keys {
			if edit.Keep >= 0 {
				if edit.Keep >= len(keys) {
					return ModelConnection{}, ConnectionSecrets{}, errors.New("kept API key does not exist")
				}
				next = append(next, keys[edit.Keep])
			} else {
				if edit.Value == "" {
					return ModelConnection{}, ConnectionSecrets{}, errors.New("new API key is empty")
				}
				next = append(next, edit.Value)
			}
		}
		keys = next
		clearing = len(keys) == 0
	case u.ClearAPIKey:
		keys = nil
	case u.APIKey != "":
		if len(keys) == 0 {
			keys = []string{u.APIKey}
		} else {
			keys[0] = u.APIKey
		}
	}
	if u.Auth == "none" {
		keys = nil
	}
	if len(keys) > MaxConnectionKeys {
		return ModelConnection{}, ConnectionSecrets{}, fmt.Errorf("at most %d API keys", MaxConnectionKeys)
	}
	for _, key := range keys {
		if key == "" || len(key) > 8192 || strings.ContainsAny(key, "\x00\r\n") {
			return ModelConnection{}, ConnectionSecrets{}, errors.New("invalid API key")
		}
	}
	secret.APIKeys, secret.APIKey = keys, ""
	if len(keys) > 0 {
		secret.APIKey = keys[0]
	}
	if u.ReplaceHeaders {
		secret.Headers = cloneConnectionHeaders(u.Headers)
	} else {
		secret.Headers = cloneConnectionHeaders(secret.Headers)
	}
	if u.Auth == "none" {
		secret.APIKey = ""
	}
	if len(secret.APIKey) > 8192 || strings.ContainsAny(secret.APIKey, "\x00\r\n") {
		return ModelConnection{}, ConnectionSecrets{}, errors.New("invalid API key")
	}
	if len(secret.Headers) > 64 {
		return ModelConnection{}, ConnectionSecrets{}, errors.New("too many explicit model headers")
	}
	names := make([]string, 0, len(secret.Headers))
	seen := map[string]bool{}
	size := 0
	for k, v := range secret.Headers {
		name := http.CanonicalHeaderKey(k)
		if name == "" || len(k) > 128 || strings.ContainsAny(k, " :\r\n\x00") || strings.ContainsAny(v, "\r\n\x00") || seen[name] {
			return ModelConnection{}, ConnectionSecrets{}, errors.New("invalid or duplicate explicit model header")
		}
		for _, r := range k {
			if r > 127 || !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
				return ModelConnection{}, ConnectionSecrets{}, errors.New("invalid model header name")
			}
		}
		switch name {
		case "Host", "Content-Length", "Transfer-Encoding", "Connection", "Content-Type", "Accept":
			return ModelConnection{}, ConnectionSecrets{}, errors.New("transport-controlled model header")
		}
		seen[name] = true
		names = append(names, name)
		size += len(k) + len(v)
	}
	if size > 32<<10 {
		return ModelConnection{}, ConnectionSecrets{}, errors.New("explicit model headers exceed 32 KiB")
	}
	sort.Strings(names)
	c.Revision++
	c.Name = u.Name
	c.Protocol = u.Protocol
	c.Endpoint = u.Endpoint
	c.CatalogURL = u.CatalogURL
	c.ProxyURL = strings.TrimSpace(u.ProxyURL)
	c.Auth = u.Auth
	// The API key is optional (product decision 2026-11-08): local and
	// unauthenticated services need none, so a connection left without a key
	// sends no credential instead of being refused for the chosen mode. A key
	// the connection already had but storage no longer returns is not "left
	// without": that stays an error rather than silently dropping credentials.
	if c.Auth == "api_key" && secret.APIKey == "" && (!hadKey || clearing) {
		c.Auth = "none"
	}
	c.Enabled = u.Enabled
	c.Models = make([]ConnectionModel, len(u.Models))
	for i, m := range u.Models {
		m.Protocol = strings.TrimSpace(m.Protocol)
		m.Endpoint = strings.TrimSpace(m.Endpoint)
		c.Models[i] = m
	}
	c.ProviderOptions = u.ProviderOptions.Normalized()
	c.HasAPIKey = len(keys) > 0
	c.KeyHints = keyHints(keys)
	c.HeaderNames = names
	if err := c.Validate(); err != nil {
		return ModelConnection{}, ConnectionSecrets{}, err
	}
	return c, secret, nil
}
func cloneConnectionHeaders(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for k, v := range source {
		result[k] = v
	}
	return result
}

// EffectiveProtocol returns the model's explicit protocol override or the
// connection's default protocol.
func (c ModelConnection) EffectiveProtocol(model ConnectionModel) string {
	if p := strings.TrimSpace(model.Protocol); p != "" {
		return p
	}
	return c.Protocol
}

// BaseURL extracts the versioned API base URL from c.Endpoint by stripping
// conventional protocol request suffixes.
func (c ModelConnection) BaseURL() string {
	address, err := url.Parse(c.Endpoint)
	if err != nil || address.Host == "" || (address.Scheme != "https" && address.Scheme != "http") {
		return ""
	}
	path := strings.TrimRight(address.Path, "/")
	if index := strings.Index(path, "/models/"); index >= 0 {
		path = path[:index]
	} else {
		for _, suffix := range []string{"/chat/completions", "/completions", "/responses", "/messages"} {
			if strings.HasSuffix(path, suffix) {
				path = strings.TrimSuffix(path, suffix)
				break
			}
		}
	}
	return address.Scheme + "://" + address.Host + path
}

func substituteModelEndpoint(endpoint, modelID string) string {
	return strings.ReplaceAll(endpoint, "{model}", url.PathEscape(modelID))
}

func deriveProtocolEndpoint(baseURL, protocol, modelID string) string {
	switch protocol {
	case "openai_responses":
		return baseURL + "/responses"
	case "anthropic":
		return baseURL + "/messages"
	case "gemini":
		u, err := url.Parse(baseURL)
		if err == nil && isBaseURLPath(u.Path) {
			return baseURL + "/models/" + url.PathEscape(modelID) + ":generateContent"
		}
		return baseURL + "/v1beta/models/" + url.PathEscape(modelID) + ":generateContent"
	default:
		return baseURL + "/chat/completions"
	}
}

// ResolveModelEndpoint computes the effective protocol and concrete request
// endpoint for model. Explicit per-model endpoints win; legacy full connection
// endpoints stay verbatim when the model inherits the connection protocol; base
// URLs and cross-protocol overrides derive the standard endpoint path.
func (c ModelConnection) ResolveModelEndpoint(model ConnectionModel) (protocol, endpoint string) {
	protocol = c.EffectiveProtocol(model)
	if explicit := strings.TrimSpace(model.Endpoint); explicit != "" {
		return protocol, substituteModelEndpoint(explicit, model.ID)
	}
	override := strings.TrimSpace(model.Protocol)
	sameProtocol := override == "" || override == c.Protocol
	if sameProtocol && !isBaseURL(c.Endpoint) {
		return protocol, substituteModelEndpoint(c.Endpoint, model.ID)
	}
	base := c.BaseURL()
	if base == "" {
		return protocol, substituteModelEndpoint(c.Endpoint, model.ID)
	}
	return protocol, deriveProtocolEndpoint(base, protocol, model.ID)
}

func (c ModelConnection) ModelEndpoint(modelID string) string {
	for _, m := range c.Models {
		if m.ID == modelID {
			_, ep := c.ResolveModelEndpoint(m)
			return ep
		}
	}
	_, ep := c.ResolveModelEndpoint(ConnectionModel{ID: modelID})
	return ep
}

func (c ModelConnection) Target(model ConnectionModel) Target {
	proto, ep := c.ResolveModelEndpoint(model)
	return Target{EngineID: "alva", ModelID: model.ID, ProviderID: proto, AccountSource: "connection:" + c.ID, BillingRoute: ep}
}
