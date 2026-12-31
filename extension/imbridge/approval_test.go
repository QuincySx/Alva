package imbridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestApprovalTokenCodecSignVerifyAntiReplayAndExpiry(t *testing.T) {
	if _, err := NewApprovalTokenCodec(nil, time.Minute, nil); err == nil {
		t.Fatal("expected empty signing secret rejected")
	}

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	nonces := NewApprovalNonceStore()
	codec, err := NewApprovalTokenCodec([]byte("super-secret-hmac-key"), 2*time.Minute, nonces)
	if err != nil {
		t.Fatal(err)
	}
	codec.SetClock(func() time.Time { return now })

	scope := ApprovalTokenScope{Platform: "telegram", ChatID: "-200", SenderID: "42"}
	approveTok, denyTok, err := codec.IssuePair("req-42", scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(approveTok) > 64 || len(denyTok) > 64 {
		t.Fatalf("expected compact callback tokens <= 64 bytes for Telegram, got approve=%d deny=%d", len(approveTok), len(denyTok))
	}
	if !strings.HasPrefix(approveTok, "approve:req-42.") || !strings.HasPrefix(denyTok, "deny:req-42.") {
		t.Fatalf("unexpected token prefixes: approve=%q deny=%q", approveTok, denyTok)
	}

	// Forged signature rejected without consuming nonce.
	tampered := approveTok[:len(approveTok)-1] + "X"
	if tampered == approveTok {
		tampered = approveTok[:len(approveTok)-1] + "Y"
	}
	if _, err := codec.Verify(tampered, scope); !errors.Is(err, ErrApprovalTokenSignature) {
		t.Fatalf("expected ErrApprovalTokenSignature for tampered token, got %v", err)
	}

	// Wrong scope (different chat or sender or platform) rejected without consuming nonce.
	if _, err := codec.Verify(approveTok, ApprovalTokenScope{Platform: "telegram", ChatID: "-200", SenderID: "999"}); !errors.Is(err, ErrApprovalTokenSignature) {
		t.Fatalf("expected ErrApprovalTokenSignature for mismatched sender, got %v", err)
	}
	if _, err := codec.Verify(approveTok, ApprovalTokenScope{Platform: "feishu", ChatID: "-200", SenderID: "42"}); !errors.Is(err, ErrApprovalTokenSignature) {
		t.Fatalf("expected ErrApprovalTokenSignature for mismatched platform, got %v", err)
	}

	// Unsigned legacy token rejected by codec.
	if _, err := codec.Verify("approve:req-42", scope); !errors.Is(err, ErrApprovalTokenInvalid) {
		t.Fatalf("expected ErrApprovalTokenInvalid for unsigned callback, got %v", err)
	}

	// Valid first verification succeeds.
	decision, err := codec.Verify(approveTok, scope)
	if err != nil {
		t.Fatalf("expected valid token verification, got %v", err)
	}
	if !decision.Approved || decision.ApprovalID != "req-42" || decision.ChatID != "-200" || decision.SenderID != "42" {
		t.Fatalf("unexpected decision: %+v", decision)
	}

	// Replaying the same token is rejected.
	if _, err := codec.Verify(approveTok, scope); !errors.Is(err, ErrApprovalTokenReplayed) {
		t.Fatalf("expected ErrApprovalTokenReplayed on reuse, got %v", err)
	}
	// Using the paired deny token after approve was consumed is also rejected.
	if _, err := codec.Verify(denyTok, scope); !errors.Is(err, ErrApprovalTokenReplayed) {
		t.Fatalf("expected ErrApprovalTokenReplayed on paired deny reuse, got %v", err)
	}

	// Expiry check: issue a fresh token, advance past TTL, verify rejected with ErrApprovalTokenExpired.
	freshTok, err := codec.Issue(ApprovalTokenClaims{ApprovalID: "req-99", Approved: false, Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := codec.Verify(freshTok, scope); !errors.Is(err, ErrApprovalTokenExpired) {
		t.Fatalf("expected ErrApprovalTokenExpired at TTL boundary, got %v", err)
	}

	// Different secret rejects token issued by original codec.
	otherCodec, err := NewApprovalTokenCodec([]byte("different-secret"), 2*time.Minute, NewApprovalNonceStore())
	if err != nil {
		t.Fatal(err)
	}
	otherCodec.SetClock(func() time.Time { return now })
	freshTok2, err := codec.Issue(ApprovalTokenClaims{ApprovalID: "req-100", Approved: true, Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := otherCodec.Verify(freshTok2, scope); !errors.Is(err, ErrApprovalTokenSignature) {
		t.Fatalf("expected ErrApprovalTokenSignature for wrong key, got %v", err)
	}
}

func TestTelegramAdapterSignedApprovalAntiReplay(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	codec, err := NewApprovalTokenCodec([]byte("tg-signing-key"), 2*time.Minute, NewApprovalNonceStore())
	if err != nil {
		t.Fatal(err)
	}
	codec.SetClock(func() time.Time { return now })

	scope := ApprovalTokenScope{Platform: "telegram", ChatID: "-200", SenderID: "42"}
	approveTok, denyTok, err := codec.IssuePair("appr-7", scope)
	if err != nil {
		t.Fatal(err)
	}

	const botToken = "123:signed-test-token"
	var sentButtons []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/bot" + botToken + "/sendMessage":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			sentButtons = append(sentButtons, body)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
		case "/bot" + botToken + "/getUpdates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": []map[string]any{
					{
						"update_id": 1,
						"callback_query": map[string]any{
							"id":      "cb-unsigned",
							"from":    map[string]any{"id": 42},
							"message": map[string]any{"message_id": 1, "chat": map[string]any{"id": -200, "type": "supergroup"}},
							"data":    "approve:appr-7",
						},
					},
					{
						"update_id": 2,
						"callback_query": map[string]any{
							"id":      "cb-valid",
							"from":    map[string]any{"id": 42},
							"message": map[string]any{"message_id": 1, "chat": map[string]any{"id": -200, "type": "supergroup"}},
							"data":    approveTok,
						},
					},
					{
						"update_id": 3,
						"callback_query": map[string]any{
							"id":      "cb-replay",
							"from":    map[string]any{"id": 42},
							"message": map[string]any{"message_id": 1, "chat": map[string]any{"id": -200, "type": "supergroup"}},
							"data":    denyTok,
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	router := NewRouter()
	router.SetEnabled(true)
	if err := router.Bind(ChannelBinding{
		Platform: "telegram",
		ChatID:   "-200",
		OwnerID:  "42",
	}); err != nil {
		t.Fatal(err)
	}

	var approvals []ApprovalDecision
	adapter, err := NewTelegramAdapter(TelegramConfig{
		BotToken:      botToken,
		BaseURL:       srv.URL,
		HTTPClient:    srv.Client(),
		Router:        router,
		ApprovalCodec: codec,
		OnApproval: func(_ context.Context, _ ChannelBinding, d ApprovalDecision) error {
			approvals = append(approvals, d)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := adapter.SendSignedApprovalPrompt(context.Background(), "-200", "Deploy?", "appr-8", "42"); err != nil {
		t.Fatal(err)
	}
	if len(sentButtons) != 1 {
		t.Fatalf("expected 1 signed approval prompt sent, got %d", len(sentButtons))
	}

	// Empty senderID must be rejected fail-closed with zero HTTP calls.
	if err := adapter.SendSignedApprovalPrompt(context.Background(), "-200", "Deploy?", "appr-empty-sender", "   "); err == nil {
		t.Fatal("expected SendSignedApprovalPrompt to reject empty senderID")
	}
	if len(sentButtons) != 1 {
		t.Fatalf("expected zero HTTP call for empty senderID, got %d", len(sentButtons))
	}

	res, err := adapter.PollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(approvals) != 1 || approvals[0].ApprovalID != "appr-7" || !approvals[0].Approved {
		t.Fatalf("expected exactly 1 verified approval, got %+v", approvals)
	}
	if len(res.Rejections) != 2 || !errors.Is(res.Rejections[0].Err, ErrApprovalTokenInvalid) || !errors.Is(res.Rejections[1].Err, ErrApprovalTokenReplayed) {
		t.Fatalf("expected unsigned + replay rejections, got %+v", res.Rejections)
	}
}

func TestApprovalTokenCodecLongIDsCompactHandlesWithinTelegram64Bytes(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	nonces := NewApprovalNonceStore()
	codec, err := NewApprovalTokenCodec([]byte("long-id-signing-secret"), 2*time.Minute, nonces)
	if err != nil {
		t.Fatal(err)
	}
	codec.SetClock(func() time.Time { return now })

	scope := ApprovalTokenScope{Platform: "telegram", ChatID: "-100200300", SenderID: "987654321"}
	longIDs := []string{
		"a1b2c3d4e5f60718293a4b5c6d7e8f90",     // 32-char hex (ApprovalBroker format)
		"550e8400-e29b-41d4-a716-446655440000", // 36-char UUID
	}
	for _, fullID := range longIDs {
		approveTok, denyTok, err := codec.IssuePair(fullID, scope)
		if err != nil {
			t.Fatalf("IssuePair(%q) failed: %v", fullID, err)
		}
		if len(approveTok) > MaxApprovalCallbackBytes || len(denyTok) > MaxApprovalCallbackBytes {
			t.Fatalf("token for %q exceeded %d bytes: approve=%d deny=%d", fullID, MaxApprovalCallbackBytes, len(approveTok), len(denyTok))
		}
		decision, err := codec.Verify(approveTok, scope)
		if err != nil {
			t.Fatalf("Verify(%q) failed: %v", fullID, err)
		}
		if decision.ApprovalID != fullID || !decision.Approved {
			t.Fatalf("expected full ApprovalID %q, got %+v", fullID, decision)
		}
		// Direct replay and paired deny token both fail as replayed.
		if _, err := codec.Verify(approveTok, scope); !errors.Is(err, ErrApprovalTokenReplayed) {
			t.Fatalf("expected ErrApprovalTokenReplayed on approve replay, got %v", err)
		}
		if _, err := codec.Verify(denyTok, scope); !errors.Is(err, ErrApprovalTokenReplayed) {
			t.Fatalf("expected ErrApprovalTokenReplayed on paired deny replay, got %v", err)
		}
	}

	// Expired long-ID handle fails closed and is pruned.
	expID := "deadbeefcafebabe0123456789abcdef"
	expTok, _, err := codec.IssuePair(expID, scope)
	if err != nil {
		t.Fatal(err)
	}
	if nonces.PendingHandles() != 1 {
		t.Fatalf("expected 1 pending handle, got %d", nonces.PendingHandles())
	}
	now = now.Add(3 * time.Minute)
	if _, err := codec.Verify(expTok, scope); !errors.Is(err, ErrApprovalTokenExpired) {
		t.Fatalf("expected ErrApprovalTokenExpired after TTL, got %v", err)
	}
	// Issuing another token triggers expiry pruning of stale handles.
	if _, _, err := codec.IssuePair("00112233445566778899aabbccddeeff", scope); err != nil {
		t.Fatal(err)
	}
	if nonces.PendingHandles() != 1 {
		t.Fatalf("expected expired handle pruned leaving 1 active, got %d", nonces.PendingHandles())
	}
}
