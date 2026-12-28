package bootstrap

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
)

const githubPRsModuleName = "github-prs"

func (f FeatureSet) GitHubPRsEnabled() bool {
	switch f.GitHubPRs {
	case FeatureEnabled:
		return true
	case FeatureDisabled:
		return false
	default:
		return f.Bot
	}
}

// mountGitHubPRsModule mounts the optional GitHub PR decision workbench as a
// non-background module (Start=nil, HasWork=nil). It performs zero network or
// CLI calls on Open and registers itself as a read-only AttentionSource on the
// shared Attention Inbox.
func (a *Application) mountGitHubPRsModule(config Config, dir string, gitExecutable string) error {
	if !a.features.GitHubPRsEnabled() {
		return nil
	}
	provider := config.PullRequestProvider
	if provider == nil {
		provider = localcli.GHCLIProvider{}
	}
	var conflicts hub.PullRequestConflictChecker = config.PullRequestConflicts
	if conflicts == nil && gitExecutable != "" {
		conflicts = localcli.GitMergeTreeChecker{GitExecutable: gitExecutable}
	}
	svc, err := product.NewPullRequestsService(dir, provider, conflicts)
	if err != nil {
		return err
	}
	a.deps.PullRequests = svc
	a.deps.AttentionSources = append(a.deps.AttentionSources, svc)
	return a.modules.register(Module{
		Name:  githubPRsModuleName,
		Close: svc.Close,
	})
}
