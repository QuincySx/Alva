package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/QuincySx/Alva/platform/system/process"
	strictjson "github.com/QuincySx/Alva/platform/system/strictjson"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type shellTool struct {
	plugin *Plugin
	name   string
}

var ErrExecution = errors.New("owned shell command execution failed")

func (t *shellTool) Name() string { return t.name }
func (t *shellTool) Description() string {
	return map[string]string{
		"execute_shell":     "Run a shell command in the workspace (default timeout 120s, max 600s). Prefer read, write, search_files, and find_files over shell cat/sed/grep/find. Chain dependent steps with && in one call and disable interactive pagers (e.g. git --no-pager). Use run_in_background=true only for long-running servers or watchers; foreground waits for full cleanup. Large output is returned via session references.",
		"read_shell_output": "Read bounded output references and status of a background shell job owned by this session.",
		"write_shell_stdin": "Write UTF-8 stdin and/or EOF (close=true) to a running shell job owned by this session.",
		"kill_shell":        "Terminate and reap a running shell job owned by this session.",
	}[t.name]
}
func (*shellTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ExecutionMode: abi.Coordinator, ManagesOwnTimeout: true}
}
func (t *shellTool) IsReadOnly(wire.ToolCall) bool { return t.name == "read_shell_output" }
func (t *shellTool) DescribeEffect(wire.ToolCall) abi.Effect {
	kind := abi.EffectUnknown
	if t.name == "read_shell_output" {
		kind = abi.EffectRead
	}
	if policy := t.plugin.config.Sandbox; policy != nil {
		network := "network blocked"
		if policy.AllowNetwork {
			network = "network enabled"
		}
		fallback := ""
		if policy.FallbackIfUnavailable {
			fallback = "; fallback allowed if OS sandbox unavailable"
		}
		return abi.Effect{
			Kind:        kind,
			Description: "Execute or manage explicitly owned shell under OS sandbox confinement (writes restricted to workspace/writable/temp paths, configured sensitive reads denied, " + network + fallback + ")",
		}
	}
	return abi.Effect{Kind: kind, Description: "Execute or manage explicitly owned host shell; command/stdin may affect host files/network; no OS sandbox"}
}
func (t *shellTool) ParametersSchema() json.RawMessage {
	switch t.name {
	case "execute_shell":
		return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command"],"properties":{"command":{"type":"string","maxLength":49152},"timeout_ms":{"type":"integer","minimum":1,"maximum":600000},"run_in_background":{"type":"boolean"},"stdin":{"type":"string","maxLength":131072}}}`)
	case "write_shell_stdin":
		return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["job_id"],"properties":{"job_id":{"type":"string"},"stdin":{"type":"string","maxLength":131072},"close":{"type":"boolean"}}}`)
	case "read_shell_output":
		return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["job_id"],"properties":{"job_id":{"type":"string"},"after":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":8}}}`)
	default:
		return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["job_id"],"properties":{"job_id":{"type":"string"}}}`)
	}
}

type args struct {
	Command    string  `json:"command"`
	TimeoutMS  int64   `json:"timeout_ms"`
	Background bool    `json:"run_in_background"`
	Stdin      *string `json:"stdin"`
	JobID      string  `json:"job_id"`
	After      int     `json:"after"`
	Limit      int     `json:"limit"`
	Close      bool    `json:"close"`
}

var shellToolDecodeSpecs = map[string]struct {
	allowed  map[string]bool
	required []string
}{
	"execute_shell": {
		allowed:  map[string]bool{"command": true, "timeout_ms": true, "run_in_background": true, "stdin": true},
		required: []string{"command"},
	},
	"write_shell_stdin": {
		allowed:  map[string]bool{"job_id": true, "stdin": true, "close": true},
		required: []string{"job_id"},
	},
	"read_shell_output": {
		allowed:  map[string]bool{"job_id": true, "after": true, "limit": true},
		required: []string{"job_id"},
	},
	"kill_shell": {
		allowed:  map[string]bool{"job_id": true},
		required: []string{"job_id"},
	},
}

func (t *shellTool) decode(raw json.RawMessage) (args, error) {
	spec := shellToolDecodeSpecs[t.name]
	a, err := strictjson.DecodeObject[args](raw, strictjson.DecodeOptions{
		MaxBytes:   256 << 10,
		Allowed:    spec.allowed,
		Required:   spec.required,
		RejectNull: true,
	})
	if err != nil {
		return a, err
	}
	if a.Stdin != nil && (len(*a.Stdin) > 128<<10 || strings.ContainsRune(*a.Stdin, 0)) {
		return a, errors.New("bounded UTF-8 stdin without NUL required")
	}
	if t.name == "execute_shell" {
		if a.Command == "" || len(a.Command) > 48<<10 || strings.ContainsRune(a.Command, 0) {
			return a, errors.New("bounded explicit shell command required")
		}
		if a.TimeoutMS == 0 {
			a.TimeoutMS = 120000
		}
		if a.TimeoutMS < 1 || a.TimeoutMS > 600000 {
			return a, errors.New("shell timeout must be 1..600000 ms")
		}
	} else if a.JobID == "" || len(a.JobID) > 64 {
		return a, errors.New("opaque owned session job ID required")
	}
	if t.name == "read_shell_output" {
		if a.Limit == 0 {
			a.Limit = 4
		}
		if a.After < 0 || a.Limit < 1 || a.Limit > 8 {
			return a, errors.New("bounded output cursor/limit required")
		}
	}
	if t.name == "write_shell_stdin" && a.Stdin == nil && !a.Close {
		return a, errors.New("explicit stdin or EOF required")
	}
	return a, nil
}
func (t *shellTool) Execute(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	var zero wire.ToolResult
	if e.ActualTool != t || call.ID == "" || e.CallID != call.ID || call.Name != t.name {
		return zero, errors.New("shell requires its actual dispatched tool/call identity")
	}
	a, err := t.decode(call.Arguments)
	if err != nil {
		return zero, modelFailure(err)
	}
	p := t.plugin
	life, runCtx, finishCall, err := p.beginCall(e)
	if err != nil {
		return zero, err
	}
	defer finishCall()
	operation, cancel := context.WithCancel(ctx)
	defer cancel()
	stopLife, stopRun := context.AfterFunc(life, cancel), context.AfterFunc(runCtx, cancel)
	defer stopLife()
	defer stopRun()
	if life.Err() != nil || runCtx.Err() != nil {
		cancel()
	}
	ctx = operation
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	if err = p.config.Guard.Authorize(ctx, e, call, t.DescribeEffect(call)); err != nil {
		return zero, security.Recoverable(err)
	}
	if t.name == "execute_shell" {
		return t.launch(ctx, e, call, a)
	}
	if err = p.check(e); err != nil {
		return zero, err
	}
	p.mu.Lock()
	j := p.jobs[a.JobID]
	p.mu.Unlock()
	if j == nil || !p.persistent && j.runID != e.RunID {
		return zero, modelFailure(errors.New("job is not owned by this actual run/session"))
	}
	var body any
	switch t.name {
	case "read_shell_output":
		j.mu.Lock()
		if a.After > len(j.frames) {
			j.mu.Unlock()
			return zero, modelFailure(errors.New("shell output cursor exceeds high water"))
		}
		end := min(len(j.frames), a.After+a.Limit)
		frames := append([]Frame(nil), j.frames[a.After:end]...)
		total := len(j.frames)
		j.mu.Unlock()
		body = map[string]any{"status": j.snapshot(), "frames": frames, "next": end, "high_water": total, "has_more": end < total}
	case "write_shell_stdin":
		if err = p.admit(ctx, e, call); err != nil {
			return zero, err
		}
		text := ""
		if a.Stdin != nil {
			text = *a.Stdin
		}
		deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err = p.write(deadline, j, text, a.Close); err != nil {
			return zero, err
		}
		body = map[string]any{"status": j.snapshot(), "stdin_bytes": len(text), "stdin_closed": a.Close}
	case "kill_shell":
		if err = p.admit(ctx, e, call); err != nil {
			return zero, err
		}
		j.cancel()
		j.process.BeginClose()
		if err = waitJobReap(ctx, j); err != nil {
			return zero, err
		}
		j.mu.Lock()
		err = j.err
		j.mu.Unlock()
		if err != nil && !abi.OnlyCancellation(err) {
			return zero, err
		}
		body = j.snapshot()
	}
	return output(call.ID, body, false)
}
func output(id string, body any, isError bool) (wire.ToolResult, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return wire.ToolResult{}, err
	}
	if len(data) > 16<<10 {
		return wire.ToolResult{}, errors.New("shell receipt metadata exceeds 16 KiB; select fewer output frames")
	}
	return wire.ToolResult{CallID: id, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(data)}}, IsError: isError}, nil
}
func (p *Plugin) admit(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall) error {
	if err := p.check(e); err != nil {
		return err
	}
	h := sha256.Sum256([]byte(e.RunID + "\x00" + call.ID))
	id := "shell-" + hex.EncodeToString(h[:16])
	if err := p.config.Report(ctx, Activity{ID: id, Name: call.Name, SessionID: e.SessionID, RunID: e.RunID, CallID: e.CallID, Effect: abi.EffectUnknown}); err != nil {
		return err
	}
	return p.append(ctx, "operation_intent", map[string]any{"run_id": e.RunID, "call_id": call.ID, "tool": call.Name, "arguments": json.RawMessage(call.Arguments), "state": "operation_attempted", "notice": "No replay; actual process outcome is recorded separately"})
}
func (t *shellTool) launch(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall, a args) (wire.ToolResult, error) {
	var zero wire.ToolResult
	p := t.plugin
	// Deliberate Coordinator: acquire exactly the host's shared global lease,
	// then transfer ownership to the job until physical group cleanup.
	release, err := p.config.Locks.Acquire(ctx, abi.Scheduling{ExecutionMode: abi.SerialGlobal}, p.config.Cwd)
	if err != nil {
		return zero, err
	}
	transferred := false
	var releaseWorkspace func()
	defer func() {
		if !transferred {
			release()
			if releaseWorkspace != nil {
				releaseWorkspace()
			}
		}
	}()
	select {
	case p.gate <- struct{}{}:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	defer func() { <-p.gate }()
	if err = p.check(e); err != nil {
		return zero, err
	}
	p.mu.Lock()
	budget := p.started < 8 && len(p.jobs) < 64
	life := p.life
	p.mu.Unlock()
	if !budget {
		return zero, modelFailure(errors.New("shell job budget exceeds 8 per run/64 retained per session owner; explicitly stop/reset the session shell owner"))
	}
	if _, err = p.config.Guard.CheckPath(ctx, p.config.Cwd, abi.AccessWrite); err != nil {
		// The shell's own Cwd is configuration, not model input: a missing or
		// refused Cwd is a host fault the model cannot fix, so it aborts.
		return zero, err
	}
	if err = p.admit(ctx, e, call); err != nil {
		return zero, err
	}
	input, _ := json.Marshal(map[string]any{"command": a.Command, "stdin": a.Stdin, "explicit_environment": p.config.Env, "background": a.Background, "timeout_ms": a.TimeoutMS})
	inputRef, err := p.retain(ctx, "shell-input", call.ID, input)
	if err != nil {
		return zero, err
	}
	task, err := agentabi.NewTask(agentabi.TaskLocalBash, "Explicit host shell job", call.ID, "")
	if err != nil {
		return zero, err
	}
	if err = p.append(ctx, "job_intent", map[string]any{"task": task, "input": inputRef, "run_id": e.RunID, "call_id": call.ID}); err != nil {
		return zero, err
	}
	if err = p.check(e); err != nil {
		return zero, err
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	if a.Background && p.persistent && p.config.RetainWorkspace != nil {
		releaseWorkspace, err = p.config.RetainWorkspace()
		if err != nil {
			return zero, err
		}
		if releaseWorkspace == nil {
			return zero, errors.New("host workspace retention returned no owned release")
		}
	}
	jobCtx, cancel := context.WithTimeout(life, time.Duration(a.TimeoutMS)*time.Millisecond)
	proc, err := process.Start(process.Config{Command: p.config.Executable, Args: []string{"-c", a.Command}, Cwd: p.config.Cwd, Env: p.config.Env, Sandbox: p.config.Sandbox})
	if err != nil {
		cancel()
		cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer end()
		return zero, errors.Join(err, p.append(cleanup, "job_start_failed", map[string]any{"job_id": task.ID, "run_id": e.RunID, "call_id": call.ID, "started": false}))
	}
	task.Transition(agentabi.TaskRunning)
	releaseOwned := func() {
		release()
		if releaseWorkspace != nil {
			releaseWorkspace()
		}
	}
	j := &job{task: task, process: proc, cancel: cancel, done: make(chan struct{}), leaseDone: make(chan struct{}), release: releaseOwned, runID: e.RunID, callID: call.ID, background: a.Background, status: Status{Task: task, SourceNotice: jobNotice(p.config.Sandbox)}}
	p.mu.Lock()
	p.jobs[task.ID] = j
	p.started++
	p.mu.Unlock()
	transferred = true
	go j.watchLease()
	go p.runJob(jobCtx, j)
	if a.Stdin != nil || !a.Background {
		text := ""
		if a.Stdin != nil {
			text = *a.Stdin
		}
		if err = p.write(ctx, j, text, !a.Background); err != nil {
			cancel()
			proc.BeginClose()
			cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer end()
			waitErr := waitJobReap(cleanup, j)
			j.mu.Lock()
			runErr := j.err
			j.mu.Unlock()
			if ctx.Err() == nil && abi.OnlyCancellation(err) {
				err = errors.Join(ErrExecution, err)
			}
			return zero, errors.Join(err, waitErr, runErr)
		}
	}
	if a.Background {
		lifetime := "this_run_only"
		if p.persistent {
			lifetime = "this_application_native_session; normal turn completion keeps ownership; Stop/failure/timeout/application Close reaps; never restart/replay"
		}
		return output(call.ID, map[string]any{"job_id": task.ID, "status": j.snapshot(), "input": inputRef, "lifetime": lifetime}, false)
	}
	select {
	case <-j.done:
		cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer end()
		if err := waitJobReap(cleanup, j); err != nil {
			return zero, err
		}
	case <-ctx.Done():
		cancel()
		proc.BeginClose()
		cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer end()
		if err := waitJobReap(cleanup, j); err != nil {
			return zero, errors.Join(ctx.Err(), err)
		}
	}
	j.mu.Lock()
	runErr := j.err
	j.mu.Unlock()
	if runErr != nil {
		if ctx.Err() == nil && abi.OnlyCancellation(runErr) {
			runErr = errors.Join(ErrExecution, runErr)
		}
		return zero, runErr
	}
	return output(call.ID, map[string]any{"job_id": task.ID, "status": j.snapshot(), "input": inputRef, "output": "Use read_shell_output with this job_id for complete captured frame references"}, j.snapshot().Task.Status == agentabi.TaskFailed)
}

func waitJobReap(ctx context.Context, j *job) error {
	select {
	case <-j.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-j.leaseDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// modelFailure marks a failure the model can correct (bad arguments, a job it
// does not own, an exhausted job budget). Host faults never use it.
func modelFailure(err error) error { return &abi.ToolFailedError{Reason: err.Error(), Cause: err} }
