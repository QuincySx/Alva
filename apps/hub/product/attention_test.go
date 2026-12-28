package product

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type stubAttentionSource struct {
	name  string
	items []hub.AttentionItem
	err   error
}

func (s stubAttentionSource) Name() string { return s.name }
func (s stubAttentionSource) Collect(context.Context) ([]hub.AttentionItem, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.items, nil
}

func TestAttentionProjectionPrioritizesOwnerTurnsIsolatesErrorsAndSupportsDynamicSources(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newDependencyFixture(t)
	s, err := NewHubServiceWithDependencies(f.deps)
	if err != nil {
		t.Fatal(err)
	}
	if s.Attention == nil {
		t.Fatal("expected core AttentionService")
	}

	// Empty hub produces empty counts.
	empty, err := s.Attention.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if empty.OwnerTurnCount != 0 || empty.ProblemCount != 0 || len(empty.Items) != 0 {
		t.Fatalf("unexpected empty snapshot: %+v", empty)
	}

	// Register two optional A/B sources (GitHub PR decision + Offer proposal) and one failing source.
	if err := s.Attention.RegisterSource(stubAttentionSource{
		name: "github-prs",
		items: []hub.AttentionItem{
			{
				Kind:      hub.AttentionKindPullReview,
				Severity:  hub.AttentionOwnerTurn,
				TargetID:  "owner/repo#42",
				Version:   "abc1234",
				Title:     "Merge owner/repo#42?",
				Summary:   "Approved · CI green",
				UpdatedAt: 200,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Attention.RegisterSource(stubAttentionSource{
		name: "offers",
		items: []hub.AttentionItem{
			{
				Kind:      hub.AttentionKindOffer,
				Severity:  hub.AttentionOwnerTurn,
				TargetID:  "offer-1",
				Title:     "3 proposed follow-ups",
				UpdatedAt: 100,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Attention.RegisterSource(stubAttentionSource{
		name: "broken-watcher",
		err:  errors.New("rate limited"),
	}); err != nil {
		t.Fatal(err)
	}

	// Also create a failed session via core Store so Problem severity is verified.
	sess, err := s.Create(ctx, "broken build", "")
	if err != nil {
		t.Fatal(err)
	}
	failedAdapter := &delegationTestAdapter{
		onStart: func(_ context.Context, _ engine.Request, _ func(engine.Event) error) error {
			return errors.New("boom")
		},
	}
	if err := s.Runtime.Register("alva", failedAdapter); err != nil {
		t.Fatal(err)
	}
	start, err := s.Turns.Start(ctx, sess.ID, "trigger failure")
	if err != nil {
		t.Fatal(err)
	}
	<-start.Done

	snap, err := s.Attention.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.OwnerTurnCount != 2 || snap.ProblemCount != 1 {
		t.Fatalf("counts = (owner:%d, problem:%d), want (2, 1)", snap.OwnerTurnCount, snap.ProblemCount)
	}
	if len(snap.SourceErrors) != 1 || snap.SourceErrors[0] != "broken-watcher: rate limited" {
		t.Fatalf("source errors = %v, want broken-watcher error", snap.SourceErrors)
	}
	// OwnerTurn items must sort before Problem items; PR review sorts before Offer.
	if len(snap.Items) != 3 ||
		snap.Items[0].Kind != hub.AttentionKindPullReview ||
		snap.Items[1].Kind != hub.AttentionKindOffer ||
		snap.Items[2].Kind != hub.AttentionKindFailed {
		t.Fatalf("unexpected ordering: %+v", snap.Items)
	}
	if snap.Items[0].Version != "abc1234" {
		t.Fatalf("expected PR head SHA version preserved, got %q", snap.Items[0].Version)
	}

	// Unregistering optional module sources leaves core items intact.
	s.Attention.UnregisterSource("github-prs")
	s.Attention.UnregisterSource("offers")
	s.Attention.UnregisterSource("broken-watcher")
	after, err := s.Attention.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.OwnerTurnCount != 0 || after.ProblemCount != 1 || len(after.SourceErrors) != 0 {
		t.Fatalf("after unregister: %+v", after)
	}
}

func TestAttentionProjectionBoundsOutputAtMaxAttentionItems(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newDependencyFixture(t)
	many := make([]hub.AttentionItem, hub.MaxAttentionItems+10)
	for i := range many {
		many[i] = hub.AttentionItem{
			ID:        fmt.Sprintf("item-%03d", i),
			Kind:      hub.AttentionKindPullReview,
			Severity:  hub.AttentionOwnerTurn,
			Title:     "PR",
			UpdatedAt: int64(i),
		}
	}
	f.deps.AttentionSources = []AttentionSource{stubAttentionSource{name: "flood", items: many}}
	s, err := NewHubServiceWithDependencies(f.deps)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.Attention.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Truncated || len(snap.Items) != hub.MaxAttentionItems || snap.OwnerTurnCount != len(many) {
		t.Fatalf("bounding mismatch: truncated=%v len=%d ownerCount=%d", snap.Truncated, len(snap.Items), snap.OwnerTurnCount)
	}
}

func TestAttentionQueryFiltersByGroupWorkspaceAndKind(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newDependencyFixture(t)
	f.deps.AttentionSources = []AttentionSource{
		stubAttentionSource{
			name: "github-prs",
			items: []hub.AttentionItem{
				{
					ID:        "pr-g1",
					Kind:      hub.AttentionKindPullReview,
					Severity:  hub.AttentionOwnerTurn,
					GroupID:   "grp-alpha",
					Workspace: "/proj/alpha",
					TargetID:  "org/alpha#10",
					Version:   "sha10",
					Title:     "Merge org/alpha#10?",
				},
				{
					ID:        "pr-g2",
					Kind:      hub.AttentionKindPullReview,
					Severity:  hub.AttentionOwnerTurn,
					GroupID:   "grp-beta",
					Workspace: "/proj/beta",
					TargetID:  "org/beta#20",
					Version:   "sha20",
					Title:     "Merge org/beta#20?",
				},
			},
		},
		stubAttentionSource{
			name: "offers",
			items: []hub.AttentionItem{
				{
					ID:        "offer-alpha-ws",
					Kind:      hub.AttentionKindOffer,
					Severity:  hub.AttentionOwnerTurn,
					Workspace: "/proj/alpha",
					TargetID:  "offer-1",
					Title:     "Follow up on alpha CI",
				},
			},
		},
	}
	s, err := NewHubServiceWithDependencies(f.deps)
	if err != nil {
		t.Fatal(err)
	}

	// Group query matches explicit GroupID and untagged items from the same workspace.
	alphaAll, err := s.Attention.Query(ctx, hub.AttentionQuery{GroupID: "grp-alpha", Workspace: "/proj/alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if alphaAll.OwnerTurnCount != 2 || len(alphaAll.Items) != 2 {
		t.Fatalf("expected 2 alpha items (PR + workspace offer), got %+v", alphaAll)
	}

	// Kind filter isolates PR items for the group's GitHub panel.
	alphaPRs, err := s.Attention.Query(ctx, hub.AttentionQuery{
		GroupID:   "grp-alpha",
		Workspace: "/proj/alpha",
		Kinds:     []hub.AttentionKind{hub.AttentionKindPullReview},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(alphaPRs.Items) != 1 || alphaPRs.Items[0].TargetID != "org/alpha#10" {
		t.Fatalf("expected only org/alpha#10, got %+v", alphaPRs.Items)
	}
}
