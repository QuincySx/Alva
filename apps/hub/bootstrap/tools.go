package bootstrap

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/interaction"
	interactionnative "github.com/QuincySx/Alva/extension/interaction/native"
	"github.com/QuincySx/Alva/extension/notebook"
	planningnative "github.com/QuincySx/Alva/extension/planning/native"
	"github.com/QuincySx/Alva/extension/shell"
	utilitynative "github.com/QuincySx/Alva/extension/utility/native"
	"github.com/QuincySx/Alva/extension/web"
	"github.com/QuincySx/Alva/harness/durable"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/platform/system/process"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

func (a *Application) optionalTools(ctx context.Context, owner, native, cwd string, s hub.ToolSettings, w *workspacefs.Workspace, g *security.Guard, locks *core.ToolLockRegistry, waits *durable.Controller, report func(context.Context, string, string, string) error, retainWorkspace func() (func(), error), plugins *[]core.Plugin, trusted, jsonApprovalTools *[]abi.Tool, resources *[]attemptResource) error {
	add := func(p core.Plugin, tools []abi.Tool) {
		*plugins = append(*plugins, p)
		*trusted = append(*trusted, tools...)
	}
	if s.Planning {
		p, err := planningnative.New(ctx, planningnative.Config{Repository: a.Repository, Owner: owner, SessionID: native, Cwd: cwd, Guard: g})
		if err != nil {
			return err
		}
		add(p, p.Tools())
	}
	if s.Utility {
		p, err := utilitynative.New(ctx, utilitynative.Config{Repository: a.Repository, Owner: owner, SessionID: native, Cwd: cwd, Guard: g})
		if err != nil {
			return err
		}
		add(p, p.Tools())
	}
	if s.Interaction {
		var handler interaction.Handler = a.Questions
		if waits != nil {
			handler = waits
		}
		p, err := interactionnative.New(ctx, interactionnative.Config{Repository: a.Repository, Owner: owner, SessionID: native, Cwd: cwd, Guard: g, Handler: handler})
		if err != nil {
			return err
		}
		add(p, p.Tools())
	}
	if s.Notebook {
		p, err := notebook.New(ctx, notebook.Config{Repository: a.Repository, Owner: owner, SessionID: native, Cwd: cwd, Guard: g, Workspace: w, Locks: locks, Report: func(ctx context.Context, v notebook.Activity) error { return report(ctx, v.SessionID, v.ID, v.Name) }})
		if err != nil {
			return err
		}
		add(p, p.Tools())
	}
	if s.Shell.Enabled {
		if retainWorkspace == nil {
			return errors.New("Hub shell requires the actual admitted product workspace retention capability")
		}
		executable := s.Shell.Executable
		if executable == "" && !s.Shell.Custom() {
			executable = hub.DefaultShellExecutable()
		}
		var sandbox *process.SandboxPolicy
		if s.Shell.Sandbox.Enabled {
			homeDir, err := os.UserHomeDir()
			if err != nil {
				homeDir = ""
			}
			sandbox = &process.SandboxPolicy{
				WorkspaceDir:          cwd,
				DenyReadDirs:          process.DefaultSensitiveReadDenies(homeDir),
				AllowNetwork:          s.Shell.Sandbox.AllowNetwork,
				FallbackIfUnavailable: false,
			}
		}
		p, err := a.Shells.Bind(ctx, shell.Config{Repository: a.Repository, Owner: owner, SessionID: native, Cwd: cwd, Guard: g, Locks: locks, Executable: executable, Env: s.Shell.Env, ApprovedHostAccess: s.Shell.HostAccessApproved, RetainWorkspace: retainWorkspace, Sandbox: sandbox, Report: func(ctx context.Context, v shell.Activity) error { return report(ctx, v.SessionID, v.ID, v.Name) }})
		if err != nil {
			return err
		}
		*resources = append(*resources, p)
		tools := p.Tools()
		for _, tool := range tools {
			if tool.Name() == "execute_shell" {
				*jsonApprovalTools = append(*jsonApprovalTools, tool)
			}
		}
		add(p, tools)
	}
	if s.Web.Enabled {
		c := web.Config{Repository: a.Repository, Owner: owner, SessionID: native, Cwd: cwd, Guard: g, ReadURLs: s.Web.ReadURLs, ApprovedNetworkAccess: s.Web.NetworkAccessApproved, Timeout: time.Duration(s.Web.TimeoutMS) * time.Millisecond, Network: web.NetworkPolicy{AllowedPrivateOrigins: s.Web.AllowedPrivateOrigins}, Report: func(ctx context.Context, v web.Activity) error { return report(ctx, v.SessionID, v.ID, v.Name) }}
		if s.Web.SearchEndpoint != "" {
			c.Search = &web.SearchConfig{Kind: "duckduckgo_instant", Endpoint: s.Web.SearchEndpoint}
		}
		p, err := web.New(ctx, c)
		if err != nil {
			return err
		}
		*resources = append(*resources, p)
		add(p, p.Tools())
	}
	return nil
}
