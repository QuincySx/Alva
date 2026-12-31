package imbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

const (
	defaultTelegramBaseURL     = "https://api.telegram.org"
	defaultAdapterHTTPTimeout  = 35 * time.Second
	maxAdapterResponseBodySize = 1 << 20
)

// MessageHandler processes an inbound IM message admitted by Router.Route.
type MessageHandler func(ctx context.Context, binding ChannelBinding, msg InboundMessage) error

// ApprovalDecision represents a structured inline approval action
// (`approve:<id>` or `deny:<id>`).
type ApprovalDecision struct {
	Platform   string
	ChatID     string
	SenderID   string
	ApprovalID string
	Approved   bool
	CallbackID string
	RawData    string
}

// ApprovalHandler processes an admitted inline approval callback.
type ApprovalHandler func(ctx context.Context, binding ChannelBinding, decision ApprovalDecision) error

// ParseApprovalCallback parses `approve:<id>` or `deny:<id>` callback payloads.
func ParseApprovalCallback(data string) (ApprovalDecision, bool) {
	trimmed := strings.TrimSpace(data)
	action, id, ok := strings.Cut(trimmed, ":")
	if !ok {
		return ApprovalDecision{}, false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ApprovalDecision{}, false
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "approve":
		return ApprovalDecision{ApprovalID: id, Approved: true, RawData: trimmed}, true
	case "deny":
		return ApprovalDecision{ApprovalID: id, Approved: false, RawData: trimmed}, true
	default:
		return ApprovalDecision{}, false
	}
}

// TelegramConfig configures a zero-external-dependency Telegram Bot API adapter.
type TelegramConfig struct {
	BotToken      string
	BotUsername   string       // optional bot handle (with or without leading '@') for mention detection
	BaseURL       string       // defaults to https://api.telegram.org; override in httptest
	HTTPClient    *http.Client // defaults to a client with 35s timeout
	PollTimeout   int          // getUpdates timeout in seconds (0 for non-blocking poll)
	Router        *Router
	ApprovalCodec *ApprovalTokenCodec // optional signed anti-replay approval token verifier
	OnMessage     MessageHandler
	OnApproval    ApprovalHandler
}

// TelegramRejection records a single Telegram update refused by Router.Route.
type TelegramRejection struct {
	UpdateID int64
	ChatID   string
	SenderID string
	Err      error
}

// TelegramPollResult summarizes one PollOnce cycle.
type TelegramPollResult struct {
	Updates    int
	NextOffset int64
	Messages   []InboundMessage
	Approvals  []ApprovalDecision
	Rejections []TelegramRejection
}

// TelegramAdapter implements a Bot API polling + sending bridge on top of Router.
// It makes zero network connections unless Router is explicitly enabled.
type TelegramAdapter struct {
	botToken      string
	botUsername   string
	baseURL       string
	httpClient    *http.Client
	pollTimeout   int
	router        *Router
	approvalCodec *ApprovalTokenCodec
	onMessage     MessageHandler
	onApproval    ApprovalHandler

	mu     sync.Mutex
	offset int64
}

var _ ChannelBridge = (*TelegramAdapter)(nil)

// NewTelegramAdapter constructs a TelegramAdapter without performing network I/O.
func NewTelegramAdapter(cfg TelegramConfig) (*TelegramAdapter, error) {
	token := strings.TrimSpace(cfg.BotToken)
	if token == "" {
		return nil, errors.New("imbridge/telegram: botToken is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultTelegramBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultAdapterHTTPTimeout}
	}
	username := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.BotUsername)), "@")
	return &TelegramAdapter{
		botToken:      token,
		botUsername:   username,
		baseURL:       baseURL,
		httpClient:    client,
		pollTimeout:   max(cfg.PollTimeout, 0),
		router:        cfg.Router,
		approvalCodec: cfg.ApprovalCodec,
		onMessage:     cfg.OnMessage,
		onApproval:    cfg.OnApproval,
	}, nil
}

// Platform implements ChannelBridge.
func (a *TelegramAdapter) Platform() string { return "telegram" }

// Send implements ChannelBridge by delegating to SendMessage.
func (a *TelegramAdapter) Send(ctx context.Context, chatID, text string) error {
	return a.SendMessage(ctx, chatID, text)
}

// Offset returns the next update_id offset that PollOnce will request.
func (a *TelegramAdapter) Offset() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.offset
}

