package process

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/protocol/acp"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
	owned "github.com/QuincySx/Alva/platform/system/process"
)

const (
	acpMaxPendingRequests = 16
	acpMaxTotalRequests   = 256
	acpMaxWarningChars    = 512
	acpMaxReplyBytes      = 1 << 20
	acpMaxMessageBytes    = 60 << 10
	acpAuthRequiredCode   = -32000
)

// acpDialect isolates vendor-specific ACP quirks (launch args, environment
// sanitization, server identity checks, auth/rate-limit codes, failure notices,
// interactive questions, and tool field mappings) from the shared ACP runner.
// Any omitted callback falls back to standard ACP behavior.
type acpDialect struct {
	displayName  string
	idPrefix     string
	loginCommand string

	// Launch & environment
	buildArgs         func(cfg Config) []string
	composeEnv        func(a *Adapter) (env map[string]string, secrets []string, nativeStreamSecrets bool, err error)
	composeNativeEnv  func(inherited []string, overrides map[string]string, windows bool) map[string]string
	verifyNative      func(env map[string]string, profile string, windows bool) error
	composePrivateEnv func(home string, overrides map[string]string, windows bool) (map[string]string, error)

	// Capabilities
	linksFileMentions   bool
	supportsModelSwitch bool
	modelConfigID       string
	effortConfigID      string
	mapEffort           func(string) (string, error)

	// Handshake & session lifecycle
	validateServer func(init acp.InitializeResponse) error
	resumeError    func() string

	// Error & text-notice classification
	isAuthError      func(err error) bool
	classifyRPCError func(err error) (engine.FailureKind, string)
	ignoreTextChunk  func(text string) bool
	classifyNotice   func(text string) (engine.FailureKind, string)

	// Interactions & tool display
	isQuestionRequest func(req acp.PermissionRequest) bool
	securityWarning   func(options []acp.PermissionOption) string
	toolName          func(tool acp.ToolCallUpdate) string
	normalizeRawInput func(raw json.RawMessage) json.RawMessage
	toolDisplay       func(kind, name, title string, rawInput, rawOutput, locations json.RawMessage) *engine.ToolDisplay
}

func (d *acpDialect) label() string {
	if d.displayName != "" {
		return d.displayName
	}
	return "ACP Agent"
}

func (d *acpDialect) prefix() string {
	if d.idPrefix != "" {
		return d.idPrefix
	}
	return "acp"
}

func (d *acpDialect) loginHint() string {
	if d.loginCommand != "" {
		return fmt.Sprintf("请在终端运行 %s 重新登录。", d.loginCommand)
	}
	return "请重新登录。"
}

func (d *acpDialect) checkAuthError(err error) bool {
	if d.isAuthError != nil && d.isAuthError(err) {
		return true
	}
	var rpcErr *acp.RPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == acpAuthRequiredCode
}

type acpPendingPermission struct {
	reply chan engine.PermissionDecision
}

type acpPendingQuestion struct {
	question engine.UserInputRequest
	options  map[string]string // option label -> ACP optionId
	reply    chan acpQuestionAnswer
}

type acpQuestionAnswer struct {
	response engine.UserInputResponse
	skipped  bool
}

type acpRun struct {
	dialect    *acpDialect
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	cleanupErr error

	runID      string
	journalURI string
	journal    *journal
	secrets    []string

	emitMu sync.Mutex
	emit   func(engine.Event) error

	mu            sync.Mutex
	sessionID     string
	closed        bool
	requestSeq    int
	totalRequests int
	permissions   map[string]*acpPendingPermission
	questions     map[string]*acpPendingQuestion

	// Stream and dialect state (owned by the single update-drain goroutine).
	stream            nativeStream
	tools             map[string]string
	displays          map[string]*engine.ToolDisplay
	reply             strings.Builder
	replyOverflow     bool
	streamedAny       bool
	noticeFailureKind engine.FailureKind
	noticeFailureText string
}

func (r *acpRun) reference() *engine.Reference {
	r.mu.Lock()
	session := r.sessionID
	r.mu.Unlock()
	return &engine.Reference{SessionID: session, URI: r.journalURI}
}

func (r *acpRun) publish(event engine.Event) error {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	return r.emit(event)
}

func (a *Adapter) acpDialect() *acpDialect {
	if a.config.Transport != "acp" {
		return nil
	}
	return processDrivers[a.config.Vendor].acp
}

func (a *Adapter) acpRun(session string) *acpRun {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.acpRuns[session]
}

