//go:build desktop

package hubdesktop

import (
	"context"
	"path"
	"slices"
	"time"

	"github.com/QuincySx/Alva/apps/projectfiles"
)

type workspaceDirectoryPoll struct {
	next, retry, preload time.Time
	cancel, stop         context.CancelFunc
	cursor               int
	watched              []string
	events               chan []string
	pending              map[string]bool
}

func (w *workspaceDirectoryPoll) stopWatch() {
	if w.stop != nil {
		w.stop()
	}
	w.stop, w.events, w.watched, w.pending = nil, nil, nil, nil
	w.next, w.retry, w.preload = time.Time{}, time.Time{}, time.Time{}
}

func (p *NativePage) syncDirectoryWatch(t *workspaceFileTree, dirs []string, now time.Time) {
	w := &t.directoryPoll
	dirs = dirs[:min(len(dirs), projectfiles.WatchLimit)]
	if slices.Equal(dirs, w.watched) || now.Before(w.retry) {
		return
	}
	if w.stop != nil {
		w.stop()
	}
	ctx, stop := context.WithCancel(p.ctx)
	events := make(chan []string, 8)
	w.stop, w.events, w.watched = stop, events, slices.Clone(dirs)
	session, branch := t.session, t.branch
	go func() {
		defer close(events)
		defer stop()
		_ = p.api().WatchWorkspaceDirectories(ctx, session, branch, dirs, func(batch []string) {
			select {
			case events <- batch:
			default:
				// Backpressure: end this subscription and reconcile before retrying.
				stop()
			}
		})
	}()
}

