// Package viewstate keeps display preferences local to a client. The Hub
// remains authoritative for the membership and identity of resource tabs.
package viewstate

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

type Port interface {
	Read(context.Context, string) (hub.WorkspaceView, error)
	Save(context.Context, hub.WorkspaceView, uint64) (hub.WorkspaceView, error)
}

type position struct {
	ID, Dock               string
	Selected               bool
	X, Y                   float32
	Revision, Query, After string
	Offset                 int64
	Cursor, HighWater      uint64
}

// Command and tool-diff cursors identify committed evidence. All other
// cursors are the reader's position within an already identified resource.
func evidenceCursor(t hub.WorkspaceTab) bool {
	return t.Kind == "tool-diff" || t.Kind == "command-output"
}

func revision(t hub.WorkspaceTab) string {
	if t.File != nil {
		return t.File.Revision
	}
	return ""
}

type layout struct {
	Session, Active    string
	Collapsed, Focused bool
	Width              float32
	Tabs               []position
}

func capture(v hub.WorkspaceView) layout {
	l := layout{Session: v.SessionID, Active: v.Active, Collapsed: v.Collapsed, Focused: v.Focused, Width: v.Width}
	for _, t := range v.Tabs {
		l.Tabs = append(l.Tabs, position{
			ID: t.ID, Dock: t.Dock, Selected: t.DockActive, X: t.ScrollX, Y: t.ScrollY,
			Revision: revision(t), Query: t.Query, After: t.After,
			Offset: t.Offset, Cursor: t.Cursor, HighWater: t.HighWater,
		})
	}
	return l
}

// The existing wire format requires an active tab. Use a deterministic
// placeholder and stable order so changing focus or docking is local only.
func resources(v hub.WorkspaceView) hub.WorkspaceView {
	r := hub.WorkspaceView{SessionID: v.SessionID, Revision: v.Revision, Tabs: hub.CloneWorkspaceView(v).Tabs}
	for i := range r.Tabs {
		t := &r.Tabs[i]
		t.Dock, t.DockActive, t.ScrollX, t.ScrollY = "", false, 0, 0
		t.Query, t.After, t.Offset, t.HighWater = "", "", 0, 0
		if !evidenceCursor(*t) {
			t.Cursor = 0
		}
	}
	slices.SortFunc(r.Tabs, func(a, b hub.WorkspaceTab) int { return strings.Compare(a.ID, b.ID) })
	if len(r.Tabs) > 0 {
		r.Active = r.Tabs[0].ID
	}
	return r
}

// Only join on tab IDs returned by this session's Hub. Cached layout can
// neither resurrect a closed tab nor supply a file path or a branch.
func (l layout) apply(v hub.WorkspaceView) hub.WorkspaceView {
	if l.Session != v.SessionID {
		return v
	}
	out := resources(v)
	out.Width, out.Collapsed, out.Focused = l.Width, l.Collapsed, l.Focused
	tabs := out.Tabs
	out.Tabs = nil
	seen := make(map[string]bool)
	for _, pos := range l.Tabs {
		for _, t := range tabs {
			if pos.ID != t.ID || seen[t.ID] {
				continue
			}
			t.Dock, t.DockActive = pos.Dock, pos.Selected
			if pos.Revision == revision(t) && (!evidenceCursor(t) || t.Cursor == pos.Cursor) {
				t.ScrollX, t.ScrollY = pos.X, pos.Y
				t.Query, t.After, t.Offset, t.HighWater = pos.Query, pos.After, pos.Offset, pos.HighWater
				if !evidenceCursor(t) {
					t.Cursor = pos.Cursor
				}
			}
			out.Tabs = append(out.Tabs, t)
			seen[t.ID] = true
			if t.ID == l.Active {
				out.Active = t.ID
			}
		}
	}
	for _, t := range tabs {
		if !seen[t.ID] {
			out.Tabs = append(out.Tabs, t)
		}
	}
	if out.Validate() != nil {
		return resources(v)
	}
	return out
}

// One binding per open view. The desktop serializes loads and saves for
// that view. Other windows share the local cache, never this baseline.
type Binding struct {
	store  *Store
	shared hub.WorkspaceView
}

func (s *Store) Bind() *Binding { return &Binding{store: s} }

func (b *Binding) Read(ctx context.Context, p Port, id string) (hub.WorkspaceView, error) {
	v, err := p.Read(ctx, id)
	if err != nil {
		return hub.WorkspaceView{}, err
	}
	if v.SessionID != id || v.Validate() != nil {
		return hub.WorkspaceView{}, hub.ErrWorkspaceViewConflict
	}
	b.shared = resources(v)
	l, ok := b.store.get(id)
	if !ok {
		// A local desktop upgrading from a combined record can retain its layout.
		if b.store.importDesktop {
			return v, nil
		}
		return resources(v), nil
	}
	return l.apply(v), nil
}

func (b *Binding) Save(ctx context.Context, p Port, v hub.WorkspaceView) (hub.WorkspaceView, error) {
	if err := ctx.Err(); err != nil {
		return hub.WorkspaceView{}, err
	}
	if err := v.Validate(); err != nil {
		return hub.WorkspaceView{}, err
	}
	if b.shared.SessionID != v.SessionID || b.shared.Revision != v.Revision {
		return hub.WorkspaceView{}, hub.ErrWorkspaceViewConflict
	}
	next := resources(v)
	if !reflect.DeepEqual(next, b.shared) {
		saved, err := p.Save(ctx, next, v.Revision)
		if err != nil {
			return hub.WorkspaceView{}, err
		}
		b.shared = resources(saved)
		v.Revision = saved.Revision
	}
	b.store.put(capture(v))
	return v, nil
}
