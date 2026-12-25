package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/cmd/internal/cliutil"
)

// The relay subcommand has its own flags and never starts a Hub or a model.
func runRelay(ctx context.Context, args []string, input io.Reader, out, diagnostic io.Writer) error {
	f := flag.NewFlagSet("alva-hub relay", flag.ContinueOnError)
	f.SetOutput(diagnostic)
	cfg := relay.Config{}
	port := f.Int("dev-port", 0, "share one loopback HTTP development service, including WebSockets")
	open := f.Bool("open-dev", false, "open a development invitation from stdin on a private localhost origin")
	f.BoolVar(&cfg.AutoRoute, "auto-route", false, "use private WSS with public relay fallback (requires --listen and --server)")
	f.StringVar(&cfg.Backend, "backend", "", "explicit local backend: herdr or hc")
	f.StringVar(&cfg.TerminalID, "terminal", "", "existing terminal IDs, comma separated (up to 16)")
	f.StringVar(&cfg.Server, "server", "", "outbound connection to a trusted Alva Relay origin, e.g. https://relay.example.com")
	f.StringVar(&cfg.RegistrationFile, "registration-file", "", "absolute path to the owner-only registration file from alva-relay init")
	f.StringVar(&cfg.CAFile, "ca-file", "", "optional PEM trust roots for the selected relay instead of system roots")
	f.DurationVar(&cfg.Lifetime, "ttl", 15*time.Minute, "link lifetime, up to 1h")
	f.StringVar(&cfg.Listen, "listen", "", "optional HTTPS viewer on a specific private IP:port (requires TLS certificate and key)")
	f.StringVar(&cfg.CertFile, "tls-cert", "", "PEM certificate chain for the viewer IP")
	f.StringVar(&cfg.KeyFile, "tls-key", "", "PEM key for the viewer certificate")
	f.StringVar(&cfg.FilesRoot, "files-root", "", "also share non-hidden project files read-only under this canonical absolute directory")
	f.BoolVar(&cfg.VTStream, "vt-stream", false, "share hc observer VT bytes including concealed output with a trusted viewer")
	f.BoolVar(&cfg.AllowInput, "allow-input", false, "allow the paired viewer to control this terminal, including the shell")
	if err := f.Parse(args); err != nil {
		return cliutil.FlagError(err)
	}
	if f.NArg() == 0 && (*open || *port != 0) {
		publish := func(link string) error { _, e := fmt.Fprintln(out, link); return e }
		if *open {
			if *port != 0 || cfg.RegistrationFile != "" || cfg.AutoRoute || cfg.Listen != "" || cfg.CertFile != "" || cfg.KeyFile != "" || cfg.TerminalID != "" || cfg.Backend != "" || cfg.FilesRoot != "" || cfg.AllowInput || cfg.VTStream {
				return errors.New("use --open-dev only with --server and optional --ca-file")
			}
			return relay.OpenDevPort(ctx, cfg.Server, cfg.CAFile, input, publish)
		}
		return relay.ShareDevPort(ctx, cfg, *port, publish)
	}
	if f.NArg() != 0 || cfg.Backend == "" || cfg.TerminalID == "" {
		return errors.New("usage: alva-hub relay --backend herdr|hc --terminal ID[,ID...] [--server HTTPS_ORIGIN --registration-file FILE] [--files-root DIR] [--vt-stream] [--ttl 15m] [--allow-input]")
	}
	return relay.Preview(ctx, cfg, func(link string) error {
		access := "只读"
		if cfg.AllowInput {
			access = "允许临时控制"
		}
		if cfg.VTStream {
			access += " · 原生流（包含隐藏输出）"
		}
		if cfg.FilesRoot != "" {
			access += " · 只读项目文件 " + cfg.FilesRoot
		}
		scope := "仅本机"
		if cfg.Listen != "" {
			scope = "HTTPS · " + cfg.Listen
		}
		if cfg.Server != "" {
			scope = "公网中继 · " + cfg.Server
		}
		if _, err := fmt.Fprintf(diagnostic, "Alva Relay · %s · %s · %s · Ctrl+C 停止分享\n", scope, access, cfg.Lifetime); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, link)
		return err
	})
}