func (a *Adapter) executeACP(parent context.Context, request engine.Request, sink func(engine.Event) error) error {
	dialect := a.acpDialect()
	if dialect == nil {
		return fmt.Errorf("%w: ACP dialect not registered for %s", engine.ErrUnsupported, a.config.Vendor)
	}
	if err := a.validateRunOwner(parent, request); err != nil {
		return err
	}
	if err := request.Generation.Validate(); err != nil {
		return err
	}
	if request.Generation.HasSampling() || (request.Generation.ReasoningEffort != "" && dialect.effortConfigID == "") || request.SystemPrompt != "" || request.MaxTurns != 0 || request.WaitRevision != 0 || len(request.InputSkills) != 0 || (!dialect.linksFileMentions && len(request.InputFiles) != 0) || (request.Model != "" && request.Model != "engine-default" && !dialect.supportsModelSwitch && dialect.modelConfigID == "") {
		return fmt.Errorf("%w: %s ACP generation, system, turn-limit, file, skill or durable-wait overrides are not configured", engine.ErrUnsupported, dialect.label())
	}
	effortValue := request.Generation.ReasoningEffort
	if effortValue != "" && dialect.mapEffort != nil {
		mapped, err := dialect.mapEffort(effortValue)
		if err != nil {
			return err
		}
		effortValue = mapped
	}
	if len(request.InputFiles) > 0 {
		if err := engine.ValidateInputFiles(request.InputFiles); err != nil {
			return err
		}
		if err := verifyCapturedInputFiles(parent, request.InputFiles); err != nil {
			return err
		}
	}
	if !validRunInput(request, sink) || !utf8.ValidString(request.Prompt) || strings.ContainsRune(request.Prompt, '\x00') {
		return errors.New("bounded UTF-8 prompt, absolute cwd and event sink required")
	}
	if request.ResumeSession != "" && !nativeID.MatchString(request.ResumeSession) {
		return errors.New("invalid native resume identity")
	}
	windows := runtime.GOOS == "windows"
	var env map[string]string
	var secrets []string
	var nativeStreamSecrets bool
	var err error
	if dialect.composeEnv != nil {
		env, secrets, nativeStreamSecrets, err = dialect.composeEnv(a)
		if err != nil {
			return err
		}
	} else if a.config.NativeProfile {
		compose := dialect.composeNativeEnv
		if compose == nil {
			compose = composeDefaultNativeACPEnvironment
		}
		env = compose(a.nativeEnvironment(), a.config.Env, windows)
		if dialect.verifyNative != nil {
			if err = dialect.verifyNative(env, a.config.CLIConfigDirectory, windows); err != nil {
				return err
			}
		}
		secrets = nativeEnvironmentSecrets(env, a.config.Env)
		nativeStreamSecrets = len(secrets) != 0
	} else {
		var home string
		home, err = private.EnsureDir(filepath.Join(a.config.StateDirectory, "home"))
		if err != nil {
			return err
		}
		compose := dialect.composePrivateEnv
		if compose == nil {
			compose = composeDefaultPrivateACPEnvironment
		}
		env, err = compose(home, a.config.Env, windows)
		if err != nil {
			return err
		}
		if dialect.composePrivateEnv == nil && a.config.CLIConfigDirectory != "" {
			if key := processDrivers[a.config.Vendor].profileEnv; key != "" {
				env[key] = a.config.CLIConfigDirectory
			}
		}
		secrets = redaction.EnvironmentSecrets(a.config.Env)
	}
	connSecrets, err := a.applyConnectionOverlay(parent, request, env)
	if err != nil {
		return err
	}
	if len(connSecrets) != 0 {
		secrets = append(secrets, connSecrets...)
		nativeStreamSecrets = true
	}
	if _, err = codexStreamKeep(secrets); err != nil {
		return err
	}
	if _, err = redaction.RedactJSON(json.RawMessage(`null`), secrets...); err != nil {
		return fmt.Errorf("%s environment credential redaction exceeds its bounded policy", dialect.label())
	}
	if err = a.admitRun(parent, &request, "external engine"); err != nil {
		return err
	}
	defer a.wg.Done()

	var identity [16]byte
	if _, err = rand.Read(identity[:]); err != nil {
		return err
	}
	runID := "engine-" + hex.EncodeToString(identity[:])
	j, err := a.openRunJournal(runID)
	if err != nil {
		return err
	}
	defer j.file.Close()
	j.secrets = secrets
	if nativeStreamSecrets {
		j.nativeStreamSecrets = true
	}

	ctx, cancel := a.runContext(parent)
	defer cancel()

	contract := engine.StreamContract{}
	emit := func(event engine.Event) error {
		if err := contract.Accept(event); err != nil {
			return err
		}
		return sink(event)
	}
	run := &acpRun{
		dialect:     dialect,
		ctx:         ctx,
		cancel:      cancel,
		done:        make(chan struct{}),
		runID:       runID,
		journalURI:  "engine-journal://" + runID,
		journal:     j,
		secrets:     secrets,
		emit:        emit,
		sessionID:   request.ResumeSession,
		permissions: make(map[string]*acpPendingPermission),
		questions:   make(map[string]*acpPendingQuestion),
		tools:       make(map[string]string),
		displays:    make(map[string]*engine.ToolDisplay),
	}
	defer close(run.done)
	defer run.stream.clearStreams()

	if err = ctx.Err(); err != nil {
		return err
	}

	var args []string
	if dialect.buildArgs != nil {
		args = dialect.buildArgs(a.config)
	} else {
		args = append(append([]string(nil), a.config.PrefixArgs...), "--acp")
	}

	observer := acp.ObserverFunc(func(_ context.Context, event acp.IOEvent) error {
		switch event.Direction {
		case "stderr":
			if event.Stage == "received_truncated" || event.Stage == "received_prefix_limit" {
				return j.write("stderr", "[stderr line exceeded 1 MiB; body omitted]")
			}
			if event.Stage == "received" || event.Stage == "received_partial" {
				return j.write("stderr", string(event.Data), event.Stage == "received")
			}
		case "stdin":
			if event.Stage == "write_attempt" {
				return j.write("stdin", string(event.Data))
			}
		case "stdout":
			if event.Stage == "received" {
				return j.write("stdout", string(event.Data))
			}
			if event.Stage == "received_prefix_limit" || event.Stage == "received_incomplete" {
				return j.write("stdout", "[stdout frame incomplete or exceeded limit; body omitted]")
			}
		}
		return nil
	})

	handler := acp.PermissionFunc(func(hctx context.Context, req acp.PermissionRequest) (acp.PermissionOutcome, error) {
		return run.handlePermissionRequest(hctx, req)
	})

	client, err := acp.Open(ctx, acp.Config{
		ID:              runID,
		Process:         owned.Config{Command: a.config.Command, Args: args, Cwd: request.Workspace, Env: env},
		ClientInfo:      acp.Implementation{Name: "alva", Version: "1.0.0"},
		ConnectTimeout:  15 * time.Second,
		RequestTimeout:  a.config.Timeout,
		CancelTimeout:   5 * time.Second,
		ObserverTimeout: 5 * time.Second,
		MaxFrameBytes:   4 << 20,
	}, handler, observer)
	if err != nil {
		failureKind := engine.FailureStartup
		text := dialect.label() + " 没能启动"
		if ctx.Err() != nil && pureCancellation(err) {
			var outcome engine.Outcome
			outcome, failureKind, text = a.endedRun(parent, ctx, err, 0, false, false)
			_ = run.publish(engine.Event{Kind: engine.Error, Text: text, Failure: failureKind, Reference: run.reference()})
			return run.publish(engine.Event{Kind: engine.Completed, Outcome: outcome, Reference: run.reference()})
		}
		if emitErr := run.publish(engine.Event{Kind: engine.Error, Text: text, Failure: failureKind, Reference: run.reference()}); emitErr != nil {
			return emitErr
		}
		return run.publish(engine.Event{Kind: engine.Completed, Outcome: engine.Failed, Reference: run.reference()})
	}

	closeClient := func() error {
		closeCtx, stop := context.WithTimeout(context.Background(), runCloseTimeout)
		defer stop()
		closeErr := client.Close(closeCtx)
		run.cleanupErr = closeErr
		if !client.CleanupComplete() {
			a.mu.Lock()
			a.acpCleanup[client] = closeErr
			a.mu.Unlock()
		}
		return closeErr
	}

	var runErr error
	var startupFailureText string
	var rpcFailureKind engine.FailureKind
	var rpcFailureText string
	var boundSession string

	defer func() {
		if boundSession != "" {
			a.mu.Lock()
			if a.acpRuns[boundSession] == run {
				delete(a.acpRuns, boundSession)
			}
			a.mu.Unlock()
		}
	}()

	init := client.Initialize()
	if dialect.validateServer != nil {
		if err = dialect.validateServer(init); err != nil {
			startupFailureText = err.Error()
			runErr = err
		}
	}

	var session *acp.Session
	if runErr == nil {
		if request.ResumeSession != "" {
			if !init.AgentCapabilities.HasSessionCapability("resume") {
				if dialect.resumeError != nil {
					startupFailureText = dialect.resumeError()
				} else {
					startupFailureText = fmt.Sprintf("%s 不支持 session/resume，无法无重复地恢复会话。", dialect.label())
				}
				runErr = errors.New(startupFailureText)
			} else {
				session, err = client.ResumeSession(ctx, request.ResumeSession, request.Workspace)
			}
		} else {
			session, err = client.NewSession(ctx, request.Workspace)
		}
		if runErr == nil && err != nil {
			if dialect.checkAuthError(err) {
				rpcFailureKind = engine.FailureAuth
				rpcFailureText = fmt.Sprintf("%s 尚未登录或登录已失效，%s", dialect.label(), dialect.loginHint())
			} else if dialect.classifyRPCError != nil {
				if kind, msg := dialect.classifyRPCError(err); kind != "" {
					rpcFailureKind, rpcFailureText = kind, msg
				}
			}
			runErr = err
		}
	}

	if runErr == nil {
		if err = a.bindNative(ctx, request, session.ID()); err != nil {
			runErr = err
		} else {
			a.mu.Lock()
			if _, exists := a.acpRuns[session.ID()]; exists {
				a.mu.Unlock()
				runErr = errors.New("external native session already running")
			} else {
				a.acpRuns[session.ID()] = run
				boundSession = session.ID()
				a.mu.Unlock()
				run.mu.Lock()
				run.sessionID = session.ID()
				run.mu.Unlock()
				runErr = run.publish(engine.Event{Kind: engine.SessionStarted, SessionID: session.ID(), Reference: run.reference()})
			}
		}
	}

	if runErr == nil && request.Model != "" && request.Model != "engine-default" {
		if dialect.modelConfigID != "" {
			if err = session.SetConfigOption(ctx, dialect.modelConfigID, request.Model); err != nil {
				runErr = err
			}
		} else if dialect.supportsModelSwitch {
			if err = session.SetModel(ctx, request.Model); err != nil {
				runErr = err
			}
		}
	}
	if runErr == nil && effortValue != "" && dialect.effortConfigID != "" {
		if err = session.SetConfigOption(ctx, dialect.effortConfigID, effortValue); err != nil {
			runErr = err
		}
	}

	if runErr == nil {
		blocks := buildACPPromptBlocks(request.Prompt, request.InputFiles, dialect.linksFileMentions)
		type promptResult struct {
			resp acp.PromptResponse
			err  error
		}
		promptCh := make(chan promptResult, 1)
		go func() {
			resp, pErr := session.Prompt(ctx, blocks)
			promptCh <- promptResult{resp: resp, err: pErr}
		}()

		drainCtx, stopDrain := context.WithCancel(ctx)
		updateDone := make(chan error, 1)
		go func() {
			for {
				update, uErr := session.NextUpdate(drainCtx)
				if uErr != nil {
					if errors.Is(uErr, context.Canceled) && drainCtx.Err() != nil {
						updateDone <- nil
						return
					}
					updateDone <- uErr
					return
				}
				if hErr := run.handleUpdate(update); hErr != nil {
					cancel()
					updateDone <- hErr
					return
				}
			}
		}()

		res := <-promptCh
		stopDrain()
		uErr := <-updateDone
		if uErr != nil && !errors.Is(uErr, acp.ErrClosed) && ctx.Err() == nil {
			runErr = errors.Join(runErr, uErr)
		}
		// Drain any final updates buffered before Prompt returned.
		if runErr == nil {
			canceledCtx, c := context.WithCancel(context.Background())
			c()
			for {
				update, dErr := session.NextUpdate(canceledCtx)
				if dErr != nil {
					break
				}
				if hErr := run.handleUpdate(update); hErr != nil {
					runErr = errors.Join(runErr, hErr)
					break
				}
			}
		}
		if res.err != nil {
			if dialect.checkAuthError(res.err) {
				rpcFailureKind = engine.FailureAuth
				rpcFailureText = fmt.Sprintf("%s 认证失效，%s", dialect.label(), dialect.loginHint())
			} else if dialect.classifyRPCError != nil {
				if kind, msg := dialect.classifyRPCError(res.err); kind != "" {
					rpcFailureKind, rpcFailureText = kind, msg
				}
			}
			runErr = errors.Join(runErr, res.err)
		} else if res.resp.StopReason == "cancelled" && ctx.Err() == nil {
			runErr = errors.Join(runErr, fmt.Errorf("%s cancelled the turn", dialect.label()))
		} else if res.resp.StopReason == "refusal" {
			runErr = errors.Join(runErr, fmt.Errorf("%s refused the turn", dialect.label()))
		}
	}

	if err = run.flushReply(); err != nil {
		runErr = errors.Join(runErr, err)
	}
	if err = run.abandonPending(); err != nil {
		runErr = errors.Join(runErr, err)
	}

	closeErr := closeClient()
	if !client.CleanupComplete() {
		return errors.Join(runErr, closeErr, errors.New("external process physical cleanup remains incomplete"))
	}
	if closeErr != nil && ctx.Err() == nil && !errors.Is(closeErr, acp.ErrClosed) {
		// Ignore normal process termination errors only if the run itself succeeded cleanly.
		if runErr != nil {
			runErr = errors.Join(runErr, closeErr)
		}
	}
	runErr = j.flush(runErr, dialect.label())
	if ctx.Err() != nil {
		runErr = errors.Join(runErr, ctx.Err())
	}
	if run.noticeFailureKind != "" && runErr == nil {
		runErr = errors.New(run.noticeFailureText)
	}

	if err = run.closeOpenTools(); err != nil {
		return errors.Join(runErr, err)
	}

	outcome := engine.Succeeded
	if runErr != nil {
		code, exited := client.ExitCode()
		var kind engine.FailureKind
		var text string
		switch {
		case startupFailureText != "":
			outcome, kind, text = engine.Failed, engine.FailureStartup, startupFailureText
		case rpcFailureKind != "" && ctx.Err() == nil:
			outcome, kind, text = engine.Failed, rpcFailureKind, rpcFailureText
		case run.noticeFailureKind != "" && ctx.Err() == nil:
			outcome, kind, text = engine.Failed, run.noticeFailureKind, run.noticeFailureText
		default:
			outcome, kind, text = a.endedRun(parent, ctx, runErr, code, exited, run.noticeFailureKind != "")
		}
		if err = run.publish(engine.Event{Kind: engine.Error, Text: text, Failure: kind, Reference: run.reference()}); err != nil {
			return errors.Join(runErr, err)
		}
	}
	return run.publish(engine.Event{Kind: engine.Completed, SessionID: boundSession, Outcome: outcome, Reference: run.reference()})
}

