// INPUT: Explicit Antigravity ACP configuration, official integration/protocol/acp client, engine requests and owned journal
// OUTPUT: Antigravity ACP execution (session/new, session/resume, streaming updates, tool normalization, one-shot approvals, interaction_* human questions, pseudo-success notice detection and physical cleanup)
// POS: [integration / native external-engine adapter] Drives official `agy acp` with session-only no-paid-credits settings, sanitized environment and real client identity; never reads or copies credentials
package process

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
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
	agyMaxPendingRequests = 16
	agyMaxTotalRequests   = 256
	agyMaxWarningChars    = 512
	agyMaxReplyBytes      = 1 << 20
	agyMaxMessageBytes    = 60 << 10
)

var (
	agyRetryNotice = regexp.MustCompile(`^\s*\x{26a0} Model produced invalid output\.\s*$`)

	// Matches notices agy emits as regular text chunks before ending the turn
	// with stopReason="end_turn" (from stablyai/orca@d9f911ad antigravity-dialect.ts).
	agyTurnFailureNotice = regexp.MustCompile(
		`^(?:\x{26a0} (?:UNAUTHENTICATED \(code 401\)|agent executor error|failed to construct executor): [^\n]*` +
			`|API key not valid\. Please pass a valid API key\.` +
			`|Agent execution error: failed to create Gemini client: [^\n]*` +
			`|Agent connection was lost and could not be re-established: Failed to rebuild agent: [\s\S]*` +
			`|Cloud Code Assist API error \(\d{3}\):[\s\S]*)$`,
	)
	agyCloudCodeError = regexp.MustCompile(`^Cloud Code Assist API error \((\d{3})\):\s*`)
)

type agyPendingPermission struct {
	reply chan engine.PermissionDecision
}

type agyPendingQuestion struct {
	question engine.UserInputRequest
	options  map[string]string // option label -> ACP optionId
	reply    chan agyQuestionAnswer
}

type agyQuestionAnswer struct {
	response engine.UserInputResponse
	skipped  bool
}

