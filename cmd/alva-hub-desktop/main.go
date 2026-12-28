//go:build desktop

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/QuincySx/Alva/apps/debug"
	bootstrap "github.com/QuincySx/Alva/apps/hub/bootstrap"
	hubdesktop "github.com/QuincySx/Alva/apps/hub/desktop"
	"github.com/QuincySx/Alva/cmd/internal/callflags"
	"github.com/QuincySx/Alva/cmd/internal/cliutil"
	"github.com/QuincySx/Alva/cmd/internal/hubcli"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

// allowDemoFixture keeps the offline deterministic model out of the shipped
// desktop. Only the smoke QA build (smoke_desktop.go) and package tests turn it
// on; without it, no --live route means models come from saved Connections.
var allowDemoFixture bool

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ALVA Hub native:", err)
		os.Exit(1)
	}
}
func run() (result error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if productionDesktop && len(os.Args) == 3 && os.Args[1] == "--internal-hub" {
		defer stop()
		return hostMode(ctx, os.Args[2])
	}
	executable, err := os.Executable()
	if err != nil {
		stop()
		return err
	}
	var startup *desktopStartup
	if productionDesktop {
		var launch desktopLaunchProfile
		launch, err = loadDesktopLaunchProfile(executable, os.Args[1:])
		if err == nil {
			startup, err = prepareProfile(ctx, launch, os.Stdin, os.Stderr, true)
		}
	} else {
		startup, err = prepareDesktopFromExecutable(ctx, executable, os.Args[1:], os.Stdin, os.Stderr)
	}
	startupErr := ctx.Err()
	// Restore ordinary native event-loop signal behavior after startup instead
	// of silently consuming termination signals throughout the window lifetime.
	stop()
	if err != nil {
		// A double-clicked app has no visible stderr: explain the refusal in a
		// native alert before exiting. The start is still refused.
		if startupErr == nil && launchedAsBundle(executable, os.Args[1:]) {
			showStartupFailure(startupFailureText(err))
		}
		return err
	}
	if startup == nil {
		return nil // --help
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		result = errors.Join(result, startup.close(shutdown))
	}()
	if startupErr != nil {
		return startupErr
	}
	if startup.diagnostics != nil {
		address, err := startup.diagnostics.Start(startup.address)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "ALVA UI diagnostics:", address)
	}
	if startup.host != nil {
		return hubdesktop.RunClient(startup.host.lease.Client, startup.profileDir, startup.diagnostics, startup.share)
	}
	if err := startup.application.StartBackground(context.Background()); err != nil {
		return err
	}
	return runDesktop(startup.application.Service, startup.diagnostics, startup.share)
}

type desktopStartup struct {
	profileDir  string
	host        *hosted
	share       relay.Config
	application *bootstrap.Application
	diagnostics *debug.Server
	address     string
}

func (s *desktopStartup) close(ctx context.Context) error {
	var err error
	if s.diagnostics != nil {
		err = s.diagnostics.Close(ctx)
	}
	if s.host != nil {
		return errors.Join(err, s.host.close(ctx))
	}
	if s.application != nil {
		err = errors.Join(err, s.application.Close(ctx))
	}
	return err
}

// prepareDesktop owns startup only; it cannot open windows or start Agent work.
func prepareDesktop(ctx context.Context, args []string, input io.Reader, diagnostic io.Writer) (*desktopStartup, error) {
	return prepareDesktopProfile(ctx, desktopLaunchProfile{Arguments: args}, input, diagnostic)
}

