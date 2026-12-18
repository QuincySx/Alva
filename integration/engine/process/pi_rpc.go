package process

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
	owned "github.com/QuincySx/Alva/platform/system/process"
)

func (a *Adapter) executePiRPC(parent context.Context, request engine.Request, sink func(engine.Event) error) error {
	if err := a.validateRunOwner(parent, request); err != nil {
		return err
	}
	if err := request.Generation.Validate(); err != nil {
		return err
	}
	if request.Generation.HasSampling() || request.SystemPrompt != "" || request.MaxTurns != 0 || request.WaitRevision != 0 || len(request.InputSkills) != 0 {
		return fmt.Errorf("%w: Pi RPC sampling/system/turn-limit/wait/Skill overrides are not configured", engine.ErrUnsupported)
	}
	if err := engine.ValidateInputFiles(request.InputFiles); err != nil {
		return err
	}
	request.InputFiles = engine.CloneInputFiles(request.InputFiles)
	if !validRunInput(request, sink) || !utf8.ValidString(request.Prompt) || strings.ContainsRune(request.Prompt, 0) {
		return errors.New("bounded UTF-8 prompt, absolute cwd and event sink required")
	}
	if request.ResumeSession != "" && !nativeID.MatchString(request.ResumeSession) {
		return errors.New("invalid native Pi resume identity")
	}
	if err := a.admitRun(parent, &request, "Pi"); err != nil {
		return err
	}
	defer a.wg.Done()
	var identity [24]byte
	if _, err := rand.Read(identity[:]); err != nil {
		return err
	}
	runID := "engine-" + hex.EncodeToString(identity[:16])
	nonce := hex.EncodeToString(identity[:])
	var sessionPath string
	var err error
	if request.ResumeSession != "" {
		sessionPath, err = a.piSession(request)
	} else {
		sessionPath, err = a.piFreshSession(runID)
	}
	if err != nil {
		return err
	}
	bridge, err := a.piBridge()
	if err != nil {
		return err
	}
	j, err := a.openRunJournal(runID)
	if err != nil {
		return err
	}
	defer j.file.Close()
	ctx, cancel := a.runContext(parent)
	defer cancel()
	home, err := private.EnsureDir(filepath.Join(a.config.StateDirectory, "home"))
	if err != nil {
		return err
	}
	env := make(map[string]string)
	for key, value := range a.config.Env {
		env[key] = value
	}
	env["HOME"], env["CODEX_HOME"], env["CLAUDE_CONFIG_DIR"], env["PI_CODING_AGENT_DIR"] = home, filepath.Join(home, "codex"), filepath.Join(home, "claude"), filepath.Join(home, "pi")
	if a.config.CLIConfigDirectory != "" {
		env["PI_CODING_AGENT_DIR"] = a.config.CLIConfigDirectory
	}
	platform, err := platformHome(home)
	if err != nil {
		return err
	}
	for key, value := range platform {
		env[key] = value
	}
	env["ALVA_PI_BRIDGE_NONCE"] = nonce
	connSecrets, err := a.applyConnectionOverlay(ctx, request, env)
	if err != nil {
		return err
	}
	secrets := append(redaction.EnvironmentSecrets(a.config.Env), connSecrets...)
	if _, err := codexStreamKeep(secrets); err != nil {
		return err
	}
	j.secrets, j.nativeStreamSecrets = secrets, len(secrets) != 0
	if err := verifyCapturedInputFiles(ctx, request.InputFiles); err != nil {
		return err
	}
	message := request.Prompt
	if len(request.InputFiles) > 0 {
		message += "\n\n" + fileInputIndex(request.InputFiles)
	}
	prompt := map[string]any{"message": message}
	if err := j.write("prepared-input", mustJSON(map[string]any{"prompt": request.Prompt, "files": request.InputFiles, "bridge": filepath.Base(bridge)})); err != nil {
		return err
	}
	args := append(append([]string(nil), a.config.PrefixArgs...), "--mode", "rpc", "--session-dir", filepath.Join(a.config.StateDirectory, "sessions"), "--session", sessionPath, "--tools", "read,bash,edit,write,grep,find,ls,ask_user", "--no-extensions", "--extension", bridge, "--no-mcp", "--no-skills", "--no-prompt-templates", "--no-themes", "--no-context-files", "--no-approve", "--offline")
	if request.Model != "" && request.Model != "engine-default" {
		args = append(args, "--model", request.Model)
	}
	if provider := piProviderArg(request.Provider); provider != "" && !strings.Contains(request.Model, "/") {
		args = append(args, "--provider", provider)
	}
	if effort := request.Generation.ReasoningEffort; effort != "" {
		args = append(args, "--thinking", piThinkingLevel(effort))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	contract := engine.StreamContract{}
	emit := func(event engine.Event) error {
		if err := contract.Accept(event); err != nil {
			return err
		}
		return sink(event)
	}
	proc, err := owned.Start(owned.Config{Command: a.config.Command, Args: args, Cwd: request.Workspace, Env: env})
	if err != nil {
		if err := emit(engine.Event{Kind: engine.Error, Text: "Pi 没能启动", Failure: engine.FailureStartup}); err != nil {
			return err
		}
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Failed})
	}
	run := &piRun{context: ctx, cancel: cancel, done: make(chan struct{}), nonce: nonce, session: request.ResumeSession, mapper: newMapper("pi", "engine-journal://"+runID), emit: emit, pending: make(map[string]piPending), admissions: make(map[string]piAdmission), seen: make(map[string]bool), resolutions: make(chan piResolution, 32)}
	run.mapper.referenceSession = request.ResumeSession
	defer close(run.done)
	defer run.clearStreams()
	defer run.closeSteering()
	run.connection = newPiConnection(proc, j)
	cleanup := runCleanup{adapter: a, proc: proc, result: &run.cleanupErr}
	defer cleanup.closeOnReturn()
	stderrDone := make(chan struct{})
	var stderrErr error
	go func() {
		defer close(stderrDone)
		err := owned.ReadLines(proc.Stderr, 1<<20, func(line owned.StreamLine) error {
			if line.Truncated {
				return errors.New("Pi stderr record exceeds 1 MiB")
			}
			return j.write("stderr", string(line.Data), line.Complete)
		})
		if err != nil {
			run.connection.fail(err)
			proc.BeginClose()
		}
		stderrErr = err
	}()
	watchDone, watchJoined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watchJoined)
		select {
		case <-ctx.Done():
			run.stopNative()
		case <-watchDone:
		}
	}()
	defer func() { close(watchDone); <-watchJoined }()
	var runErr error
	var state struct {
		SessionID    string `json:"sessionId"`
		SessionFile  string `json:"sessionFile"`
		IsStreaming  bool   `json:"isStreaming"`
		IsCompacting bool   `json:"isCompacting"`
	}
	startup, endStartup := context.WithTimeout(ctx, 10*time.Second)
	runErr = run.connection.call(startup, "get_state", nil, &state, false)
	if errors.Is(runErr, errMethodNotFound) {
		runErr = errors.Join(runErr, errTransportUnsupported)
	}
	if runErr == nil {
		ready := false
		for !ready && runErr == nil {
			select {
			case frame, ok := <-run.connection.frames:
				run.connection.releaseFrame(frame)
				if !ok {
					runErr = errors.New("Pi ended before its owned bridge became ready")
				} else if run.ready(frame) {
					ready = true
				} else {
					runErr = errors.New("Pi emitted unexpected work before its owned bridge became ready")
				}
			case <-startup.Done():
				runErr = startup.Err()
			}
		}
	}
	endStartup()
	if runErr == nil {
		if !nativeID.MatchString(state.SessionID) || state.IsStreaming || state.IsCompacting || filepath.Clean(state.SessionFile) != filepath.Clean(sessionPath) {
			runErr = errors.New("Pi RPC state changed the exact native session file or started unrequested work")
		}
	}
	if runErr == nil {
		verify := request
		verify.ResumeSession = state.SessionID
		exact, err := a.piSession(verify)
		if err != nil || exact != sessionPath {
			runErr = errors.New("Pi RPC state does not match its private native header/cwd")
		}
	}
	if runErr == nil {
		runErr = a.bindNative(ctx, request, state.SessionID)
	}
	if runErr == nil {
		run.session = state.SessionID
		a.mu.Lock()
		if _, exists := a.active[run.session]; exists {
			runErr = errors.New("Pi native session already running")
		} else {
			a.active[run.session] = &activeRun{cancel: cancel, done: run.done}
			a.piRuns[run.session] = run
		}
		a.mu.Unlock()
		if runErr == nil {
			defer func() { a.mu.Lock(); delete(a.active, run.session); delete(a.piRuns, run.session); a.mu.Unlock() }()
			events, _ := run.mapper.start(run.session)
			for _, event := range events {
				if err := run.event(event); err != nil {
					runErr = err
					break
				}
			}
		}
	}
	if runErr == nil {
		var accepted struct {
			Disposition string `json:"disposition"`
		}
		runErr = run.connection.call(ctx, "prompt", prompt, &accepted, len(request.InputFiles) != 0)
		if runErr == nil && accepted.Disposition != "started" {
			runErr = errors.New("Pi did not accept the prompt as one new native run")
		}
		if runErr == nil {
			// Pi keeps a steer sent while idle silently queued, so steering opens
			// only once this prompt is a running native run.
			run.mu.Lock()
			run.steerOpen = true
			run.mu.Unlock()
		}
	}
	if runErr == nil {
		for !run.mapper.done && run.mapper.failure == "" && runErr == nil {
			select {
			case frame, ok := <-run.connection.frames:
				run.connection.releaseFrame(frame)
				if !ok {
					runErr = errors.New("Pi RPC ended without a settled native result")
				} else {
					runErr = run.handle(frame)
				}
			case resolved := <-run.resolutions:
				runErr = run.resolve(resolved)
			case <-ctx.Done():
				runErr = ctx.Err()
			}
		}
	}
	forced := false
	// Share the existing two-second budget between the tail and natural exit.
	exitDeadline := time.Now().Add(2 * time.Second)
	if runErr == nil && run.mapper.done {
		_ = proc.Stdin.Close()
		forced, runErr = run.drainSettled(ctx, stderrDone, exitDeadline)
	}
	if ctx.Err() != nil {
		<-watchJoined
	}
	// Resolve committed replies in the owner event loop before its terminal edge.
	for runErr == nil {
		select {
		case resolved := <-run.resolutions:
			runErr = run.resolve(resolved)
		default:
			goto drained
		}
	}
