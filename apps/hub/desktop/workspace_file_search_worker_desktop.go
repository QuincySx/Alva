//go:build desktop

package hubdesktop

import (
	"context"
	"maps"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/projectfiles"
)

// A result can be consumed only by the same query, immutable index and Git
// snapshot. The UI owns the job; workers only read captured inputs.
type workspaceSearchJob struct {
	index           *projectfiles.Index
	query           string
	git, generation uint64
	filtered        bool
	cancel          context.CancelFunc
	ready           bool
	matches         []projectfiles.FileMatch
}

func (t *workspaceFileTree) cancelSearch() {
	if t.search != nil {
		t.search.cancel()
		t.search = nil
	}
}

func (p *NativePage) workspaceMatches(t *workspaceFileTree, git uint64, changed map[string]hub.GitChangedFile) ([]projectfiles.FileMatch, bool) {
	index, query := t.index, t.query
	if j := t.search; j != nil {
		if j.index == index && j.query == query && j.git == git && j.filtered == (changed != nil) && j.generation == t.generation {
			if !j.ready {
				return nil, false
			}
			t.cancelSearch()
			return j.matches, true
		}
		t.cancelSearch()
	}
	match := func(ctx context.Context, removed []string, entries map[string]projectfiles.DirectoryEntry, files map[string]hub.GitChangedFile) []projectfiles.FileMatch {
		source := projectfiles.WithRemoved(*index, removed, entries)
		if files != nil {
			return projectfiles.MatchChanged(source, query, func(relative string) bool { _, ok := files[relative]; return ok })
		}
		return projectfiles.MatchContext(ctx, source, query)
	}
	if len(index.Entries) <= projectfiles.IndexNodes {
		return match(p.ctx, t.removed, t.entries, changed), true
	}
	ctx, cancel := context.WithCancel(p.ctx)
	j := &workspaceSearchJob{index: index, query: query, git: git, generation: t.generation, filtered: changed != nil, cancel: cancel}
	t.search = j
	removed, files := slices.Clone(t.removed), maps.Clone(changed)
	var entries map[string]projectfiles.DirectoryEntry
	if len(removed) > 0 {
		entries = maps.Clone(t.entries)
	}
	go func() {
		matches := match(ctx, removed, entries, files)
		if ctx.Err() != nil {
			return
		}
		p.dispatch(func() {
			if t.search == j && ctx.Err() == nil {
				j.ready = true
				j.matches = matches
			}
		})
	}()
	return nil, false
}
