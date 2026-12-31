package imbridge

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultApprovalTokenTTL is the default validity window for remote IM
	// approval tokens when no explicit TTL is supplied.
	DefaultApprovalTokenTTL = 5 * time.Minute

	defaultMaxApprovalNonces = 4096
	approvalNonceByteLen     = 8  // 64-bit cryptographic nonce (11 base64url chars)
	approvalMACByteLen       = 16 // 128-bit truncated HMAC-SHA256 tag (22 base64url chars)
	approvalDomainPrefix     = "alva-im-approval-v1"
)

var (
	// ErrApprovalTokenInvalid is returned when a callback token is malformed.
	ErrApprovalTokenInvalid = errors.New("imbridge: invalid approval token")

	// ErrApprovalTokenSignature is returned when HMAC verification fails or the
	// token scope (platform/chat/sender) does not match.
	ErrApprovalTokenSignature = errors.New("imbridge: invalid approval token signature")

	// ErrApprovalTokenExpired is returned when a signed approval token is past its TTL.
	ErrApprovalTokenExpired = errors.New("imbridge: approval token expired")

	// ErrApprovalTokenReplayed is returned when a single-use approval token (or
	// its paired approve/deny counterpart) has already been consumed.
	ErrApprovalTokenReplayed = errors.New("imbridge: approval token already used")
)

// ApprovalTokenScope binds a signed approval token to a specific IM context
// without adding extra bytes to the compact callback payload.
type ApprovalTokenScope struct {
	Platform string
	ChatID   string
	SenderID string
}

func (s ApprovalTokenScope) normalize() ApprovalTokenScope {
	return ApprovalTokenScope{
		Platform: strings.ToLower(strings.TrimSpace(s.Platform)),
		ChatID:   strings.TrimSpace(s.ChatID),
		SenderID: strings.TrimSpace(s.SenderID),
	}
}

// ApprovalTokenClaims specifies the parameters for issuing a signed remote
// approval callback token (`approve:<id>.<exp>.<nonce>.<sig>` or `deny:...`).
type ApprovalTokenClaims struct {
	ApprovalID string
	Approved   bool
	Scope      ApprovalTokenScope
	ExpiresAt  time.Time // optional; zero applies codec default TTL
	Nonce      string    // optional; empty generates a fresh random nonce
}

// ApprovalNonceStore tracks consumed single-use approval nonces with automatic
// expiry pruning and bounded memory growth.
type ApprovalNonceStore struct {
	mu         sync.Mutex
	maxEntries int
	used       map[string]time.Time
}

// NewApprovalNonceStore creates a bounded thread-safe nonce store.
func NewApprovalNonceStore() *ApprovalNonceStore {
	return NewApprovalNonceStoreWithLimit(defaultMaxApprovalNonces)
}

// NewApprovalNonceStoreWithLimit creates a thread-safe nonce store capped at
// maxEntries active entries (defaults to 4096 when <= 0).
func NewApprovalNonceStoreWithLimit(maxEntries int) *ApprovalNonceStore {
	if maxEntries <= 0 {
		maxEntries = defaultMaxApprovalNonces
	}
	return &ApprovalNonceStore{
		maxEntries: maxEntries,
		used:       make(map[string]time.Time),
	}
}

// Consume atomically records key as used until expiresAt, returning
// ErrApprovalTokenReplayed if key is still active in the store.
func (s *ApprovalNonceStore) Consume(key string, expiresAt, now time.Time) error {
	if s == nil {
		return ErrApprovalTokenInvalid
	}
	if strings.TrimSpace(key) == "" {
		return ErrApprovalTokenInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used == nil {
		s.used = make(map[string]time.Time)
	}
	for k, exp := range s.used {
		if !exp.After(now) {
			delete(s.used, k)
		}
	}
	if _, exists := s.used[key]; exists {
		return ErrApprovalTokenReplayed
	}
	if len(s.used) >= s.maxEntries {
		var oldestKey string
		var oldestExp time.Time
		first := true
		for k, exp := range s.used {
			if first || exp.Before(oldestExp) {
				oldestKey = k
				oldestExp = exp
				first = false
			}
		}
		if !first {
			delete(s.used, oldestKey)
		}
	}
	s.used[key] = expiresAt
	return nil
}

// Len returns the number of currently tracked nonces.
func (s *ApprovalNonceStore) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.used)
}