type agyRun struct {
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
	permissions   map[string]*agyPendingPermission
	questions     map[string]*agyPendingQuestion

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

func (r *agyRun) reference() *engine.Reference {
	r.mu.Lock()
	session := r.sessionID
	r.mu.Unlock()
	return &engine.Reference{SessionID: session, URI: r.journalURI}
}

func (r *agyRun) publish(event engine.Event) error {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	return r.emit(event)
}

func (a *Adapter) agyACP() bool {
	return a.config.Vendor == "antigravity" && a.config.Transport == "acp"
}

func (a *Adapter) agyRun(session string) *agyRun {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.agyRuns[session]
}

func (a *Adapter) executeAgyACP(parent context.Context, request engine.Request, sink func(engine.Event) error) error {
	if err := a.validateRunOwner(parent, request); err != nil {
		return err
	}
	if err := request.Generation.Validate(); err != nil {
		return err
	}
	if !request.Generation.Empty() || request.SystemPrompt != "" || request.MaxTurns != 0 || request.WaitRevision != 0 || len(request.InputFiles) != 0 || len(request.InputSkills) != 0 {
		return fmt.Errorf("%w: Antigravity ACP generation, system, turn-limit, file, skill or durable-wait overrides are not configured", engine.ErrUnsupported)
	}
	if !validRunInput(request, sink) || !utf8.ValidString(request.Prompt) || strings.ContainsRune(request.Prompt, '\x00') {
		return errors.New("bounded UTF-8 prompt, absolute cwd and event sink required")
	}
	if request.ResumeSession != "" && !nativeID.MatchString(request.ResumeSession) {
		return errors.New("invalid native resume identity")
	}
	windows := runtime.GOOS == "windows"
	var env map[string]string
	var err error
	if a.config.NativeProfile {
		env = composeAgyNativeEnvironment(a.nativeEnvironment(), a.config.Env, windows)
		if err = agyNativeProfile(env, a.config.CLIConfigDirectory, windows); err != nil {
			return err
		}
	} else {
		var home string
		home, err = private.EnsureDir(filepath.Join(a.config.StateDirectory, "home"))
		if err != nil {
			return err
		}
		env, err = composeAgyPrivateEnvironment(home, a.config.Env, windows)
		if err != nil {
			return err
		}
	}
	secrets := redaction.EnvironmentSecrets(a.config.Env)
	if a.config.NativeProfile {
		secrets = nativeEnvironmentSecrets(env, a.config.Env)
	}
	if _, err = codexStreamKeep(secrets); err != nil {
		return err
	}
	if _, err = redaction.RedactJSON(json.RawMessage(`null`), secrets...); err != nil {
		return errors.New("Antigravity environment credential redaction exceeds its bounded policy")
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
	if a.config.NativeProfile && len(secrets) != 0 {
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
	run := &agyRun{
		ctx:         ctx,
		cancel:      cancel,
		done:        make(chan struct{}),
		runID:       runID,
		journalURI:  "engine-journal://" + runID,
		journal:     j,
		secrets:     secrets,
		emit:        emit,
		sessionID:   request.ResumeSession,
		permissions: make(map[string]*agyPendingPermission),
		questions:   make(map[string]*agyPendingQuestion),
		tools:       make(map[string]string),
		displays:    make(map[string]*engine.ToolDisplay),
	}
	defer close(run.done)
	defer run.stream.clearStreams()

	if err = ctx.Err(); err != nil {
		return err
	}

	args := append(append([]string(nil), a.config.PrefixArgs...), "--settings", agySessionSettings, "acp", "--disable-telemetry")
	if !a.config.NativeProfile && a.config.CLIConfigDirectory != "" {
		args = append(args, "--gemini-dir", a.config.CLIConfigDirectory)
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
		text := "Antigravity 没能启动"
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
	var authFailureText string
	var rateLimitFailureText string
	var boundSession string

	defer func() {
		if boundSession != "" {
			a.mu.Lock()
			if a.agyRuns[boundSession] == run {
				delete(a.agyRuns, boundSession)
			}
			a.mu.Unlock()
		}
	}()

	init := client.Initialize()
	if err = validateAgyServer(init); err != nil {
		startupFailureText = err.Error()
		runErr = err
	}

	var session *acp.Session
	if runErr == nil {
		if request.ResumeSession != "" {
			if !init.AgentCapabilities.HasSessionCapability("resume") {
				startupFailureText = "Antigravity CLI 不支持 session/resume，无法无重复地恢复会话。请升级 agy。"
				runErr = errors.New(startupFailureText)
			} else {
				session, err = client.ResumeSession(ctx, request.ResumeSession, request.Workspace)
			}
		} else {
			session, err = client.NewSession(ctx, request.Workspace)
		}
		if runErr == nil && err != nil {
			if isAgyAuthError(err) {
				authFailureText = "Antigravity 尚未登录或登录已失效，请在终端运行 agy 重新登录。"
			}
			runErr = err
		}
	}

	if runErr == nil {
		if err = a.bindNative(ctx, request, session.ID()); err != nil {
			runErr = err
		} else {
			a.mu.Lock()
			if _, exists := a.agyRuns[session.ID()]; exists {
				a.mu.Unlock()
				runErr = errors.New("external native session already running")
			} else {
				a.agyRuns[session.ID()] = run
				boundSession = session.ID()
				a.mu.Unlock()
				run.mu.Lock()
				run.sessionID = session.ID()
				run.mu.Unlock()
				runErr = run.publish(engine.Event{Kind: engine.SessionStarted, SessionID: session.ID(), Reference: run.reference()})
			}
		}
	}

	if runErr == nil {
		type promptResult struct {
			resp acp.PromptResponse
			err  error
		}
		promptCh := make(chan promptResult, 1)
		go func() {
			resp, pErr := session.Prompt(ctx, []acp.ContentBlock{acp.Text(request.Prompt)})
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
			if isAgyAuthError(res.err) {
				authFailureText = "Antigravity 认证失效，请在终端运行 agy 重新登录。"
			} else if msg := classifyAgyRPCFailure(res.err); msg != "" {
				if isAgyQuotaText(msg) {
					rateLimitFailureText = msg
				}
			}
			runErr = errors.Join(runErr, res.err)
		} else if res.resp.StopReason == "cancelled" && ctx.Err() == nil {
			runErr = errors.Join(runErr, errors.New("Antigravity cancelled the turn"))
		} else if res.resp.StopReason == "refusal" {
			runErr = errors.Join(runErr, errors.New("Antigravity refused the turn"))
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
	runErr = j.flush(runErr, "Antigravity")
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
		case authFailureText != "":
			outcome, kind, text = engine.Failed, engine.FailureAuth, authFailureText
		case rateLimitFailureText != "":
			outcome, kind, text = engine.Failed, engine.FailureRateLimit, rateLimitFailureText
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

func validateAgyServer(init acp.InitializeResponse) error {
	if init.AgentInfo == nil || init.AgentInfo.Name != agyServerName {
		return errors.New("未识别为官方 Antigravity ACP Server，未能启动。请确认所选可执行文件为官方 agy。Alva 不会自动降级。")
	}
	cmp, ok := compareSemver(init.AgentInfo.Version, agyMinVersion)
	if !ok || cmp < 0 {
		return fmt.Errorf("Antigravity CLI 版本过旧（当前 %s，需要 %s 及以上），未能启动。请升级 agy。Alva 不会自动降级。", init.AgentInfo.Version, agyMinVersion)
	}
	return nil
}

func (r *agyRun) handleUpdate(update acp.Update) error {
	switch update.Kind {
	case "agent_message_chunk":
		if update.Content == nil || update.Content.Type != "text" || update.Content.Text == nil {
			return nil
		}
		text := *update.Content.Text
		if text == "" {
			return nil
		}
		if agyRetryNotice.MatchString(text) {
			return nil
		}
		if kind, msg := classifyAgyFailureNotice(text); kind != "" {
			r.noticeFailureKind, r.noticeFailureText = kind, msg
			return nil
		}
		if r.reply.Len()+len(text) <= agyMaxReplyBytes {
			r.reply.WriteString(text)
		} else {
			r.replyOverflow = true
		}
		// Check combined text too in case a failure notice arrived split across chunks.
		if !r.streamedAny {
			if kind, msg := classifyAgyFailureNotice(r.reply.String()); kind != "" {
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
		// available_commands_update: withhold /logout and other host-global commands.
		// usage_update: pre-compaction totals are stale per Orca dialect; do not misreport.
		return nil
	}
	return nil
}

func (r *agyRun) currentSession() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessionID
}

func (r *agyRun) handleToolUpdate(tool acp.ToolCallUpdate) error {
	id := tool.ToolCallID
	kind := derefStr(tool.Kind)
	name := agyNormalizedToolName(tool)
	normInput := agyNormalizeRawInput(tool.RawInput)
	display := agyToolDisplay(kind, name, derefStr(tool.Title), tool.RawInput, tool.RawOutput, tool.Locations)
	finishedDisplay := finishDisplay(display, r.secrets)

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
			Effect:    agyEffect(kind),
			Display:   engine.CloneToolDisplay(finishedDisplay),
			Reference: r.reference(),
		}); err != nil {
			return err
		}
	} else if finishedDisplay != nil && finishedDisplay.Kind != engine.ToolOther {
		r.displays[id] = mergeAgyDisplay(r.displays[id], finishedDisplay)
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

func (r *agyRun) flushReply() error {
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
	if len(clean) <= agyMaxMessageBytes && !r.replyOverflow {
		return r.publish(engine.Event{Kind: engine.Message, SessionID: r.currentSession(), ID: r.runID + ":reply", Text: clean, Reference: r.reference()})
	}
	prefix := truncateUTF8(clean, agyMaxMessageBytes)
	return r.publish(engine.Event{Kind: engine.Message, SessionID: r.currentSession(), ID: r.runID + ":reply", Text: prefix, Truncated: true, Reference: r.reference()})
}

func (r *agyRun) closeOpenTools() error {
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

func (r *agyRun) handlePermissionRequest(hctx context.Context, req acp.PermissionRequest) (acp.PermissionOutcome, error) {
	if strings.HasPrefix(req.ToolCall.ToolCallID, "interaction_") {
		return r.handleInteractionQuestion(hctx, req)
	}
	return r.handleToolApproval(hctx, req)
}

func (r *agyRun) nextInteractionID() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.ctx.Err() != nil {
		return "", context.Canceled
	}
	if r.totalRequests >= agyMaxTotalRequests || len(r.permissions)+len(r.questions) >= agyMaxPendingRequests {
		return "", errors.New("Antigravity interaction request limit exceeded")
	}
	r.requestSeq++
	r.totalRequests++
	return "agy:" + strings.TrimPrefix(r.runID, "engine-") + ":" + strconv.Itoa(r.requestSeq), nil
}

func (r *agyRun) handleToolApproval(hctx context.Context, req acp.PermissionRequest) (acp.PermissionOutcome, error) {
	id, err := r.nextInteractionID()
	if err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}
	pending := &agyPendingPermission{reply: make(chan engine.PermissionDecision, 1)}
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

	kind := derefStr(req.ToolCall.Kind)
	name := agyNormalizedToolName(req.ToolCall)
	normInput := agyNormalizeRawInput(req.ToolCall.RawInput)
	display := finishDisplay(agyToolDisplay(kind, name, derefStr(req.ToolCall.Title), req.ToolCall.RawInput, req.ToolCall.RawOutput, req.ToolCall.Locations), r.secrets)
	text := "Approve this exact Antigravity tool call before it runs. Alva grants one-shot approval only."
	if warning := agySecurityWarning(req.Options); warning != "" {
		if clean, rErr := redactCodexText(warning, r.secrets); rErr == nil && clean != "" {
			text = text + "\n" + truncateUTF8(clean, agyMaxWarningChars)
		}
	}
	if err := r.publish(engine.Event{
		Kind:      engine.PermissionRequest,
		SessionID: r.currentSession(),
		ID:        id,
		Name:      name,
		Input:     redactToolInput(normInput, r.secrets),
		Effect:    agyEffect(kind),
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
		outcome := selectAgyPermissionOutcome(req.Options, decision.Allow)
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

func (r *agyRun) handleInteractionQuestion(hctx context.Context, req acp.PermissionRequest) (acp.PermissionOutcome, error) {
	id, err := r.nextInteractionID()
	if err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}
	title := strings.TrimSpace(derefStr(req.ToolCall.Title))
	if title == "" {
		title = "Antigravity 需要你选择一个选项"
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
			Header:   "Antigravity",
			Question: title,
			Options:  options,
			IsOther:  false,
		}},
	}
	if err := question.Validate(); err != nil {
		return acp.PermissionOutcome{Outcome: "cancelled"}, err
	}

	pending := &agyPendingQuestion{question: question, options: optionMap, reply: make(chan agyQuestionAnswer, 1)}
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

func (r *agyRun) abandonPending() error {
	r.mu.Lock()
	r.closed = true
	permIDs := make([]string, 0, len(r.permissions))
	for id, p := range r.permissions {
		permIDs = append(permIDs, id)
		close(p.reply)
	}
	r.permissions = make(map[string]*agyPendingPermission)
	qIDs := make([]string, 0, len(r.questions))
	for id, q := range r.questions {
		qIDs = append(qIDs, id)
		close(q.reply)
	}
	r.questions = make(map[string]*agyPendingQuestion)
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

func (a *Adapter) respondAgyPermission(ctx context.Context, session, id string, decision engine.PermissionDecision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run := a.agyRun(session)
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

func (a *Adapter) respondAgyUserInput(ctx context.Context, session, id string, response engine.UserInputResponse) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run := a.agyRun(session)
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
			return errors.New("Antigravity question requires selecting one offered option")
		}
	}
	pending.reply <- agyQuestionAnswer{response: response, skipped: skipped}
	return nil
}

// selectAgyPermissionOutcome maps an Alva decision strictly to one-shot ACP
// permission options. It never chooses allow_always so Alva never creates
// persistent vendor grants behind the user's back.
func selectAgyPermissionOutcome(options []acp.PermissionOption, allow bool) acp.PermissionOutcome {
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

func agySecurityWarning(options []acp.PermissionOption) string {
	for _, opt := range options {
		if len(opt.Meta) == 0 {
			continue
		}
		var meta map[string]json.RawMessage
		if json.Unmarshal(opt.Meta, &meta) != nil {
			continue
		}
		raw, ok := meta["agy.security.warning"]
		if !ok {
			continue
		}
		var warn struct {
			Title   string `json:"title"`
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &warn) != nil {
			continue
		}
		if text := strings.TrimSpace(warn.Message); text != "" {
			return text
		}
		if text := strings.TrimSpace(warn.Title); text != "" {
			return text
		}
	}
	return ""
}

func agyEffect(kind string) engine.Effect {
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

func agyNormalizedToolName(tool acp.ToolCallUpdate) string {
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

func agyNormalizeRawInput(raw json.RawMessage) json.RawMessage {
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

func mergeAgyDisplay(base, update *engine.ToolDisplay) *engine.ToolDisplay {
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

func isAgyAuthError(err error) bool {
	var rpcErr *acp.RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == agyAuthRequiredID {
		return true
	}
	return false
}

func classifyAgyRPCFailure(err error) string {
	var rpcErr *acp.RPCError
	if !errors.As(err, &rpcErr) {
		return ""
	}
	text := rpcErr.Message
	if len(rpcErr.Data) > 0 {
		text = string(rpcErr.Data) + "\n" + text
	}
	if match := agyCloudCodeError.FindStringSubmatchIndex(text); match != nil {
		rest := text[match[1]:]
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(rest), &body) == nil && strings.TrimSpace(body.Error.Message) != "" {
			return strings.TrimSpace(body.Error.Message)
		}
	}
	return rpcErr.Message
}

func isAgyQuotaText(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "quota exceeded") ||
		strings.Contains(lower, "exhausted your capacity") ||
		strings.Contains(lower, "resource_exhausted") ||
		strings.Contains(lower, "resource exhausted") ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "cloud code assist api error (429)") ||
		strings.Contains(lower, "usage limit")
}

func classifyAgyFailureNotice(text string) (engine.FailureKind, string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", ""
	}
	if strings.Contains(trimmed, "MODEL_PLACEHOLDER_") {
		return engine.FailureExecution, "Antigravity 返回了无效的内部占位模型，请重试或重新开启会话。"
	}
	if agyTurnFailureNotice.MatchString(trimmed) {
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "unauthenticated") || strings.Contains(lower, "code 401") || strings.Contains(lower, "api key not valid") {
			return engine.FailureAuth, "Antigravity 认证失效，请在终端运行 agy 重新登录。"
		}
		if isAgyQuotaText(trimmed) {
			return engine.FailureRateLimit, "Antigravity 额度或速率已达上限，请稍后再试。"
		}
		return engine.FailureExecution, "Antigravity 报告这一轮执行失败"
	}
	if strings.HasPrefix(trimmed, "\u26a0 ") && isAgyQuotaText(trimmed) {
		return engine.FailureRateLimit, "Antigravity 额度或速率已达上限，请稍后再试。"
	}
	return "", ""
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
