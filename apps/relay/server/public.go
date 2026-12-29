// Package server hosts the standalone self-hosted Alva Relay rendezvous server
// and viewer static assets. It has zero dependency on Hub, SQLite, terminals,
// project files, or the Alva SDK.
package server

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/platform/system/loopback"
	"github.com/QuincySx/Alva/platform/system/secretinput"
	"golang.org/x/net/websocket"
)

// ActivityHeader signals that a connecting host emits workspace activity hints.
const ActivityHeader = "Alva-Workspace-Activity"

//go:embed viewer.html viewer.css viewer.js viewer-wire.js viewer-vt.js viewer_mobile_outbox.js
var viewerAssets embed.FS

// ViewerAssets returns the embedded static viewer assets filesystem.
func ViewerAssets() fs.FS { return viewerAssets }

// ValidToken reports whether s is a 32-byte RawURLEncoding bearer token.
func ValidToken(s string) bool {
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
	if !ValidToken(token) {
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

const MaxDirectAuthorities = 3

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// ValidDirectAddr reports whether addr is a canonical loopback, RFC 1918/ULA
// private, or RFC 6598 CGNAT (Tailscale/mesh) ip:port authority.
func ValidDirectAddr(addr string) (netip.AddrPort, bool) {
	a, err := netip.ParseAddrPort(addr)
	if err != nil {
		return netip.AddrPort{}, false
	}
	ip := a.Addr()
	if a.Port() == 0 || a.String() != addr || ip.Zone() != "" || ip.Is4In6() ||
		!(ip.IsLoopback() || ip.IsPrivate() || cgnatPrefix.Contains(ip)) {
		return netip.AddrPort{}, false
	}
	return a, true
}

// DirectAuthorities validates a /direct/<addr1>[,<addr2>,...] viewer path,
// capped at MaxDirectAuthorities distinct private/loopback/CGNAT authorities.
func DirectAuthorities(path string) []string {
	raw, ok := strings.CutPrefix(path, "/direct/")
	if !ok || raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) == 0 || len(parts) > MaxDirectAuthorities {
		return nil
	}
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if _, ok := ValidDirectAddr(part); !ok || seen[part] {
			return nil
		}
		seen[part] = true
		out = append(out, part)
	}
	return out
}

// DirectAuthority validates a single /direct/<private-ip:port> viewer path.
func DirectAuthority(path string) string {
	addrs := DirectAuthorities(path)
	if len(addrs) != 1 {
		return ""
	}
	return addrs[0]
}

// ServePublic takes ownership of a TLS listener. It serves only the viewer
// assets and the two rendezvous endpoints. It never opens a local terminal.
func ServePublic(parent context.Context, ln net.Listener, origin, registration string) error {
	return ServePublicWithWrapper(parent, ln, origin, registration, nil)
}

// ServePublicWithWrapper behaves like ServePublic while allowing the caller
// (e.g. Hub's workbench relay) to mount additional verified static assets such
// as the hash-versioned terminal WASM module without coupling apps/relay/server
// to terminal dependencies.
func ServePublicWithWrapper(parent context.Context, ln net.Listener, origin, registration string, wrap func(authority string, next http.Handler) http.Handler) error {
	authority, err := PublicAuthority(origin)
	if err != nil || !ValidToken(registration) {
		_ = ln.Close()
		return errors.New("invalid relay origin or registration")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	b := newPublicBroker(authority, registration)
	handler := ViewerRoutes(authority, true, true, b)
	if wrap != nil {
		handler = wrap(authority, handler)
	}
	done := RunServer(ctx, cancel, ln, handler)
	<-ctx.Done()
	return errors.Join(b.Close(), <-done, parent.Err())
}

// RunServer starts an HTTP server bounded by ctx and joins both Serve and Close.
func RunServer(ctx context.Context, cancel context.CancelFunc, ln net.Listener, handler http.Handler) <-chan error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	closed, stopped := make(chan error, 1), make(chan error, 1)
	go func() { <-ctx.Done(); closed <- server.Close() }()
	go func() {
		err := server.Serve(ln)
		cancel()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		stopped <- errors.Join(err, <-closed)
	}()
	return stopped
}