func buildACPPromptBlocks(prompt string, files []engine.InputFile, linkFiles bool) []acp.ContentBlock {
	blocks := make([]acp.ContentBlock, 0, 1+len(files))
	blocks = append(blocks, acp.Text(prompt))
	if !linkFiles {
		return blocks
	}
	for _, f := range files {
		path := filepath.ToSlash(f.Path)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		size := f.Bytes
		blocks = append(blocks, acp.ContentBlock{
			Type:     "resource_link",
			URI:      (&url.URL{Scheme: "file", Path: path}).String(),
			Name:     f.Name,
			MimeType: f.MediaType,
			Size:     &size,
		})
	}
	return blocks
}

func (r *acpRun) handleUpdate(update acp.Update) error {
	switch update.Kind {
	case "agent_message_chunk":
		if update.Content == nil || update.Content.Type != "text" || update.Content.Text == nil {
			return nil
		}
		text := *update.Content.Text
		if text == "" {
			return nil
		}
		if r.dialect.ignoreTextChunk != nil && r.dialect.ignoreTextChunk(text) {
			return nil
		}
		if r.dialect.classifyNotice != nil {
			if kind, msg := r.dialect.classifyNotice(text); kind != "" {
				r.noticeFailureKind, r.noticeFailureText = kind, msg
				return nil
			}
		}
		if r.reply.Len()+len(text) <= acpMaxReplyBytes {
			r.reply.WriteString(text)
		} else {
			r.replyOverflow = true
		}
		// Check combined text too in case a failure notice arrived split across chunks.
		if !r.streamedAny && r.dialect.classifyNotice != nil {
			if kind, msg := r.dialect.classifyNotice(r.reply.String()); kind != "" {
				r.noticeFailureKind, r.noticeFailureText = kind, msg
				return nil
			}
		}
		r.journal.mu.Lock()
		private := r.journal.privateOutput
		r.journal.mu.Unlock()
		if private {
			return nil
		}
		clean, err := r.stream.filterDelta(engine.Event{Kind: engine.MessageDelta, ID: "reply", Text: text}, r.secrets)
		if err != nil {
			return err
		}
		if clean == "" {
			return nil
		}
		r.streamedAny = true
		msgID := r.runID + ":reply"
		if update.MessageID != nil && *update.MessageID != "" {
			msgID = *update.MessageID
		}
		return r.publish(engine.Event{Kind: engine.MessageDelta, SessionID: r.currentSession(), ID: msgID, Text: clean, Reference: r.reference()})

	case "agent_thought_chunk":
		if update.Content == nil || update.Content.Type != "text" || update.Content.Text == nil || *update.Content.Text == "" {
			return nil
		}
		r.journal.mu.Lock()
		private := r.journal.privateOutput
		r.journal.mu.Unlock()
		if private {
			return nil
		}
		clean, err := r.stream.filterDelta(engine.Event{Kind: engine.ReasoningDelta, ID: "thought", Text: *update.Content.Text}, r.secrets)
		if err != nil {
			return err
		}
		if clean == "" {
			return nil
		}
		thoughtID := r.runID + ":thought"
		if update.MessageID != nil && *update.MessageID != "" {
			thoughtID = *update.MessageID
		}
		return r.publish(engine.Event{Kind: engine.ReasoningDelta, SessionID: r.currentSession(), ID: thoughtID, Text: clean, Reference: r.reference()})

	case "tool_call", "tool_call_update":
		if update.Tool == nil {
			return nil
		}
		return r.handleToolUpdate(*update.Tool)

	case "available_commands_update", "usage_update", "plan", "current_mode_update", "config_option_update":
		// Withhold host-global slash commands (e.g. /logout) and stale pre-compaction
		// usage totals until explicitly modeled by dialect capabilities.
		return nil
	}
	return nil
}

