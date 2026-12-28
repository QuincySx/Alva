package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	bootstrap "github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/server"
	"github.com/QuincySx/Alva/cmd/internal/callflags"
	"github.com/QuincySx/Alva/cmd/internal/cliutil"
	"github.com/QuincySx/Alva/cmd/internal/hubcli"
	"github.com/QuincySx/Alva/platform/system/loopback"
	"github.com/QuincySx/Alva/platform/system/secretinput"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "ALVA Hub server:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, input io.Reader, output, diagnostic io.Writer) error {
	return runWith(ctx, args, input, output, diagnostic, bootstrap.Open)
}

func runWith(ctx context.Context, args []string, input io.Reader, output, diagnostic io.Writer, openApp func(context.Context, bootstrap.Config) (*bootstrap.Application, error)) (result error) {
	flags := flag.NewFlagSet("alva-hub-server", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	var startup hubcli.StartupFlags
	startup.Register(flags, "offline deterministic fixture (default without --workspace-host; with --workspace-host disables saved local engines)")
	workspace := flags.Bool("workspace-host", false, "enable workspace session invitations and explicitly saved engine routes")
	var share relay.Config
	flags.StringVar(&share.Server, "workspace-relay", "", "HTTPS origin for outbound workspace invitations")
	flags.StringVar(&share.Listen, "workspace-direct", "", "private WSS IP:port for automatic direct/relay switching")
	flags.StringVar(&share.CertFile, "workspace-cert", "", "private WSS certificate")
	flags.StringVar(&share.KeyFile, "workspace-key", "", "private WSS key")
	flags.StringVar(&share.RegistrationFile, "workspace-registration", "", "private relay registration file")
	flags.StringVar(&share.CAFile, "workspace-ca", "", "private relay CA certificate")

	listen := flags.String("listen", "127.0.0.1:0", "numeric loopback IP:port only; 0 chooses an ephemeral port")
	newToken := flags.Bool("new-token", false, "print a new 256-bit base64url token and exit without opening any application")
	secretsStdin := flags.Bool("secrets-stdin", false, "required: read strict JSON {token,api_key?} from stdin; never save or print these secrets")
	imageCapable := flags.Bool("image-capable", false, "operator declaration: exactly this configured live provider/model supports images; never inferred")
	defaultEngine := flags.String("default-engine", "", "initial engine for new sessions; requires an explicitly configured external engine, or alva")
	turnChanges := flags.Bool("turn-changes", false, "capture bounded workspace changes before each Turn for reviewed undo")
	gitExecutable := flags.String("git-executable", "", "optional explicit absolute Git executable for managed Worker worktrees")
	gitApproved := flags.Bool("git-host-approved", false, "approve the explicit Git host snapshot; provision/adopt still need independent consent")
	calls := callflags.Register(flags)
	if err := flags.Parse(args); err != nil {
		return cliutil.FlagError(err)
	}
	if err := calls.Validate(); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("positional arguments are not accepted")
	}
	if *newToken {
		if len(args) != 1 {
			return errors.New("--new-token cannot be combined with server options")
		}
		token, err := loopback.NewToken()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(output, token)
		return err
	}
	share.AutoRoute = share.Listen != "" || share.CertFile != "" || share.KeyFile != ""
	if share.AutoRoute && (share.Server == "" || share.Listen == "" || share.CertFile == "" || share.KeyFile == "") {
		return errors.New("incomplete workspace direct configuration")
	}
	if (share.Server == "") != (share.RegistrationFile == "") || share.Server == "" && share.CAFile != "" || share.Server != "" && !*workspace {
		return errors.New("workspace relay requires --workspace-host, origin and registration file")
	}
	if share.Server != "" {
		if _, err := relay.PublicAuthority(share.Server); err != nil {
			return err
		}
	}
	if startup.DataDirectory == "" || !*secretsStdin {
		return errors.New("--data-dir and --secrets-stdin are required")
	}
	defaultMode := hubcli.DefaultDemo
	if *workspace {
		defaultMode = hubcli.DefaultConnectionsOnly
	}
	mode, err := startup.ValidateMode(defaultMode)
	if err != nil {
		return err
	}
	if !mode.Live && *imageCapable {
		return errors.New("provider options require --live")
	}
	config, err := startup.BaseConfig(flags, mode)
	config.Calls = *calls
	if err != nil {
		return err
	}
	if err := cliutil.ParseLoopbackListen(*listen); err != nil {
		return err
	}
	data, err := secretinput.Read(ctx, input, 16<<10)
	if err != nil {
		return err
	}
	if !wire.ValidJSON(data) {
		return errors.New("stdin secrets must be a bounded valid JSON object")
	}
	secrets, err := parseSecrets(data)
	if err != nil {
		return err
	}
	if !mode.Live && secrets.APIKey != "" {
		return errors.New("api_key requires --live")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return errors.New("loopback listener could not be opened")
	}
	defer listener.Close()
	transportConfig := server.Config{Authority: listener.Addr().String(), Token: secrets.Token}
	if *workspace {
		transportConfig.Workspace = &share
	}
	if err = transportConfig.Validate(); err != nil {
		return err
	}
	config.DefaultEngine = *defaultEngine
	config.TurnChanges = *turnChanges
	config.ImageCapable = *imageCapable
	config.GitExecutable = *gitExecutable
	config.GitHostAccessApproved = *gitApproved
	if mode.Live {
		config.Provider.APIKey = secrets.APIKey
	}
	if *workspace {
		config.WorkspaceFeatures = true
		config.LocalEngines = !mode.Demo
	}
	application, err := openApp(ctx, config)
	if application != nil {
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result = errors.Join(result, application.Close(cleanup))
		}()
	}
	if err != nil {
		return err
	}
	transportConfig.Commands = application.RemoteCommands()
	handler, err := server.New(application.Service, transportConfig)
	if err != nil {
		return err
	}
	defer handler.Close()
	if err = application.StartBackground(ctx); err != nil {
		return err
	}
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	return cliutil.ServeHTTPGraceful(ctx, httpServer, listener, func() error {
		_, err := fmt.Fprintf(output, "ALVA Hub server http://%s (bearer authentication required; demo=%t)\n", listener.Addr(), config.Demo)
		return err
	}, func(context.Context) error { return handler.Close() })
}

type secretValues struct{ Token, APIKey string }

func parseSecrets(data []byte) (secretValues, error) {
	invalid := errors.New("stdin secrets must be an exact object with unique token and optional bounded api_key strings")
	d := json.NewDecoder(bytes.NewReader(data))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return secretValues{}, invalid
	}
	seen := map[string]bool{}
	var value secretValues
	for d.More() {
		raw, err := d.Token()
		if err != nil {
			return secretValues{}, invalid
		}
		key, ok := raw.(string)
		if !ok || seen[key] || (key != "token" && key != "api_key") {
			return secretValues{}, invalid
		}
		seen[key] = true
		raw, err = d.Token()
		text, ok := raw.(string)
		if err != nil || !ok || len(text) > 8192 {
			return secretValues{}, invalid
		}
		if key == "token" {
			value.Token = text
		} else {
			value.APIKey = text
		}
	}
	if final, err := d.Token(); err != nil || final != json.Delim('}') || !seen["token"] {
		return secretValues{}, invalid
	}
	if d.Decode(new(any)) != io.EOF {
		return secretValues{}, invalid
	}
	return value, nil
}