// ViewerRoutes serves the static viewer assets and delegates /host & /viewer
// upgrades to sockets. The standalone relay serves no local WASM terminal binary.
func ViewerRoutes(authority string, secure, public bool, sockets http.Handler) http.Handler {
	socket := "ws://" + authority
	if secure {
		socket = "wss://" + authority
	}
	policy := fmt.Sprintf("default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'wasm-unsafe-eval'; connect-src %s 'self'", socket)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loopback.SecureHeaders(w)
		w.Header().Set("Content-Security-Policy", policy)
		if public && r.URL.Path == "/host" && strings.HasSuffix(authority, "]") && r.Host == authority+":443" {
			r = r.WithContext(r.Context())
			r.Host = authority
		}
		if (r.TLS != nil) != secure || r.Host != authority || r.URL.IsAbs() || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if addrs := DirectAuthorities(r.URL.Path); public && len(addrs) > 0 {
			var b strings.Builder
			b.WriteString(policy)
			for _, addr := range addrs {
				b.WriteString(" wss://")
				b.WriteString(addr)
			}
			w.Header().Set("Content-Security-Policy", b.String())
			r.URL.Path = "/"
		}
		var file, mime string
		switch r.URL.Path {
		case "/host", "/viewer":
			sockets.ServeHTTP(w, r)
			return
		case "/":
			file, mime = "viewer.html", "text/html"
		case "/viewer.js":
			file, mime = "viewer.js", "text/javascript"
		case "/viewer-vt.js":
			file, mime = "viewer-vt.js", "text/javascript"
		case "/viewer-wire.js":
			file, mime = "viewer-wire.js", "text/javascript"
		case "/viewer_mobile_outbox.js":
			file, mime = "viewer_mobile_outbox.js", "text/javascript"
		case "/viewer.css":
			file, mime = "viewer.css", "text/css"
		default:
			http.NotFound(w, r)
			return
		}
		data, err := viewerAssets.ReadFile(file)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if public && file == "viewer.html" {
			data = bytes.Replace(data, []byte(`data-relay="local"`), []byte(`data-relay="public"`), 1)
		}
		w.Header().Set("Content-Type", mime+"; charset=utf-8")
		_, _ = w.Write(data)
	})
}

func validUpgrade(w http.ResponseWriter, r *http.Request, authority, origin string) bool {
	if r.URL.Path != "/host" && r.URL.Path != "/viewer" {
		http.NotFound(w, r)
		return false
	}
	origins, sites := r.Header.Values("Origin"), r.Header.Values("Sec-Fetch-Site")
	if r.Host != authority || r.URL.IsAbs() || r.URL.User != nil || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		len(origins) != 1 || origins[0] != origin ||
		len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" && sites[0] != "none" {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	if _, ok := w.(http.Hijacker); !ok || r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") ||
		len(r.Header.Values("Sec-WebSocket-Protocol")) != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return true
}

var textFrame = websocket.Codec{
	Unmarshal: func(data []byte, kind byte, out any) error {
		if kind != websocket.TextFrame {
			return websocket.ErrNotSupported
		}
		*out.(*[]byte) = data
		return nil
	},
}

func sendText(ws *websocket.Conn, data []byte) error {
	if err := ws.SetWriteDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return err
	}
	_, err := ws.Write(data)
	if err != nil {
		return err
	}
	return ws.SetWriteDeadline(time.Time{})
}

type wireFrame struct {
	data   []byte
	binary bool
}

var applicationFrame = websocket.Codec{Unmarshal: func(data []byte, kind byte, out any) error {
	if kind != websocket.TextFrame && kind != websocket.BinaryFrame {
		return websocket.ErrNotSupported
	}
	*out.(*wireFrame) = wireFrame{data, kind == websocket.BinaryFrame}
	return nil
}}

func (f wireFrame) send(ws *websocket.Conn) error {
	if !f.binary {
		return sendText(ws, f.data)
	}
	if err := ws.SetWriteDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return err
	}
	if err := websocket.Message.Send(ws, f.data); err != nil {
		return err
	}
	return ws.SetWriteDeadline(time.Time{})
}

type packet struct {
	Type  string `json:"type"`
	Nonce string `json:"nonce,omitempty"`
	Data  []byte `json:"data,omitempty"`
}