func (r *acpRun) currentSession() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessionID
}

func (r *acpRun) resolveTool(tool acp.ToolCallUpdate) (kind, name string, normInput json.RawMessage, display *engine.ToolDisplay) {
	kind = derefStr(tool.Kind)
	if r.dialect.toolName != nil {
		name = r.dialect.toolName(tool)
	} else {
		name = acpDefaultToolName(tool)
	}
	if r.dialect.normalizeRawInput != nil {
		normInput = r.dialect.normalizeRawInput(tool.RawInput)
	} else {
		normInput = acpDefaultNormalizeRawInput(tool.RawInput)
	}
	if r.dialect.toolDisplay != nil {
		display = r.dialect.toolDisplay(kind, name, derefStr(tool.Title), tool.RawInput, tool.RawOutput, tool.Locations)
	} else {
		display = acpDefaultToolDisplay(kind, name, derefStr(tool.Title), tool.RawInput, tool.RawOutput, tool.Locations)
	}
	return kind, name, normInput, finishDisplay(display, r.secrets)
}

func (r *acpRun) handleToolUpdate(tool acp.ToolCallUpdate) error {
	id := tool.ToolCallID
	kind, name, normInput, finishedDisplay := r.resolveTool(tool)

	_, open := r.tools[id]
	status := derefStr(tool.Status)
	isTerminal := status == "completed" || status == "failed"

	if !open {
		r.tools[id] = name
		r.displays[id] = finishedDisplay
		if err := r.publish(engine.Event{
			Kind:      engine.ToolStart,
			SessionID: r.currentSession(),
			ID:        id,
			Name:      name,
			Input:     redactToolInput(normInput, r.secrets),
			Effect:    acpEffect(kind),
			Display:   engine.CloneToolDisplay(finishedDisplay),
			Reference: r.reference(),
		}); err != nil {
			return err
		}
	} else if finishedDisplay != nil && finishedDisplay.Kind != engine.ToolOther {
		r.displays[id] = mergeACPDisplay(r.displays[id], finishedDisplay)
	}

	if isTerminal {
		endName := r.tools[id]
		endDisplay := r.displays[id]
		if endDisplay == nil {
			endDisplay = finishedDisplay
		}
		delete(r.tools, id)
		delete(r.displays, id)
		return r.publish(engine.Event{
			Kind:      engine.ToolEnd,
			SessionID: r.currentSession(),
			ID:        id,
			Name:      endName,
			IsError:   status == "failed",
			Display:   settledDisplay(endDisplay, status == "failed"),
			Reference: r.reference(),
		})
	}
	return nil
}