// PollOnce performs one getUpdates request, advances the tracked offset, and
// routes every inbound message and inline approval callback through Router.Route.
// Returns ErrBridgeDisabled with zero network calls while Router is disabled.
func (a *TelegramAdapter) PollOnce(ctx context.Context) (TelegramPollResult, error) {
	if !a.router.IsEnabled() {
		return TelegramPollResult{}, ErrBridgeDisabled
	}

	a.mu.Lock()
	offset := a.offset
	a.mu.Unlock()

	params := url.Values{}
	if offset > 0 {
		params.Set("offset", strconv.FormatInt(offset, 10))
	}
	if a.pollTimeout > 0 {
		params.Set("timeout", strconv.Itoa(a.pollTimeout))
	}
	endpoint := a.methodURL("getUpdates")
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return TelegramPollResult{}, errors.New("imbridge/telegram: failed to build getUpdates request")
	}

	var updates []telegramUpdate
	if err := a.doAPI(req, &updates); err != nil {
		return TelegramPollResult{}, err
	}

	res := TelegramPollResult{
		Updates:    len(updates),
		NextOffset: offset,
	}

	for _, u := range updates {
		if u.CallbackQuery != nil {
			if err := a.handleCallbackQuery(ctx, u.UpdateID, u.CallbackQuery, &res); err != nil {
				return res, err
			}
		} else if u.Message != nil {
			if err := a.handleMessage(ctx, u.UpdateID, u.Message, &res); err != nil {
				return res, err
			}
		}

		next := u.UpdateID + 1
		a.mu.Lock()
		if next > a.offset {
			a.offset = next
		}
		res.NextOffset = a.offset
		a.mu.Unlock()
	}

	return res, nil
}

// SendMessage delivers a plain-text message to chatID via Telegram sendMessage.
// Returns ErrBridgeDisabled with zero network calls while Router is disabled.
func (a *TelegramAdapter) SendMessage(ctx context.Context, chatID, text string) error {
	if !a.router.IsEnabled() {
		return ErrBridgeDisabled
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return errors.New("imbridge/telegram: chatID is required")
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("imbridge/telegram: message text is required")
	}
	payload := map[string]any{
		"chat_id": chatID,
		"text":    text,
	}
	return a.postJSON(ctx, "sendMessage", payload, nil)
}

// SendApprovalPrompt sends an inline keyboard with `approve:<id>` and `deny:<id>`
// buttons for interactive tool/action approval.
func (a *TelegramAdapter) SendApprovalPrompt(ctx context.Context, chatID, text, approvalID string) error {
	if !a.router.IsEnabled() {
		return ErrBridgeDisabled
	}
	chatID = strings.TrimSpace(chatID)
	approvalID = strings.TrimSpace(approvalID)
	if chatID == "" || approvalID == "" || strings.TrimSpace(text) == "" {
		return errors.New("imbridge/telegram: chatID, text, and approvalID are required")
	}
	payload := map[string]any{
		"chat_id": chatID,
		"text":    text,
		"reply_markup": map[string]any{
			"inline_keyboard": [][]map[string]string{
				{
					{"text": "Approve", "callback_data": "approve:" + approvalID},
					{"text": "Deny", "callback_data": "deny:" + approvalID},
				},
			},
		},
	}
	return a.postJSON(ctx, "sendMessage", payload, nil)
}

// SendSignedApprovalPrompt sends an inline keyboard with signed, expiring,
// single-use anti-replay approval tokens bound to platform, chatID, and senderID.
func (a *TelegramAdapter) SendSignedApprovalPrompt(ctx context.Context, chatID, text, approvalID, senderID string) error {
	if !a.router.IsEnabled() {
		return ErrBridgeDisabled
	}
	if a.approvalCodec == nil {
		return errors.New("imbridge/telegram: approval codec is required for signed prompts")
	}
	chatID = strings.TrimSpace(chatID)
	approvalID = strings.TrimSpace(approvalID)
	senderID = strings.TrimSpace(senderID)
	if chatID == "" || approvalID == "" || senderID == "" || strings.TrimSpace(text) == "" {
		return errors.New("imbridge/telegram: chatID, text, approvalID, and senderID are required")
	}
	approveData, denyData, err := a.approvalCodec.IssuePair(approvalID, ApprovalTokenScope{
		Platform: a.Platform(),
		ChatID:   chatID,
		SenderID: senderID,
	})
	if err != nil {
		return err
	}
	if len(approveData) > MaxApprovalCallbackBytes || len(denyData) > MaxApprovalCallbackBytes {
		return fmt.Errorf("imbridge/telegram: signed callback_data exceeds %d-byte Telegram limit", MaxApprovalCallbackBytes)
	}
	payload := map[string]any{
		"chat_id": chatID,
		"text":    text,
		"reply_markup": map[string]any{
			"inline_keyboard": [][]map[string]string{
				{
					{"text": "Approve", "callback_data": approveData},
					{"text": "Deny", "callback_data": denyData},
				},
			},
		},
	}
	return a.postJSON(ctx, "sendMessage", payload, nil)
}

