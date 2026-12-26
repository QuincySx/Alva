package relay

import (
	"context"
	"net"

	relayserver "github.com/QuincySx/Alva/apps/relay/server"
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

// ServePublic takes ownership of a TLS listener and serves the standalone relay.
func ServePublic(parent context.Context, ln net.Listener, origin, registration string) error {
	return relayserver.ServePublic(parent, ln, origin, registration)
}