func (r *acpRun) flushReply() error {
	r.journal.mu.Lock()
	private := r.journal.privateOutput
	r.journal.mu.Unlock()

	if !private {
		keys := make([]codexStreamKey, 0, len(r.stream.streamTails))
		for key := range r.stream.streamTails {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].id != keys[j].id {
				return keys[i].id < keys[j].id
			}
			return keys[i].kind < keys[j].kind
		})
		for _, key := range keys {
			value := r.stream.streamTails[key]
			delete(r.stream.streamTails, key)
			r.stream.streamBytes -= len(value)
			if value == "" {
				continue
			}
			clean, err := redactCodexText(value, r.secrets)
			if err != nil {
				return err
			}
			if key.kind == engine.MessageDelta {
				r.streamedAny = true
			}
			eventID := r.runID + ":" + key.id
			if err := r.publish(engine.Event{Kind: key.kind, SessionID: r.currentSession(), ID: eventID, Text: clean, Reference: r.reference()}); err != nil {
				return err
			}
		}
		return nil
	}

	// Private/secret answer mode suppressed raw deltas; emit the complete
	// aggregate redacted as a single bounded Message (or safe chunks).
	full := r.reply.String()
	if full == "" || r.noticeFailureKind != "" {
		return nil
	}
	clean, err := redactCodexText(full, r.secrets)
	if err != nil {
		return err
	}
	if len(clean) <= acpMaxMessageBytes && !r.replyOverflow {
		return r.publish(engine.Event{Kind: engine.Message, SessionID: r.currentSession(), ID: r.runID + ":reply", Text: clean, Reference: r.reference()})
	}
	prefix := truncateUTF8(clean, acpMaxMessageBytes)
	return r.publish(engine.Event{Kind: engine.Message, SessionID: r.currentSession(), ID: r.runID + ":reply", Text: prefix, Truncated: true, Reference: r.reference()})
}

