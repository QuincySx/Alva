// Package relay shares explicitly selected tabs for a bounded time.
// It supports local viewers, private HTTPS, and an outbound WSS connector.
// Neither the Hub HTTP API nor a raw herdr-core socket is published.
package relay

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/projectfiles"
	relayserver "github.com/QuincySx/Alva/apps/relay/server"
	"github.com/QuincySx/Alva/platform/system/ghosttyvt"
	"github.com/QuincySx/Alva/platform/system/loopback"
)

// Config grants access to existing local terminals for this run.
// Changing the terminal or extending the lifetime requires a new invitation.
type Config struct {
	AutoRoute                        bool
	VTStream                         bool
	FilesRoot                        string // Optional, explicit read-only project grant.
	TerminalID                       string
	AllowInput                       bool
	Listen, CertFile, KeyFile        string   // optional private HTTPS endpoint, all or none
	ExtraDirectListens               []string // optional additional private/overlay HTTPS endpoints (max 2)
	Lifetime                         time.Duration
	Server, RegistrationFile, CAFile string // optional outbound public relay
}

func terminalLabel(t workbench.Terminal) string {
	if t.Title != "" {
		return t.Title
	}
	return t.ID
}

// Preview announces the viewer link only after the host has registered.
// The fragment is a bearer capability. Keep it out of HTTP requests and logs.
func Preview(ctx context.Context, cfg Config, announce func(string) error) error {
	if cfg.TerminalID == "" || cfg.Lifetime <= 0 || cfg.Lifetime > time.Hour || announce == nil {
		return errors.New("需要明确选择终端和不超过一小时的分享时长")
	}
	// Listing through hc connect may start a service. Reject malformed
	// selections before opening any files, relay or terminal connection.
	ids := strings.SplitN(cfg.TerminalID, ",", MaxTabs+1)
	if len(ids) > MaxTabs {
		return errors.New("分享标签过多")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" || seen[id] {
			return errors.New("终端 ID 重复或为空")
		}
		seen[id] = true
	}
	var files *projectfiles.Browser
	if root := cfg.FilesRoot; root != "" {
		if !filepath.IsAbs(root) || filepath.Dir(root) == root {
			return errors.New("需要明确指定要共享的项目绝对路径")
		}
		var err error
		files, err = projectfiles.Open(root)
		if err != nil {
			return err
		}
		defer files.Close()
	}
	remote, err := cfg.remote(ctx)
	if err != nil {
		return err
	}
	viewerTLS, err := cfg.viewerTLS()
	if err != nil {
		return err
	}
	client, err := workbench.New(workbench.Config{})
	if err != nil {
		return err
	}
	items, err := client.List(ctx)
	if err != nil {
		return err
	}
	name := "这台电脑"
	if runtime.GOOS == "darwin" {
		name = "这台 Mac"
	}
	var tabs []host
	for _, id := range ids {
		for _, target := range items {
			if target.ID == id {
				tabs = append(tabs, host{label: terminalLabel(target), vt: cfg.VTStream, files: files, device: name, target: target, client: client, allowInput: cfg.AllowInput})
				break
			}
		}
	}
	if len(tabs) != len(ids) {
		return errors.New("找不到所选终端，请核对当前工作台")
	}
	h := tabs[0]
	if len(tabs) > 1 {
		h = host{tabs: tabs, vt: cfg.VTStream}
	}
	if remote != nil {
		return remote.share(ctx, h, cfg.Lifetime, announce)
	}
	return serve(ctx, h, cfg, viewerTLS, announce)
}