// AnswerCallbackQuery acknowledges an inline button callback to Telegram.
func (a *TelegramAdapter) AnswerCallbackQuery(ctx context.Context, callbackID, text string) error {
	if !a.router.IsEnabled() {
		return ErrBridgeDisabled
	}
	callbackID = strings.TrimSpace(callbackID)
	if callbackID == "" {
		return errors.New("imbridge/telegram: callbackID is required")
	}
	payload := map[string]any{
		"callback_query_id": callbackID,
	}
	if text != "" {
		payload["text"] = text
	}
	return a.postJSON(ctx, "answerCallbackQuery", payload, nil)
}

func (a *TelegramAdapter) handleMessage(ctx context.Context, updateID int64, msg *telegramMessage, res *TelegramPollResult) error {
	chatID := ""
	if msg.Chat != nil {
		chatID = strconv.FormatInt(msg.Chat.ID, 10)
	}
	senderID := ""
	if msg.From != nil {
		senderID = strconv.FormatInt(msg.From.ID, 10)
	}
	text := msg.Text
	entities := msg.Entities
	if text == "" {
		text = msg.Caption
		entities = msg.CaptionEntities
	}

	inbound := InboundMessage{
		Platform:  a.Platform(),
		ChatID:    chatID,
		SenderID:  senderID,
		Text:      text,
		Mentioned: a.isMentioned(msg, text, entities),
	}

	binding, err := a.router.Route(inbound)
	if err != nil {
		res.Rejections = append(res.Rejections, TelegramRejection{
			UpdateID: updateID,
			ChatID:   chatID,
			SenderID: senderID,
			Err:      err,
		})
		return nil
	}

	res.Messages = append(res.Messages, inbound)
	if a.onMessage != nil {
		if err := a.onMessage(ctx, binding, inbound); err != nil {
			return err
		}
	}
	return nil
}

func (a *TelegramAdapter) handleCallbackQuery(ctx context.Context, updateID int64, cb *telegramCallbackQuery, res *TelegramPollResult) error {
	chatID := ""
	if cb.Message != nil && cb.Message.Chat != nil {
		chatID = strconv.FormatInt(cb.Message.Chat.ID, 10)
	}
	senderID := ""
	if cb.From != nil {
		senderID = strconv.FormatInt(cb.From.ID, 10)
	}

	// Clicking an inline button sent by the bot is a direct interaction with the
	// bot, while Router.Route still enforces enabled state, chat binding, and
	// strict sender allowlist.
	inbound := InboundMessage{
		Platform:  a.Platform(),
		ChatID:    chatID,
		SenderID:  senderID,
		Text:      cb.Data,
		Mentioned: true,
	}

	binding, err := a.router.Route(inbound)
	if err != nil {
		res.Rejections = append(res.Rejections, TelegramRejection{
			UpdateID: updateID,
			ChatID:   chatID,
			SenderID: senderID,
			Err:      err,
		})
		return nil
	}

	var decision ApprovalDecision
	if a.approvalCodec != nil {
		verified, verifyErr := a.approvalCodec.Verify(cb.Data, ApprovalTokenScope{
			Platform: a.Platform(),
			ChatID:   chatID,
			SenderID: senderID,
		})
		if verifyErr != nil {
			res.Rejections = append(res.Rejections, TelegramRejection{
				UpdateID: updateID,
				ChatID:   chatID,
				SenderID: senderID,
				Err:      verifyErr,
			})
			return nil
		}
		decision = verified
	} else {
		parsed, ok := ParseApprovalCallback(cb.Data)
		if !ok {
			return nil
		}
		decision = parsed
		decision.Platform = a.Platform()
		decision.ChatID = chatID
		decision.SenderID = senderID
	}
	decision.CallbackID = cb.ID

	res.Approvals = append(res.Approvals, decision)
	if a.onApproval != nil {
		if err := a.onApproval(ctx, binding, decision); err != nil {
			return err
		}
	}
	return nil
}

