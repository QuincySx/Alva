// Command alva-relay serves the self-hosted terminal relay. It has no Hub
// database, terminal configuration or default listener.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/net/netutil"

	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/cmd/internal/cliutil"
	"github.com/QuincySx/Alva/platform/system/loopback"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

const usage = `Usage:
  alva-relay init --registration-file /absolute/path
  alva-relay serve --listen :8443 --origin https://relay.example.com:8443 --tls-cert FILE --tls-key FILE --registration-file /absolute/path`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stderr)
	stop()
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "Alva Relay:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, diagnostic io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(diagnostic, usage)
		return err
	}
	if len(args) == 0 || (args[0] != "init" && args[0] != "serve") {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("alva-relay "+args[0], flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	path := flags.String("registration-file", "", "absolute path to the owner-only host registration file")
	var listen, origin, certFile, keyFile string
	if args[0] == "serve" {
		flags.StringVar(&listen, "listen", "", "explicit TCP listening address, e.g. :8443")
		flags.StringVar(&origin, "origin", "", "public HTTPS origin, e.g. https://relay.example.com")
		flags.StringVar(&certFile, "tls-cert", "", "PEM certificate chain for the public origin")
		flags.StringVar(&keyFile, "tls-key", "", "PEM private key for the certificate")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return cliutil.FlagError(err)
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*path) {
		return errors.New(usage)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if args[0] == "init" {
		return createRegistration(*path)
	}
	if listen == "" || origin == "" || certFile == "" || keyFile == "" {
		return errors.New(usage)
	}
	authority, err := relay.PublicAuthority(origin)
	if err != nil {
		return err
	}
	registration, err := relay.LoadRegistration(ctx, *path)
	if err != nil {
		return err
	}
	cfg, err := serverTLS(authority, certFile, keyFile)
	if err != nil {
		return err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", listen)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(diagnostic, "Alva Relay %s · %s\n", origin, ln.Addr()); err != nil {
		_ = ln.Close()
		return err
	}
	// Keep TLS outermost so net/http exposes the verified transport in r.TLS.
	return relay.ServePublic(ctx, tls.NewListener(netutil.LimitListener(ln, 256), cfg), origin, registration)
}

func createRegistration(path string) error {
	token, err := loopback.NewToken()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create new registration file: %w", err)
	}
	// Check owner and ACLs before writing, including platforms where the
	// permission bits on OpenFile are not sufficient.
	check, err := privatefs.OpenFile(path)
	if err != nil {
		_ = f.Close()
		return err
	}
	written, werr := f.Stat()
	checked, cerr := check.Stat()
	_ = check.Close()
	if werr != nil || cerr != nil || !os.SameFile(written, checked) {
		_ = f.Close()
		return errors.New("cannot verify registration file ownership")
	}
	_, err = io.WriteString(f, token+"\n")
	return errors.Join(err, f.Close())
}

func serverTLS(authority, certFile, keyFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load TLS certificate and key: %w", err)
	}
	now := time.Now()
	u := url.URL{Host: authority}
	if cert.Leaf == nil || now.Before(cert.Leaf.NotBefore) || now.After(cert.Leaf.NotAfter) {
		return nil, errors.New("TLS certificate is outside its validity period")
	}
	if err := cert.Leaf.VerifyHostname(u.Hostname()); err != nil {
		return nil, errors.New("TLS certificate does not cover the public origin")
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{"http/1.1"},
	}, nil
}
