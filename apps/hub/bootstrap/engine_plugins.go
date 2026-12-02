// INPUT: Host-selected Hub engine specifications, external configuration and binding storage
// OUTPUT: EnginePlugin, BuiltinEnginePlugins and owned ExternalAdapter
// POS: [L7 Hub bootstrap] Composes cold engine factories per application, before storage opens.
package bootstrap

import (
	"context"
	"errors"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	vendorengine "github.com/QuincySx/Alva/integration/engine/process"
	"github.com/QuincySx/Alva/platform/storage"
)

// ExternalAdapter takes ownership of the provided bindings on successful construction.
type ExternalAdapter interface {
	Descriptor() engine.Descriptor
	AccountSource() string
	Close(context.Context) error
}

type EnginePlugin struct {
	hub.EngineSpec
	ValidateExternal func(ExternalEngine) error
	ValidateLocal    func(hub.LocalEngine) error
	// ResolveLocal can refine a checked snapshot after explicit local-account approval.
	ResolveLocal  func(hub.LocalEngine, ExternalEngine) (ExternalEngine, error)
	BuildExternal func(context.Context, ExternalEngine, string, storage.BindingStore) (ExternalAdapter, error)
}

func BuiltinEnginePlugins() []EnginePlugin {
	var plugins []EnginePlugin
	for _, spec := range hub.BuiltinEngineSpecs() {
		plugins = append(plugins, EnginePlugin{EngineSpec: spec, BuildExternal: buildProcessEngine})
	}
	return plugins
}

func buildProcessEngine(ctx context.Context, entry ExternalEngine, stateDirectory string, bindings storage.BindingStore) (ExternalAdapter, error) {
	return vendorengine.New(vendorengine.Config{Bindings: bindings, Vendor: entry.Vendor, Command: entry.Command, PrefixArgs: entry.PrefixArgs, Env: entry.Env, StateDirectory: stateDirectory, CLIConfigDirectory: entry.CLIConfigDirectory, NativeProfile: entry.NativeProfile, ApprovedHostAccess: entry.ApprovedHostAccess, Transport: entry.Transport, CodexSandbox: entry.CodexSandbox, CodexApprovalPolicy: entry.CodexApprovalPolicy, ProductInstructions: product.DataBlockInstructions})
}

func enginePlugins(plugins []EnginePlugin) ([]EnginePlugin, error) {
	if plugins == nil {
		plugins = BuiltinEnginePlugins()
	}
	plugins = slices.Clone(plugins)
	seen := map[string]bool{}
	for i, p := range plugins {
		if err := p.EngineSpec.Validate(); err != nil {
			return nil, err
		}
		if p.BuildExternal == nil || seen[p.ID] {
			return nil, errors.New("engine plugins require unique IDs and a factory")
		}
		plugins[i].Transports = slices.Clone(p.Transports)
		seen[p.ID] = true
	}
	return plugins, nil
}

func findPlugin(plugins []EnginePlugin, id string) (EnginePlugin, bool) {
	for _, p := range plugins {
		if p.ID == id {
			return p, true
		}
	}
	return EnginePlugin{}, false
}

func (p EnginePlugin) validateEntry(entry ExternalEngine) error {
	if entry.Transport != "" && !slices.Contains(p.Transports, entry.Transport) {
		return errors.New("unsupported external engine transport")
	}
	if entry.NativeProfile && (!p.NativeHome || entry.CLIConfigDirectory == "" || entry.Transport != p.Transports[0] && !(entry.Transport == "" && p.Transports[0] == "exec")) {
		return errors.New("native CLI profile requires its approved home profile directory and native transport")
	}
	if p.ValidateExternal != nil {
		return p.ValidateExternal(entry)
	}
	return nil
}