// ApprovalTokenCodec issues and verifies compact HMAC-SHA256 signed, expiring,
// single-use remote approval tokens for `approve:<id>` / `deny:<id>` callbacks.
type ApprovalTokenCodec struct {
	secret []byte
	ttl    time.Duration
	nonces *ApprovalNonceStore

	clockMu sync.RWMutex
	nowFn   func() time.Time
}

// NewApprovalTokenCodec builds a fail-closed codec. A non-empty signing secret
// is required; ttl defaults to DefaultApprovalTokenTTL when 0.
func NewApprovalTokenCodec(secret []byte, ttl time.Duration, nonces *ApprovalNonceStore) (*ApprovalTokenCodec, error) {
	if len(secret) == 0 {
		return nil, errors.New("imbridge: approval token signing secret is required")
	}
	if ttl < 0 {
		return nil, errors.New("imbridge: approval token ttl must be non-negative")
	}
	if ttl == 0 {
		ttl = DefaultApprovalTokenTTL
	}
	if nonces == nil {
		nonces = NewApprovalNonceStore()
	}
	secretCopy := make([]byte, len(secret))
	copy(secretCopy, secret)
	return &ApprovalTokenCodec{
		secret: secretCopy,
		ttl:    ttl,
		nonces: nonces,
		nowFn:  time.Now,
	}, nil
}

// SetClock overrides the wall clock used for issuing and expiry checks (tests).
func (c *ApprovalTokenCodec) SetClock(fn func() time.Time) {
	if c == nil {
		return
	}
	c.clockMu.Lock()
	if fn == nil {
		c.nowFn = time.Now
	} else {
		c.nowFn = fn
	}
	c.clockMu.Unlock()
}

func (c *ApprovalTokenCodec) now() time.Time {
	c.clockMu.RLock()
	fn := c.nowFn
	c.clockMu.RUnlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// Issue encodes and signs a compact remote approval callback token.
func (c *ApprovalTokenCodec) Issue(claims ApprovalTokenClaims) (string, error) {
	if c == nil || len(c.secret) == 0 {
		return "", ErrApprovalTokenInvalid
	}
	id := strings.TrimSpace(claims.ApprovalID)
	if !validTokenSegment(id) {
		return "", fmt.Errorf("%w: invalid approval id", ErrApprovalTokenInvalid)
	}
	now := c.now()
	expiresAt := claims.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = now.Add(c.ttl)
	}
	if !expiresAt.After(now) {
		return "", fmt.Errorf("%w: expiresAt must be in the future", ErrApprovalTokenExpired)
	}
	nonce := strings.TrimSpace(claims.Nonce)
	if nonce == "" {
		var err error
		nonce, err = randomApprovalNonce()
		if err != nil {
			return "", err
		}
	} else if !validTokenSegment(nonce) {
		return "", fmt.Errorf("%w: invalid nonce", ErrApprovalTokenInvalid)
	}

	action := "deny"
	if claims.Approved {
		action = "approve"
	}
	expStr := strconv.FormatInt(expiresAt.Unix(), 36)
	sig := c.sign(action, id, expStr, nonce, claims.Scope.normalize())
	sigStr := base64.RawURLEncoding.EncodeToString(sig)
	return action + ":" + id + "." + expStr + "." + nonce + "." + sigStr, nil
}

