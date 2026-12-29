package relay

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	"io"
	"net/netip"
	"os"
	"strings"
	"time"

	"golang.org/x/net/websocket"

	"github.com/QuincySx/Alva/platform/system/loopback"
)

type connector struct {
	listen        string
	extraListens  []string
	directTLS     *tls.Config
	dial          *websocket.Config
	registration  string
	watchInterval time.Duration
	probeIPs      func() map[netip.Addr]bool
}

func (c *connector) directListens() []string {
	var all []string
	if c.listen != "" {
		all = append(all, c.listen)
	}
	for _, extra := range c.extraListens {
		if extra != "" && extra != c.listen {
			all = append(all, extra)
		}
	}
	return sortDirectListens(all)
}

// Only explicit dual-route invitations can open a listener alongside WSS.
func (cfg Config) remote(ctx context.Context) (*connector, error) {
	if cfg.AutoRoute && cfg.Server == "" {
		return nil, errors.New("automatic routing requires a relay")
	}
	if cfg.Server == "" && cfg.RegistrationFile == "" && cfg.CAFile == "" {
		return nil, nil
	}
	if !cfg.AutoRoute && (cfg.Listen != "" || len(cfg.ExtraDirectListens) > 0 || cfg.CertFile != "" || cfg.KeyFile != "") {
		return nil, errors.New("cannot combine an outbound relay with a viewer listener")
	}
	authority, err := PublicAuthority(cfg.Server)
	if err != nil {
		return nil, err
	}
	registration, err := LoadRegistration(ctx, cfg.RegistrationFile)
	if err != nil {
		return nil, err
	}
	// x/net/websocket adds another set of brackets to IPv6 literals
	// without a port. The Origin still uses the browser's canonical form.
	address := authority
	if strings.HasSuffix(address, "]") {
		address += ":443"
	}
	dial, err := websocket.NewConfig("wss://"+address+"/host", "https://"+authority)
	if err != nil {
		return nil, err
	}
	dial.TlsConfig, err = relayTLS(dial.Location.Hostname(), cfg.CAFile)
	if err != nil {
		return nil, err
	}
	local, err := cfg.viewerTLS()
	if err != nil {
		return nil, err
	}
	return &connector{dial: dial, registration: registration, listen: cfg.Listen, extraListens: append([]string(nil), cfg.ExtraDirectListens...), directTLS: local}, nil
}

var errRegistration = errors.New("relay rejected host registration")

func (c *connector) share(parent context.Context, h host, lifetime time.Duration, announce func(string) error) error {
	token, err := loopback.NewToken()
	if err != nil {
		return err
	}
	secret, _ := base64.RawURLEncoding.DecodeString(token)
	ctx, cancel := context.WithTimeout(parent, lifetime)
	defer cancel()
	path := "/"
	if c.directTLS != nil {
		h.routes = &routeOwner{}
		route, stop, e := c.startDirectRoutes(ctx, h, secret)
		if e != nil {
			return e
		}
		defer func() { cancel(); stop() }()
		path = route
	}
	announced := false
	retry := 150 * time.Millisecond
	for ctx.Err() == nil {
		dialCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		ws, err := dialRelay(dialCtx, 1200*time.Millisecond, func(attempt context.Context) (*websocket.Conn, error) {
			cfg := *c.dial
			cfg.Header = c.dial.Header.Clone()
			if len(h.tabs) > 0 {
				cfg.Header.Set(activityHeader, "1")
			}
			return cfg.DialContext(attempt)
		})
		stop()
		if err == nil {
			err = c.attach(ctx, ws, h, secret, func() error {
				if announced {
					return nil
				}
				if err := announce(c.dial.Origin.String() + path + "#v1." + token); err != nil {
					return err
				}
				announced = true
				return nil
			})
		}
		if ctx.Err() != nil {
			break
		}
		if !announced || errors.Is(err, errRegistration) {
			return err
		}
		// Only reconnect the waiting room. The old session and input
		// stream have fully stopped and no key is retried.
		if err == nil {
			retry = 150 * time.Millisecond
		}
		select {
		case <-ctx.Done():
		case <-time.After(retry):
			retry = min(retry*2, 5*time.Second)
		}
	}
	return parent.Err()
}

func (c *connector) attach(ctx context.Context, ws *websocket.Conn, h host, secret []byte, registered func() error) error {
	defer interrupt(ws)
	stop := context.AfterFunc(ctx, func() { interrupt(ws) })
	defer stop()
	ws.MaxPayloadBytes = 96 << 10
	stream := &publicStream{ws: ws}
	end, _ := ctx.Deadline()
	remaining := time.Until(end)
	if remaining <= 0 {
		return context.DeadlineExceeded
	}
	ttl := int((remaining + time.Second - 1) / time.Second)
	if err := stream.send(map[string]any{"type": "join", "token": c.registration, "room": roomID(secret), "ttl": ttl}); err != nil {
		return err
	}
	state, err := stream.receive(time.Now().Add(8 * time.Second))
	if err != nil {
		return err
	}
	if state.Type == "busy" {
		return errors.New("relay capacity unavailable")
	}
	if state.Type != "waiting" {
		return errRegistration
	}
	if err := registered(); err != nil {
		return err
	}
	state, err = stream.receive(time.Time{})
	if err != nil {
		return err
	}
	if state.Type != "connected" {
		return errWire
	}
	if err := stream.handshake(secret, h.dev != nil); err != nil {
		return err
	}
	if h.dev != nil {
		if err := stream.encrypt([]byte("dev1")); err != nil {
			return err
		}
		h.dev(ctx, stream)
	} else {
		h.paired(ctx, stream, link.Relay)
	}
	return nil
}

func relayTLS(hostname, ca string) (*tls.Config, error) {
	rootsConfig := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: hostname}
	if ca != "" {
		f, err := os.Open(ca)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		pem, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		roots := x509.NewCertPool()
		if err != nil || len(pem) > 1<<20 || !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid relay trust roots")
		}
		rootsConfig.RootCAs = roots
	}
	return rootsConfig, nil
}
