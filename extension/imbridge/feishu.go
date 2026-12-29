package imbridge

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const defaultFeishuBaseURL = "https://open.feishu.cn"

// FeishuConfig configures a zero-external-dependency Feishu/Lark webhook and
// messaging adapter built on top of Router.
type FeishuConfig struct {
	BaseURL           string       // defaults to https://open.feishu.cn; override in httptest
	HTTPClient        *http.Client // defaults to a client with 35s timeout
	VerificationToken string       // optional Feishu event verification token
	SigningSecret     string       // optional HMAC-SHA256 secret checked via X-Lark-Signature / X-Feishu-Signature
	TenantAccessToken string       // optional pre-issued tenant_access_token for SendText
	AppID             string       // optional app_id for fetching tenant_access_token when TenantAccessToken is empty
	AppSecret         string       // optional app_secret paired with AppID
	BotOpenID         string       // optional bot open_id / user_id for group @mention matching
	BotName           string       // optional bot display name for group @mention matching
	Router            *Router
	OnMessage         MessageHandler
}

// FeishuAdapter serves Feishu webhook callbacks (url_verification and
// im.message.receive_v1) and sends outbound text messages via Feishu Open API.
// All inbound messages are routed through Router.Route, and outbound sends
// return ErrBridgeDisabled with zero network calls while Router is OFF.
type FeishuAdapter struct {
	baseURL           string
	httpClient        *http.Client
	verificationToken string
	signingSecret     string
	staticToken       string
	appID             string
	appSecret         string
	botOpenID         string
	botName           string
	router            *Router
	onMessage         MessageHandler

	tokenMu     sync.Mutex
	cachedToken string
	tokenExpiry time.Time
}

var (
	_ ChannelBridge = (*FeishuAdapter)(nil)
	_ http.Handler  = (*FeishuAdapter)(nil)
)

// NewFeishuAdapter constructs a FeishuAdapter without performing network I/O.
func NewFeishuAdapter(cfg FeishuConfig) *FeishuAdapter {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultFeishuBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultAdapterHTTPTimeout}
	}
	return &FeishuAdapter{
		baseURL:           baseURL,
		httpClient:        client,
		verificationToken: strings.TrimSpace(cfg.VerificationToken),
		signingSecret:     strings.TrimSpace(cfg.SigningSecret),
		staticToken:       strings.TrimSpace(cfg.TenantAccessToken),
		appID:             strings.TrimSpace(cfg.AppID),
		appSecret:         strings.TrimSpace(cfg.AppSecret),
		botOpenID:         strings.TrimSpace(cfg.BotOpenID),
		botName:           strings.TrimSpace(cfg.BotName),
		router:            cfg.Router,
		onMessage:         cfg.OnMessage,
	}
}

// Platform implements ChannelBridge.
func (a *FeishuAdapter) Platform() string { return "feishu" }

// Send implements ChannelBridge by delegating to SendText.
func (a *FeishuAdapter) Send(ctx context.Context, chatID, text string) error {
	return a.SendText(ctx, chatID, text)
}

// ComputeFeishuSignature returns the lowercase hex-encoded HMAC-SHA256 digest
// for a Feishu webhook request. When timestamp or nonce is non-empty, it signs
// `timestamp + "\n" + nonce + "\n" + string(body)`; otherwise it signs `body`.
func ComputeFeishuSignature(secret, timestamp, nonce string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	if timestamp != "" || nonce != "" {
		mac.Write([]byte(timestamp))
		mac.Write([]byte{'\n'})
		mac.Write([]byte(nonce))
		mac.Write([]byte{'\n'})
	}
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature checks the webhook HMAC-SHA256 signature header when
// SigningSecret is configured.
func (a *FeishuAdapter) VerifySignature(headers http.Header, body []byte) error {
	if a.signingSecret == "" {
		return nil
	}
	sig := strings.TrimSpace(headers.Get("X-Lark-Signature"))
	if sig == "" {
		sig = strings.TrimSpace(headers.Get("X-Feishu-Signature"))
	}
	sig = strings.TrimPrefix(strings.ToLower(sig), "sha256=")
	if sig == "" {
		return errors.New("imbridge/feishu: missing webhook signature")
	}
	timestamp := strings.TrimSpace(headers.Get("X-Lark-Request-Timestamp"))
	nonce := strings.TrimSpace(headers.Get("X-Lark-Request-Nonce"))
	expected := ComputeFeishuSignature(a.signingSecret, timestamp, nonce, body)
	if subtle.ConstantTimeCompare([]byte(sig), []byte(expected)) != 1 {
		return errors.New("imbridge/feishu: invalid webhook signature")
	}
	return nil
}

// ServeHTTP handles Feishu webhook POST callbacks:
//   - `url_verification` handshake challenge
//   - `im.message.receive_v1` inbound message events routed via Router.Route
func (a *FeishuAdapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxAdapterResponseBodySize))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "read_body_failed"})
		return
	}

	if err := a.VerifySignature(r.Header, body); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_signature"})
		return
	}

	var envelope feishuWebhookEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
		return
	}

	if err := a.verifyToken(envelope); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_token"})
		return
	}

	if envelope.Type == "url_verification" {
		if strings.TrimSpace(envelope.Challenge) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing_challenge"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"challenge": envelope.Challenge})
		return
	}

	if envelope.Header == nil || envelope.Header.EventType != "im.message.receive_v1" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignored": true})
		return
	}

	var ev feishuMessageReceiveEvent
	if err := json.Unmarshal(envelope.Event, &ev); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_event"})
		return
	}

	inbound := a.parseInboundMessage(ev)
	binding, err := a.router.Route(inbound)
	if err != nil {
		switch {
		case errors.Is(err, ErrBridgeDisabled):
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "admitted": false, "reason": "disabled"})
		case errors.Is(err, ErrSenderUnauthorized):
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "admitted": false, "reason": "sender_unauthorized"})
		case errors.Is(err, ErrMentionRequired):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "admitted": false, "reason": "mention_required"})
		case errors.Is(err, ErrChatNotBound):
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "admitted": false, "reason": "chat_not_bound"})
		default:
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "admitted": false, "reason": "denied"})
		}
		return
	}

	if a.onMessage != nil {
		if err := a.onMessage(r.Context(), binding, inbound); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "handler_failed"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "admitted": true})
}

