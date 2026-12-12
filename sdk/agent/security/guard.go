package security

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type AuthorizedRoot struct {
	Path   string
	Access abi.Access
}
type PathResolver interface {
	Resolve(context.Context, string, abi.Access) (string, error)
}
type PathResolverFunc func(context.Context, string, abi.Access) (string, error)

func (fn PathResolverFunc) Resolve(ctx context.Context, path string, access abi.Access) (string, error) {
	if fn == nil {
		return "", errors.New("host path resolver unavailable")
	}
	return fn(ctx, path, access)
}

type SensitivePathFilter struct{}

func (SensitivePathFilter) IsSensitive(path string) bool {
	parts := strings.FieldsFunc(strings.ToLower(filepath.ToSlash(path)), func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		switch part {
		case ".ssh", ".aws", ".gnupg", ".azure", ".kube", "keychains", "credentials", "id_rsa", "id_ed25519", ".npmrc", ".netrc", ".pypirc":
			return true
		}
		if part == ".env" || strings.HasPrefix(part, ".env.") {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(path))
	for _, extension := range []string{".pem", ".key", ".p12", ".pfx", ".keystore"} {
		if strings.HasSuffix(base, extension) {
			return true
		}
	}
	return false
}

type Guard struct {
	workspace   string
	roots       []AuthorizedRoot
	resolver    PathResolver
	permissions *PermissionManager
	filter      SensitivePathFilter
}

func NewGuard(workspace string, roots []AuthorizedRoot, resolver PathResolver, permissions *PermissionManager) (*Guard, error) {
	if !filepath.IsAbs(workspace) {
		return nil, errors.New("security workspace must be absolute")
	}
	if resolver != nil && nilImplementation(resolver) {
		return nil, errors.New("typed-nil host path resolver")
	}
	workspace = filepath.Clean(workspace)
	owned := []AuthorizedRoot{{Path: workspace, Access: abi.AccessWrite}}
	for _, root := range roots {
		if !filepath.IsAbs(root.Path) || (root.Access != abi.AccessRead && root.Access != abi.AccessWrite) {
			return nil, errors.New("invalid authorized root")
		}
		root.Path = filepath.Clean(root.Path)
		owned = append(owned, root)
	}
	if permissions == nil {
		permissions = NewPermissionManager(Ask, nil)
	}
	return &Guard{workspace: workspace, roots: owned, resolver: resolver, permissions: permissions}, nil
}
func (guard *Guard) CheckPath(ctx context.Context, path string, access abi.Access) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if path == "" || strings.ContainsRune(path, 0) || (access != abi.AccessRead && access != abi.AccessWrite) {
		return "", errors.New("invalid requested path/access")
	}
	if guard.filter.IsSensitive(path) {
		return "", denied(ReasonPathDenied)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(guard.workspace, path)
	}
	path = filepath.Clean(path)
	if guard.filter.IsSensitive(path) || !guard.contains(path, access) {
		return "", denied(ReasonPathDenied)
	}
	if guard.resolver == nil {
		return "", errors.New("host path resolver unavailable; lexical checks are not a sandbox")
	}
	resolved, err := guard.resolver.Resolve(ctx, path, access)
	if canceled := ctx.Err(); canceled != nil {
		return "", errors.Join(err, canceled)
	}
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(resolved) {
		return "", errors.New("host path resolver returned relative path")
	}
	resolved = filepath.Clean(resolved)
	if guard.filter.IsSensitive(resolved) || !guard.contains(resolved, access) {
		return "", denied(ReasonPathDenied)
	}
	return resolved, nil
}
func (guard *Guard) contains(path string, access abi.Access) bool {
	for _, root := range guard.roots {
		if access == abi.AccessWrite && root.Access != abi.AccessWrite {
			continue
		}
		relative, err := filepath.Rel(root.Path, path)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative) {
			return true
		}
	}
	return false
}
func (guard *Guard) Authorize(ctx context.Context, execution abi.ToolExecutionContext, call wire.ToolCall, effect abi.Effect) error {
	if execution.SessionID == "" || execution.CallID != call.ID {
		return errors.New("security execution identity mismatch")
	}
	if len(call.Arguments) > 2<<20 || !utf8.Valid(call.Arguments) {
		return errors.New("approval arguments must be valid UTF-8 within 2 MiB")
	}
	if len(call.Arguments) > 0 && !wire.ValidJSON(call.Arguments) {
		return errors.New("approval arguments require non-normalizing valid JSON")
	}
	summary := string(call.Arguments)
	var fields map[string]json.RawMessage
	if json.Unmarshal(call.Arguments, &fields) == nil {
		for _, key := range []string{"command", "path", "file_path"} {
			var text string
			if raw := fields[key]; raw != nil && json.Unmarshal(raw, &text) == nil {
				summary = text
				break
			}
		}
	}
	summary = truncateUTF8(summary, 4<<10)
	argumentsHash := sha256.Sum256(call.Arguments)
	for _, resource := range effect.Resources {
		path, checkLocal, err := localPathResource(resource.Resource, effect.Kind == abi.EffectNetwork)
		if err != nil {
			return err
		}
		if !checkLocal {
			continue
		}
		if _, err := guard.CheckPath(ctx, path, resource.Access); err != nil {
			return err
		}
	}
	// A compound tool can name the ordinary operations it performs. Their
	// rules may tighten the decision; approval remains bound to the complete
	// outer invocation (including all paths and the hash of its arguments).
	var operations map[string][]string
	if tool, ok := execution.ActualTool.(interface {
		PermissionRuleInputs(wire.ToolCall) map[string][]string
	}); ok && (effect.Kind == abi.EffectWrite || effect.Kind == abi.EffectRead) && guard.permissions.rules != nil {
		operations = tool.PermissionRuleInputs(wire.CloneToolCall(call))
	}
	return guard.permissions.authorize(ctx, ApprovalRequest{ID: execution.RunID + "/" + call.ID, SessionID: execution.SessionID, RunID: execution.RunID, CallID: call.ID, ToolName: call.Name, Effect: effect, InputSummary: summary, ArgumentsSHA256: hex.EncodeToString(argumentsHash[:])}, operations)
}