func (p *NativePage) pollWorkspaceDirectories(now time.Time) {
	if !p.workspaceResourcesVisible() || p.isWorkspaceSettings() || p.selected == "" || p.selected != p.detail.Session.ID {
		return
	}
	t := p.workspaceActiveFileTree()
	if t == nil {
		return
	}
	if t.hidden || t.branch != p.detail.Session.ActiveBranchID {
		t.directoryPoll.stopWatch()
		return
	}
	if t.refreshing {
		return
	}
	w := &t.directoryPoll
	root := t.folders["."]
	// The project can briefly disappear during a checkout or remount.
	if root != nil && root.problem != "" && !root.loading && !now.Before(w.next) {
		w.next = now.Add(workspaceFileRefreshInterval)
		p.rereadWorkspaceFiles(p.workspaceFileTreeTab().ID, t)
		return
	}
	if root == nil || !root.loaded || root.listing.Revision == "" {
		return
	}
	if w.cancel != nil {
		return
	}
	if w.pending == nil {
		w.pending = map[string]bool{}
	}
	// Drain the bounded queue once per UI tick and coalesce duplicate hints.
	for remaining := len(w.events); remaining >= 0; remaining-- {
		select {
		case batch, ok := <-w.events:
			if !ok {
				for _, dir := range w.watched {
					if _, ok := w.pending[dir]; !ok {
						w.pending[dir] = false
					}
				}
				w.events, w.watched = nil, nil
				w.retry = now.Add(10 * time.Second)
			} else {
				for _, dir := range batch {
					w.pending[dir] = true
				}
			}
		default:
		}
	}
	periodic := !now.Before(w.next)
	if !periodic && len(w.pending) == 0 {
		return
	}
	tabID := p.workspaceFileTreeTab().ID
	revisions := map[string]string{".": root.listing.Revision}
	dirs := []string{"."}
	for dir := range t.outline.Open.All() {
		if f := t.folders[dir]; dir != "." && f != nil && f.loaded && f.listing.Revision != "" {
			dirs = append(dirs, dir)
			revisions[dir] = f.listing.Revision
		}
	}
	slices.Sort(dirs[1:])
	index := t.index
	// A project may have over 100k directories. Only copy native watch
	// candidates and this tick's sample onto the UI thread.
	var indexed []string
	if index != nil {
		indexed = index.Directories
		for dir, rev := range revisions {
			if old, ok := index.Revisions[dir]; ok && !index.Limited && old != rev {
				w.pending[dir] = true
			}
		}
		for _, dir := range indexed {
			if len(dirs) >= projectfiles.WatchLimit {
				break
			}
			if _, ok := revisions[dir]; !ok {
				dirs = append(dirs, dir)
				revisions[dir] = index.Revisions[dir]
			}
		}
	}
	p.syncDirectoryWatch(t, dirs, now)
	// Warm the bounded metadata index only after the visible tree settles.
	if w.preload.IsZero() {
		w.preload = now.Add(time.Second)
	} else if index == nil && !t.indexing && t.indexProblem == "" && !now.Before(w.preload) {
		p.indexWorkspaceFiles(tabID, t)
	}
	check := map[string]string{}
	if periodic {
		w.next = now.Add(workspaceFileRefreshInterval)
		check["."] = revisions["."]
		// Rotate over the complete index as well as expanded levels. Duplicates
		// are harmless and the scan is bounded even on deeply expanded trees.
		total := len(dirs) - 1 + len(indexed)
		for range min(62, total) {
			n := w.cursor % total
			w.cursor = (n + 1) % total
			if n < len(dirs)-1 {
				dir := dirs[n+1]
				check[dir] = revisions[dir]
			} else {
				dir := indexed[n-(len(dirs)-1)]
				if _, ok := revisions[dir]; !ok {
					revisions[dir] = index.Revisions[dir]
				}
				check[dir] = revisions[dir]
			}
			if len(check) == 32 {
				break
			}
		}
	}
	for dir := range w.pending {
		if _, included := check[dir]; !included && len(check) >= 32 {
			break
		}
		force := w.pending[dir]
		delete(w.pending, dir)
		if rev, ok := revisions[dir]; ok {
			check[dir] = rev
			if force {
				check[dir] = ""
			}
		}
	}
	if len(check) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	w.cancel = cancel
	session, branch, seq := t.session, t.branch, t.refreshSeq
	go func() {
		changes, err := p.api().WorkspaceDirectoryUpdates(ctx, session, branch, check)
		var patched *projectfiles.Index
		if len(changes) > 0 {
			patched = projectfiles.PatchIndex(index, changes)
		}
		p.dispatch(func() {
			defer cancel()
			w.cancel = nil
			if ctx.Err() != nil || t.refreshSeq != seq || p.selected != session || p.workspaceActiveFileTree() != t || t.hidden || !p.workspaceResourcesVisible() || p.isWorkspaceSettings() || p.detail.Session.ActiveBranchID != branch {
				return
			}
			if err != nil {
				// A removed directory or replaced ancestor invalidates descendant handles.
				t.diskRevision++
				p.rereadWorkspaceFiles(tabID, t)
				return
			}
			if len(changes) == 0 {
				return
			}
			for dir := range t.folders {
				if dir != "." && !t.workspaceFolderStillListed(changes, dir) {
					t.diskRevision++
					p.rereadWorkspaceFiles(tabID, t)
					return
				}
			}
			for dir, list := range changes {
				if f := t.folders[dir]; f != nil && f.loaded && !f.loading && f.listing.Revision == revisions[dir] {
					p.acceptWorkspaceFolder(t, dir, f, list)
				}
			}
			if _, exists := t.entries[t.selectedPath]; t.selectedPath != "" && !exists {
				target := t.selectedPath
				for target != "." {
					if _, exists := t.entries[target]; exists {
						t.reveal = target
						break
					}
					target = path.Dir(target)
				}
			}
			if t.indexing {
				t.indexCancel()
				t.indexing = false
				t.indexCancel = nil
			}
			if t.index != index {
				patched = nil
			}
			t.index, t.matched, t.indexProblem = patched, "\x00", ""
			if patched == nil && (t.query != "" || t.onlyChanges) {
				p.indexWorkspaceFiles(tabID, t)
			}
		})
	}()
}
