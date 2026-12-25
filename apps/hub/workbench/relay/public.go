package relay

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/platform/system/secretinput"
)

func validToken(s string) bool {
	if len(s) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

// LoadRegistration reads the self-hosted server's enrollment credential.
// It is separate from every viewer capability and from Hub credentials.
func LoadRegistration(ctx context.Context, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("registration file must be an absolute path")
	}
	f, err := secretinput.OpenPrivateFile(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := secretinput.Read(ctx, f, 45)
	if err != nil {
		return "", err
	}
	token := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if !validToken(token) {
		return "", errors.New("invalid relay registration file")
	}
	return token, nil
}

// PublicAuthority returns the exact browser authority for a root HTTPS
// origin. Never infer an origin from a forwarded header or accept credentials
// in a URL. DNS names should be ASCII (punycode for IDNs).
func PublicAuthority(origin string) (string, error) {
	invalid := errors.New("expected a relay origin like https://relay.example.com[:port]")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		strings.TrimSuffix(origin, "/") != "https://"+u.Host {
		return "", invalid
	}
	name := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(name); err == nil {
		if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || ip.Is4In6() {
			return "", invalid
		}
		name = ip.String()
		if ip.Is6() {
			name = "[" + name + "]"
		}
	} else {
		if len(name) == 0 || len(name) > 253 || name[len(name)-1] >= '0' && name[len(name)-1] <= '9' {
			return "", invalid
		}
		for _, part := range strings.Split(name, ".") {
			if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
				return "", invalid
			}
			for _, c := range part {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
					return "", invalid
				}
			}
		}
	}
	authority := name
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || port[0] == '0' {
			return "", invalid
		}
		authority += ":" + port
	}
	if authority != strings.ToLower(u.Host) {
		return "", invalid
	}
	return strings.TrimSuffix(authority, ":443"), nil
}

// ServePublic takes ownership of a TLS listener. It serves only the viewer
// assets and the two rendezvous endpoints. It never opens a local terminal.
func ServePublic(parent context.Context, ln net.Listener, origin, registration string) error {
	authority, err := PublicAuthority(origin)
	if err != nil || !validToken(registration) {
		_ = ln.Close()
		return errors.New("invalid relay origin or registration")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	b := newPublicBroker(authority, registration)
	done := runServer(ctx, cancel, ln, viewerRoutes(authority, true, true, b))
	<-ctx.Done()
	return errors.Join(b.Close(), <-done, parent.Err())
}
