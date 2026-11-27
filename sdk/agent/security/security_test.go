// INPUT: context, crypto/sha256, encoding/hex, encoding/json, errors, path/filepath, strings, testing, kernel/abi, llm/wire
// OUTPUT: Fail-closed permission, cache isolation and ordered path validation regressions
// POS: [L3 capability library] Proves policy decisions do not imply host sandbox enforcement or inherit authority across sessions.
package security

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuardChecksSensitiveAndRootsBeforeResolutionOrApproval(t *testing.T) {
	resolved, approved := 0, 0
	manager := NewPermissionManager(Ask, ApprovalFunc(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		approved++
		return ApprovalDecision{true, Once}, nil
	}))
	guard, err := NewGuard(abs("/work"), nil, PathResolverFunc(func(_ context.Context, path string, _ abi.Access) (string, error) { resolved++; return path, nil }), manager)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".env", "../outside", abs("/work-other/file"), ".ssh/id_rsa"} {
		if _, err := guard.CheckPath(context.Background(), path, abi.AccessRead); err == nil {
			t.Fatal("unsafe path allowed", path)
		}
	}
	if resolved != 0 || approved != 0 {
		t.Fatal("unsafe path reached later authority")
	}
	if path, err := guard.CheckPath(context.Background(), "notes.txt", abi.AccessRead); err != nil || path != filepath.Join(abs("/work"), "notes.txt") {
		t.Fatal(path, err)
	}
}
func TestGuardRejectsResolvedEscapeAndNoResolver(t *testing.T) {
	for _, resolved := range []string{abs("/outside/file"), abs("/work/.env.local"), "relative"} {
		guard, err := NewGuard(abs("/work"), nil, PathResolverFunc(func(context.Context, string, abi.Access) (string, error) { return resolved, nil }), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := guard.CheckPath(context.Background(), "safe", abi.AccessRead); err == nil {
			t.Fatal("resolver escape allowed", resolved)
		}
	}
	guard, err := NewGuard(abs("/work"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guard.CheckPath(context.Background(), "safe", abi.AccessRead); err == nil {
		t.Fatal("lexical check pretended to be sandbox")
	}
}
func TestPermissionModesAndSessionCacheIsolation(t *testing.T) {
	calls := 0
	manager := NewPermissionManager(Ask, ApprovalFunc(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		calls++
		return ApprovalDecision{true, Session}, nil
	}))
	request := ApprovalRequest{SessionID: "one", ToolName: "write", Effect: abi.Effect{Kind: abi.EffectWrite}}
	for i := 0; i < 2; i++ {
		if err := manager.Authorize(context.Background(), request); err != nil {
			t.Fatal(err)
		}
	}
	request.SessionID = "two"
	if err := manager.Authorize(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("authority leaked sessions", calls)
	}
	if err := manager.SetMode(Plan); err != nil {
		t.Fatal(err)
	}
	if err := manager.Authorize(context.Background(), request); !errors.Is(err, ErrPermissionDenied) {
		t.Fatal("plan ignored cached write denial", err)
	}
	request.Effect.Kind = abi.EffectRead
	if err := manager.Authorize(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}
func TestLateApprovalAfterCancellationCannotCache(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	manager := NewPermissionManager(Ask, ApprovalFunc(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		cancel()
		return ApprovalDecision{true, Session}, nil
	}))
	request := ApprovalRequest{SessionID: "one", ToolName: "exec", Effect: abi.Effect{Kind: abi.EffectExecute}}
	if err := manager.Authorize(ctx, request); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(manager.cache) != 0 {
		t.Fatal("late approval granted future authority")
	}
}
func TestGuardAuthorizePlanAndReadOnlyExtraRoot(t *testing.T) {
	manager := NewPermissionManager(Plan, nil)
	guard, err := NewGuard(abs("/work"), []AuthorizedRoot{{abs("/readonly"), abi.AccessRead}}, PathResolverFunc(func(_ context.Context, path string, _ abi.Access) (string, error) { return path, nil }), manager)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guard.CheckPath(context.Background(), abs("/readonly/a"), abi.AccessWrite); err == nil {
		t.Fatal("read-only root writable")
	}
	execution := abi.ToolExecutionContext{SessionID: "s", RunID: "r", CallID: "c"}
	call := wire.ToolCall{ID: "c", Name: "shell"}
	if err := guard.Authorize(context.Background(), execution, call, abi.Effect{Kind: abi.EffectExecute}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatal(err)
	}
}

func TestPermissionBillableAlwaysAsksAndNeverCachesSessionAndIsolatesEffectKind(t *testing.T) {
	ruleSet := PermissionRules{Allow: []string{"billed_tool"}}
	for _, mode := range []PermissionMode{Ask, AcceptEdits, Plan} {
		var calls int
		manager := NewPermissionManager(mode, ApprovalFunc(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			calls++
			return ApprovalDecision{Allowed: true, Scope: Session}, nil
		}), ruleSet)
		effectKind := abi.EffectWrite
		if mode == Plan || mode == Ask {
			effectKind = abi.EffectRead
		}
		req := ApprovalRequest{SessionID: "s1", ToolName: "billed_tool", Effect: abi.Effect{Kind: effectKind, Billable: true}}
		if err := manager.Authorize(context.Background(), req); err != nil {
			t.Fatalf("mode %s first billable authorize failed: %v", mode, err)
		}
		if err := manager.Authorize(context.Background(), req); err != nil {
			t.Fatalf("mode %s second billable authorize failed: %v", mode, err)
		}
		if calls != 2 {
			t.Fatalf("mode %s billable skipped approval or cached session grant: calls=%d", mode, calls)
		}
	}

	// Non-billable read session cache must not satisfy a later write call with the same tool name.
	var calls int
	manager := NewPermissionManager(Ask, ApprovalFunc(func(_ context.Context, r ApprovalRequest) (ApprovalDecision, error) {
		calls++
		return ApprovalDecision{Allowed: r.Effect.Kind == abi.EffectRead, Scope: Session}, nil
	}))
	if err := manager.Authorize(context.Background(), ApprovalRequest{SessionID: "s1", ToolName: "dual", Effect: abi.Effect{Kind: abi.EffectUnknown}}); err == nil {
		t.Fatal("expected unknown effect to be declined")
	}
	if calls != 1 {
		t.Fatalf("expected 1 call, got %d", calls)
	}
	// Approve read explicitly with Session scope, then escalate to write.
	var lastKind abi.EffectKind
	manager2 := NewPermissionManager(Ask, ApprovalFunc(func(_ context.Context, r ApprovalRequest) (ApprovalDecision, error) {
		lastKind = r.Effect.Kind
		return ApprovalDecision{Allowed: true, Scope: Session}, nil
	}))
	if err := manager2.Authorize(context.Background(), ApprovalRequest{SessionID: "s1", ToolName: "dual", Effect: abi.Effect{Kind: abi.EffectUnknown}}); err != nil {
		t.Fatal(err)
	}
	if err := manager2.Authorize(context.Background(), ApprovalRequest{SessionID: "s1", ToolName: "dual", Effect: abi.Effect{Kind: abi.EffectWrite}}); err != nil {
		t.Fatal(err)
	}
	if lastKind != abi.EffectWrite {
		t.Fatalf("expected second call to ask for write instead of reusing EffectUnknown cache, got lastKind=%s", lastKind)
	}
}

func TestLocalPathResourceSeparatesHostsFromLocalPaths(t *testing.T) {
	for _, tc := range []struct {
		resource string
		network  bool
		check    bool
		path     string
		deny     bool
	}{
		{resource: "api.example.com:443", network: true},
		{resource: "example.com", network: true},
		{resource: "https://example.com/.env", network: true},
		{resource: "mailto:ops@example.com", network: true},
		{resource: ".ssh/id_rsa", network: true, check: true, path: ".ssh/id_rsa"},
		{resource: "./data", network: true, check: true, path: "./data"},
		{resource: "~/.netrc", network: true, check: true, path: "~/.netrc"},
		{resource: `C:\secrets`, network: true, check: true, path: `C:\secrets`},
		{resource: "http://example.com/x", network: false, check: true, path: "http://example.com/x"},
		{resource: "api.example.com:443", network: false, check: true, path: "api.example.com:443"},
		{resource: "file:/work/%2e%2e/etc/passwd", network: true, check: true, path: filepath.FromSlash("/work/../etc/passwd")},
		{resource: "file:///work/a%20b", network: false, check: true, path: filepath.FromSlash("/work/a b")},
		{resource: "file://localhost/work/x", network: true, check: true, path: filepath.FromSlash("/work/x")},
		{resource: "file://evil.example/work/x", network: true, check: true, deny: true},
		{resource: "file://localhost:8080/work/x", network: true, check: true, deny: true},
		{resource: "file:relative", network: true, check: true, deny: true},
		{resource: "file:/work/%zz", network: true, check: true, deny: true},
	} {
		path, check, err := localPathResource(tc.resource, tc.network)
		if tc.deny {
			if !errors.Is(err, ErrPermissionDenied) || !check {
				t.Fatalf("%q network=%v: want fail-closed denial, got path=%q check=%v err=%v", tc.resource, tc.network, path, check, err)
			}
			continue
		}
		if err != nil || check != tc.check || path != tc.path {
			t.Fatalf("%q network=%v: got path=%q check=%v err=%v, want path=%q check=%v", tc.resource, tc.network, path, check, err, tc.path, tc.check)
		}
	}
}

func TestGuardNetworkValidatesLocalPathsAndAllows512KiBWithBoundedSummary(t *testing.T) {
	var seen []ApprovalRequest
	manager := NewPermissionManager(Ask, ApprovalFunc(func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
		seen = append(seen, req)
		return ApprovalDecision{Allowed: true, Scope: Once}, nil
	}))
	guard, err := NewGuard(abs("/work"), nil, PathResolverFunc(func(_ context.Context, path string, _ abi.Access) (string, error) {
		return path, nil
	}), manager)
	if err != nil {
		t.Fatal(err)
	}
	exec := abi.ToolExecutionContext{SessionID: "s1", RunID: "r1", CallID: "c1"}

	for _, badResource := range []string{".ssh/id_rsa", "../outside", "file:///etc/passwd", "file://~/.ssh/id_rsa", "file:/work/%2e%2e/etc/passwd"} {
		err := guard.Authorize(context.Background(), exec, wire.ToolCall{ID: "c1", Name: "fetch"}, abi.Effect{
			Kind:      abi.EffectNetwork,
			Resources: []abi.ResourceClaim{{Resource: badResource, Access: abi.AccessRead}},
		})
		if !errors.Is(err, ErrPermissionDenied) {
			t.Fatalf("EffectNetwork allowed sensitive/outside local resource %q: err=%v", badResource, err)
		}
	}
	if len(seen) != 0 {
		t.Fatalf("blocked local resource reached approval handler: %+v", seen)
	}

	// Non-file URI schemes must not be treated as local paths.
	if err := guard.Authorize(context.Background(), exec, wire.ToolCall{ID: "c1", Name: "fetch"}, abi.Effect{
		Kind:      abi.EffectNetwork,
		Resources: []abi.ResourceClaim{{Resource: "https://example.com/.env", Access: abi.AccessRead}},
	}); err != nil {
		t.Fatalf("valid https URI failed CheckPath: %v", err)
	}
	if err := guard.Authorize(context.Background(), exec, wire.ToolCall{ID: "c1", Name: "connect"}, abi.Effect{
		Kind:      abi.EffectNetwork,
		Resources: []abi.ResourceClaim{{Resource: "api.example.com:443", Access: abi.AccessRead}},
	}); err != nil {
		t.Fatalf("network host:port was misread as a local path: %v", err)
	}

	// 512 KiB write_file succeeds and bounds InputSummary while hashing full arguments.
	largeContent := strings.Repeat("a", 512<<10)
	args512, _ := json.Marshal(map[string]string{"path": "big.txt", "content": largeContent})
	if err := guard.Authorize(context.Background(), exec, wire.ToolCall{ID: "c1", Name: "write_file", Arguments: args512}, abi.Effect{
		Kind:      abi.EffectWrite,
		Resources: []abi.ResourceClaim{{Resource: "big.txt", Access: abi.AccessWrite}},
	}); err != nil {
		t.Fatalf("512 KiB write_file rejected: %v", err)
	}

	// 512 KiB args without path/command/file_path truncates InputSummary cleanly <= 4 KiB.
	rawArgs, _ := json.Marshal(map[string]string{"blob": largeContent})
	if err := guard.Authorize(context.Background(), exec, wire.ToolCall{ID: "c1", Name: "custom", Arguments: rawArgs}, abi.Effect{
		Kind: abi.EffectWrite,
	}); err != nil {
		t.Fatalf("512 KiB custom args rejected: %v", err)
	}
	last := seen[len(seen)-1]
	wantSum := sha256.Sum256(rawArgs)
	if len(last.InputSummary) > 4<<10 || last.ArgumentsSHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("summary len=%d hash=%s want=%s", len(last.InputSummary), last.ArgumentsSHA256, hex.EncodeToString(wantSum[:]))
	}
}
