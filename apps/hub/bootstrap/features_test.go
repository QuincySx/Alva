package bootstrap

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestBootstrapMinimalCoreProfileOpensWithoutOptionalModules(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := filepath.Join(t.TempDir(), "minimal-core")

	app, err := OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()))
	if err != nil {
		t.Fatalf("OpenWithOptions(MinimalCoreFeatures): %v", err)
	}
	defer func() { closeApp(t, app) }()

	if app.Features() != MinimalCoreFeatures() {
		t.Fatalf("Features() = %+v, want MinimalCoreFeatures", app.Features())
	}

	// Optional storage directories must not be created.
	for _, sub := range []string{"remote", "plugins", "search", "browser-profiles"} {
		if _, err := os.Stat(filepath.Join(dataDir, sub)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("minimal core unexpectedly created %q directory (stat err=%v)", sub, err)
		}
	}

	// All optional service pointers must remain nil.
	if app.Service.Search != nil {
		t.Fatal("expected Service.Search == nil in minimal core")
	}
	if app.Service.Plugins != nil {
		t.Fatal("expected Service.Plugins == nil in minimal core")
	}
	if app.Service.ArtifactFeedback != nil {
		t.Fatal("expected Service.ArtifactFeedback == nil in minimal core")
	}
	if app.Service.Companions != nil || app.Service.Teams != nil || app.Service.Automations != nil || app.Service.Delegation != nil {
		t.Fatalf("expected Bot services nil in minimal core: companions=%v teams=%v automations=%v delegation=%v",
			app.Service.Companions != nil, app.Service.Teams != nil, app.Service.Automations != nil, app.Service.Delegation != nil)
	}
	if app.Service.Developer != nil {
		t.Fatal("expected Service.Developer == nil in minimal core")
	}
	if app.Service.Worktrees != nil || app.Service.DeveloperWorkspaces != nil || app.Service.GitReview != nil {
		t.Fatal("expected Git/Worktree services nil in minimal core")
	}
	if app.RemoteCommands() != nil || app.Service.RemoteCommands() != nil {
		t.Fatal("expected RemoteCommands nil in minimal core")
	}

	// Core session creation + Turn admission/execution still work cleanly.
	sess, err := app.Service.Create(ctx, "minimal chat", "")
	if err != nil {
		t.Fatalf("Create session in minimal core: %v", err)
	}
	if _, err := app.Service.SubmitArtifactFeedback(ctx, product.ArtifactFeedbackSubmitRequest{
		SessionID:  sess.ID,
		ArtifactID: "arch-choice",
	}); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for ArtifactFeedback in minimal core, got %v", err)
	}
	if _, err := app.Service.Submit(ctx, sess.ID, "hello minimal core", nil); err != nil {
		t.Fatalf("Submit in minimal core: %v", err)
	}
	detail := awaitTerminal(t, app, sess.ID)
	if detail.Session.Status != engine.Succeeded {
		t.Fatalf("minimal core turn status = %q, want Succeeded", detail.Session.Status)
	}
	history, err := app.Store.History(ctx, sess.ID, 0, 64)
	if err != nil || len(history) == 0 {
		t.Fatalf("minimal core history missing: len=%d err=%v", len(history), err)
	}
}

func TestBootstrapSingleFeatureToggleSearchOnly(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := filepath.Join(t.TempDir(), "search-only")

	app, err := OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	}, WithFeatures(FeatureSet{Search: true}))
	if err != nil {
		t.Fatalf("OpenWithOptions(Search: true): %v", err)
	}
	defer func() { closeApp(t, app) }()

	if _, err := os.Stat(filepath.Join(dataDir, "search", "index.sqlite")); err != nil {
		t.Fatalf("expected search/index.sqlite when Search=true: %v", err)
	}
	for _, sub := range []string{"remote", "plugins"} {
		if _, err := os.Stat(filepath.Join(dataDir, sub)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("search-only profile unexpectedly created %q (stat err=%v)", sub, err)
		}
	}
	if app.Service.Search == nil || app.Service.Plugins != nil || app.Service.Companions != nil || app.Service.Teams != nil || app.Service.Developer != nil || app.RemoteCommands() != nil {
		t.Fatal("single-feature toggle did not isolate Search cleanly")
	}

	sess, err := app.Service.Create(ctx, "search-only chat", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Service.Submit(ctx, sess.ID, "unique-needle-search-only", nil); err != nil {
		t.Fatal(err)
	}
	detail := awaitTerminal(t, app, sess.ID)
	if detail.Session.Status != engine.Succeeded {
		t.Fatalf("turn status = %q, want Succeeded", detail.Session.Status)
	}
	page, err := app.Service.Search.FindMessages(ctx, "unique-needle-search-only", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) == 0 || page.Hits[0].SessionID != sess.ID {
		t.Fatalf("Search.FindMessages in search-only profile failed: %+v err=%v", page, err)
	}
}

func TestBootstrapDefaultFeaturesPreservesFullHubProfile(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := filepath.Join(t.TempDir(), "full-default")

	app, err := Open(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, app) }()

	if app.Features() != DefaultFeatures() {
		t.Fatalf("default Features() = %+v, want DefaultFeatures", app.Features())
	}
	if app.Service.Search == nil || app.Service.Plugins == nil || app.Service.ArtifactFeedback == nil || app.Service.Companions == nil || app.Service.Teams == nil || app.Service.Automations == nil || app.Service.Delegation == nil || app.Service.Developer == nil || app.RemoteCommands() == nil {
		t.Fatal("default Open omitted one or more full-profile subsystems")
	}
}
