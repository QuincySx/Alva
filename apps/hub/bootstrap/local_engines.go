// INPUT: Approved ExternalEngine snapshots, the selected binding factory, saved hub.LocalEngines and localcli detection
// OUTPUT: Application.installExternal (one registration path for flags and saved choices), the Codex/Claude/Pi local-account mapping and the live LocalEnginesService wiring
// POS: [L7 Hub product] Saved "使用本机账号" choices become the same ExternalEngine registration as the --*-command flags (Claude adds its native profile); no CLI starts here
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
	vendorengine "github.com/QuincySx/Alva/integration/engine/process"
	"github.com/QuincySx/Alva/platform/storage"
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
var LocalEngineSupported = []string{"codex", "claude", "pi", "antigravity", "antigravity-cli"}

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
	adapter, err := vendorengine.New(vendorengine.Config{Bindings: bindings, Vendor: entry.Vendor, Command: entry.Command, PrefixArgs: entry.PrefixArgs, Env: entry.Env, StateDirectory: stateDirectory, CLIConfigDirectory: entry.CLIConfigDirectory, NativeProfile: entry.NativeProfile, ApprovedHostAccess: entry.ApprovedHostAccess, Transport: entry.Transport, CodexSandbox: entry.CodexSandbox, CodexApprovalPolicy: entry.CodexApprovalPolicy, ProductInstructions: product.DataBlockInstructions})
	if err != nil {
		return hub.Target{}, err
	}
	a.external = append(a.external, adapter)
	a.uninstalledBindings = a.uninstalledBindings[:len(a.uninstalledBindings)-1]
	if err = a.Runtime.RegisterDescriptor(entry.Vendor, adapter.Descriptor()); err != nil {
		return hub.Target{}, err
	}
	return hub.Target{EngineID: entry.Vendor, ModelID: "engine-default", ProviderID: "engine-default", AccountSource: adapter.AccountSource(), BillingRoute: "external runtime account"}, nil
}

// localExternal maps a saved choice to the same snapshot the flags produce.
// The saved record is the user's explicit, confirmed host/account approval.
func localExternal(saved hub.LocalEngine) (ExternalEngine, error) {
	if err := saved.Validate(); err != nil {
		return ExternalEngine{}, err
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
	if saved.Vendor == "claude" {
		// The user's own Claude login lives under the native HOME's default
		// profile; the adapter re-checks HOME/.claude before every start.
		if entry.CLIConfigDirectory == "" || entry.Transport != "stream-json" {
			return ExternalEngine{}, errors.New("Claude Code 本机账号需要 ~/.claude 与审批通道")
		}
		home, err := os.UserHomeDir()
		current := ""
		if err == nil {
			current, err = filepath.EvalSymlinks(filepath.Join(home, ".claude"))
		}
		if err != nil || current != entry.CLIConfigDirectory {
			return ExternalEngine{}, errors.New("Claude Code 的本机配置目录已不是当前用户的 ~/.claude，请重新启用：" + saved.ConfigDirectory)
		}
		entry.NativeProfile = true
	}
	if saved.Vendor == "antigravity" || saved.Vendor == "antigravity-cli" {
		// The user's own Antigravity login lives under the native HOME's OS
		// keyring and ~/.gemini/antigravity-cli; re-checked by metadata only.
		wantTransport := "acp"
		if saved.Vendor == "antigravity-cli" {
			wantTransport = "exec"
		}
		if entry.CLIConfigDirectory == "" || entry.Transport != wantTransport {
			return ExternalEngine{}, errors.New(hub.LocalEngineName(saved.Vendor) + " 本机账号需要 ~/.gemini/antigravity-cli 与对应的官方通道")
		}
		home, err := os.UserHomeDir()
		current := ""
		if err == nil {
			current, err = filepath.EvalSymlinks(filepath.Join(home, ".gemini", "antigravity-cli"))
		}
		if err != nil || current != entry.CLIConfigDirectory {
			return ExternalEngine{}, errors.New(hub.LocalEngineName(saved.Vendor) + " 的本机配置目录已不是当前用户的 ~/.gemini/antigravity-cli，请重新启用：" + saved.ConfigDirectory)
		}
		entry.NativeProfile = true
	}
	return entry, nil
}

func (a *Application) registerLocalEngine(ctx context.Context, openBindings BindingsFactory, dir string, saved hub.LocalEngine) (hub.Target, error) {
	entry, err := localExternal(saved)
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
	var startup []string
	for vendor := range flagged {
		startup = append(startup, vendor)
	}
	return product.NewLocalEnginesService(ctx, store, product.LocalEnginesOptions{
		Detect: func(ctx context.Context) []hub.LocalEngineCandidate { return localcli.Detect(ctx, environment()) },
		Probe: func(ctx context.Context, vendor, command string) hub.LocalEngineCandidate {
			return localcli.Probe(ctx, environment(), vendor, command)
		},
		Register: func(ctx context.Context, saved hub.LocalEngine) (hub.Target, error) {
			return a.registerLocalEngine(ctx, openBindings, dir, saved)
		},
		Startup:   startup,
		Supported: LocalEngineSupported,
	})
}
