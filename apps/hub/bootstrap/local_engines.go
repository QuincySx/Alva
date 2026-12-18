package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
	"slices"
)

// localRegistration remembers the exact snapshot registered for a vendor; the
// Hub runtime never replaces a registered engine, so a different snapshot for
// the same vendor waits for the next start.
type localRegistration struct {
	key    string
	target hub.Target
}

// LocalEngineSupported are the vendors the desktop offers to enable. Each one
// reaches the user's own login without Alva reading it: Codex app-server with
// the native HOME and CODEX_HOME=~/.codex; Claude stream-json with the native
// HOME and no CLAUDE_CONFIG_DIR (any value, even ~/.claude, selects another
// login item and global config); Pi rpc with PI_CODING_AGENT_DIR=~/.pi/agent
// and the private HOME, where its auth.json/settings.json/models.json live;
// Antigravity ACP (`antigravity`, transport acp) and Antigravity CLI
// (`antigravity-cli`, headless stream-json) both use the native HOME and
// sanitized environment so agy uses its own OS keyring login and
// ~/.gemini/antigravity-cli without Alva reading it.
var LocalEngineSupported = slices.Clone(hub.LocalEngineVendors)

// installExternal is the only external engine registration: it opens the
// engine's identity store, constructs the adapter (no process starts) and
// registers its descriptor. It is safe after Open for live registration.
func (a *Application) installExternal(ctx context.Context, openBindings BindingsFactory, dir string, entry ExternalEngine) (hub.Target, error) {
	if openBindings == nil {
		return hub.Target{}, errors.New("external runtime identity storage was not installed by assembly")
	}
	a.externalMu.Lock()
	defer a.externalMu.Unlock()
	if a.externalClosed {
		return hub.Target{}, storage.ErrClosed
	}
	plugin, ok := findPlugin(a.plugins, entry.Vendor)
	if !ok {
		return hub.Target{}, errors.New("engine plugin is not installed")
	}
	if err := plugin.validateEntry(entry); err != nil {
		return hub.Target{}, err
	}
	stateDirectory := filepath.Join(dir, "engines", entry.Vendor)
	bindings, err := openBindings(ctx, stateDirectory)
	if !storage.Missing(bindings) {
		a.uninstalledBindings = append(a.uninstalledBindings, bindings)
	}
	if err != nil {
		return hub.Target{}, err
	}
	if storage.Missing(bindings) {
		return hub.Target{}, errors.New("binding factory returned a missing or typed-nil provider")
	}
	if entry.resolveConnection == nil {
		vendor := entry.Vendor
		entry.resolveConnection = func(ctx context.Context, req engine.Request) (map[string]string, []string, error) {
			var connections *product.ConnectionsService
			if a.Service != nil {
				connections = a.Service.Connections
			}
			return resolveExternalConnectionEnv(ctx, connections, vendor, req)
		}
	}
	adapter, err := plugin.BuildExternal(ctx, entry, stateDirectory, bindings)
	if !storage.Missing(adapter) {
		a.external = append(a.external, adapter)
		a.uninstalledBindings = a.uninstalledBindings[:len(a.uninstalledBindings)-1]
	}
	if err != nil {
		return hub.Target{}, err
	}
	if storage.Missing(adapter) {
		return hub.Target{}, errors.New("engine plugin returned a missing adapter")
	}
	if err = a.Runtime.RegisterDescriptor(entry.Vendor, adapter.Descriptor()); err != nil {
		return hub.Target{}, err
	}
	return hub.Target{EngineID: entry.Vendor, ModelID: "engine-default", ProviderID: "engine-default", AccountSource: adapter.AccountSource(), BillingRoute: "external runtime account"}, nil
}

