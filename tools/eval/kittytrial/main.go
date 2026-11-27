// INPUT: Pinned public SWE-Atlas-QnA kitty prompt, local Magpie route and offline Docker image.
// OUTPUT: One Alva SDK trial, exact answer bytes, command receipts and a portable result.
// POS: Standalone developer validation utility. No candidate or verifier assets are copied into the image.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/platform/system/secretinput"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const (
	task             = "qa-6905333b74f22949d97ba9e3"
	revision         = "b3cdddf44414c0ccca50c6e89fe978bb4d844d26"
	repository       = "815df1e210e0a9ab4622f5c7f2d6891d7dbeddf1"
	rubrics          = "d42f512f04638bed15b57aaaf279f025a5bb61df013cf7a093324f719eede757"
	image            = "ghcr.io/scaleapi/swe-atlas-v1.1:qa-6905333b74f22949d97ba9e3-815df1e-v1.01.99@sha256:e99ced1f496ee8efa04c9d09d640108df1b21f3026da0474db8860b13ad20689"
	platform         = "linux/amd64"
	promptSHA256     = "8c100c48fdd95b3b853916f4063d17ecd87619966e74bc5c1466c024dd15549e"
	baseSystem       = "Answer the user's codebase question in the isolated, offline container. The repository is read-only. Run commands with terminal. Use only the supplied checkout and environment. Write /logs/agent/answer.txt early with what you know in the required format, then update it as you gather evidence. Prioritize completion of that file. Investigate execution and source early in the same bounded session. Use focused command outputs, clean up any temporary files and processes you start, and finish after verifying the answer file. There are at most eight minutes and 32 model responses. The first 24 responses can use terminal, unless the runner closes it early to reserve time for your final answer. Try a small live check early when relevant to the question. Watch for the runner's cleanup notice. In the finalization response with no tools, send just the complete tagged final answer. The runner will write that exact response to /logs/agent/answer.txt."
	maxModelRequests = 32
	explorationLimit = 24
	maxOutputTokens  = 12000
	maxCommandBytes  = 20000
	maxShellArgBytes = 72 << 10
	maxAnswerBytes   = 65536
)

type environment struct {
	Image              string `json:"image"`
	ImageID            string `json:"image_id"`
	Platform           string `json:"platform"`
	Network            string `json:"network"`
	RepositoryReadOnly bool   `json:"repository_read_only"`
	WorkingTreeClean   *bool  `json:"working_tree_clean,omitempty"`
}

type step struct {
	Kind          string      `json:"kind"`
	Phase         string      `json:"phase,omitempty"`
	Name          string      `json:"name,omitempty"`
	Status        string      `json:"status"`
	DurationMS    int64       `json:"duration_ms"`
	Detail        string      `json:"detail,omitempty"`
	ExitCode      *int        `json:"exit_code,omitempty"`
	RequestIndex  int         `json:"request_index,omitempty"`
	RequestSHA256 string      `json:"request_sha256,omitempty"`
	Usage         *wire.Usage `json:"usage,omitempty"`
}

type result struct {
	Version            int         `json:"version"`
	Kind               string      `json:"kind"`
	TaskID             string      `json:"task_id"`
	DatasetRevision    string      `json:"dataset_revision"`
	RepositoryCommit   string      `json:"repository_commit"`
	RubricsSHA256      string      `json:"rubrics_sha256"`
	RunID              string      `json:"run_id"`
	Model              string      `json:"model"`
	Protocol           string      `json:"protocol"`
	Status             string      `json:"status"`
	Environment        environment `json:"environment"`
	Answer             string      `json:"answer"`
	AnswerSHA256       string      `json:"answer_sha256,omitempty"`
	Trace              []step      `json:"trace"`
	GradingUnavailable string      `json:"grading_unavailable"`
	PromptSHA256       string      `json:"prompt_sha256"`
	SystemPrompt       string      `json:"system_prompt"`
	Guidance           string      `json:"guidance,omitempty"`
	ModelRequestLimit  int         `json:"model_request_limit"`
	ExplorationLimit   int         `json:"exploration_request_limit"`
	ArtifactOrigin     string      `json:"artifact_origin,omitempty"`
	RunTimeoutSeconds  int         `json:"run_timeout_seconds"`
	StartedAt          string      `json:"started_at"`
	DurationMS         int64       `json:"duration_ms"`
	RunError           string      `json:"run_error,omitempty"`
}