func (a *TelegramAdapter) isMentioned(msg *telegramMessage, text string, entities []telegramMessageEntity) bool {
	if msg.Chat != nil && strings.EqualFold(msg.Chat.Type, "private") {
		return true
	}
	// Fail closed in non-private chats when the bot's own username is not configured.
	if a.botUsername == "" {
		return false
	}
	if msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil && msg.ReplyToMessage.From.IsBot {
		if strings.EqualFold(msg.ReplyToMessage.From.Username, a.botUsername) {
			return true
		}
	}
	for _, ent := range entities {
		switch ent.Type {
		case "mention":
			token := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(extractUTF16Slice(text, ent.Offset, ent.Length))), "@")
			if token == a.botUsername {
				return true
			}
		case "bot_command":
			cmd := strings.ToLower(strings.TrimSpace(extractUTF16Slice(text, ent.Offset, ent.Length)))
			if _, target, hasAt := strings.Cut(cmd, "@"); hasAt && target == a.botUsername {
				return true
			}
		}
	}
	lower := strings.ToLower(text)
	needle := "@" + a.botUsername
	for idx := strings.Index(lower, needle); idx >= 0; {
		end := idx + len(needle)
		if end == len(lower) || !isTelegramHandleChar(lower[end]) {
			return true
		}
		next := strings.Index(lower[end:], needle)
		if next < 0 {
			break
		}
		idx = end + next
	}
	return false
}

func isTelegramHandleChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func extractUTF16Slice(s string, offset, length int) string {
	if offset < 0 || length <= 0 {
		return ""
	}
	units := utf16.Encode([]rune(s))
	if offset >= len(units) {
		return ""
	}
	end := min(offset+length, len(units))
	return string(utf16.Decode(units[offset:end]))
}

func (a *TelegramAdapter) methodURL(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", a.baseURL, url.PathEscape(a.botToken), method)
}

func (a *TelegramAdapter) postJSON(ctx context.Context, method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("imbridge/telegram: encode %s payload: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.methodURL(method), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("imbridge/telegram: build %s request", method)
	}
	req.Header.Set("Content-Type", "application/json")
	return a.doAPI(req, out)
}

func (a *TelegramAdapter) doAPI(req *http.Request, out any) error {
	resp, err := a.httpClient.Do(req)
	if err != nil {
		// Never embed the raw *url.Error, which contains the bot token in the request URL.
		if errors.Is(err, context.Canceled) {
			return fmt.Errorf("imbridge/telegram: request failed: %w", context.Canceled)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("imbridge/telegram: request failed: %w", context.DeadlineExceeded)
		}
		return errors.New("imbridge/telegram: request failed")
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAdapterResponseBodySize))
	if err != nil {
		return fmt.Errorf("imbridge/telegram: read response: %w", err)
	}

	var env telegramAPIResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("imbridge/telegram: http %d", resp.StatusCode)
		}
		return fmt.Errorf("imbridge/telegram: decode response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !env.OK {
		desc := strings.TrimSpace(env.Description)
		if desc == "" {
			return fmt.Errorf("imbridge/telegram: api error (http %d)", resp.StatusCode)
		}
		return fmt.Errorf("imbridge/telegram: api error (http %d): %s", resp.StatusCode, desc)
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("imbridge/telegram: decode result: %w", err)
		}
	}
	return nil
}

type telegramAPIResponse struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
}

type telegramUpdate struct {
	UpdateID      int64                  `json:"update_id"`
	Message       *telegramMessage       `json:"message,omitempty"`
	CallbackQuery *telegramCallbackQuery `json:"callback_query,omitempty"`
}

type telegramUser struct {
	ID       int64  `json:"id"`
	IsBot    bool   `json:"is_bot,omitempty"`
	Username string `json:"username,omitempty"`
}

type telegramChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type telegramMessageEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

type telegramMessage struct {
	MessageID       int64                   `json:"message_id"`
	From            *telegramUser           `json:"from,omitempty"`
	Chat            *telegramChat           `json:"chat,omitempty"`
	Text            string                  `json:"text,omitempty"`
	Caption         string                  `json:"caption,omitempty"`
	Entities        []telegramMessageEntity `json:"entities,omitempty"`
	CaptionEntities []telegramMessageEntity `json:"caption_entities,omitempty"`
	ReplyToMessage  *telegramMessage        `json:"reply_to_message,omitempty"`
}

type telegramCallbackQuery struct {
	ID      string           `json:"id"`
	From    *telegramUser    `json:"from,omitempty"`
	Message *telegramMessage `json:"message,omitempty"`
	Data    string           `json:"data,omitempty"`
}
