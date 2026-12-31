package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/cmd/internal/callflags"
	"github.com/QuincySx/Alva/cmd/internal/cliutil"
	"github.com/QuincySx/Alva/cmd/internal/hubcli"
	"github.com/QuincySx/Alva/cmd/internal/hubtui"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/system/terminaltext"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "ALVA Hub CLI:", terminaltext.Escape(err.Error()))
		code := 1
		if errors.Is(err, context.Canceled) {
			code = 130
		}
		if errors.Is(err, context.DeadlineExceeded) {
			code = 124
		}
		os.Exit(code)
	}
}

type cli struct {
	app                *bootstrap.Application
	input              *commandInput
	output, diagnostic io.Writer
	session            string
	timeout            time.Duration
	ask                bool
	demo               bool
}

func run(ctx context.Context, args []string, input io.ReadCloser, output, diagnostic io.Writer) (result error) {
	if input == nil || output == nil || diagnostic == nil {
		return errors.New("owned input and output/diagnostic streams required")
	}
	if len(args) > 0 && args[0] == "relay" {
		return runRelay(ctx, args[1:], input, output, diagnostic)
	}
	if len(args) > 0 && args[0] == "plugin-exec" {
		return runPluginExec(ctx, args[1:], input, output, diagnostic)
	}
	if len(args) > 0 && args[0] == "miniapp" {
		return runMiniapp(ctx, args[1:], output, diagnostic)
	}
	flags := flag.NewFlagSet("alva-hub", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	var startup hubcli.StartupFlags
	startup.Register(flags, "offline deterministic fixture; refuses live saved-connection routes")
	selected := flags.String("session", "", "resume this actual durable product session; never a native ID")
	workspace := flags.String("workspace", "", "explicit workspace for a new session; resume may not retarget cwd")
	title := flags.String("title", "", "title for an explicitly created session (default: first line of the first prompt)")
	prompt := flags.String("prompt", "", "new prompt; one-shot or initial REPL turn")
	repl := flags.Bool("repl", false, "explicit multi-turn REPL; commands /session /sessions /engine /history /tui /quit")
	tui := flags.Bool("tui", false, "standalone interactive hc workbench (local or SSH; no data directory needed)")
	engineID := flags.String("engine", "", "explicit configured engine route; resume keeps its branch unless provided")
	list := flags.Bool("sessions", false, "cold list of at most64 durable product sessions; no creation/execution")
	history := flags.Bool("history", false, "cold bounded history page for --session")
	after := flags.Uint64("after", 0, "exclusive history sequence cursor")
	handoff := flags.String("handoff", "", "cold read of an exact saved handoff in --session")
	keyFD := flags.Int("api-key-fd", 0, "separate explicitly granted regular/pipe fd3..10; stdin remains REPL")
	keyFile := flags.String("api-key-file", "", "explicit existing owner-only regular API key file; portable alternative to Unix fd3")
	serverURL := flags.String("server", "", "thin HTTP client mode against a running alva-hub-server (no local DB)")
	tokenFile := flags.String("token-file", "", "explicit owner-only bearer token file for --server")
	tokenFD := flags.Int("token-fd", 0, "explicit granted regular/pipe fd3..10 carrying bearer token for --server")
	permission := flags.String("permission", "deny", "deny (default), or ask with --repl; no automatic allow/bypass")
	timeout := flags.Duration("timeout", 30*time.Minute, "per-Turn deadline1s..30m; cancellation joins actual execution")
	calls := callflags.Register(flags)
	if err := flags.Parse(args); err != nil {
		return cliutil.FlagError(err)
	}
	if err := calls.Validate(); err != nil {
		return err
	}
	if *tui {
		if flags.NArg() != 0 || flags.NFlag() != 1 {
			return errors.New("use --tui alone, or open /tui from --repl")
		}
		defer input.Close()
		return hubtui.Run(ctx, input, output)
	}
	if strings.TrimSpace(*serverURL) != "" {
		var badFlag string
		flags.Visit(func(f *flag.Flag) {
			if badFlag != "" {
				return
			}
			switch f.Name {
			case "server", "token-file", "token-fd", "sessions", "history", "after", "session", "workspace", "title", "prompt", "timeout":
			default:
				badFlag = f.Name
			}
		})
		if badFlag != "" {
			return fmt.Errorf("flag --%s cannot be used with --server", badFlag)
		}
		if flags.NArg() != 0 || *timeout < time.Second || *timeout > 30*time.Minute || (!*history && *after != 0) {
			return errors.New("invalid --server invocation; see --help")
		}
		return runRemoteClient(ctx, remoteClientOptions{
			serverURL: *serverURL,
			tokenFile: *tokenFile,
			tokenFD:   *tokenFD,
			list:      *list,
			history:   *history,
			after:     *after,
			session:   *selected,
			workspace: *workspace,
			title:     *title,
			prompt:    *prompt,
			timeout:   *timeout,
		}, output)
	}
	cold := 0
	for _, v := range []bool{*list, *history, *handoff != ""} {
		if v {
			cold++
		}
	}
	if flags.NArg() != 0 || startup.DataDirectory == "" || cold > 1 || *timeout < time.Second || *timeout > 30*time.Minute || *permission != "deny" && *permission != "ask" || *permission == "ask" && !*repl {
		return errors.New("invalid explicit Hub invocation; see --help")
	}
	mode, err := startup.ValidateMode(hubcli.DefaultConnectionsOnly)
	if err != nil {
		return err
	}
	if cold > 0 && (*repl || *prompt != "" || *workspace != "" || *engineID != "") {
		return errors.New("cold commands cannot also execute, create or switch a session")
	}
	if (*history || *handoff != "") && *selected == "" || cold == 0 && !*repl && strings.TrimSpace(*prompt) == "" {
		return errors.New("provide a prompt/--repl or an explicit cold command with required --session")
	}
	if !*history && *after != 0 {
		return errors.New("--after requires --history")
	}
	if !mode.Live && (*keyFD != 0 || *keyFile != "") {
		return errors.New("provider endpoint/model/key require explicit --live")
	}
	keySource := cliutil.APIKeySource{FD: *keyFD, File: *keyFile}
	if err := keySource.Validate(); err != nil {
		return err
	}
	if *engineID != "" && *engineID != "alva" && !startup.External.Supports(*engineID) {
		return errors.New("unknown configured engine")
	}
	config, err := startup.BaseConfig(flags, mode)
	config.Calls = *calls
	if err != nil {
		return err
	}
	if len(*prompt) > 32<<10 || !utf8.ValidString(*prompt) {
		return errors.New("prompt exceeds32KiB or is not UTF-8")
	}
	config.OfflineDemo = mode.Demo
	config.LocalEngines = mode.ConnectionsOnly && cold == 0
	config.SkipBackgroundSearchIndex = cold > 0
	if mode.Live {
		rawKey, err := keySource.Read(ctx, nil, 4096)
		if err != nil {
			return err
		}
		config.Provider.APIKey = strings.TrimSpace(rawKey)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	app, err := bootstrap.Open(ctx, config)
	if app != nil {
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result = errors.Join(result, app.Close(cleanup))
		}()
	}
	if err != nil {
		// A backend may surface its own interrupted operation while opening.
		// Keep the owner's cancellation identity without interpreting backend errors.
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		return err
	}
	c := &cli{app: app, input: newInput(input), output: output, diagnostic: diagnostic, session: *selected, timeout: *timeout, ask: *permission == "ask", demo: mode.Demo}
	defer c.input.close()
	if *engineID != "" {
		found := false
		for _, target := range app.Targets {
			found = found || target.EngineID == *engineID
		}
		if !found {
			return errors.New("selected engine requires its explicit configured executable and host approval")
		}
	}
	if *list {
		page, err := app.Service.Conversations.Page(ctx, "", hub.SessionCursor{}, 64)
		if err != nil {
			return err
		}
		return writeJSON(ctx, output, page)
	}
	if *history {
		page, err := app.Service.Conversations.History(ctx, *selected, *after, 128)
		if err != nil {
			return err
		}
		return writeJSON(ctx, output, page)
	}
	if *handoff != "" {
		value, err := app.Service.Conversations.Handoff(ctx, *selected, *handoff)
		if err != nil {
			return err
		}
		return writeJSON(ctx, output, value)
	}
	if c.session != "" {
		detail, err := app.Service.Conversations.Detail(ctx, c.session)
		if err != nil {
			return err
		}
		if *workspace != "" {
			canonical, err := filepath.EvalSymlinks(*workspace)
			if err != nil || canonical != detail.Session.Workspace {
				return errors.New("resume workspace must equal the saved cwd; cannot retarget native history")
			}
		}
		if c.demo && *engineID == "" {
			branch, err := product.ActiveBranch(detail)
			if err != nil {
				return err
			}
			if product.IsConnectionTarget(branch.Target) {
				return errors.New("demo mode refuses live saved-connection routes")
			}
		}
	} else if strings.TrimSpace(*prompt) != "" {
		created, err := createCLISession(ctx, app, product.SessionTitle(*title, *prompt), *workspace)
		if err != nil {
			return err
		}
		c.session = created.ID
	}
	if *engineID != "" && c.session != "" {
		if err := c.switchEngine(ctx, *engineID); err != nil {
			return err
		}
	}
	if c.session != "" {
		if _, err := fmt.Fprintln(diagnostic, "Hub session:", c.session); err != nil {
			return err
		}
	}
	if strings.TrimSpace(*prompt) != "" {
		if err := c.turn(ctx, *prompt); err != nil {
			return err
		}
	}
	if !*repl {
		return nil
	}
	for {
		if _, err := fmt.Fprint(diagnostic, "alva-hub> "); err != nil {
			return err
		}
		line, err := c.input.line(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if line == "/quit" || line == "/exit" || line == "/q" {
			return nil
		}
		if strings.HasPrefix(line, "/") {
			if err := c.command(ctx, line); err != nil {
				return err
			}
			continue
		}
		if c.session == "" {
			created, err := createCLISession(ctx, app, product.SessionTitle(*title, line), *workspace)
			if err != nil {
				return err
			}
			c.session = created.ID
			if *engineID != "" {
				if err := c.switchEngine(ctx, *engineID); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintln(diagnostic, "Hub session:", c.session); err != nil {
				return err
			}
		}
		if err := c.turn(ctx, line); err != nil {
			return err
		}
	}
}

func (c *cli) switchEngine(ctx context.Context, name string) error {
	for _, target := range c.app.Targets {
		if target.EngineID == name {
			_, err := c.app.Service.SwitchTarget(ctx, c.session, target, "Explicit Hub CLI engine selection")
			return err
		}
	}
	return errors.New("engine not present in the explicit configured executable/provider routes")
}
func (c *cli) command(ctx context.Context, line string) error {
	parts := strings.Fields(line)
	switch parts[0] {
	case "/help":
		if len(parts) != 1 {
			return errors.New("/help takes no arguments")
		}
		_, err := fmt.Fprintln(c.diagnostic, "/session /sessions /engine <engine-id> /history [after] /rename <title> /pin /unpin /delete <session-id> /fork <turn-id> /tui /quit; prompts execute only on explicit input")
		return err
	case "/tui":
		if len(parts) != 1 {
			return errors.New("/tui takes no arguments")
		}
		return hubtui.Run(ctx, c.input.source, c.output)
	case "/session":
		if len(parts) != 1 {
			return errors.New("/session takes no arguments")
		}
		_, err := fmt.Fprintln(c.diagnostic, "Hub session:", c.session)
		return err
	case "/sessions":
		if len(parts) != 1 {
			return errors.New("/sessions takes no arguments")
		}
		page, err := c.app.Service.Conversations.Page(ctx, "", hub.SessionCursor{}, 64)
		if err != nil {
			return err
		}
		return writeJSON(ctx, c.diagnostic, page)
	case "/rename":
		title := strings.TrimSpace(strings.TrimPrefix(line, "/rename"))
		if title == "" || c.session == "" {
			return errors.New("/rename requires a title and an existing session")
		}
		return c.app.Service.Conversations.Rename(ctx, c.session, title)
	case "/pin", "/unpin":
		if len(parts) != 1 || c.session == "" {
			return errors.New(parts[0] + " takes no arguments and needs an existing session")
		}
		return c.app.Service.Conversations.SetPinned(ctx, c.session, parts[0] == "/pin")
	case "/delete":
		// Soft delete names the session explicitly so a typo cannot hide the
		// current one; a running session is refused by the product.
		if len(parts) != 2 {
			return errors.New("/delete requires exactly one explicit session id")
		}
		if err := c.app.Service.Conversations.Delete(ctx, parts[1]); err != nil {
			return err
		}
		if parts[1] == c.session {
			c.session = ""
		}
		_, err := fmt.Fprintln(c.diagnostic, "Deleted (hidden; data kept):", parts[1])
		return err
	case "/fork":
		// Fork continues from the end of an explicit Turn in a new session; the
		// REPL stays on the current one, and the new id is printed to switch to.
		// Edit, regenerate and the queue need a second concurrent input (the
		// REPL runs one blocking Turn at a time), so they stay in the desktop
		// and HTTP entries.
		if len(parts) != 2 || c.session == "" {
			return errors.New("/fork requires exactly one explicit Turn id and an existing session")
		}
		result, err := c.app.Service.Conversations.Fork(ctx, c.session, parts[1])
		if err != nil {
			return err
		}
		notice := ""
		if result.Degraded {
			notice = " (this engine cannot fork natively: the model sees only a summary)"
		}
		_, err = fmt.Fprintln(c.diagnostic, "Forked session:", result.Session.ID+notice)
		return err
	case "/engine":
		if len(parts) != 2 || c.session == "" {
			return errors.New("/engine requires one configured engine and an existing session")
		}
		return c.switchEngine(ctx, parts[1])
	case "/history":
		if len(parts) > 2 || c.session == "" {
			return errors.New("/history requires a session and optional sequence")
		}
		var after uint64
		if len(parts) == 2 {
			value, err := strconv.ParseUint(parts[1], 10, 64)
			if err != nil || strconv.FormatUint(value, 10) != parts[1] {
				return errors.New("invalid history sequence")
			}
			after = value
		}
		page, err := c.app.Service.Conversations.History(ctx, c.session, after, 128)
		if err != nil {
			return err
		}
		return writeJSON(ctx, c.diagnostic, page)
	default:
		return errors.New("unknown Hub command; see /help")
	}
}

// createCLISession creates a session for this process and turns durable waits
// off for it. The product default (on) parks a Turn at its first human
// decision and ends the run so it can survive a restart; this CLI answers
// approvals inline in the same process and reads the final answer when the run
// ends, so a parked Waiting run would end the one-shot with no answer. Desktop
// and server sessions keep the product default.
func createCLISession(ctx context.Context, app *bootstrap.Application, title, workspace string) (hub.Session, error) {
	created, err := app.Service.Create(ctx, title, workspace)
	if err != nil {
		return created, err
	}
	if err = app.Service.EnableDurableWaits(ctx, created.ID, false); err != nil && !errors.Is(err, engine.ErrUnsupported) {
		return created, err
	}
	return created, nil
}
