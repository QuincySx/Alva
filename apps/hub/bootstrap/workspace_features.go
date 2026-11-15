// INPUT: Explicit Git/savepoint launch flags, the saved hub.WorkspaceFeatures, localcli Git detection and the Application's Git owner and savepoint recorder
// OUTPUT: The pre-runtime Git owner/savepoint plan used by Open (flags win, saved choices otherwise) and the WorkspaceFeaturesService wiring
// POS: [L7 Hub product] Saved "Git 与改动保存点" choices become the same worktree.Manager and TurnChangesService as --git-executable/--git-host-approved and --turn-changes; nothing runs here
package bootstrap

import (
	"context"
	"os"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
)

// workspaceFeaturePlan is what Open decides before it builds the Git owner and
// the runtime: both are construction-time owners, so the plan is fixed then.
type workspaceFeaturePlan struct {
	saved hub.WorkspaceFeatures
	// gitExecutable/gitApproved feed worktree.New exactly like the flags.
	gitExecutable string
	gitApproved   bool
	gitFlags      bool
	gitProblem    string
	// changes builds the savepoint recorder; recording is its initial switch.
	changes          bool
	recording        bool
	turnChangesFlags bool
}

// planWorkspaceFeatures applies a saved choice only where no launch flag
// spoke. A saved Git whose executable disappeared stays on its settings row
// and never blocks the application; the flags keep failing loudly as before.
func planWorkspaceFeatures(ctx context.Context, config Config, store hub.WorkspaceFeaturesStore) (workspaceFeaturePlan, error) {
	plan := workspaceFeaturePlan{gitExecutable: config.GitExecutable, gitApproved: config.GitHostAccessApproved, gitFlags: config.GitExecutable != "" || config.GitHostAccessApproved,
		changes: config.TurnChanges, recording: config.TurnChanges, turnChangesFlags: config.TurnChanges}
	if !config.WorkspaceFeatures {
		return plan, nil
	}
	saved, err := store.WorkspaceFeatures(ctx)
	if err != nil {
		return plan, err
	}
	if err = saved.Validate(); err != nil {
		return plan, err
	}
	// The recorder exists whenever the storage keeps savepoints, so the switch
	// can change live. A saved "on" without such storage fails like the flag.
	_, supported := store.(hub.TurnChangesStore)
	plan.saved, plan.recording = saved, config.TurnChanges || saved.TurnChanges
	plan.changes = plan.recording || supported
	if !plan.gitFlags && saved.Git.Enabled() {
		if info, err := os.Stat(saved.Git.Executable); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			plan.gitProblem = "Git 可执行文件已不存在：" + saved.Git.Executable
		} else {
			// The saved record is the user's explicit, confirmed host approval.
			plan.gitExecutable, plan.gitApproved = saved.Git.Executable, true
		}
	}
	return plan, nil
}

func (a *Application) openWorkspaceFeatures(store hub.WorkspaceFeaturesStore, plan workspaceFeaturePlan, detection *localcli.Environment) (*product.WorkspaceFeaturesService, error) {
	environment := func() localcli.Environment {
		if detection != nil {
			return *detection
		}
		return localcli.CurrentEnvironment()
	}
	active := ""
	if a.git != nil {
		active = plan.gitExecutable
	}
	options := product.WorkspaceFeaturesOptions{
		DetectGit:          func(ctx context.Context) hub.GitCandidate { return localcli.DetectGit(ctx, environment()) },
		GitStartup:         plan.gitFlags,
		TurnChangesStartup: plan.turnChangesFlags,
		ActiveGit:          active,
		GitProblem:         plan.gitProblem,
	}
	if changes, flagged := a.changes, plan.turnChangesFlags; changes != nil {
		// --turn-changes keeps recording on whatever the setting says.
		options.SetTurnChanges = func(on bool) { changes.SetRecording(on || flagged) }
	}
	return product.NewWorkspaceFeaturesService(store, plan.saved, options)
}