// SendText delivers a text message to a Feishu chat via `/open-apis/im/v1/messages`.
// Returns ErrBridgeDisabled with zero network calls while Router is disabled.
func (a *FeishuAdapter) SendText(ctx context.Context, chatID, text string) error {
	if !a.router.IsEnabled() {
		return ErrBridgeDisabled
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return errors.New("imbridge/feishu: chatID is required")
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("imbridge/feishu: message text is required")
	}

	token, err := a.tenantToken(ctx)
	if err != nil {
		return err
	}

	contentJSON, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return fmt.Errorf("imbridge/feishu: encode text content: %w", err)
	}
	reqBody, err := json.Marshal(map[string]string{
		"receive_id": chatID,
		"msg_type":   "text",
		"content":    string(contentJSON),
	})
	if err != nil {
		return fmt.Errorf("imbridge/feishu: encode send payload: %w", err)
	}

	endpoint := a.baseURL + "/open-apis/im/v1/messages?receive_id_type=chat_id"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return errors.New("imbridge/feishu: build send request failed")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("imbridge/feishu: send request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAdapterResponseBodySize))
	if err != nil {
		return fmt.Errorf("imbridge/feishu: read send response: %w", err)
	}
	var apiResp feishuAPIResponse
	if err := json.Unmarshal(raw, &apiResp); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("imbridge/feishu: http %d", resp.StatusCode)
		}
		return fmt.Errorf("imbridge/feishu: decode send response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || apiResp.Code != 0 {
		msg := strings.TrimSpace(apiResp.Msg)
		if msg == "" {
			return fmt.Errorf("imbridge/feishu: api error code=%d (http %d)", apiResp.Code, resp.StatusCode)
		}
		return fmt.Errorf("imbridge/feishu: api error code=%d (http %d): %s", apiResp.Code, resp.StatusCode, msg)
	}
	return nil
}

func (a *FeishuAdapter) verifyToken(env feishuWebhookEnvelope) error {
	if a.verificationToken == "" {
		return nil
	}
	got := strings.TrimSpace(env.Token)
	if got == "" && env.Header != nil {
		got = strings.TrimSpace(env.Header.Token)
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(a.verificationToken)) != 1 {
		return errors.New("imbridge/feishu: verification token mismatch")
	}
	return nil
}

func (a *FeishuAdapter) parseInboundMessage(ev feishuMessageReceiveEvent) InboundMessage {
	senderID := strings.TrimSpace(ev.Sender.SenderID.OpenID)
	if senderID == "" {
		senderID = strings.TrimSpace(ev.Sender.SenderID.UserID)
	}
	if senderID == "" {
		senderID = strings.TrimSpace(ev.Sender.SenderID.UnionID)
	}

	text := extractFeishuText(ev.Message.MessageType, ev.Message.Content)
	mentioned := a.isFeishuMentioned(ev.Message, text)

	return InboundMessage{
		Platform:  a.Platform(),
		ChatID:    strings.TrimSpace(ev.Message.ChatID),
		SenderID:  senderID,
		Text:      text,
		Mentioned: mentioned,
	}
}

