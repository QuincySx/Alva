package imbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRouterRouteStrictAllowlistAndGates(t *testing.T) {
	var nilRouter *Router
	if _, err := nilRouter.Route(InboundMessage{Platform: "telegram", ChatID: "1", SenderID: "u1"}); !errors.Is(err, ErrBridgeDisabled) {
		t.Fatalf("expected ErrBridgeDisabled for nil router, got %v", err)
	}

	r := NewRouter()
	if err := r.Bind(ChannelBinding{
		Platform:       "telegram",
		ChatID:         "grp-1",
		Workspace:      "/repo/alva",
		AllowedSenders: []string{"1001"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Bind(ChannelBinding{
		Platform:  "telegram",
		ChatID:    "empty-allowlist",
		Workspace: "/repo/alva",
	}); err != nil {
		t.Fatal(err)
	}

	// Default OFF refuses all messages.
	if _, err := r.Route(InboundMessage{Platform: "telegram", ChatID: "grp-1", SenderID: "1001", Mentioned: true}); !errors.Is(err, ErrBridgeDisabled) {
		t.Fatalf("expected ErrBridgeDisabled when default-OFF, got %v", err)
	}

	r.SetEnabled(true)

	// Unbound chat denied.
	if _, err := r.Route(InboundMessage{Platform: "telegram", ChatID: "unknown", SenderID: "1001", Mentioned: true}); !errors.Is(err, ErrChatNotBound) {
		t.Fatalf("expected ErrChatNotBound, got %v", err)
	}

	// Group mention gate enforced.
	if _, err := r.Route(InboundMessage{Platform: "telegram", ChatID: "grp-1", SenderID: "1001", Mentioned: false}); !errors.Is(err, ErrMentionRequired) {
		t.Fatalf("expected ErrMentionRequired, got %v", err)
	}

	// Unauthorized sender denied.
	if _, err := r.Route(InboundMessage{Platform: "telegram", ChatID: "grp-1", SenderID: "9999", Mentioned: true}); !errors.Is(err, ErrSenderUnauthorized) {
		t.Fatalf("expected ErrSenderUnauthorized, got %v", err)
	}

	// Empty AllowedSenders fails closed under Route.
	if _, err := r.Route(InboundMessage{Platform: "telegram", ChatID: "empty-allowlist", SenderID: "1001", Mentioned: true}); !errors.Is(err, ErrSenderUnauthorized) {
		t.Fatalf("expected ErrSenderUnauthorized for empty allowlist, got %v", err)
	}

	// Authorized + mentioned succeeds.
	b, err := r.Route(InboundMessage{Platform: "telegram", ChatID: "grp-1", SenderID: "1001", Mentioned: true, Text: "status"})
	if err != nil || b.Workspace != "/repo/alva" {
		t.Fatalf("expected route admission, err=%v binding=%+v", err, b)
	}
}

func TestTelegramAdapterDefaultOffZeroNetwork(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	router := NewRouter() // default OFF
	adapter, err := NewTelegramAdapter(TelegramConfig{
		BotToken:   "123456:secret-token",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
		Router:     router,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if _, err := adapter.PollOnce(ctx); !errors.Is(err, ErrBridgeDisabled) {
		t.Fatalf("expected PollOnce ErrBridgeDisabled, got %v", err)
	}
	if err := adapter.SendMessage(ctx, "100", "hello"); !errors.Is(err, ErrBridgeDisabled) {
		t.Fatalf("expected SendMessage ErrBridgeDisabled, got %v", err)
	}
	if err := adapter.SendApprovalPrompt(ctx, "100", "Approve?", "req-1"); !errors.Is(err, ErrBridgeDisabled) {
		t.Fatalf("expected SendApprovalPrompt ErrBridgeDisabled, got %v", err)
	}
	if err := adapter.AnswerCallbackQuery(ctx, "cb-1", "ok"); !errors.Is(err, ErrBridgeDisabled) {
		t.Fatalf("expected AnswerCallbackQuery ErrBridgeDisabled, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected zero HTTP requests while disabled, got %d", hits.Load())
	}
}

func TestTelegramAdapterPollingOffsetGatingAndApprovalCallbacks(t *testing.T) {
	const botToken = "999:test-secret-token"
	var (
		pollCount      atomic.Int32
		seenOffsets    []string
		sentPayloads   []map[string]any
		callbackAnswer map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/bot" + botToken + "/getUpdates":
			n := pollCount.Add(1)
			seenOffsets = append(seenOffsets, r.URL.Query().Get("offset"))
			if n == 1 {
				// Emoji prefix exercises UTF-16 entity offset calculation.
				// "🚀 @alva_bot status": 🚀 is 2 UTF-16 code units, space is 1 -> offset=3, length=9.
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"result": []map[string]any{
						{
							"update_id": 100,
							"message": map[string]any{
								"message_id": 1,
								"from":       map[string]any{"id": 42},
								"chat":       map[string]any{"id": -200, "type": "supergroup"},
								"text":       "random chatter without mention",
							},
						},
						{
							"update_id": 101,
							"message": map[string]any{
								"message_id": 2,
								"from":       map[string]any{"id": 777},
								"chat":       map[string]any{"id": -200, "type": "supergroup"},
								"text":       "@alva_bot run deploy",
								"entities":   []map[string]any{{"type": "mention", "offset": 0, "length": 9}},
							},
						},
						{
							"update_id": 102,
							"message": map[string]any{
								"message_id": 3,
								"from":       map[string]any{"id": 42},
								"chat":       map[string]any{"id": -200, "type": "supergroup"},
								"text":       "🚀 @alva_bot status",
								"entities":   []map[string]any{{"type": "mention", "offset": 3, "length": 9}},
							},
						},
						{
							"update_id": 103,
							"callback_query": map[string]any{
								"id":   "cb-unauth",
								"from": map[string]any{"id": 777},
								"message": map[string]any{
									"message_id": 4,
									"chat":       map[string]any{"id": -200, "type": "supergroup"},
								},
								"data": "approve:req-42",
							},
						},
						{
							"update_id": 104,
							"callback_query": map[string]any{
								"id":   "cb-approve",
								"from": map[string]any{"id": 42},
								"message": map[string]any{
									"message_id": 4,
									"chat":       map[string]any{"id": -200, "type": "supergroup"},
								},
								"data": "approve:req-42",
							},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": []map[string]any{
					{
						"update_id": 105,
						"message": map[string]any{
							"message_id": 5,
							"from":       map[string]any{"id": 42},
							"chat":       map[string]any{"id": 42, "type": "private"},
							"text":       "direct message",
						},
					},
					{
						"update_id": 106,
						"callback_query": map[string]any{
							"id":   "cb-deny",
							"from": map[string]any{"id": 42},
							"message": map[string]any{
								"message_id": 6,
								"chat":       map[string]any{"id": -200, "type": "supergroup"},
							},
							"data": "deny:req-99",
						},
					},
				},
			})
		case "/bot" + botToken + "/sendMessage":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			sentPayloads = append(sentPayloads, body)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 88}})
		case "/bot" + botToken + "/answerCallbackQuery":
			_ = json.NewDecoder(r.Body).Decode(&callbackAnswer)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "not found"})
		}
	}))
	defer srv.Close()

	router := NewRouter()
	router.SetEnabled(true)
	if err := router.Bind(ChannelBinding{
		Platform:       "telegram",
		ChatID:         "-200",
		Workspace:      "/repo/alva",
		AllowedSenders: []string{"42"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := router.Bind(ChannelBinding{
		Platform:       "telegram",
		ChatID:         "42",
		Workspace:      "/repo/alva-dm",
		AllowedSenders: []string{"42"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}

	var (
		receivedMsgs      []InboundMessage
		receivedBindings  []ChannelBinding
		receivedApprovals []ApprovalDecision
	)
	adapter, err := NewTelegramAdapter(TelegramConfig{
		BotToken:    botToken,
		BotUsername: "@Alva_Bot",
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
		Router:      router,
		OnMessage: func(_ context.Context, b ChannelBinding, m InboundMessage) error {
			receivedBindings = append(receivedBindings, b)
			receivedMsgs = append(receivedMsgs, m)
			return nil
		},
		OnApproval: func(_ context.Context, _ ChannelBinding, d ApprovalDecision) error {
			receivedApprovals = append(receivedApprovals, d)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	res1, err := adapter.PollOnce(ctx)
	if err != nil {
		t.Fatalf("first PollOnce failed: %v", err)
	}
	if res1.Updates != 5 || res1.NextOffset != 105 || adapter.Offset() != 105 {
		t.Fatalf("unexpected first poll metadata: %+v offset=%d", res1, adapter.Offset())
	}
	if len(res1.Messages) != 1 || res1.Messages[0].Text != "🚀 @alva_bot status" {
		t.Fatalf("unexpected admitted messages in poll 1: %+v", res1.Messages)
	}
	if len(res1.Approvals) != 1 || !res1.Approvals[0].Approved || res1.Approvals[0].ApprovalID != "req-42" || res1.Approvals[0].CallbackID != "cb-approve" {
		t.Fatalf("unexpected approvals in poll 1: %+v", res1.Approvals)
	}
	if len(res1.Rejections) != 3 {
		t.Fatalf("expected 3 rejections in poll 1, got %+v", res1.Rejections)
	}
	if !errors.Is(res1.Rejections[0].Err, ErrMentionRequired) ||
		!errors.Is(res1.Rejections[1].Err, ErrSenderUnauthorized) ||
		!errors.Is(res1.Rejections[2].Err, ErrSenderUnauthorized) {
		t.Fatalf("unexpected rejection reasons: %+v", res1.Rejections)
	}

	res2, err := adapter.PollOnce(ctx)
	if err != nil {
		t.Fatalf("second PollOnce failed: %v", err)
	}
	if res2.NextOffset != 107 || adapter.Offset() != 107 {
		t.Fatalf("expected offset 107 after poll 2, got %d", adapter.Offset())
	}
	if len(seenOffsets) != 2 || seenOffsets[0] != "" || seenOffsets[1] != "105" {
		t.Fatalf("unexpected tracked offsets sent to getUpdates: %+v", seenOffsets)
	}
	if len(receivedMsgs) != 2 || receivedMsgs[1].Text != "direct message" || receivedBindings[1].Workspace != "/repo/alva-dm" {
		t.Fatalf("unexpected received messages: msgs=%+v bindings=%+v", receivedMsgs, receivedBindings)
	}
	if len(receivedApprovals) != 2 || receivedApprovals[1].Approved || receivedApprovals[1].ApprovalID != "req-99" {
		t.Fatalf("unexpected received approvals: %+v", receivedApprovals)
	}

	if err := adapter.Send(ctx, "-200", "CI is green"); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if err := adapter.SendApprovalPrompt(ctx, "-200", "Allow git push?", "req-7"); err != nil {
		t.Fatalf("SendApprovalPrompt failed: %v", err)
	}
	if err := adapter.AnswerCallbackQuery(ctx, "cb-approve", "Approved"); err != nil {
		t.Fatalf("AnswerCallbackQuery failed: %v", err)
	}
	if len(sentPayloads) != 2 || sentPayloads[0]["chat_id"] != "-200" || sentPayloads[0]["text"] != "CI is green" {
		t.Fatalf("unexpected sendMessage payloads: %+v", sentPayloads)
	}
	if callbackAnswer["callback_query_id"] != "cb-approve" {
		t.Fatalf("unexpected answerCallbackQuery payload: %+v", callbackAnswer)
	}
}

func TestTelegramErrorDoesNotLeakBotToken(t *testing.T) {
	const secretToken = "999:SUPER_SECRET_BOT_TOKEN"
	router := NewRouter()
	router.SetEnabled(true)

	// Closed server triggers transport error containing the request URL if unwrapped.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()

	adapter, err := NewTelegramAdapter(TelegramConfig{
		BotToken: secretToken,
		BaseURL:  closedURL,
		Router:   router,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.SendMessage(context.Background(), "123", "ping"); err == nil || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("transport error must be non-nil and must not leak bot token: %v", err)
	}

	// Cancelled and deadline-exceeded contexts must preserve sentinel errors without leaking BotToken.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slowSrv.Close()

	slowAdapter, err := NewTelegramAdapter(TelegramConfig{
		BotToken:   secretToken,
		BaseURL:    slowSrv.URL,
		HTTPClient: slowSrv.Client(),
		Router:     router,
	})
	if err != nil {
		t.Fatal(err)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := slowAdapter.PollOnce(cancelCtx); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("canceled PollOnce must match context.Canceled without leaking token: %v", err)
	}

	deadlineCtx, stopDeadline := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stopDeadline()
	if _, err := slowAdapter.PollOnce(deadlineCtx); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("timed-out PollOnce must match context.DeadlineExceeded without leaking token: %v", err)
	}
}

func TestGroupMentionGateFailsClosedWhenBotIdentityUnconfigured(t *testing.T) {
	router := NewRouter()
	router.SetEnabled(true)
	if err := router.Bind(ChannelBinding{
		Platform:       "telegram",
		ChatID:         "-300",
		Workspace:      "/repo/alva",
		AllowedSenders: []string{"42"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := router.Bind(ChannelBinding{
		Platform:       "feishu",
		ChatID:         "oc_group_unconfigured",
		Workspace:      "/repo/alva",
		AllowedSenders: []string{"ou_owner"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Telegram: empty BotUsername must NOT match mentions of other users/bots or replies to other bots.
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": []map[string]any{
				{
					"update_id": 1,
					"message": map[string]any{
						"message_id": 1,
						"from":       map[string]any{"id": 42},
						"chat":       map[string]any{"id": -300, "type": "supergroup"},
						"text":       "@someone_else hello",
						"entities":   []map[string]any{{"type": "mention", "offset": 0, "length": 13}},
					},
				},
				{
					"update_id": 2,
					"message": map[string]any{
						"message_id": 2,
						"from":       map[string]any{"id": 42},
						"chat":       map[string]any{"id": -300, "type": "supergroup"},
						"text":       "/status@other_bot",
						"entities":   []map[string]any{{"type": "bot_command", "offset": 0, "length": 17}},
					},
				},
				{
					"update_id": 3,
					"message": map[string]any{
						"message_id": 3,
						"from":       map[string]any{"id": 42},
						"chat":       map[string]any{"id": -300, "type": "supergroup"},
						"text":       "replying to another bot",
						"reply_to_message": map[string]any{
							"message_id": 99,
							"from":       map[string]any{"id": 888, "is_bot": true, "username": "other_bot"},
						},
					},
				},
			},
		})
	}))
	defer tgSrv.Close()

	tgCalls := 0
	tgAdapter, err := NewTelegramAdapter(TelegramConfig{
		BotToken:   "123:tok",
		BaseURL:    tgSrv.URL,
		HTTPClient: tgSrv.Client(),
		Router:     router,
		OnMessage: func(_ context.Context, _ ChannelBinding, _ InboundMessage) error {
			tgCalls++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := tgAdapter.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce failed: %v", err)
	}
	if tgCalls != 0 || len(res.Messages) != 0 || len(res.Rejections) != 3 {
		t.Fatalf("expected all 3 unconfigured-bot group messages rejected, calls=%d res=%+v", tgCalls, res)
	}
	for i, rej := range res.Rejections {
		if !errors.Is(rej.Err, ErrMentionRequired) {
			t.Fatalf("rejection[%d] = %v, want ErrMentionRequired", i, rej.Err)
		}
	}

	// Feishu: empty BotOpenID + BotName must NOT treat a mention of another user as mentioning the bot.
	feishuCalls := 0
	feishuAdapter := NewFeishuAdapter(FeishuConfig{
		Router: router,
		OnMessage: func(_ context.Context, _ ChannelBinding, _ InboundMessage) error {
			feishuCalls++
			return nil
		},
	})
	contentBytes, _ := json.Marshal(map[string]string{"text": "@_user_1 hey bob"})
	raw, _ := json.Marshal(map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"event_id":   "evt-unconfigured",
			"event_type": "im.message.receive_v1",
		},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id": map[string]any{"open_id": "ou_owner"},
			},
			"message": map[string]any{
				"message_id":   "om_unconfigured",
				"chat_id":      "oc_group_unconfigured",
				"chat_type":    "group",
				"message_type": "text",
				"content":      string(contentBytes),
				"mentions": []map[string]any{
					{"key": "@_user_1", "id": map[string]any{"open_id": "ou_bob"}, "name": "Bob"},
				},
			},
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/feishu/webhook", bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	feishuAdapter.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || feishuCalls != 0 || !strings.Contains(rec.Body.String(), "mention_required") {
		t.Fatalf("expected Feishu unconfigured-bot mention to fail closed: code=%d calls=%d body=%s", rec.Code, feishuCalls, rec.Body.String())
	}
}

func TestFeishuAdapterWebhookChallengeSignatureAndRouting(t *testing.T) {
	const (
		verifyToken   = "feishu-verify-tok"
		signingSecret = "feishu-hmac-secret"
	)

	router := NewRouter() // default OFF
	if err := router.Bind(ChannelBinding{
		Platform:       "feishu",
		ChatID:         "oc_group_1",
		Workspace:      "/repo/alva",
		AllowedSenders: []string{"ou_owner"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := router.Bind(ChannelBinding{
		Platform:       "feishu",
		ChatID:         "oc_p2p_1",
		Workspace:      "/repo/alva-dm",
		AllowedSenders: []string{"ou_owner"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}

	var admitted []InboundMessage
	var admittedWorkspaces []string
	adapter := NewFeishuAdapter(FeishuConfig{
		VerificationToken: verifyToken,
		SigningSecret:     signingSecret,
		BotOpenID:         "ou_bot_alva",
		BotName:           "Alva",
		Router:            router,
		OnMessage: func(_ context.Context, b ChannelBinding, msg InboundMessage) error {
			admitted = append(admitted, msg)
			admittedWorkspaces = append(admittedWorkspaces, b.Workspace)
			return nil
		},
	})

	postSigned := func(t *testing.T, payload any, sigOverride string) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/feishu/webhook", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		ts := "1700000000"
		nonce := "nonce-abc"
		req.Header.Set("X-Lark-Request-Timestamp", ts)
		req.Header.Set("X-Lark-Request-Nonce", nonce)
		if sigOverride == "" {
			req.Header.Set("X-Lark-Signature", ComputeFeishuSignature(signingSecret, ts, nonce, raw))
		} else if sigOverride != "OMIT" {
			req.Header.Set("X-Lark-Signature", sigOverride)
		}
		rec := httptest.NewRecorder()
		adapter.ServeHTTP(rec, req)
		return rec
	}

	// 1. url_verification succeeds with valid token and HMAC-SHA256 signature.
	rec := postSigned(t, map[string]any{
		"type":      "url_verification",
		"token":     verifyToken,
		"challenge": "challenge-xyz-123",
	}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for url_verification, got %d body=%s", rec.Code, rec.Body.String())
	}
	var chalResp struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &chalResp); err != nil || chalResp.Challenge != "challenge-xyz-123" {
		t.Fatalf("unexpected challenge response: err=%v resp=%+v", err, chalResp)
	}

	// 2. Bad signature and missing signature rejected with 401.
	if rec := postSigned(t, map[string]any{"type": "url_verification", "token": verifyToken, "challenge": "c"}, "deadbeef"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad signature, got %d", rec.Code)
	}
	if rec := postSigned(t, map[string]any{"type": "url_verification", "token": verifyToken, "challenge": "c"}, "OMIT"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing signature, got %d", rec.Code)
	}

	// 3. Wrong verification token rejected with 401.
	if rec := postSigned(t, map[string]any{"type": "url_verification", "token": "wrong-token", "challenge": "c"}, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong verification token, got %d", rec.Code)
	}

	makeMessageEvent := func(chatID, chatType, senderOpenID, text string, mentions []map[string]any) map[string]any {
		contentBytes, _ := json.Marshal(map[string]string{"text": text})
		return map[string]any{
			"schema": "2.0",
			"header": map[string]any{
				"event_id":   "evt-1",
				"event_type": "im.message.receive_v1",
				"token":      verifyToken,
			},
			"event": map[string]any{
				"sender": map[string]any{
					"sender_id": map[string]any{"open_id": senderOpenID},
				},
				"message": map[string]any{
					"message_id":   "om_1",
					"chat_id":      chatID,
					"chat_type":    chatType,
					"message_type": "text",
					"content":      string(contentBytes),
					"mentions":     mentions,
				},
			},
		}
	}

	botMention := []map[string]any{
		{"key": "@_user_1", "id": map[string]any{"open_id": "ou_bot_alva"}, "name": "Alva"},
	}

	// 4. Default-OFF refuses inbound message with 403.
	rec = postSigned(t, makeMessageEvent("oc_group_1", "group", "ou_owner", "@_user_1 run tests", botMention), "")
	if rec.Code != http.StatusForbidden || len(admitted) != 0 {
		t.Fatalf("expected 403 default-OFF denial, code=%d admitted=%d", rec.Code, len(admitted))
	}

	router.SetEnabled(true)

	// 5. Unauthorized sender refused with 403.
	rec = postSigned(t, makeMessageEvent("oc_group_1", "group", "ou_stranger", "@_user_1 run tests", botMention), "")
	if rec.Code != http.StatusForbidden || len(admitted) != 0 {
		t.Fatalf("expected 403 unauthorized sender denial, code=%d admitted=%d", rec.Code, len(admitted))
	}

	// 6. Group message without mention gated (not admitted).
	rec = postSigned(t, makeMessageEvent("oc_group_1", "group", "ou_owner", "casual chat", nil), "")
	if rec.Code != http.StatusOK || len(admitted) != 0 {
		t.Fatalf("expected mention-gated 200 without admission, code=%d admitted=%d", rec.Code, len(admitted))
	}
	if !strings.Contains(rec.Body.String(), "mention_required") {
		t.Fatalf("expected mention_required reason in body, got %s", rec.Body.String())
	}

	// 7. Authorized + mentioned group message routed cleanly.
	rec = postSigned(t, makeMessageEvent("oc_group_1", "group", "ou_owner", "@_user_1 check build", botMention), "")
	if rec.Code != http.StatusOK || len(admitted) != 1 {
		t.Fatalf("expected admitted group message, code=%d admitted=%d body=%s", rec.Code, len(admitted), rec.Body.String())
	}
	if admitted[0].Text != "@_user_1 check build" || admittedWorkspaces[0] != "/repo/alva" {
		t.Fatalf("unexpected routed group message: msg=%+v ws=%q", admitted[0], admittedWorkspaces[0])
	}

	// 8. Authorized p2p direct message routed without explicit @mention.
	rec = postSigned(t, makeMessageEvent("oc_p2p_1", "p2p", "ou_owner", "summarize diff", nil), "")
	if rec.Code != http.StatusOK || len(admitted) != 2 {
		t.Fatalf("expected admitted p2p message, code=%d admitted=%d", rec.Code, len(admitted))
	}
	if admitted[1].Text != "summarize diff" || admittedWorkspaces[1] != "/repo/alva-dm" {
		t.Fatalf("unexpected routed p2p message: msg=%+v ws=%q", admitted[1], admittedWorkspaces[1])
	}
}

func TestFeishuAdapterSendTextDefaultOffAndTokenExchange(t *testing.T) {
	var (
		tokenHits atomic.Int32
		msgHits   atomic.Int32
		lastAuth  string
		lastBody  map[string]string
		lastQuery string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			tokenHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":                0,
				"msg":                 "ok",
				"tenant_access_token": "t-cached-token-123",
				"expire":              7200,
			})
		case "/open-apis/im/v1/messages":
			msgHits.Add(1)
			lastAuth = r.Header.Get("Authorization")
			lastQuery = r.URL.RawQuery
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "success"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	router := NewRouter() // default OFF
	adapter := NewFeishuAdapter(FeishuConfig{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
		AppID:      "cli_test_app",
		AppSecret:  "cli_test_secret",
		Router:     router,
	})

	ctx := context.Background()
	if err := adapter.SendText(ctx, "oc_chat_1", "hello"); !errors.Is(err, ErrBridgeDisabled) {
		t.Fatalf("expected ErrBridgeDisabled while default-OFF, got %v", err)
	}
	if tokenHits.Load() != 0 || msgHits.Load() != 0 {
		t.Fatalf("expected zero network calls while disabled, tokenHits=%d msgHits=%d", tokenHits.Load(), msgHits.Load())
	}

	router.SetEnabled(true)
	if err := adapter.SendText(ctx, "oc_chat_1", "Build succeeded"); err != nil {
		t.Fatalf("first SendText failed: %v", err)
	}
	if err := adapter.Send(ctx, "oc_chat_1", "Second message"); err != nil {
		t.Fatalf("second Send failed: %v", err)
	}

	if tokenHits.Load() != 1 || msgHits.Load() != 2 {
		t.Fatalf("expected 1 cached token fetch and 2 message sends, got tokenHits=%d msgHits=%d", tokenHits.Load(), msgHits.Load())
	}
	if lastAuth != "Bearer t-cached-token-123" || lastQuery != "receive_id_type=chat_id" {
		t.Fatalf("unexpected auth/query: auth=%q query=%q", lastAuth, lastQuery)
	}
	if lastBody["receive_id"] != "oc_chat_1" || lastBody["msg_type"] != "text" {
		t.Fatalf("unexpected send body: %+v", lastBody)
	}
	var decodedContent struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(lastBody["content"]), &decodedContent); err != nil || decodedContent.Text != "Second message" {
		t.Fatalf("unexpected encoded content JSON: err=%v raw=%q", err, lastBody["content"])
	}

	// Static TenantAccessToken bypasses token exchange.
	staticAdapter := NewFeishuAdapter(FeishuConfig{
		BaseURL:           srv.URL,
		HTTPClient:        srv.Client(),
		TenantAccessToken: "t-static-456",
		Router:            router,
	})
	if err := staticAdapter.SendText(ctx, "oc_chat_2", "Static token send"); err != nil {
		t.Fatalf("static token SendText failed: %v", err)
	}
	if tokenHits.Load() != 1 || msgHits.Load() != 3 || lastAuth != "Bearer t-static-456" {
		t.Fatalf("expected static token send without extra token exchange: tokenHits=%d msgHits=%d auth=%q", tokenHits.Load(), msgHits.Load(), lastAuth)
	}
}