type recorder struct {
	file   *os.File
	result *result
}

func (r *recorder) write(item step, command, output string) error {
	r.result.Trace = append(r.result.Trace, item)
	fmt.Fprintf(os.Stderr, "%s %s %dms %s\n", item.Kind, item.Status, item.DurationMS, item.Detail)
	return json.NewEncoder(r.file).Encode(struct {
		Step    step   `json:"step"`
		Command string `json:"command,omitempty"`
		Output  string `json:"output,omitempty"`
	}{item, command, output})
}

type terminal struct {
	container string
	record    *recorder
}

func (terminal) Name() string { return "terminal" }
func (terminal) Description() string {
	return "Run a Bash command in /app in the same isolated benchmark container. Returns observed output and exit code. Commands may take up to 45 seconds. The container has no network or host paths."
}
func (terminal) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","description":"Bash commands executed in the isolated Linux container."}},"required":["command"],"additionalProperties":false}`)
}
func (terminal) Scheduling(wire.ToolCall) abi.Scheduling { return abi.Scheduling{} }
func (terminal) DescribeEffect(wire.ToolCall) abi.Effect { return abi.Effect{Kind: abi.EffectExecute} }
func (terminal) IsReadOnly(wire.ToolCall) bool           { return false }

func (t terminal) Execute(ctx context.Context, _ abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	started := time.Now()
	item := step{Kind: "tool_execution", Name: t.Name()}
	var args struct{ Command string }
	if json.Unmarshal(call.Arguments, &args) != nil {
		item.Detail = "Command arguments were not valid JSON"
	} else if len(args.Command) > maxShellArgBytes {
		item.Detail = fmt.Sprintf("Command exceeds the %d-byte limit", maxShellArgBytes)
	} else if strings.TrimSpace(args.Command) == "" || strings.ContainsRune(args.Command, 0) {
		item.Detail = "Expected a nonempty command without NUL"
	}
	if item.Detail != "" {
		item.Status = "failed"
		if err := t.record.write(item, "", ""); err != nil {
			return wire.ToolResult{}, err
		}
		return terminalResult(call.ID, item.Detail, true), nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 53*time.Second)
	defer cancel()
	output, commandErr := docker(callCtx, maxCommandBytes, "exec", t.container, "/usr/bin/timeout", "--kill-after=3s", "45s", "/bin/bash", "-c", args.Command)
	item.Status, item.DurationMS = "completed", time.Since(started).Milliseconds()
	code := 0
	if commandErr != nil {
		item.Status = "failed"
		code = -1
		var processErr *exec.ExitError
		if errors.As(commandErr, &processErr) {
			code = processErr.ExitCode()
		}
		output = fmt.Sprintf("%s\nExecution error: %v", output, commandErr)
	}
	item.ExitCode = &code
	item.Detail = fmt.Sprintf("Exit %d", code)
	if err := t.record.write(item, args.Command, output); err != nil {
		return wire.ToolResult{}, err
	}
	message := fmt.Sprintf("Exit code: %d\n%s", code, output)
	return terminalResult(call.ID, message, commandErr != nil), nil
}

func terminalResult(id, message string, isError bool) wire.ToolResult {
	return wire.ToolResult{CallID: id, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: message}}, IsError: isError}
}

type cappedOutput struct {
	remaining int
	buf       bytes.Buffer
	truncated bool
}

func (o *cappedOutput) Write(p []byte) (int, error) {
	n := min(len(p), o.remaining)
	_, _ = o.buf.Write(p[:n])
	o.remaining -= n
	o.truncated = o.truncated || n != len(p)
	return len(p), nil
}

