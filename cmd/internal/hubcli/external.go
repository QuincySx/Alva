// INPUT: flag.FlagSet, explicit native engine options and Hub bootstrap contracts
// OUTPUT: ExternalFlags.Register and ExternalSnapshots for the three Hub commands
// POS: [L7 Hub entry] Translate operator-selected CLI flags to cold engine snapshots.
package hubcli

import (
	"errors"
	"flag"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub/bootstrap"
)

type ExternalFlags struct {
	entries         []*bootstrap.ExternalEngine
	byID            map[string]*bootstrap.ExternalEngine
	sandbox, policy string
	approved        bool
}

func (e *ExternalFlags) Register(flags *flag.FlagSet) {
	e.byID = map[string]*bootstrap.ExternalEngine{}
	for _, plugin := range bootstrap.BuiltinEnginePlugins() {
		engine := &bootstrap.ExternalEngine{Vendor: plugin.ID, Transport: plugin.Transports[0]}
		e.entries = append(e.entries, engine)
		e.byID[plugin.ID] = engine
		flags.StringVar(&engine.Command, engine.Vendor+"-command", "", "explicit "+engine.Vendor+" executable; started only on Send")
		flags.StringVar(&engine.CLIConfigDirectory, engine.Vendor+"-config-dir", "", "absolute existing CLI configuration directory")
		if len(plugin.Transports) > 1 && !plugin.NativeHome {
			flags.StringVar(&engine.Transport, engine.Vendor+"-transport", engine.Transport, plugin.Name+" transport")
		}
		if plugin.CodexPolicy {
			flags.StringVar(&e.sandbox, "codex-sandbox", "workspace-write", "Codex app-server sandbox")
			flags.StringVar(&e.policy, "codex-approval-policy", "on-request", "Codex app-server approval policy")
		}
	}
	flags.BoolVar(&e.approved, "external-host-approved", false, "approve selected native executables' host/account access")
}

func (e ExternalFlags) Supports(id string) bool { return e.byID[id] != nil }

func (e ExternalFlags) ExternalSnapshots(flags *flag.FlagSet) ([]bootstrap.ExternalEngine, error) {
	codex, pi := e.byID["codex"], e.byID["pi"]
	var flagErr error
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "pi-transport":
			if pi.Command == "" {
				flagErr = errors.New("Pi transport requires its corresponding --pi-command")
			}
		case "codex-transport", "codex-sandbox", "codex-approval-policy":
			if codex.Command == "" {
				flagErr = errors.New("Codex transport/policy flags require their corresponding --codex-command")
			} else if f.Name != "codex-transport" && codex.Transport == "exec" {
				flagErr = errors.New("Codex native policy flags require app-server transport")
			}
		}
	})
	if flagErr != nil {
		return nil, flagErr
	}
	if codex.Command != "" {
		switch codex.Transport {
		case "app-server":
			codex.CodexSandbox = map[string]string{"read-only": "readOnly", "workspace-write": "workspaceWrite"}[e.sandbox]
			codex.CodexApprovalPolicy = map[string]string{"on-request": "onRequest", "untrusted": "unlessTrusted", "never": "never"}[e.policy]
			if codex.CodexSandbox == "" || codex.CodexApprovalPolicy == "" {
				return nil, errors.New("invalid explicit Codex native policy")
			}
		case "exec":
		default:
			return nil, errors.New("invalid explicit Codex transport")
		}
	}
	if pi.Command != "" && pi.Transport != "rpc" && pi.Transport != "exec" {
		return nil, errors.New("Pi transport must be rpc or exec")
	}
	var out []bootstrap.ExternalEngine
	for _, selected := range e.entries {
		engine := *selected
		if engine.Command == "" {
			if engine.CLIConfigDirectory != "" {
				return nil, fmt.Errorf("--%s-config-dir requires its corresponding --%s-command", engine.Vendor, engine.Vendor)
			}
			continue
		}
		if !e.approved {
			return nil, errors.New("explicit external executable and host/account access approval required")
		}
		engine.ApprovedHostAccess = true
		out = append(out, engine)
	}
	return out, nil
}
