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
	claude, codex, pi, antigravity, antigravityCLI bootstrap.ExternalEngine
	sandbox, policy                                string
	approved                                       bool
}

func (e *ExternalFlags) Register(flags *flag.FlagSet) {
	e.claude = bootstrap.ExternalEngine{Vendor: "claude", Transport: "stream-json"}
	e.antigravity = bootstrap.ExternalEngine{Vendor: "antigravity", Transport: "acp"}
	e.antigravityCLI = bootstrap.ExternalEngine{Vendor: "antigravity-cli", Transport: "exec"}
	e.codex.Vendor, e.pi.Vendor = "codex", "pi"
	for _, engine := range []*bootstrap.ExternalEngine{&e.claude, &e.codex, &e.pi, &e.antigravity, &e.antigravityCLI} {
		flags.StringVar(&engine.Command, engine.Vendor+"-command", "", "explicit "+engine.Vendor+" executable; started only on Send")
		flags.StringVar(&engine.CLIConfigDirectory, engine.Vendor+"-config-dir", "", "absolute existing "+engine.Vendor+" configuration directory; reuses the complete CLI configuration")
	}
	flags.StringVar(&e.codex.Transport, "codex-transport", "app-server", "Codex app-server (default) or explicit exec transport; no protocol fallback")
	flags.StringVar(&e.sandbox, "codex-sandbox", "workspace-write", "Codex app-server read-only or workspace-write in the saved cwd; network disabled")
	flags.StringVar(&e.policy, "codex-approval-policy", "on-request", "Codex app-server on-request, untrusted or explicit never; independent of Alva permissions")
	flags.StringVar(&e.pi.Transport, "pi-transport", "rpc", "Pi rpc with product tool approvals (default), or explicit read-only exec transport")
	flags.BoolVar(&e.approved, "external-host-approved", false, "approve selected native executables' host/account access")
}

func (e ExternalFlags) ExternalSnapshots(flags *flag.FlagSet) ([]bootstrap.ExternalEngine, error) {
	var flagErr error
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "pi-transport":
			if e.pi.Command == "" {
				flagErr = errors.New("Pi transport requires its corresponding --pi-command")
			}
		case "codex-transport", "codex-sandbox", "codex-approval-policy":
			if e.codex.Command == "" {
				flagErr = errors.New("Codex transport/policy flags require their corresponding --codex-command")
			} else if f.Name != "codex-transport" && e.codex.Transport == "exec" {
				flagErr = errors.New("Codex native policy flags require app-server transport")
			}
		}
	})
	if flagErr != nil {
		return nil, flagErr
	}
	if e.codex.Command != "" {
		switch e.codex.Transport {
		case "app-server":
			e.codex.CodexSandbox = map[string]string{"read-only": "readOnly", "workspace-write": "workspaceWrite"}[e.sandbox]
			e.codex.CodexApprovalPolicy = map[string]string{"on-request": "onRequest", "untrusted": "unlessTrusted", "never": "never"}[e.policy]
			if e.codex.CodexSandbox == "" || e.codex.CodexApprovalPolicy == "" {
				return nil, errors.New("invalid explicit Codex native policy")
			}
		case "exec":
		default:
			return nil, errors.New("invalid explicit Codex transport")
		}
	}
	if e.pi.Command != "" && e.pi.Transport != "rpc" && e.pi.Transport != "exec" {
		return nil, errors.New("Pi transport must be rpc or exec")
	}
	var out []bootstrap.ExternalEngine
	for _, engine := range []bootstrap.ExternalEngine{e.claude, e.codex, e.pi, e.antigravity, e.antigravityCLI} {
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