// IssuePair issues matching `approve:` and `deny:` tokens sharing one nonce and
// expiry so consuming either decision atomically invalidates the counterpart.
func (c *ApprovalTokenCodec) IssuePair(approvalID string, scope ApprovalTokenScope) (approveToken, denyToken string, err error) {
	if c == nil || len(c.secret) == 0 {
		return "", "", ErrApprovalTokenInvalid
	}
	nonce, err := randomApprovalNonce()
	if err != nil {
		return "", "", err
	}
	expiresAt := c.now().Add(c.ttl)
	approveToken, err = c.Issue(ApprovalTokenClaims{
		ApprovalID: approvalID,
		Approved:   true,
		Scope:      scope,
		ExpiresAt:  expiresAt,
		Nonce:      nonce,
	})
	if err != nil {
		return "", "", err
	}
	denyToken, err = c.Issue(ApprovalTokenClaims{
		ApprovalID: approvalID,
		Approved:   false,
		Scope:      scope,
		ExpiresAt:  expiresAt,
		Nonce:      nonce,
	})
	if err != nil {
		return "", "", err
	}
	return approveToken, denyToken, nil
}

// Verify checks syntax, HMAC-SHA256 signature (bound to scope), TTL expiry,
// and single-use nonce consumption in fail-closed order.
func (c *ApprovalTokenCodec) Verify(raw string, scope ApprovalTokenScope) (ApprovalDecision, error) {
	if c == nil || len(c.secret) == 0 || c.nonces == nil {
		return ApprovalDecision{}, ErrApprovalTokenInvalid
	}
	trimmed := strings.TrimSpace(raw)
	action, payload, ok := strings.Cut(trimmed, ":")
	if !ok {
		return ApprovalDecision{}, ErrApprovalTokenInvalid
	}
	action = strings.ToLower(strings.TrimSpace(action))
	var approved bool
	switch action {
	case "approve":
		approved = true
	case "deny":
		approved = false
	default:
		return ApprovalDecision{}, ErrApprovalTokenInvalid
	}

	parts := strings.Split(payload, ".")
	if len(parts) != 4 {
		return ApprovalDecision{}, ErrApprovalTokenInvalid
	}
	id, expStr, nonce, sigStr := parts[0], parts[1], parts[2], parts[3]
	if !validTokenSegment(id) || !validTokenSegment(expStr) || !validTokenSegment(nonce) || sigStr == "" {
		return ApprovalDecision{}, ErrApprovalTokenInvalid
	}
	expUnix, err := strconv.ParseInt(expStr, 36, 64)
	if err != nil || expUnix <= 0 {
		return ApprovalDecision{}, ErrApprovalTokenInvalid
	}
	sigBytes, err := base64.RawURLEncoding.Strict().DecodeString(sigStr)
	if err != nil || len(sigBytes) != approvalMACByteLen {
		return ApprovalDecision{}, ErrApprovalTokenSignature
	}

	normScope := scope.normalize()
	expected := c.sign(action, id, expStr, nonce, normScope)
	if !hmac.Equal(sigBytes, expected) {
		return ApprovalDecision{}, ErrApprovalTokenSignature
	}

	now := c.now()
	expiresAt := time.Unix(expUnix, 0)
	if !now.Before(expiresAt) {
		return ApprovalDecision{}, ErrApprovalTokenExpired
	}

	if err := c.nonces.Consume(id+":"+nonce, expiresAt, now); err != nil {
		return ApprovalDecision{}, err
	}

	return ApprovalDecision{
		Platform:   normScope.Platform,
		ChatID:     normScope.ChatID,
		SenderID:   normScope.SenderID,
		ApprovalID: id,
		Approved:   approved,
		RawData:    trimmed,
	}, nil
}

func (c *ApprovalTokenCodec) sign(action, id, expStr, nonce string, scope ApprovalTokenScope) []byte {
	mac := hmac.New(sha256.New, c.secret)
	for _, field := range []string{
		approvalDomainPrefix,
		action,
		id,
		expStr,
		nonce,
		scope.Platform,
		scope.ChatID,
		scope.SenderID,
	} {
		mac.Write([]byte(field))
		mac.Write([]byte{0})
	}
	sum := mac.Sum(nil)
	return sum[:approvalMACByteLen]
}

func randomApprovalNonce() (string, error) {
	var buf [approvalNonceByteLen]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("imbridge: generate approval nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

func validTokenSegment(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r <= 0x20 || r == 0x7f || r == ':' || r == '.' {
			return false
		}
	}
	return true
}