func prepareDesktopProfile(ctx context.Context, launch desktopLaunchProfile, input io.Reader, diagnostic io.Writer) (*desktopStartup, error) {
	return prepareProfile(ctx, launch, input, diagnostic, false)
}
func prepareProfile(ctx context.Context, launch desktopLaunchProfile, input io.Reader, diagnostic io.Writer, managed bool) (*desktopStartup, error) {
	args := launch.Arguments
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	flags := flag.NewFlagSet("alva-hub-desktop", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	var share relay.Config
	flags.StringVar(&share.Server, "workspace-relay", "", "HTTPS relay origin for explicit GUI invitations")
	flags.StringVar(&share.Listen, "workspace-direct", "", "private WSS IP:port for automatic direct/relay switching")
	flags.StringVar(&share.CertFile, "workspace-cert", "", "private WSS certificate")
	flags.StringVar(&share.KeyFile, "workspace-key", "", "private WSS key")
	flags.StringVar(&share.RegistrationFile, "workspace-registration", "", "private relay registration file")
	flags.StringVar(&share.CAFile, "workspace-ca", "", "private relay CA certificate")

	var debugOptions debug.Options
	debugOptions.Bind(flags)
	directory := flags.String("data-dir", "", "explicit owner-only directory for Go product/native databases")
	var useAppData, forceLegacyRestart bool
	if productionDesktop {
		flags.BoolVar(&forceLegacyRestart, "restart-retained-hub", false, "stop an incompatible legacy Hub, interrupting its tasks and shares")
		flags.BoolVar(&useAppData, "use-app-data", false, "use the installed app's default per-user data directory; mutually exclusive with --data-dir")
	}
	live := flags.Bool("live", false, "optional extra explicit model route for development; saved Connections remain the normal source; no model calls occur before Send")
	demo := new(bool)
	if allowDemoFixture {
		// Tests and the smoke QA build only; the shipped binary has no such flag.
		demo = flags.Bool("demo", false, "local deterministic demonstration fixture (tests and smoke builds only)")
	}
	endpoint := flags.String("endpoint", "", "full OpenAI-chat-compatible URL required with --live")
	model := flags.String("model", "", "model ID required with --live")
	kind := flags.String("provider-kind", string(provider.OpenAIChatKind), "explicit protocol: openai_chat, openai_responses, anthropic or gemini")
	keyStdin := flags.Bool("api-key-stdin", false, "read optional API key from a cancellable pipe or regular file, never saved config/environment")
	imageCapable := flags.Bool("image-capable", false, "operator declares this exact live provider/model route supports image input; not inferred, not a media enable switch")
	var engines hubcli.ExternalFlags
	var defaultEngine, gitExecutable string
	var gitApproved, turnChanges bool
	if productionDesktop {
		flags.StringVar(&defaultEngine, "default-engine", "", "initial engine for new chats/tabs; requires an explicitly configured external engine, or alva")
		engines.Register(flags)
		flags.StringVar(&gitExecutable, "git-executable", "", "optional explicit absolute Git for managed Worker worktrees; no discovery or startup execution; wins over the saved settings choice")
		flags.BoolVar(&gitApproved, "git-host-approved", false, "approve this explicit Git host snapshot; each isolation/adoption still requires its own user action")
		flags.BoolVar(&turnChanges, "turn-changes", false, "capture bounded workspace bytes before each Turn and allow explicitly reviewed undo; requires Git approval for repositories; keeps savepoints on whatever settings say")
	}
	calls := callflags.Register(flags)
	if err := flags.Parse(args); err != nil {
		return nil, cliutil.FlagError(err)
	}
	if err := calls.Validate(); err != nil {
		return nil, err
	}
	if err := validateMode(*live); err != nil {
		return nil, err
	}
	share.AutoRoute = share.Listen != "" || share.CertFile != "" || share.KeyFile != ""
	if share.AutoRoute && (share.Server == "" || share.Listen == "" || share.CertFile == "" || share.KeyFile == "") {
		return nil, errors.New("incomplete workspace direct configuration")
	}
	if (share.Server == "") != (share.RegistrationFile == "") || share.Server == "" && share.CAFile != "" {
		return nil, errors.New("workspace relay requires both origin and registration file")
	}
	if share.Server != "" {
		if _, err := relay.PublicAuthority(share.Server); err != nil {
			return nil, err
		}
	}
	if flags.NArg() != 0 {
		return nil, errors.New("positional arguments are not accepted")
	}
	useDefaultAppData := productionDesktop && (useAppData || launch.Bundle && *directory == "")
	if productionDesktop && !useDefaultAppData && *directory == "" {
		return nil, errors.New("--data-dir is required unless --use-app-data is set")
	}
	if *live && *demo {
		return nil, errors.New("choose --live or --demo")
	}
	if !*live && (*endpoint != "" || *model != "" || *keyStdin || *imageCapable) {
		return nil, errors.New("provider options require --live")
	}
	if *live && (*endpoint == "" || *model == "") {
		return nil, errors.New("--live requires --endpoint and --model")
	}
	var dataDirFlag bool
	flags.Visit(func(f *flag.Flag) { dataDirFlag = dataDirFlag || f.Name == "data-dir" })
	if useAppData && dataDirFlag {
		return nil, errors.New("choose --use-app-data or --data-dir")
	}
	if !productionDesktop && dataDirFlag && *directory == "" {
		return nil, errors.New("--data-dir requires a path")
	}
	if useDefaultAppData && allowDemoFixture {
		return nil, errors.New("the demo fixture requires an isolated data directory")
	}
	external, err := engines.ExternalSnapshots(flags)
	if err != nil {
		return nil, err
	}
	if err := applyDesktopLaunchEnvironment(external, launch.ExternalEnvironment); err != nil {
		return nil, err
	}
	if err := debugOptions.Validate(*keyStdin); err != nil {
		return nil, err
	}
	startupSecrets, readErr := debugOptions.Read(ctx, input)
	if readErr != nil {
		return nil, readErr
	}
	if !*live && startupSecrets.APIKey != "" {
		return nil, errors.New("api_key requires --live")
	}
	config := provider.Config{Endpoint: *endpoint, Model: *model, APIKey: startupSecrets.APIKey}
	if *live {
		if *keyStdin {
			data, err := (cliutil.APIKeySource{Stdin: true}).Read(ctx, input, 8192)
			if err != nil {
				return nil, err
			}
			config.APIKey = strings.TrimRight(data, "\r\n")
		}
		// Validate the route without making a network request or discovering credentials.
		if _, err := provider.Build(provider.Kind(*kind), config); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if useDefaultAppData {
		dataDir, err := userDataDirectory()
		if err != nil {
			return nil, err
		}
		keepBundleDataDirectoryPrivate(dataDir)
		*directory = dataDir
	} else {
		var err error
		*directory, err = prepareDataDirectory(*directory)
		if err != nil {
			return nil, err
		}
	}
	diagnostics, err := debugOptions.New(startupSecrets, config.APIKey)
	if err != nil {
		return nil, err
	}
	// Without --live there is no startup route; the kind default must not imply one.
	var startupKind provider.Kind
	if *live {
		startupKind = provider.Kind(*kind)
	}
	if managed {
		// Transport loss is surfaced non-fatally in the desktop UI via
		// RunClient -> Client.SetLostHandler rather than quitting the app.
		h, e := startHost(ctx, hostProfile{Calls: *calls, forceLegacyRestart: forceLegacyRestart, Directory: *directory, Engine: defaultEngine, Endpoint: config.Endpoint, Model: config.Model, APIKey: config.APIKey, Kind: startupKind, External: external, Images: *imageCapable, Git: gitExecutable, GitApproved: gitApproved, Changes: turnChanges, Share: share}, nil)
		if e != nil {
			if diagnostics != nil {
				_ = diagnostics.Close(context.Background())
			}
			return nil, attributeDataDirectory(e, *directory)
		}
		return &desktopStartup{host: h, profileDir: *directory, share: share, diagnostics: diagnostics, address: debugOptions.Address}, nil
	}
	application, err := bootstrap.Open(ctx, bootstrap.Config{Calls: *calls, OpenStores: bootstrap.LocalStores, OpenMemory: bootstrap.LocalMemory, OpenBindings: bootstrap.LocalBindings, DataDirectory: *directory, Demo: !*live && allowDemoFixture, DefaultEngine: defaultEngine, ProviderKind: startupKind, Provider: config, ImageCapable: *imageCapable, External: external, GitExecutable: gitExecutable, GitHostAccessApproved: gitApproved, TurnChanges: turnChanges, LocalEngines: productionDesktop, WorkspaceFeatures: productionDesktop})
	if err != nil {
		err = attributeDataDirectory(err, *directory)
		if application != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err = errors.Join(err, application.Close(cleanup))
			cancel()
		}
		if diagnostics != nil {
			err = errors.Join(err, diagnostics.Close(context.Background()))
		}
		return nil, err
	}
	return &desktopStartup{share: share, application: application, diagnostics: diagnostics, address: debugOptions.Address}, nil
}