func docker(ctx context.Context, limit int, args ...string) (string, error) {
	output := &cappedOutput{remaining: limit}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	value := output.buf.String()
	if output.truncated {
		value += "\n[output truncated at runner limit]"
	}
	return strings.ToValidUTF8(value, "�"), err
}

func digest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

func run(ctx context.Context, prompt, out string, config provider.Config, res *result) (err error) {
	hostStart, stopHostStart := context.WithTimeout(ctx, 30*time.Second)
	defer stopHostStart()
	id, err := docker(hostStart, 256, "image", "inspect", "--format", "{{.Id}} {{.Os}}/{{.Architecture}}", image)
	if err != nil {
		return fmt.Errorf("inspect pinned image: %w: %s", err, id)
	}
	fields := strings.Fields(id)
	if len(fields) != 2 || fields[1] != platform {
		return errors.New("unexpected pinned image platform")
	}
	res.Environment = environment{Image: image, ImageID: fields[0], Platform: platform, Network: "none", RepositoryReadOnly: true}
	containerID, err := docker(hostStart, 4096,
		"run", "--detach", "--rm", "--pull", "never", "--platform", platform, "--network", "none",
		"--read-only", "--tmpfs", "/tmp:rw,exec,mode=1777", "--tmpfs", "/logs:rw,mode=1777",
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--init",
		"--cpus", "4", "--memory", "8g", "--pids-limit", "256",
		"--env", "XDG_CACHE_HOME=/tmp/kitty-cache",
		"--entrypoint", "/bin/sleep", image, "600")
	if err != nil {
		return fmt.Errorf("start pinned container: %w: %s", err, containerID)
	}
	containerID = strings.TrimSpace(containerID)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		output, cleanupErr := docker(cleanup, 4096, "rm", "-f", "--volumes", containerID)
		if cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("remove trial container: %w: %s", cleanupErr, output))
		}
	}()
	checked, err := docker(hostStart, 4096, "exec", containerID, "/bin/bash", "-c",
		"set -eu; git rev-parse HEAD; git status --porcelain; test ! -e /tests; test ! -e /solution")
	if err != nil || strings.TrimSpace(checked) != repository {
		return fmt.Errorf("container preflight: %s %v", checked, err)
	}
	receipts, err := os.OpenFile(filepath.Join(out, "receipts.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, receipts.Close()) }()
	record := &recorder{file: receipts, result: res}
	model, err := provider.Build(provider.OpenAIChatKind, config)
	if err != nil {
		return err
	}
	modelIndex := 0
	var finalizing bool
	var notice, finalText string
	tokens := uint32(maxOutputTokens)
	builder := core.NewBuilder(model, core.NewMemorySession(res.RunID)).
		SystemPrompt(res.SystemPrompt).
		Workspace("/app").
		ModelConfig(wire.ModelConfig{MaxTokens: &tokens}).
		MaxIterations(maxModelRequests).
		MaxConcurrentTools(1).
		MaxResponseBytes(256 << 10).
		Tool(terminal{containerID, record}).
		Middleware(core.BeforeModel("pilot-finalization", func(ctx context.Context, _ abi.RuntimeContext, request *abi.ModelRequest) error {
			modelIndex++
			notice = ""
			deadline, _ := ctx.Deadline()
			finalizing = modelIndex > explorationLimit || time.Until(deadline) <= 150*time.Second
			switch {
			case finalizing:
				request.Config.DisableTools = true
				notice = "The terminal phase is over. Provide your complete final answer now. Send only the required <<FINAL_ANSWER>> tags and your final answer between them, without a code fence. The runner will write these exact bytes to the required answer file. Report any unverified observations or unfinished cleanup accurately."
			case modelIndex == 15 || modelIndex == 21 || modelIndex == 24:
				notice = fmt.Sprintf("After the current response there are at most %d terminal-enabled responses before the finalization window. Prioritize your strongest runtime evidence, settle cleanup of temporary files and processes, and prepare the final answer.", explorationLimit-modelIndex)
			}
			if notice != "" {
				request.Messages = append(request.Messages, wire.TextMessage(wire.RoleUser, "[Local runner] "+notice))
			}
			return nil
		})).
		Middleware(core.WrapModel("pilot-receipts", func(ctx context.Context, runtime abi.RuntimeContext, request abi.ModelRequest, emit func(wire.StreamChunk) error, next abi.ModelFunc) error {
			start := time.Now()
			callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			payload, err := json.Marshal(request)
			if err != nil {
				return err
			}
			phase := "exploration"
			if finalizing {
				phase = "finalization"
			}
			item := step{Kind: "model_request", Phase: phase, Status: "completed", Detail: notice, RequestIndex: modelIndex, RequestSHA256: digest(payload)}
			err = next(callCtx, runtime, request, func(chunk wire.StreamChunk) error {
				if chunk.Usage != nil {
					usage := wire.CloneUsage(*chunk.Usage)
					item.Usage = &usage
				}
				return emit(chunk)
			})
			item.DurationMS = time.Since(start).Milliseconds()
			if err != nil {
				item.Status, item.Detail = "failed", err.Error()
			}
			return errors.Join(err, record.write(item, "", ""))
		}))
	agent, err := builder.Build(ctx)
	if err != nil {
		return err
	}
	runErr := agent.Run(ctx, []wire.Message{wire.TextMessage(wire.RoleUser, prompt)}, func(event abi.Event) error {
		if finalizing && event.Kind == abi.EventMessageCommitted {
			var text strings.Builder
			for _, content := range event.Message.Content {
				if content.Kind == wire.ContentText {
					text.WriteString(content.Text)
				}
			}
			finalText = text.String()
		}
		return nil
	})
	verify, cancelVerify := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelVerify()
	if finalizing && runErr == nil {
		start := time.Now()
		item := step{Kind: "artifact_write", Phase: "finalization", Name: "answer_file_handoff", Status: "completed", RequestIndex: modelIndex}
		var writeErr error
		if len(finalText) == 0 || len(finalText) > maxAnswerBytes {
			writeErr = errors.New("finalization answer is empty or exceeds the answer limit")
		} else {
			command := exec.CommandContext(verify, "docker", "exec", "-i", containerID, "/bin/sh", "-c",
				"umask 077; mkdir -p /logs/agent && cat > /logs/agent/answer.txt")
			command.Stdin = strings.NewReader(finalText)
			writeErr = command.Run()
		}
		item.DurationMS = time.Since(start).Milliseconds()
		if writeErr != nil {
			item.Status, item.Detail = "failed", writeErr.Error()
		} else {
			res.ArtifactOrigin = "model_finalization_response"
			item.Detail = fmt.Sprintf("Wrote %d model response bytes to /logs/agent/answer.txt", len(finalText))
		}
		runErr = errors.Join(writeErr, record.write(item, "", ""))
	} else {
		res.ArtifactOrigin = "terminal"
	}
	checked, checkErr := docker(verify, 4096, "exec", containerID, "git", "status", "--porcelain")
	clean := checkErr == nil && checked == ""
	res.Environment.WorkingTreeClean = &clean
	if !clean {
		runErr = errors.Join(runErr, fmt.Errorf("repository final status: %s %v", checked, checkErr))
	}
	answerOutput := &cappedOutput{remaining: maxAnswerBytes}
	answerCmd := exec.CommandContext(verify, "docker", "exec", containerID, "/bin/cat", "/logs/agent/answer.txt")
	answerCmd.Stdout = answerOutput
	if err := answerCmd.Run(); err != nil {
		return errors.Join(runErr, fmt.Errorf("read answer artifact: %w", err))
	}
	answerBytes := answerOutput.buf.Bytes()
	if answerOutput.truncated || !utf8.Valid(answerBytes) {
		return errors.Join(runErr, errors.New("answer artifact exceeds 65536 bytes or is not valid UTF-8"))
	}
	answer := string(answerBytes)
	if err := os.WriteFile(filepath.Join(out, "answer.txt"), answerBytes, 0600); err != nil {
		return errors.Join(runErr, err)
	}
	res.Answer, res.AnswerSHA256 = answer, digest(answerBytes)
	tagged := strings.TrimSuffix(answer, "\n")
	if !strings.HasPrefix(tagged, "<<FINAL_ANSWER>>\n") || !strings.HasSuffix(tagged, "\n<<FINAL_ANSWER>>") || strings.Count(tagged, "<<FINAL_ANSWER>>") != 2 {
		return errors.Join(runErr, errors.New("answer artifact lacked the required exact tags"))
	}
	return runErr
}

func main() {
	out := flag.String("out", "", "new private run directory")
	promptFile := flag.String("prompt", "docs/benchmarks/swe-atlas/data/qa/"+task+"/instruction.md", "exact pinned upstream prompt path")
	modelID := flag.String("model", "", "explicit OpenAI Chat model ID or route")
	modelEndpoint := flag.String("endpoint", "", "explicit full OpenAI Chat endpoint")
	readAPIKey := flag.Bool("api-key-stdin", false, "read an optional API key from a pipe or file on stdin")
	guidance := flag.String("guidance", "", "optional separately recorded runner guidance")
	flag.Parse()
	if *out == "" || *modelID == "" || *modelEndpoint == "" {
		fmt.Fprintln(os.Stderr, "require -out, -model and -endpoint")
		os.Exit(2)
	}
	rawPrompt, err := os.ReadFile(*promptFile)
	if err != nil || digest(rawPrompt) != promptSHA256 {
		fmt.Fprintln(os.Stderr, "the prompt file must have the pinned upstream SHA-256", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config := provider.Config{Endpoint: *modelEndpoint, Model: *modelID}
	if *readAPIKey {
		secretCtx, cancelRead := context.WithTimeout(ctx, 30*time.Second)
		key, readErr := secretinput.Read(secretCtx, os.Stdin, 8192)
		cancelRead()
		if readErr != nil {
			fmt.Fprintln(os.Stderr, "could not read optional API key:", readErr)
			os.Exit(2)
		}
		config.APIKey = strings.TrimSpace(string(key))
	}
	if err := os.Mkdir(*out, 0700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	systemPrompt := baseSystem
	if *guidance != "" {
		systemPrompt += "\n\n" + *guidance
	}
	started := time.Now()
	res := result{
		Version: 1, Kind: "swe-atlas-qna-pilot", TaskID: task, DatasetRevision: revision,
		RepositoryCommit: repository, RubricsSHA256: rubrics,
		RunID: filepath.Base(*out), Model: *modelID, Protocol: "openai_chat",
		Status: "completed", Trace: []step{}, GradingUnavailable: "No verifier result was recorded for this pilot.",
		PromptSHA256: promptSHA256, SystemPrompt: systemPrompt, Guidance: *guidance, StartedAt: started.UTC().Format(time.RFC3339Nano),
		ModelRequestLimit: maxModelRequests, ExplorationLimit: explorationLimit, RunTimeoutSeconds: 480,
	}
	runCtx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	err = run(runCtx, string(rawPrompt), *out, config, &res)
	res.DurationMS = time.Since(started).Milliseconds()
	if err != nil {
		res.Status, res.RunError = "failed", err.Error()
		if runCtx.Err() != nil {
			res.Status = "canceled"
		}
		fmt.Fprintln(os.Stderr, err)
	}
	data, exportErr := json.MarshalIndent(res, "", "  ")
	if exportErr == nil {
		exportErr = os.WriteFile(filepath.Join(*out, "trial.json"), append(data, '\n'), 0600)
	}
	if exportErr != nil {
		fmt.Fprintln(os.Stderr, exportErr)
	}
	if err != nil || exportErr != nil {
		os.Exit(1)
	}
}