func (r *acpRun) closeOpenTools() error {
	if len(r.tools) == 0 {
		return nil
	}
	ids := make([]string, 0, len(r.tools))
	for id := range r.tools {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		name := r.tools[id]
		display := r.displays[id]
		delete(r.tools, id)
		delete(r.displays, id)
		if err := r.publish(engine.Event{
			Kind:      engine.ToolEnd,
			SessionID: r.currentSession(),
			ID:        id,
			Name:      name,
			IsError:   true,
			Text:      toolEndedText,
			Display:   engine.CloneToolDisplay(display),
			Reference: r.reference(),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *acpRun) handlePermissionRequest(hctx context.Context, req acp.PermissionRequest) (acp.PermissionOutcome, error) {
	if r.dialect.isQuestionRequest != nil && r.dialect.isQuestionRequest(req) {
		return r.handleInteractionQuestion(hctx, req)
	}
	return r.handleToolApproval(hctx, req)
}

func (r *acpRun) nextInteractionID() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.ctx.Err() != nil {
		return "", context.Canceled
	}
	if r.totalRequests >= acpMaxTotalRequests || len(r.permissions)+len(r.questions) >= acpMaxPendingRequests {
		return "", fmt.Errorf("%s interaction request limit exceeded", r.dialect.label())
	}
	r.requestSeq++
	r.totalRequests++
	return r.dialect.prefix() + ":" + strings.TrimPrefix(r.runID, "engine-") + ":" + strconv.Itoa(r.requestSeq), nil
}

func (r *acpRun) handleToolApproval(hctx context.Context, req acp.PermissionRequest) (acp.PermissionOutcome, error) {
	id, err := r.nextInteractionID()
	if err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}
	pending := &acpPendingPermission{reply: make(chan engine.PermissionDecision, 1)}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return acp.PermissionOutcome{Outcome: "cancelled"}, context.Canceled
	}
	r.permissions[id] = pending
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.permissions, id)
		r.mu.Unlock()
	}()

	kind, name, normInput, display := r.resolveTool(req.ToolCall)
	text := fmt.Sprintf("Approve this exact %s tool call before it runs. Alva grants one-shot approval only.", r.dialect.label())
	if r.dialect.securityWarning != nil {
		if warning := r.dialect.securityWarning(req.Options); warning != "" {
			if clean, rErr := redactCodexText(warning, r.secrets); rErr == nil && clean != "" {
				text = text + "\n" + truncateUTF8(clean, acpMaxWarningChars)
			}
		}
	}
	if err := r.publish(engine.Event{
		Kind:      engine.PermissionRequest,
		SessionID: r.currentSession(),
		ID:        id,
		Name:      name,
		Input:     redactToolInput(normInput, r.secrets),
		Effect:    acpEffect(kind),
		Display:   display,
		Text:      text,
		Reference: r.reference(),
	}); err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}

	select {
	case decision, ok := <-pending.reply:
		if !ok {
			return acp.PermissionOutcome{Outcome: "cancelled"}, nil
		}
		outcome := selectACPPermissionOutcome(req.Options, decision.Allow)
		allowed := decision.Allow && outcome.Outcome == "selected"
		resolution := publishedResolution(&engine.InteractionResolution{Allowed: &allowed}, "permission", r.secrets, false)
		if err := r.publish(engine.Event{Kind: engine.InteractionResolved, SessionID: r.currentSession(), ID: id, Name: "permission", Resolution: resolution, Reference: r.reference()}); err != nil {
			return acp.PermissionOutcome{Outcome: "cancelled"}, err
		}
		return outcome, nil
	case <-hctx.Done():
		return acp.PermissionOutcome{Outcome: "cancelled"}, nil
	case <-r.ctx.Done():
		return acp.PermissionOutcome{Outcome: "cancelled"}, nil
	}
}