func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	const suffix = "..."
	if limit <= len(suffix) {
		limit = 0
	} else {
		limit -= len(suffix)
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + suffix
}

// localPathResource reports the local path a resource claim names and whether
// it must pass CheckPath. Every file: URI is decoded and checked. Network
// effects also name hosts (host:port) and remote URIs, so only an explicit
// local path form is checked there; other effects check every resource.
func localPathResource(resource string, network bool) (string, bool, error) {
	if len(resource) >= 5 && strings.EqualFold(resource[:5], "file:") {
		return fileURIPath(resource)
	}
	if network && !explicitLocalPath(resource) {
		return "", false, nil
	}
	return resource, true, nil
}

// fileURIPath handles file:/p and file:///p alike so percent-decoding and the
// Windows /C: form are never skipped for the single-slash spelling.
func fileURIPath(resource string) (string, bool, error) {
	parsed, err := url.Parse(resource)
	if err != nil || parsed.Opaque != "" || parsed.User != nil || parsed.Port() != "" || (parsed.Host != "" && !strings.EqualFold(parsed.Host, "localhost")) || parsed.Path == "" {
		return "", true, denied(ReasonPathDenied)
	}
	path := parsed.Path
	if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && isASCIILetter(path[1]) && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path), true, nil
}

func explicitLocalPath(resource string) bool {
	if resource == "" {
		return false
	}
	switch {
	case resource[0] == '/', resource[0] == '\\', resource[0] == '~', resource == ".", resource == "..":
		return true
	case strings.HasPrefix(resource, "./"), strings.HasPrefix(resource, "../"), strings.HasPrefix(resource, `.\`), strings.HasPrefix(resource, `..\`):
		return true
	case len(resource) >= 2 && isASCIILetter(resource[0]) && resource[1] == ':' && (len(resource) == 2 || resource[2] == '/' || resource[2] == '\\'):
		return true
	}
	if idx := strings.Index(resource, "://"); idx > 0 && isURIScheme(resource[:idx]) {
		return false
	}
	return strings.ContainsAny(resource, `/\`)
}

func isURIScheme(scheme string) bool {
	if len(scheme) == 0 || !isASCIILetter(scheme[0]) {
		return false
	}
	for i := 1; i < len(scheme); i++ {
		c := scheme[i]
		if !isASCIILetter(c) && (c < '0' || c > '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
