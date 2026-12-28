package bootstrap

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/worktree"
)

const (
	gitWorktreesModuleName        = "git-worktrees"
	gitReviewModuleName           = "git-review"
	developerWorkspacesModuleName = "developer-workspaces"
	workspaceFeaturesModuleName   = "workspace-features"
	conversationTabsModuleName    = "conversation-tabs"
)

func (a *Application) mountGitWorktreesModule(dir string, features workspaceFeaturePlan) error {
	if !a.features.GitWorktrees || (features.gitExecutable == "" && !features.gitApproved) {
		return nil
	}
	// UserGit is only a captured home/signing snapshot; Git reads the user's
	// global configuration for desktop review and backend Git operations.
	mgr, err := worktree.New(worktree.Config{
		GitExecutable:      features.gitExecutable,
		Root:               filepath.Join(dir, "managed-workers"),
		ApprovedHostAccess: features.gitApproved,
		UserGit:            worktree.CurrentUserGit(),
	})
	if err != nil {
		return err
	}
	a.git = mgr
	return a.modules.register(Module{
		Name: gitWorktreesModuleName,
		Close: func(ctx context.Context) error {
			gitErr := mgr.Close(ctx)
			if gitErr != nil {
				return gitErr
			}
			if !mgr.CleanupComplete() {
				return errors.New("managed Git physical cleanup incomplete; stores retained")
			}
			return nil
		},
	})
}

func (a *Application) mountGitDependentModules(store CoreProductStorage) error {
	if a.git == nil {
		return nil
	}
	devRepoStore, ok := store.(hub.DeveloperRepositoryStore)
	if !ok {
		return errors.New(`hub module "git-worktrees" requires hub.DeveloperRepositoryStore`)
	}
	devWS, err := product.NewDeveloperWorkspacesService(devRepoStore, a.git)
	if err != nil {
		return err
	}
	a.deps.DeveloperWorkspaces = devWS
	if err = a.modules.register(Module{
		Name:  developerWorkspacesModuleName,
		After: []string{gitWorktreesModuleName},
		Close: devWS.Close,
	}); err != nil {
		return err
	}
	gitReview, err := product.NewGitReviewService(store, a.git)
	if err != nil {
		return err
	}
	a.deps.GitReview = gitReview
	return a.modules.register(Module{
		Name:  gitReviewModuleName,
		After: []string{gitWorktreesModuleName},
		Close: gitReview.Close,
	})
}

func (a *Application) mountWorkspaceFeaturesModule(config Config, store CoreProductStorage, features workspaceFeaturePlan) error {
	if !config.WorkspaceFeatures {
		return nil
	}
	featureStore, ok := store.(hub.WorkspaceFeaturesStore)
	if !ok {
		return errors.New(`hub module "workspace-features" requires hub.WorkspaceFeaturesStore`)
	}
	svc, err := a.openWorkspaceFeatures(featureStore, features, config.DetectGit)
	if err != nil {
		return err
	}
	a.deps.WorkspaceFeatures = svc
	var after []string
	if a.git != nil {
		after = []string{gitWorktreesModuleName}
	}
	return a.modules.register(Module{
		Name:  workspaceFeaturesModuleName,
		After: after,
		Close: svc.Close,
	})
}

func (a *Application) mountConversationTabsModule(store CoreProductStorage) error {
	svc, err := product.NewConversationTabsService(store, a.deps.DefaultTarget, a.deps.ComposerDrafts, a.deps.DeveloperWorkspaces)
	if err != nil {
		return err
	}
	a.deps.ConversationTabs = svc
	var after []string
	if a.deps.DeveloperWorkspaces != nil {
		after = []string{developerWorkspacesModuleName}
	}
	return a.modules.register(Module{
		Name:  conversationTabsModuleName,
		After: after,
		Close: svc.Close,
	})
}