func (r *acpRun) handleInteractionQuestion(hctx context.Context, req acp.PermissionRequest) (acp.PermissionOutcome, error) {
	id, err := r.nextInteractionID()
	if err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}
	title := strings.TrimSpace(derefStr(req.ToolCall.Title))
	if title == "" {
		title = r.dialect.label() + " 需要你选择一个选项"
	}
	if clean, rErr := redactCodexText(title, r.secrets); rErr == nil && clean != "" {
		title = clean
	}
	title = truncateUTF8(title, 4096)

	optionMap := make(map[string]string, len(req.Options))
	options := make([]engine.UserInputOption, 0, len(req.Options))
	for _, opt := range req.Options {
		label := strings.TrimSpace(opt.Name)
		if label == "" {
			label = opt.OptionID
		}
		label = truncateUTF8(label, 512)
		if _, dup := optionMap[label]; dup {
			continue
		}
		optionMap[label] = opt.OptionID
		options = append(options, engine.UserInputOption{Label: label})
		if len(options) >= 16 {
			break
		}
	}
	question := engine.UserInputRequest{
		Questions: []engine.UserInputQuestion{{
			ID:       "answer",
			Header:   r.dialect.label(),
			Question: title,
			Options:  options,
			IsOther:  false,
		}},
	}
	if err := question.Validate(); err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}

	pending := &acpPendingQuestion{question: question, options: optionMap, reply: make(chan acpQuestionAnswer, 1)}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return acp.PermissionOutcome{Outcome: "cancelled"}, context.Canceled
	}
	r.questions[id] = pending
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.questions, id)
		r.mu.Unlock()
	}()

	if err := r.publish(engine.Event{
		Kind:      engine.UserInputRequested,
		SessionID: r.currentSession(),
		ID:        id,
		Name:      "question",
		Question:  &question,
		Reference: r.reference(),
	}); err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}

	select {
	case answer, ok := <-pending.reply:
		if !ok || answer.skipped {
			if err := r.publish(engine.Event{Kind: engine.InteractionResolved, SessionID: r.currentSession(), ID: id, Name: "user_input", Reference: r.reference()}); err != nil {
				return acp.PermissionOutcome{Outcome: "cancelled"}, err
			}
			return acp.PermissionOutcome{Outcome: "cancelled"}, nil
		}
		var chosenOptionID string
		if values := answer.response.Answers["answer"]; len(values) == 1 {
			chosenOptionID = pending.options[values[0]]
		}
		if chosenOptionID == "" {
			return acp.PermissionOutcome{Outcome: "cancelled"}, nil
		}
		relayed := relayedAnswers(pending.question, answer.response)
		resolution := publishedResolution(&engine.InteractionResolution{Answers: relayed}, "user_input", r.secrets, true)
		if err := r.publish(engine.Event{Kind: engine.InteractionResolved, SessionID: r.currentSession(), ID: id, Name: "user_input", Resolution: resolution, Reference: r.reference()}); err != nil {
			return acp.PermissionOutcome{Outcome: "cancelled"}, err
		}
		return acp.PermissionOutcome{Outcome: "selected", OptionID: chosenOptionID}, nil
	case <-hctx.Done():
		return acp.PermissionOutcome{Outcome: "cancelled"}, nil
	case <-r.ctx.Done():
		return acp.PermissionOutcome{Outcome: "cancelled"}, nil
	}
}

func (r *acpRun) abandonPending() error {
	r.mu.Lock()
	r.closed = true
	permIDs := make([]string, 0, len(r.permissions))
	for id, p := range r.permissions {
		permIDs = append(permIDs, id)
		close(p.reply)
	}
	r.permissions = make(map[string]*acpPendingPermission)
	qIDs := make([]string, 0, len(r.questions))
	for id, q := range r.questions {
		qIDs = append(qIDs, id)
		close(q.reply)
	}
	r.questions = make(map[string]*acpPendingQuestion)
	r.mu.Unlock()

	sort.Strings(permIDs)
	for _, id := range permIDs {
		denied := false
		if err := r.publish(engine.Event{Kind: engine.InteractionResolved, SessionID: r.currentSession(), ID: id, Name: "permission", Resolution: &engine.InteractionResolution{Allowed: &denied}, Reference: r.reference()}); err != nil {
			return err
		}
	}
	sort.Strings(qIDs)
	for _, id := range qIDs {
		if err := r.publish(engine.Event{Kind: engine.InteractionResolved, SessionID: r.currentSession(), ID: id, Name: "user_input", Reference: r.reference()}); err != nil {
			return err
		}
	}
	return nil
}

func (a *Adapter) respondACPPermission(ctx context.Context, session, id string, decision engine.PermissionDecision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run := a.acpRun(session)
	if run == nil {
		return engine.ErrSessionNotFound
	}
	run.mu.Lock()
	pending, ok := run.permissions[id]
	if !ok || run.closed {
		run.mu.Unlock()
		return engine.ErrSessionNotFound
	}
	delete(run.permissions, id)
	run.mu.Unlock()
	pending.reply <- decision
	return nil
}

func (a *Adapter) respondACPUserInput(ctx context.Context, session, id string, response engine.UserInputResponse) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dialect := a.acpDialect()
	if dialect == nil || dialect.isQuestionRequest == nil {
		return engine.ErrUnsupported
	}
	run := a.acpRun(session)
	if run == nil {
		return engine.ErrSessionNotFound
	}
	run.mu.Lock()
	pending, ok := run.questions[id]
	if !ok || run.closed {
		run.mu.Unlock()
		return engine.ErrSessionNotFound
	}
	if err := response.ValidateFor(pending.question); err != nil {
		run.mu.Unlock()
		return err
	}
	delete(run.questions, id)
	run.mu.Unlock()
	skipped := len(response.Answers) == 0
	if !skipped {
		if values := response.Answers["answer"]; len(values) != 1 || pending.options[values[0]] == "" {
			return fmt.Errorf("%s question requires selecting one offered option", dialect.label())
		}
	}
	pending.reply <- acpQuestionAnswer{response: response, skipped: skipped}
	return nil
}

// selectACPPermissionOutcome maps an Alva decision strictly to one-shot ACP
// permission options. It never chooses allow_always so Alva never creates
// persistent vendor grants behind the user's back.
func selectACPPermissionOutcome(options []acp.PermissionOption, allow bool) acp.PermissionOutcome {
	if allow {
		for _, opt := range options {
			if opt.Kind == "allow_once" {
				return acp.PermissionOutcome{Outcome: "selected", OptionID: opt.OptionID}
			}
		}
		for _, opt := range options {
			if strings.HasPrefix(opt.Kind, "allow") && opt.Kind != "allow_always" {
				return acp.PermissionOutcome{Outcome: "selected", OptionID: opt.OptionID}
			}
		}
		return acp.PermissionOutcome{Outcome: "cancelled"}
	}
	for _, opt := range options {
		if opt.Kind == "reject_once" {
			return acp.PermissionOutcome{Outcome: "selected", OptionID: opt.OptionID}
		}
	}
	for _, opt := range options {
		if strings.HasPrefix(opt.Kind, "reject") {
			return acp.PermissionOutcome{Outcome: "selected", OptionID: opt.OptionID}
		}
	}
	return acp.PermissionOutcome{Outcome: "cancelled"}
}