func (a *FeishuAdapter) isFeishuMentioned(msg feishuEventMessage, text string) bool {
	if strings.EqualFold(strings.TrimSpace(msg.ChatType), "p2p") {
		return true
	}
	// Fail closed in non-p2p chats when the bot's own identity is unconfigured.
	if a.botOpenID == "" && a.botName == "" {
		return false
	}
	for _, m := range msg.Mentions {
		if a.botOpenID != "" && (strings.TrimSpace(m.ID.OpenID) == a.botOpenID || strings.TrimSpace(m.ID.UserID) == a.botOpenID) {
			return true
		}
		if a.botName != "" && strings.EqualFold(strings.TrimSpace(m.Name), a.botName) {
			return true
		}
	}
	if a.botName != "" {
		if strings.Contains(strings.ToLower(text), "@"+strings.ToLower(a.botName)) {
			return true
		}
	}
	return false
}

func extractFeishuText(msgType, content string) string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(msgType), "text") || strings.HasPrefix(trimmed, "{") {
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(trimmed), &payload); err == nil && payload.Text != "" {
			return payload.Text
		}
	}
	return trimmed
}

func (a *FeishuAdapter) tenantToken(ctx context.Context) (string, error) {
	if a.staticToken != "" {
		return a.staticToken, nil
	}
	if a.appID == "" || a.appSecret == "" {
		return "", errors.New("imbridge/feishu: tenantAccessToken or appID/appSecret is required")
	}

	a.tokenMu.Lock()
	if a.cachedToken != "" && time.Now().Before(a.tokenExpiry) {
		tok := a.cachedToken
		a.tokenMu.Unlock()
		return tok, nil
	}
	a.tokenMu.Unlock()

	body, err := json.Marshal(map[string]string{
		"app_id":     a.appID,
		"app_secret": a.appSecret,
	})
	if err != nil {
		return "", errors.New("imbridge/feishu: encode auth payload failed")
	}
	endpoint := a.baseURL + "/open-apis/auth/v3/tenant_access_token/internal"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("imbridge/feishu: build auth request failed")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("imbridge/feishu: token request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAdapterResponseBodySize))
	if err != nil {
		return "", fmt.Errorf("imbridge/feishu: read token response: %w", err)
	}
	var tokenResp struct {
		Code              int    `json:"code"`
		Msg               string `json:"msg"`
		TenantAccessToken string `json:"tenant_access_token"`
		Expire            int    `json:"expire"`
	}
	if err := json.Unmarshal(raw, &tokenResp); err != nil {
		return "", fmt.Errorf("imbridge/feishu: decode token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || tokenResp.Code != 0 || strings.TrimSpace(tokenResp.TenantAccessToken) == "" {
		return "", fmt.Errorf("imbridge/feishu: token exchange failed (code=%d http=%d)", tokenResp.Code, resp.StatusCode)
	}

	ttl := time.Duration(tokenResp.Expire) * time.Second
	if ttl > 60*time.Second {
		ttl -= 60 * time.Second
	} else if ttl <= 0 {
		ttl = 5 * time.Minute
	}

	a.tokenMu.Lock()
	a.cachedToken = strings.TrimSpace(tokenResp.TenantAccessToken)
	a.tokenExpiry = time.Now().Add(ttl)
	tok := a.cachedToken
	a.tokenMu.Unlock()
	return tok, nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

type feishuWebhookEnvelope struct {
	Schema    string             `json:"schema,omitempty"`
	Type      string             `json:"type,omitempty"`
	Challenge string             `json:"challenge,omitempty"`
	Token     string             `json:"token,omitempty"`
	Header    *feishuEventHeader `json:"header,omitempty"`
	Event     json.RawMessage    `json:"event,omitempty"`
}

type feishuEventHeader struct {
	EventID   string `json:"event_id"`
	EventType string `json:"event_type"`
	Token     string `json:"token"`
	AppID     string `json:"app_id"`
}

type feishuUserID struct {
	OpenID  string `json:"open_id"`
	UserID  string `json:"user_id"`
	UnionID string `json:"union_id"`
}

type feishuEventSender struct {
	SenderID   feishuUserID `json:"sender_id"`
	SenderType string       `json:"sender_type"`
}

type feishuMention struct {
	Key  string       `json:"key"`
	ID   feishuUserID `json:"id"`
	Name string       `json:"name"`
}

type feishuEventMessage struct {
	MessageID   string          `json:"message_id"`
	ChatID      string          `json:"chat_id"`
	ChatType    string          `json:"chat_type"`
	MessageType string          `json:"message_type"`
	Content     string          `json:"content"`
	Mentions    []feishuMention `json:"mentions,omitempty"`
}

type feishuMessageReceiveEvent struct {
	Sender  feishuEventSender  `json:"sender"`
	Message feishuEventMessage `json:"message"`
}

type feishuAPIResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}
