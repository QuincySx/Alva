package process

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/protocol/acp"
)

// geminiACPDriver wires Gemini CLI's ACP server onto the shared ACP runtime.
// Launch flags, NO_BROWSER, resource_link file mentions, and 401/429 error codes
// follow stablyai/orca@40d2dbeb (gemini-acp-launch-spec.ts & gemini-dialect.ts).
var geminiACPDriver = processDriver{
	name:             "Gemini CLI",
	binary:           "gemini",
	transports:       []string{"acp"},
	nativeTransports: []string{"acp"},
	accountLabel:     "Gemini",
	composeNative:    composeGeminiNativeEnvironment,
	verifyNative:     geminiNativeProfile,
	acceptsFiles:     true,
	acp:              &geminiACPDialect,
}

var geminiACPDialect = acpDialect{
	displayName:       "Gemini CLI",
	idPrefix:          "gemini",
	loginCommand:      "gemini",
	buildArgs:         buildGeminiACPArgs,
	composeNativeEnv:  composeGeminiNativeEnvironment,
	verifyNative:      geminiNativeProfile,
	composePrivateEnv: composeGeminiPrivateEnvironment,
	linksFileMentions: true,
	resumeError: func() string {
		return "Gemini CLI 不支持 session/resume，无法无重复地恢复会话。请升级 gemini。"
	},
	isAuthError:      isGeminiAuthError,
	classifyRPCError: classifyGeminiRPCErr,
}

func buildGeminiACPArgs(cfg Config) []string {
	// --approval-mode default overrides any saved auto-approval mode so Alva's
	// per-call permission prompts remain the single consent path.
	return append(append([]string(nil), cfg.PrefixArgs...), "--acp", "--approval-mode", "default")
}

func composeGeminiNativeEnvironment(inherited []string, overrides map[string]string, windows bool) map[string]string {
	env := composeDefaultNativeACPEnvironment(inherited, overrides, windows)
	// Prevent a signed-out Gemini CLI from opening a host browser behind Alva.
	env["NO_BROWSER"] = "true"
	return env
}

func composeGeminiPrivateEnvironment(home string, overrides map[string]string, windows bool) (map[string]string, error) {
	env, err := composeDefaultPrivateACPEnvironment(home, overrides, windows)
	if err != nil {
		return nil, err
	}
	env["NO_BROWSER"] = "true"
	return env, nil
}

// geminiNativeProfile checks by directory metadata only that the native HOME
// resolves Gemini CLI's .gemini directory to the approved canonical directory.
func geminiNativeProfile(env map[string]string, profile string, windows bool) error {
	key := "HOME"
	if windows {
		key = "USERPROFILE"
	}
	home := ""
	for existing, value := range env {
		if existing == key || windows && strings.EqualFold(existing, key) {
			home = value
		}
	}
	if home == "" || !filepath.IsAbs(home) {
		return errors.New("native Gemini profile requires an absolute native home directory")
	}
	canonical, err := filepath.EvalSymlinks(filepath.Join(home, ".gemini"))
	if err != nil || canonical != profile {
		return errors.New("native Gemini profile is no longer the approved home .gemini directory; choose the local account again")
	}
	return nil
}

func isGeminiAuthError(err error) bool {
	var rpcErr *acp.RPCError
	return errors.As(err, &rpcErr) && (rpcErr.Code == 401 || rpcErr.Code == acpAuthRequiredCode)
}

func classifyGeminiRPCErr(err error) (engine.FailureKind, string) {
	var rpcErr *acp.RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == 429 {
		return engine.FailureRateLimit, "Gemini CLI 额度或速率已达上限，请稍后再试。"
	}
	return "", ""
}