func acpEffect(kind string) engine.Effect {
	switch kind {
	case "execute":
		return engine.EffectExecute
	case "edit", "delete", "move":
		return engine.EffectWrite
	case "fetch":
		return engine.EffectNetwork
	case "read", "search":
		return engine.EffectRead
	case "think":
		return engine.EffectNone
	}
	return engine.EffectUnknown
}

func acpDefaultToolName(tool acp.ToolCallUpdate) string {
	if tool.Kind != nil && *tool.Kind == "execute" {
		return "execute"
	}
	if tool.Name != nil && strings.TrimSpace(*tool.Name) != "" {
		return strings.TrimSpace(*tool.Name)
	}
	if tool.Kind != nil && strings.TrimSpace(*tool.Kind) != "" {
		return strings.TrimSpace(*tool.Kind)
	}
	if tool.Title != nil && strings.TrimSpace(*tool.Title) != "" {
		return truncateUTF8(strings.TrimSpace(*tool.Title), 128)
	}
	return "tool"
}

func acpDefaultNormalizeRawInput(raw json.RawMessage) json.RawMessage {
	fields := displayFieldsOf(raw)
	if fields == nil {
		return raw
	}
	command := fields.text("CommandLine", "command_line", "commandLine", "command")
	cwd := fields.text("Cwd", "WorkingDirectory", "working_dir", "workingDir", "cwd")
	if command == "" {
		return raw
	}
	normalized := map[string]string{"command": command}
	if cwd != "" {
		normalized["cwd"] = cwd
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return raw
	}
	return encoded
}

// acpDefaultToolDisplay maps standard ACP tool_call/tool_call_update payloads
// and common field-name variants to Alva's normalized ToolDisplay.
func acpDefaultToolDisplay(kind, name, title string, rawInput, rawOutput, locations json.RawMessage) *engine.ToolDisplay {
	input := displayFieldsOf(rawInput)
	output := displayFieldsOf(rawOutput)
	firstLocation := func() string {
		var locs []struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(locations, &locs) == nil && len(locs) > 0 {
			return locs[0].Path
		}
		return ""
	}
	path := input.text("Path", "path", "file_path", "TargetFile", "AbsolutePath", "FilePath")
	if path == "" {
		path = firstLocation()
	}
	switch kind {
	case "execute":
		cmd := input.text("CommandLine", "command_line", "commandLine", "command")
		if cmd == "" {
			cmd = title
		}
		return &engine.ToolDisplay{Kind: engine.ToolCommand, Command: cmd, ExitCode: output.integer("exitCode", "exit_code")}
	case "read":
		return &engine.ToolDisplay{Kind: engine.ToolRead, Path: path}
	case "edit", "delete", "move":
		if oldText, newText := input.text("TargetContent", "old_string", "oldText"), input.text("ReplacementContent", "new_string", "newText"); oldText != "" || newText != "" {
			return replaceDisplay(path, oldText, newText)
		}
		if content := input.text("CodeContent", "Content", "content"); content != "" {
			return writeDisplay(path, content)
		}
		display := &engine.ToolDisplay{Kind: engine.ToolEdit, Path: path}
		if path != "" {
			display.Files = 1
		}
		return display
	case "search", "fetch":
		return &engine.ToolDisplay{Kind: engine.ToolSearch, Query: input.text("Query", "query", "Pattern", "pattern", "Url", "url"), Path: input.text("SearchPath", "Path", "path")}
	}
	if name == "invoke_subagent" || name == "subagent" {
		return &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: input.text("Prompt", "prompt", "Role", "role")}
	}
	return other()
}

func mergeACPDisplay(base, update *engine.ToolDisplay) *engine.ToolDisplay {
	if base == nil {
		return engine.CloneToolDisplay(update)
	}
	if update == nil {
		return engine.CloneToolDisplay(base)
	}
	merged := engine.CloneToolDisplay(base)
	if merged.Kind == engine.ToolOther && update.Kind != engine.ToolOther {
		merged.Kind = update.Kind
	}
	if merged.Command == "" {
		merged.Command = update.Command
	}
	if merged.Path == "" {
		merged.Path = update.Path
	}
	if merged.Query == "" {
		merged.Query = update.Query
	}
	if update.ExitCode != nil {
		code := *update.ExitCode
		merged.ExitCode = &code
	}
	return merged
}

func composeDefaultNativeACPEnvironment(inherited []string, overrides map[string]string, windows bool) map[string]string {
	env := make(map[string]string, len(inherited)+len(overrides))
	for _, entry := range inherited {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		env[key] = value
	}
	for key, value := range overrides {
		if windows {
			for existing := range env {
				if strings.EqualFold(existing, key) {
					delete(env, existing)
				}
			}
		}
		env[key] = value
	}
	return env
}

func composeDefaultPrivateACPEnvironment(home string, overrides map[string]string, _ bool) (map[string]string, error) {
	env := make(map[string]string, len(overrides)+8)
	for key, value := range overrides {
		env[key] = value
	}
	env["HOME"] = home
	platformEnv, err := platformHome(home)
	if err != nil {
		return nil, err
	}
	for key, value := range platformEnv {
		env[key] = value
	}
	return env, nil
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
