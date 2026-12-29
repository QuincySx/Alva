package product

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// LoopbackModelProxy exposes a per-session 127.0.0.1:0 HTTP model proxy with a
// random session-scoped bearer token so external CLI/ACP harnesses reuse Alva's
// upstream model connections without ever receiving real API keys or OAuth tokens.
// Closing or revoking immediately invalidates the token and shuts down the listener.
type LoopbackModelProxy struct {
	SessionID   string
	AllowedPath string
	BaseURL     string
	Token       string

	server  *http.Server
	ln      net.Listener
	revoked atomic.Bool
	closeMu sync.Mutex
	closed  bool
}

// StartLoopbackModelProxy starts a single-session loopback proxy forwarding
// authorized requests to upstreamHandler (which injects real credentials inside
// the Hub process).
func StartLoopbackModelProxy(sessionID string, upstreamHandler http.Handler) (*LoopbackModelProxy, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("session id is required")
	}
	if upstreamHandler == nil {
		return nil, errors.New("upstream handler is required")
	}
	var tokenBytes [24]byte
	if _, err := io.ReadFull(rand.Reader, tokenBytes[:]); err != nil {
		return nil, err
	}
	token := "alva_sess_" + hex.EncodeToString(tokenBytes[:])

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &LoopbackModelProxy{
		SessionID: sessionID,
		BaseURL:   "http://" + ln.Addr().String(),
		Token:     token,
		ln:        ln,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if p.revoked.Load() {
			http.Error(w, "session proxy revoked", http.StatusUnauthorized)
			return
		}
		if !p.authorize(r) {
			http.Error(w, "unauthorized session token", http.StatusUnauthorized)
			return
		}
		// Strip the temporary proxy token before handing off to the Hub upstream handler.
		clone := r.Clone(r.Context())
		clone.Header.Del("Authorization")
		clone.Header.Del("x-api-key")
		clone.Header.Del("x-goog-api-key")
		upstreamHandler.ServeHTTP(w, clone)
	})
	p.server = &http.Server{Handler: mux}
	go func() {
		_ = p.server.Serve(ln)
	}()
	return p, nil
}

func (p *LoopbackModelProxy) authorize(r *http.Request) bool {
	candidates := []string{
		strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer "),
		strings.TrimSpace(r.Header.Get("x-api-key")),
		strings.TrimSpace(r.Header.Get("x-goog-api-key")),
	}
	want := []byte(p.Token)
	for _, c := range candidates {
		if len(c) == len(want) && subtle.ConstantTimeCompare([]byte(c), want) == 1 {
			return true
		}
	}
	return false
}

// Env returns the safe environment variables to inject into the child CLI/ACP process.
func (p *LoopbackModelProxy) Env() []string {
	return []string{
		fmt.Sprintf("ALVA_HOST_MODEL_PROXY_URL=%s/v1", p.BaseURL),
		fmt.Sprintf("ALVA_HOST_MODEL_PROXY_TOKEN=%s", p.Token),
	}
}

// Revoke immediately rejects all subsequent requests and closes the listener.
func (p *LoopbackModelProxy) Revoke() error {
	p.revoked.Store(true)
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	return p.server.Close()
}
