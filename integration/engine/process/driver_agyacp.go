package process

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/protocol/acp"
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

var agyACPDriver = processDriver{
	transports:              []string{"acp"},
	nativeTransports:        []string{"acp"},
	accountLabel:            "Antigravity",
	composeNative:           composeAgyNativeEnvironment,
	verifyNative:            agyNativeProfile,
	supportsReasoningEffort: true,
	name:                    "Antigravity ACP",
	binary:                  "agy",
	acp:                     &agyACPDialect,
}

var agyACPDialect = acpDialect{
	displayName:         "Antigravity",
	idPrefix:            "agy",
	loginCommand:        "agy",
	buildArgs:           buildAgyACPArgs,
	composeNativeEnv:    composeAgyNativeEnvironment,
	verifyNative:        agyNativeProfile,
	composePrivateEnv:   composeAgyPrivateEnvironment,
	supportsModelSwitch: true,
	effortConfigID:      "thought_level",
	mapEffort:           func(effort string) (string, error) { return agyEffortLevel(effort), nil },
	validateServer:    validateAgyServer,
	resumeError: func() string {
		return "Antigravity CLI 不支持 session/resume，无法无重复地恢复会话。请升级 agy。"
	},
	isAuthError:       isAgyAuthError,
	classifyRPCError:  classifyAgyRPCErr,
	ignoreTextChunk:   agyRetryNotice.MatchString,
	classifyNotice:    classifyAgyFailureNotice,
	isQuestionRequest: isAgyQuestionRequest,
	securityWarning:   agySecurityWarning,
}

func buildAgyACPArgs(cfg Config) []string {
	args := append(append([]string(nil), cfg.PrefixArgs...), "--settings", agySessionSettings, "acp", "--disable-telemetry")
	if !cfg.NativeProfile && cfg.CLIConfigDirectory != "" {
		args = append(args, "--gemini-dir", cfg.CLIConfigDirectory)
	}
	return args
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

func isAgyQuestionRequest(req acp.PermissionRequest) bool {
	return strings.HasPrefix(req.ToolCall.ToolCallID, "interaction_")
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

func isAgyAuthError(err error) bool {
	var rpcErr *acp.RPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == agyAuthRequiredID
}

func classifyAgyRPCErr(err error) (engine.FailureKind, string) {
	if msg := classifyAgyRPCFailure(err); msg != "" && isAgyQuotaText(msg) {
		return engine.FailureRateLimit, msg
	}
	return "", ""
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
