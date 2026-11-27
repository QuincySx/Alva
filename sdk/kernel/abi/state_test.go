// INPUT: Typed-nil model/log/tool implementations and mutable kernel state
// OUTPUT: Constructor rejection and atomic failed replacement without nil method calls
// POS: [L1 kernel contracts] State setters preserve live executable capabilities when a missing implementation is proposed.
package abi

import (
	"context"
	"testing"

	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type stateModel func(context.Context, ModelRequest, func(wire.StreamChunk) error) error

func (fn stateModel) Stream(ctx context.Context, request ModelRequest, emit func(wire.StreamChunk) error) error {
	return fn(ctx, request, emit)
}

type stateLog struct{ ConversationLog }

func (stateLog) ID() string { return "state-log" }

type absentLog struct{ ConversationLog }
type absentTool struct{ Tool }

func TestTypedNilStateInputsAndReplacementAreAtomic(t *testing.T) {
	var missing stateModel
	if _, err := NewAgentState(missing, stateLog{}, nil); err == nil {
		t.Fatal("typed-nil function model admitted")
	}
	called := 0
	model := stateModel(func(context.Context, ModelRequest, func(wire.StreamChunk) error) error { called++; return nil })
	if _, err := NewAgentState(model, (*absentLog)(nil), nil); err == nil {
		t.Fatal("typed-nil log admitted")
	}
	state, err := NewAgentState(model, stateLog{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.SetModel(missing); err == nil {
		t.Fatal("typed-nil model replaced live implementation")
	}
	if err := state.SetSession((*absentLog)(nil)); err == nil {
		t.Fatal("typed-nil log replaced live implementation")
	}
	if state.Session().ID() != "state-log" {
		t.Fatal("failed replacement mutated log")
	}
	if err := state.Model().Stream(t.Context(), ModelRequest{}, nil); err != nil || called != 1 {
		t.Fatal("failed replacement mutated model", err)
	}
	registry := state.Tools()
	before := registry.Snapshot().Version
	if err := registry.Register((*absentTool)(nil)); err == nil {
		t.Fatal("typed-nil tool registered")
	}
	if _, err := registry.Replace((*absentTool)(nil)); err == nil {
		t.Fatal("typed-nil tool replaced registered implementation")
	}
	if after := registry.Snapshot(); after.Version != before || len(after.Tools) != 0 {
		t.Fatal("failed tool mutation advanced registry")
	}
}

func TestExtensionsNilSafe(t *testing.T) {
	var nilExt *Extensions
	PutExtension(nilExt, "ignored")
	if got, ok := GetExtension[string](nilExt); ok || got != "" {
		t.Fatalf("unexpected value from nil Extensions: %q %v", got, ok)
	}
	DeleteExtension[string](nilExt)

	zero := &Extensions{}
	PutExtension(zero, "stored")
	if got, ok := GetExtension[string](zero); !ok || got != "stored" {
		t.Fatalf("expected stored value, got %q %v", got, ok)
	}
	DeleteExtension[string](zero)
	if _, ok := GetExtension[string](zero); ok {
		t.Fatal("expected extension to be deleted")
	}
}

func TestNormalizeResourceWindowsAndUNCPaths(t *testing.T) {
	cases := []struct {
		name      string
		resource  string
		workspace string
		want      string
	}{
		{"windows-drive-clean", `c:\ws\sub\..\file.txt`, "", "C:/ws/file.txt"},
		{"windows-relative-join", `sub\file.txt`, `C:\ws`, "C:/ws/sub/file.txt"},
		{"windows-abs-ignores-workspace", `D:\other.txt`, `C:\ws`, "D:/other.txt"},
		{"windows-drive-root-escape", `C:\..`, "", "C:/"},
		{"unc-ignores-workspace", `\\server\share\dir\..\file.txt`, `C:\ws`, "//server/share/file.txt"},
		{"posix-clean", `/var/tmp/../log`, "/ws", "/var/log"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeResource(tc.resource, tc.workspace)
			if got != tc.want {
				t.Fatalf("NormalizeResource(%q, %q) = %q, want %q", tc.resource, tc.workspace, got, tc.want)
			}
			if again := NormalizeResource(got, ""); again != got {
				t.Fatalf("NormalizeResource not idempotent: %q -> %q", got, again)
			}
		})
	}
	if got := NormalizeResource("///var/log", ""); got != "/var/log" {
		t.Fatalf("triple-slash POSIX path = %q", got)
	}
}
