// INPUT: flag.FlagSet and the host's selected Hub engine plugins
// OUTPUT: ExternalFlags registering explicit native engine options and producing cold snapshots
// POS: [L7 Hub entry] Binds operator-selected CLI flags without starting or probing engines.
package hubcli

import (
	"errors"
	"flag"
	"fmt"
	"slices"

	"github.com/QuincySx/Alva/apps/hub/bootstrap"
)

type engineFlags struct {
	plugin          bootstrap.EnginePlugin
	entry           bootstrap.ExternalEngine
	sandbox, policy string
}
type ExternalFlags struct {
	entries  []*engineFlags
	approved bool
}

func (e *ExternalFlags) Register(flags *flag.FlagSet) {
	if err := e.RegisterPlugins(flags, bootstrap.BuiltinEnginePlugins()); err != nil {
		panic(err)
	}
}
func (e *ExternalFlags) RegisterPlugins(flags *flag.FlagSet, plugins []bootstrap.EnginePlugin) error {
	if flags == nil {
		return errors.New("external engine flags require a flag set")
	}
	seen := make(map[string]bool)
	pending := flag.NewFlagSet(flags.Name(), flag.ContinueOnError)
	var entries []*engineFlags
	for _, p := range plugins {
		if err := p.EngineSpec.Validate(); err != nil {
			return err
		}
		if seen[p.ID] {
			return fmt.Errorf("duplicate engine flags for %s", p.ID)
		}
		seen[p.ID] = true
		p.Transports = slices.Clone(p.Transports)
		v := &engineFlags{plugin: p, entry: bootstrap.ExternalEngine{Vendor: p.ID, Transport: p.Transports[0]}}
		entries = append(entries, v)
		pending.StringVar(&v.entry.Command, p.ID+"-command", "", "explicit "+p.Name+" executable; started only on Send")
		pending.StringVar(&v.entry.CLIConfigDirectory, p.ID+"-config-dir", "", "absolute existing "+p.Name+" CLI configuration directory")
		if len(p.Transports) > 1 && !p.NativeHome {
			pending.StringVar(&v.entry.Transport, p.ID+"-transport", v.entry.Transport, p.Name+" transport")
		}
		if p.CodexPolicy {
			pending.StringVar(&v.sandbox, p.ID+"-sandbox", "workspace-write", "app-server sandbox: read-only or workspace-write")
			pending.StringVar(&v.policy, p.ID+"-approval-policy", "on-request", "app-server approval: on-request, untrusted or never")
		}
	}
	pending.BoolVar(&e.approved, "external-host-approved", false, "approve selected native executables' host/account access")
	var conflict string
	pending.VisitAll(func(f *flag.Flag) {
		if flags.Lookup(f.Name) != nil {
			conflict = f.Name
		}
	})
	if conflict != "" {
		return fmt.Errorf("engine flag already registered: %s", conflict)
	}
	pending.VisitAll(func(f *flag.Flag) { flags.Var(f.Value, f.Name, f.Usage) })
	e.entries = append(e.entries, entries...)
	return nil
}
func (e ExternalFlags) Supports(id string) bool {
	for _, v := range e.entries {
		if v.plugin.ID == id {
			return true
		}
	}
	return false
}
func (e ExternalFlags) ExternalSnapshots(flags *flag.FlagSet) ([]bootstrap.ExternalEngine, error) {
	selected := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { selected[f.Name] = true })
	var out []bootstrap.ExternalEngine
	for _, v := range e.entries {
		entry := v.entry
		id := entry.Vendor
		policy := selected[id+"-sandbox"] || selected[id+"-approval-policy"]
		if entry.Command == "" {
			if entry.CLIConfigDirectory != "" || selected[id+"-transport"] || policy {
				return nil, fmt.Errorf("%s options require their corresponding --%s-command", id, id)
			}
			continue
		}
		if !e.approved {
			return nil, errors.New("explicit external executable and host/account access approval required")
		}
		if !slices.Contains(v.plugin.Transports, entry.Transport) {
			return nil, fmt.Errorf("invalid explicit %s transport", v.plugin.Name)
		}
		if v.plugin.CodexPolicy {
			if policy && entry.Transport != "app-server" {
				return nil, errors.New("Codex native policy flags require app-server transport")
			}
			if entry.Transport == "app-server" {
				entry.CodexSandbox = map[string]string{"read-only": "readOnly", "workspace-write": "workspaceWrite"}[v.sandbox]
				entry.CodexApprovalPolicy = map[string]string{"on-request": "onRequest", "untrusted": "unlessTrusted", "never": "never"}[v.policy]
				if entry.CodexSandbox == "" || entry.CodexApprovalPolicy == "" {
					return nil, errors.New("invalid explicit Codex native policy")
				}
			}
		}
		entry.ApprovedHostAccess = true
		out = append(out, entry)
	}
	return out, nil
}
