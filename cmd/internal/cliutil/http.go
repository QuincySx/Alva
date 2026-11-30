// INPUT: Canonical loopback address, a bound listener, HTTP server and command lifecycle callbacks
// OUTPUT: ParseLoopbackListen and ServeHTTPGraceful
// POS: Shared command startup and shutdown without product dependencies
package cliutil

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"
)

func ParseLoopbackListen(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("numeric loopback IP:port required")
	}
	ip, err := netip.ParseAddr(host)
	n, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || !ip.IsLoopback() || ip.Zone() != "" || portErr != nil || net.JoinHostPort(ip.String(), strconv.FormatUint(n, 10)) != addr {
		return errors.New("canonical numeric loopback IP:port required")
	}
	return nil
}

// ServeHTTPGraceful reports startup after Serve is launched. It closes the
// product handler first so active streams can exit before the HTTP drain.
func ServeHTTPGraceful(ctx context.Context, srv *http.Server, ln net.Listener, report func() error, closeHandler func(context.Context) error) error {
	done := make(chan error, 1)
	go func(result chan<- error) { result <- srv.Serve(ln) }(done)
	var serveErr error
	reportErr := report()
	if reportErr == nil {
		select {
		case serveErr = <-done:
			done = nil
		case <-ctx.Done():
		}
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ownerErr := closeHandler(cleanup)
	shutdownErr := srv.Shutdown(cleanup)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, srv.Close())
	}
	if done != nil {
		serveErr = <-done
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, reportErr, ownerErr, shutdownErr)
}
