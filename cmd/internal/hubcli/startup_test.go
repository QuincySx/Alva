package hubcli

import (
	"flag"
	"io"
	"testing"

	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestStartupFlagsModePolicyAndBaseConfig(t *testing.T) {
	t.Parallel()

	parse := func(t *testing.T, args []string) (*flag.FlagSet, StartupFlags) {
		t.Helper()
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		var s StartupFlags
		s.Register(fs, "test demo usage")
		if err := fs.Parse(args); err != nil {
			t.Fatalf("parse %v: %v", args, err)
		}
		return fs, s
	}

	fs, s := parse(t, []string{"--data-dir", "/tmp/x"})
	mode, err := s.ValidateMode(DefaultConnectionsOnly)
	if err != nil || !mode.ConnectionsOnly || mode.Demo || mode.Live {
		t.Fatalf("default connections-only mismatch: %+v err=%v", mode, err)
	}
	cfg, err := s.BaseConfig(fs, mode)
	if err != nil || cfg.Demo || cfg.ProviderKind != "" || cfg.Provider.Endpoint != "" || cfg.DataDirectory != "/tmp/x" {
		t.Fatalf("unexpected connections-only base config: %+v err=%v", cfg, err)
	}

	fs, s = parse(t, []string{"--data-dir", "/tmp/x"})
	mode, err = s.ValidateMode(DefaultDemo)
	if err != nil || !mode.Demo || mode.Live || mode.ConnectionsOnly {
		t.Fatalf("default demo mismatch: %+v err=%v", mode, err)
	}
	cfg, err = s.BaseConfig(fs, mode)
	if err != nil || !cfg.Demo || cfg.ProviderKind != "" {
		t.Fatalf("unexpected demo base config: %+v err=%v", cfg, err)
	}

	fs, s = parse(t, []string{"--data-dir", "/tmp/x", "--demo"})
	mode, err = s.ValidateMode(DefaultConnectionsOnly)
	if err != nil || !mode.Demo || mode.Live || mode.ConnectionsOnly {
		t.Fatalf("explicit demo mismatch: %+v err=%v", mode, err)
	}

	fs, s = parse(t, []string{"--data-dir", "/tmp/x", "--live", "--endpoint", "https://example.invalid/v1/chat", "--model", "m1", "--provider-kind", string(provider.AnthropicKind)})
	mode, err = s.ValidateMode(DefaultConnectionsOnly)
	if err != nil || !mode.Live || mode.Demo || mode.ConnectionsOnly {
		t.Fatalf("live mode mismatch: %+v err=%v", mode, err)
	}
	cfg, err = s.BaseConfig(fs, mode)
	if err != nil || cfg.Demo || cfg.ProviderKind != provider.AnthropicKind || cfg.Provider.Endpoint != "https://example.invalid/v1/chat" || cfg.Provider.Model != "m1" {
		t.Fatalf("unexpected live base config: %+v err=%v", cfg, err)
	}

	for _, bad := range [][]string{
		{"--live", "--demo"},
		{"--endpoint", "https://example.invalid"},
		{"--model", "m1"},
		{"--demo", "--model", "m1"},
		{"--live", "--endpoint", "https://example.invalid"},
		{"--live", "--model", "m1"},
	} {
		_, s := parse(t, bad)
		if _, err := s.ValidateMode(DefaultConnectionsOnly); err == nil {
			t.Fatalf("expected error for invalid mode flags %v", bad)
		}
	}

	fs, s = parse(t, []string{"--data-dir", "/tmp/x", "--codex-command", "not-started"})
	mode, err = s.ValidateMode(DefaultConnectionsOnly)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.BaseConfig(fs, mode); err == nil {
		t.Fatal("expected unapproved external flag error")
	}
}