// Never infer an interface or fall back to plaintext if TLS setup fails.
func (cfg Config) viewerTLS() (*tls.Config, error) {
	if cfg.AutoRoute && (cfg.Server == "" || cfg.Listen == "") {
		return nil, errors.New("automatic routing requires relay and private listener")
	}
	if cfg.Listen == "" && len(cfg.ExtraDirectListens) == 0 && cfg.CertFile == "" && cfg.KeyFile == "" {
		return nil, nil
	}
	if cfg.Listen == "" || cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, errors.New("HTTPS 访问需要指定私网 IP 和端口、TLS 证书和私钥")
	}
	allListens := append([]string{cfg.Listen}, cfg.ExtraDirectListens...)
	if len(allListens) > relayserver.MaxDirectAuthorities {
		return nil, errors.New("最多配置 3 个私网直连监听地址")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, err
	}
	if cert.Leaf == nil || time.Now().Before(cert.Leaf.NotBefore) || time.Now().After(cert.Leaf.NotAfter) {
		return nil, errors.New("证书已过期、尚未生效或不包含指定的 IP")
	}
	seen := make(map[string]bool, len(allListens))
	for _, raw := range allListens {
		addr, err := netip.ParseAddrPort(raw)
		ip := addr.Addr()
		if err != nil || addr.String() != raw || ip.Zone() != "" || ip.Is4In6() ||
			!(ip.IsPrivate() || ip.IsLoopback() || cgnatOverlayPrefix.Contains(ip)) || seen[raw] {
			return nil, errors.New("HTTPS 访问需要指定私网 IP 和端口、TLS 证书和私钥")
		}
		seen[raw] = true
		if cert.Leaf.VerifyHostname(ip.String()) != nil {
			return nil, errors.New("证书已过期、尚未生效或不包含指定的 IP")
		}
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}, nil
}

func serve(parent context.Context, h host, cfg Config, viewerTLS *tls.Config, announce func(string) error) error {
	hostToken, err := loopback.NewToken()
	if err != nil {
		return err
	}
	viewerToken, err := loopback.NewToken()
	if err != nil {
		return err
	}
	h.path = link.Loopback

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	authority := listener.Addr().String()
	broker := NewBroker(authority, hostToken, viewerToken)
	ctx, cancel := context.WithTimeout(parent, cfg.Lifetime)
	defer cancel()
	viewerAuthority := authority
	viewer := listener
	if viewerTLS != nil {
		ln, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			_ = listener.Close()
			return err
		}
		if !ln.Addr().(*net.TCPAddr).IP.IsLoopback() {
			h.path = link.LAN
		}
		viewer = tls.NewListener(ln, viewerTLS)
		viewerAuthority = strings.TrimSuffix(ln.Addr().String(), ":443")
	}

	// Expiry must close both listeners and every upgraded socket even when
	// announcing the link or joining an external terminal process blocks.
	closed := make(chan error, 1)
	go func() { <-ctx.Done(); closed <- broker.Close() }()
	servers := []<-chan error{closed}
	origin := "http://" + viewerAuthority
	if viewerTLS != nil {
		origin = "https://" + viewerAuthority
		hostOnly := http.NewServeMux()
		hostOnly.Handle("/host", broker)
		servers = append(servers, runServer(ctx, cancel, listener, hostOnly))
	}
	servers = append(servers, runServer(ctx, cancel, viewer, routes(viewerAuthority, viewerTLS != nil, broker)))
	first := true
	hostErr := h.connect(ctx, authority, hostToken, func() error {
		if !first {
			return nil
		}
		first = false
		return announce(origin + "/#" + viewerToken)
	})
	if ctx.Err() != nil {
		hostErr = parent.Err()
	}
	cancel()
	for _, stopped := range servers {
		hostErr = errors.Join(hostErr, <-stopped)
	}
	return hostErr
}

// Any listener failure stops the entire share. Join both Serve and Close.
func runServer(ctx context.Context, cancel context.CancelFunc, ln net.Listener, handler http.Handler) <-chan error {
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

func routes(authority string, secure bool, broker *Broker) http.Handler {
	origin := "http://" + authority
	if secure {
		origin = "https://" + authority
	}
	return viewerRoutes(authority, secure, false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/host" && secure {
			http.NotFound(w, r)
			return
		}
		broker.upgrade(w, r, authority, origin)
	}))
}

// Only the hash-versioned public module is cacheable. Invitations and
// application responses retain the default no-store policy.
var moduleGzip = sync.OnceValue(func() []byte {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	_, _ = z.Write(ghosttyvt.Module())
	_ = z.Close()
	return buf.Bytes()
})

func viewerRoutes(authority string, secure, public bool, sockets http.Handler) http.Handler {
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
		if addr := directAuthority(r.URL.Path); public && addr != "" {
			w.Header().Set("Content-Security-Policy", policy+" wss://"+addr)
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
		case "/ghostty-vt-88a0576b.wasm":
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
		case "/viewer-wire.js":
			file, mime = "viewer-wire.js", "text/javascript"
		case "/viewer.css":
			file, mime = "viewer.css", "text/css"
		default:
			http.NotFound(w, r)
			return
		}
		data, err := fs.ReadFile(relayserver.ViewerAssets(), file)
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