// localExternal maps a saved choice to the same snapshot the flags produce.
// The saved record is the user's explicit, confirmed host/account approval.
func (p EnginePlugin) localExternal(saved hub.LocalEngine) (ExternalEngine, error) {
	if err := saved.Validate(); err != nil {
		return ExternalEngine{}, err
	}
	if err := p.EngineSpec.ValidateLocal(saved); err != nil {
		return ExternalEngine{}, err
	}
	if p.ValidateLocal != nil {
		if err := p.ValidateLocal(saved); err != nil {
			return ExternalEngine{}, err
		}
	}
	if info, err := os.Stat(saved.Command); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return ExternalEngine{}, errors.New("可执行文件已不存在：" + saved.Command)
	}
	entry := ExternalEngine{Vendor: saved.Vendor, Command: saved.Command, Env: map[string]string{"PATH": saved.Path}, Transport: saved.Transport,
		CodexSandbox: saved.CodexSandbox, CodexApprovalPolicy: saved.CodexApprovalPolicy, ApprovedHostAccess: true}
	if saved.ConfigDirectory != "" {
		canonical, err := filepath.EvalSymlinks(saved.ConfigDirectory)
		if err != nil {
			return ExternalEngine{}, errors.New("本机 CLI 配置目录已不存在：" + saved.ConfigDirectory)
		}
		if info, err := os.Stat(canonical); err != nil || !info.IsDir() {
			return ExternalEngine{}, errors.New("本机 CLI 配置目录已不存在：" + saved.ConfigDirectory)
		}
		entry.CLIConfigDirectory = canonical
	}
	if p.NativeHome {
		home, err := os.UserHomeDir()
		if err != nil {
			return ExternalEngine{}, err
		}
		expected, err := filepath.EvalSymlinks(filepath.Join(home, p.ProfileDirectory))
		if err != nil || entry.CLIConfigDirectory == "" || expected != entry.CLIConfigDirectory || entry.Transport != p.Transports[0] {
			return ExternalEngine{}, errors.New(p.Name + " 本机账号需要 ~/" + p.ProfileDirectory + " 与对应的官方通道，请重新启用")
		}
		entry.NativeProfile = true
	}
	if p.ResolveLocal != nil {
		resolved, err := p.ResolveLocal(saved, entry)
		if err != nil {
			return ExternalEngine{}, err
		}
		if resolved.Vendor != saved.Vendor || resolved.Command != saved.Command || !resolved.ApprovedHostAccess {
			return ExternalEngine{}, errors.New("local engine identity or confirmed executable changed")
		}
		return resolved, nil
	}
	return entry, nil
}

func (a *Application) registerLocalEngine(ctx context.Context, openBindings BindingsFactory, dir string, saved hub.LocalEngine) (hub.Target, error) {
	plugin, ok := findPlugin(a.plugins, saved.Vendor)
	if !ok {
		return hub.Target{}, errors.New("engine plugin is not installed")
	}
	entry, err := plugin.localExternal(saved)
	if err != nil {
		return hub.Target{}, err
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return hub.Target{}, err
	}
	key := string(data)
	a.externalMu.Lock()
	registered, exists := a.local[entry.Vendor]
	a.externalMu.Unlock()
	if exists {
		if registered.key == key {
			return registered.target, nil
		}
		return hub.Target{}, product.ErrLocalEngineRestart
	}
	target, err := a.installExternal(ctx, openBindings, dir, entry)
	if err != nil {
		return hub.Target{}, err
	}
	a.externalMu.Lock()
	if a.local == nil {
		a.local = make(map[string]localRegistration)
	}
	a.local[entry.Vendor] = localRegistration{key: key, target: target}
	a.externalMu.Unlock()
	return target, nil
}

func (a *Application) openLocalEngines(ctx context.Context, openBindings BindingsFactory, dir string, store hub.LocalEnginesStore, flagged map[string]bool, detection *localcli.Environment) (*product.LocalEnginesService, error) {
	environment := func() localcli.Environment {
		if detection != nil {
			return *detection
		}
		return localcli.CurrentEnvironment()
	}
	specs := make([]hub.EngineSpec, 0, len(a.plugins))
	allSpecs := make([]hub.EngineSpec, 0, len(a.plugins))
	var supported []string
	for _, p := range a.plugins {
		allSpecs = append(allSpecs, p.EngineSpec)
		if p.Binary != "" {
			specs = append(specs, p.EngineSpec)
			supported = append(supported, p.ID)
		}
	}
	var startup []string
	for vendor := range flagged {
		startup = append(startup, vendor)
	}
	return product.NewLocalEnginesService(ctx, store, product.LocalEnginesOptions{
		Specs: allSpecs,
		Detect: func(ctx context.Context) []hub.LocalEngineCandidate {
			return localcli.DetectSpecs(ctx, environment(), specs)
		},
		DetectStream: func(ctx context.Context, onResult func(hub.LocalEngineCandidate)) []hub.LocalEngineCandidate {
			return localcli.DetectSpecsStream(ctx, environment(), specs, onResult)
		},
		Probe: func(ctx context.Context, vendor, command string) hub.LocalEngineCandidate {
			return localcli.ProbeSpecs(ctx, environment(), specs, vendor, command)
		},
		DetectInstallers: func(ctx context.Context) []string {
			return localcli.DetectInstallers(ctx, environment())
		},
		Install: func(ctx context.Context, spec hub.EngineSpec, method string) error {
			return localcli.Install(ctx, environment(), spec, method)
		},
		DiscoverModels: func(ctx context.Context, saved hub.LocalEngine) ([]string, error) {
			return localcli.DiscoverModels(ctx, saved)
		},
		Register: func(ctx context.Context, saved hub.LocalEngine) (hub.Target, error) {
			return a.registerLocalEngine(ctx, openBindings, dir, saved)
		},
		Startup:   startup,
		Supported: supported,
		ValidateLocal: func(e hub.LocalEngine) error {
			p, ok := findPlugin(a.plugins, e.Vendor)
			if !ok {
				return errors.New("engine plugin is not installed")
			}
			if p.ValidateLocal != nil {
				return p.ValidateLocal(e)
			}
			return nil
		},
	})
}