drained:
	run.mu.Lock()
	unanswered := len(run.pending)
	run.stopping = true
	run.pending = make(map[string]piPending)
	run.mu.Unlock()
	if unanswered != 0 && ctx.Err() == nil {
		runErr = errors.Join(runErr, errors.New("Pi settled with unresolved native dialogs"))
	}
	if run.mapper.failure != "" && !(ctx.Err() != nil && run.mapper.piAborted) {
		runErr = errors.Join(runErr, errors.New(run.mapper.failure))
	}
	if run.mapper.pending != "" && !(ctx.Err() != nil && run.mapper.piAborted) {
		runErr = errors.Join(runErr, errors.New(run.mapper.pending))
	}
	if runErr == nil && run.mapper.done && !forced {
		natural, stop := context.WithTimeout(ctx, min(time.Second, time.Until(exitDeadline)))
		waitErr := proc.Wait(natural)
		stop()
		forced = waitErr != nil && pureCancellation(waitErr)
		if waitErr != nil && !pureCancellation(waitErr) {
			runErr = errors.Join(runErr, waitErr)
		}
	} else {
		proc.BeginClose()
	}
	cleanupErr := cleanup.closeBounded()
	if cleanup.retained {
		return errors.Join(runErr, cleanupErr, errors.New("Pi process physical cleanup remains incomplete"))
	}
	<-run.connection.readDone
	<-stderrDone
	if ctx.Err() == nil && !(forced && errors.Is(stderrErr, os.ErrClosed)) {
		runErr = errors.Join(runErr, stderrErr)
	}
	run.connection.mu.Lock()
	connectionErr := run.connection.failure
	run.connection.mu.Unlock()
	if connectionErr != nil && !errors.Is(connectionErr, io.EOF) && ctx.Err() == nil && !(forced && errors.Is(connectionErr, os.ErrClosed)) {
		runErr = errors.Join(runErr, connectionErr)
	}
	if code, available := proc.ExitCode(); ctx.Err() == nil && !forced && (!available || code != 0) {
		runErr = errors.Join(runErr, errors.New("Pi RPC process did not exit successfully"))
	}
	runErr = j.flush(runErr, "Pi native")
	if ctx.Err() != nil {
		runErr = errors.Join(runErr, ctx.Err())
	}
	for id, name := range run.mapper.tools {
		if err := run.event(engine.Event{Kind: engine.ToolEnd, ID: id, Name: name, IsError: true, Text: toolEndedText, Reference: run.reference(), Display: engine.CloneToolDisplay(run.mapper.displays[id])}); err != nil {
			return errors.Join(runErr, err)
		}
	}
	outcome := engine.Succeeded
	if runErr != nil {
		code, exited := proc.ExitCode()
		var failure engine.FailureKind
		var text string
		outcome, failure, text = a.endedRun(parent, ctx, runErr, code, exited && !forced, run.mapper.failure != "")
		if errors.Is(runErr, errTransportUnsupported) {
			failure, text = engine.FailureStartup, unsupportedTransportText("Pi rpc", "--pi-transport exec")
		}
		if err := run.event(engine.Event{Kind: engine.Error, Text: text, Failure: failure, Reference: run.reference()}); err != nil {
			return errors.Join(runErr, err)
		}
	}
	return run.event(engine.Event{Kind: engine.Completed, Outcome: outcome, Usage: &run.mapper.usage, Reference: run.reference()})
}

// Wait closes both pipes as soon as it observes the leader's exit. Drain
// them first, including any events sent after agent_settled. A long-lived RPC
// host may stay open; after terminating it, still consume the bounded queue.
func (r *piRun) drainSettled(ctx context.Context, stderrDone <-chan struct{}, deadline time.Time) (bool, error) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	frames, forced := r.connection.frames, false
	for frames != nil || stderrDone != nil {
		select {
		case frame, ok := <-frames:
			if !ok {
				frames = nil
				continue
			}
			r.connection.releaseFrame(frame)
			if err := r.handle(frame); err != nil {
				return forced, err
			}
		case <-stderrDone:
			stderrDone = nil
		case resolved := <-r.resolutions:
			if err := r.resolve(resolved); err != nil {
				return forced, err
			}
		case <-timer.C:
			forced = true
			r.connection.proc.BeginClose()
		case <-ctx.Done():
			return forced, ctx.Err()
		}
	}
	return forced, nil
}

func mustJSON(value any) string { data, _ := json.Marshal(value); return string(data) }
