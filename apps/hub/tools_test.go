package hub

import (
	"encoding/json"
	"testing"
)

func TestShellSandboxSettingsValidationAndDefaultShellNonCustom(t *testing.T) {
	t.Parallel()

	// Zero-value shell settings remain backward compatible and non-custom.
	if err := (ToolSettings{}).Validate(); err != nil {
		t.Fatalf("zero-value ToolSettings rejected: %v", err)
	}
	zeroJSON, err := json.Marshal(ShellSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if string(zeroJSON) != `{"executable":"","enabled":false,"host_access_approved":false}` {
		t.Fatalf("zero-value ShellSettings JSON changed unexpectedly: %s", zeroJSON)
	}

	// Toggling Sandbox on default shell must NOT make Custom() return true.
	for _, sb := range []ShellSandboxSettings{
		{Enabled: true, AllowNetwork: false},
		{Enabled: true, AllowNetwork: true},
	} {
		s := ShellSettings{Sandbox: sb}
		if s.Custom() {
			t.Fatalf("default shell with sandbox %+v reported Custom()=true", sb)
		}
		// Valid in AppSettings intent (Enabled=false), disabled shell, and resolved shell.
		for _, tc := range []ToolSettings{
			{Shell: ShellSettings{Sandbox: sb}},
			{Shell: ShellSettings{Disabled: true, Sandbox: sb}},
			{Shell: ShellSettings{Enabled: true, HostAccessApproved: true, Sandbox: sb}},
		} {
			if err := tc.Validate(); err != nil {
				t.Fatalf("valid sandbox config %+v rejected: %v", tc.Shell, err)
			}
		}
	}

	// AllowNetwork without Enabled must be rejected for both default and custom shells.
	for _, tc := range []ToolSettings{
		{Shell: ShellSettings{Sandbox: ShellSandboxSettings{Enabled: false, AllowNetwork: true}}},
		{Shell: ShellSettings{Executable: "/bin/sh", Sandbox: ShellSandboxSettings{Enabled: false, AllowNetwork: true}}},
	} {
		if err := tc.Validate(); err == nil {
			t.Fatalf("invalid sandbox config %+v accepted", tc.Shell)
		}
	}
}

func TestResolveSettingsPreservesShellSandboxWithoutCustomApproval(t *testing.T) {
	t.Parallel()

	app := AppSettings{
		Revision: 1,
		Capabilities: Capabilities{
			Tools: ToolSettings{
				Shell: ShellSettings{
					Sandbox: ShellSandboxSettings{Enabled: true, AllowNetwork: true},
				},
			},
		},
	}
	if err := app.Validate(); err != nil {
		t.Fatalf("app settings with default shell sandbox failed validation: %v", err)
	}
	for _, item := range app.Capabilities.Items() {
		if item.Kind == CapabilityShell {
			if item.Host || !item.Enabled || item.Fingerprint != "" {
				t.Fatalf("default shell with sandbox became host-gated: %+v", item)
			}
		}
	}

	session := Settings{Version: 1, SessionID: "s", MCP: []MCPServer{}}
	resolved := ResolveSettings(session, app, nil)
	if !resolved.Tools.Shell.Enabled || !resolved.Tools.Shell.HostAccessApproved {
		t.Fatalf("default shell with sandbox lost default enablement: %+v", resolved.Tools.Shell)
	}
	if !resolved.Tools.Shell.Sandbox.Enabled || !resolved.Tools.Shell.Sandbox.AllowNetwork {
		t.Fatalf("resolved settings lost Shell.Sandbox: %+v", resolved.Tools.Shell.Sandbox)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("resolved settings invalid: %v", err)
	}
}
