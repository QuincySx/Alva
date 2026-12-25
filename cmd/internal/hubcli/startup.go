package hubcli

import (
	"errors"
	"flag"

	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

// Mode is the resolved runtime route mode from --live and --demo.
type Mode struct {
	Live            bool
	Demo            bool
	ConnectionsOnly bool
}

// DefaultMode chooses the mode when neither --live nor --demo is passed.
type DefaultMode int

const (
	DefaultConnectionsOnly DefaultMode = iota
	DefaultDemo
)

// StartupFlags holds the shared data-directory, provider, mode and external
// engine flags used by Hub CLI and HTTP server entrypoints.
type StartupFlags struct {
	DataDirectory string
	Live          bool
	Demo          bool
	Endpoint      string
	Model         string
	ProviderKind  string
	External      ExternalFlags
}

// Register binds the shared flags onto flags using demoUsage for --demo.
func (s *StartupFlags) Register(flags *flag.FlagSet, demoUsage string) {
	if demoUsage == "" {
		demoUsage = "use offline deterministic fixture"
	}
	flags.StringVar(&s.DataDirectory, "data-dir", "", "explicit owner-only directory for Go product/native databases; no Rust import")
	flags.BoolVar(&s.Live, "live", false, "use an explicitly configured model route; only Send starts it")
	flags.BoolVar(&s.Demo, "demo", false, demoUsage)
	flags.StringVar(&s.Endpoint, "endpoint", "", "explicit full protocol endpoint required with --live")
	flags.StringVar(&s.Model, "model", "", "explicit model ID required with --live")
	flags.StringVar(&s.ProviderKind, "provider-kind", string(provider.OpenAIChatKind), "openai_chat, openai_responses, anthropic or gemini")
	s.External.Register(flags)
}

// ValidateMode validates --live/--demo mutual exclusion and provider option
// gating, resolving the effective mode using defaultMode when neither is set.
func (s StartupFlags) ValidateMode(defaultMode DefaultMode) (Mode, error) {
	if s.Live && s.Demo {
		return Mode{}, errors.New("choose --live or --demo")
	}
	if !s.Live && (s.Endpoint != "" || s.Model != "") {
		return Mode{}, errors.New("provider endpoint/model require explicit --live")
	}
	if s.Live && (s.Endpoint == "" || s.Model == "") {
		return Mode{}, errors.New("--live requires --endpoint and --model")
	}
	if s.Live {
		return Mode{Live: true}, nil
	}
	if s.Demo || defaultMode == DefaultDemo {
		return Mode{Demo: true}, nil
	}
	return Mode{ConnectionsOnly: true}, nil
}

// BaseConfig validates external engine flags and builds the shared
// bootstrap.Config skeleton for mode. Callers attach API keys, workspace
// feature flags, local-engine policy and background-worker policy.
func (s StartupFlags) BaseConfig(flags *flag.FlagSet, mode Mode) (bootstrap.Config, error) {
	external, err := s.External.ExternalSnapshots(flags)
	if err != nil {
		return bootstrap.Config{}, err
	}
	cfg := bootstrap.Config{
		OpenStores:    bootstrap.LocalStores,
		OpenMemory:    bootstrap.LocalMemory,
		OpenBindings:  bootstrap.LocalBindings,
		DataDirectory: s.DataDirectory,
		External:      external,
		Demo:          mode.Demo,
	}
	if mode.Live {
		cfg.ProviderKind = provider.Kind(s.ProviderKind)
		cfg.Provider = provider.Config{Endpoint: s.Endpoint, Model: s.Model}
	}
	return cfg, nil
}
