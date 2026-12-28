package relay

import (
	"context"
	"net"
	"net/http"
	"strings"

	relayserver "github.com/QuincySx/Alva/apps/relay/server"
	"github.com/QuincySx/Alva/platform/system/ghosttyvt"
	"github.com/QuincySx/Alva/platform/system/loopback"
)

func validToken(s string) bool { return relayserver.ValidToken(s) }

// LoadRegistration reads the self-hosted server's enrollment credential.
// It is separate from every viewer capability and from Hub credentials.
func LoadRegistration(ctx context.Context, path string) (string, error) {
	return relayserver.LoadRegistration(ctx, path)
}

// PublicAuthority returns the exact browser authority for a root HTTPS origin.
func PublicAuthority(origin string) (string, error) {
	return relayserver.PublicAuthority(origin)
}

// ServePublic takes ownership of a TLS listener and serves the public relay
// along with the hash-versioned Ghostty VT WASM module so encrypted remote
// viewers keep full VT streaming instead of silently degrading to grid mode.
func ServePublic(parent context.Context, ln net.Listener, origin, registration string) error {
	return relayserver.ServePublicWithWrapper(parent, ln, origin, registration, func(authority string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/ghostty-vt-88a0576b.wasm" {
				loopback.SecureHeaders(w)
				if r.TLS == nil || r.Host != authority || r.URL.IsAbs() || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Method != http.MethodGet {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if !ghosttyvt.ModuleAvailable() {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/wasm")
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				w.Header().Set("Vary", "Accept-Encoding")
				for _, encoding := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
					if strings.TrimSpace(encoding) == "gzip" {
						w.Header().Set("Content-Encoding", "gzip")
						_, _ = w.Write(moduleGzip())
						return
					}
				}
				_, _ = w.Write(ghosttyvt.Module())
				return
			}
			next.ServeHTTP(w, r)
		})
	})
}
