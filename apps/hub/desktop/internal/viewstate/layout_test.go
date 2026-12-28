package viewstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

type sharedPort struct {
	v      hub.WorkspaceView
	writes int
}

func (s *sharedPort) Read(context.Context, string) (hub.WorkspaceView, error) {
	return hub.CloneWorkspaceView(s.v), nil
}
func (s *sharedPort) Save(_ context.Context, v hub.WorkspaceView, rev uint64) (hub.WorkspaceView, error) {
	if rev != s.v.Revision {
		return hub.WorkspaceView{}, hub.ErrWorkspaceViewConflict
	}
	v.Revision++
	s.v = hub.CloneWorkspaceView(v)
	s.writes++
	return v, nil
}

func TestIndependentProfilesAndSharedResources(t *testing.T) {
	ctx := t.Context()
	a, b := filepath.Join(t.TempDir(), "mac"), filepath.Join(t.TempDir(), "phone")
	p := &sharedPort{v: hub.WorkspaceView{SessionID: "s"}}
	mac := New(a, true).Bind()
	v, err := mac.Read(ctx, p, "s")
	if err != nil {
		t.Fatal(err)
	}
	v.Tabs = []hub.WorkspaceTab{
		{ID: "b", Kind: "files", BranchID: "branch", Query: "private", ScrollY: 350, After: "page"},
		{ID: "a", Kind: "tool-diff", BranchID: "branch", URI: "call", Cursor: 43, Dock: "left", DockActive: true},
	}
	v.Width, v.Active, v.Focused = 800, "b", true
	v, err = mac.Save(ctx, p, v)
	if err != nil {
		t.Fatal(err)
	}
	if p.writes != 1 || p.v.Width != 0 || p.v.Focused || p.v.Active != "a" || p.v.Tabs[0].Dock != "" || p.v.Tabs[0].Cursor != 43 || p.v.Tabs[1].Query != "" || p.v.Tabs[1].ScrollY != 0 || p.v.Tabs[1].After != "" {
		t.Fatal("layout leaked to Hub or evidence cursor dropped", p.v)
	}
	mobile := New(b, false).Bind()
	small, err := mobile.Read(ctx, p, "s")
	if err != nil || !reflect.DeepEqual(small, p.v) {
		t.Fatal(small, err)
	}
	small.Width, small.Collapsed = 320, true
	small.Tabs[0].ScrollX = 10
	small, err = mobile.Save(ctx, p, small)
	if err != nil {
		t.Fatal(err)
	}
	v.Width = 720
	v, err = mac.Save(ctx, p, v)
	if err != nil || p.writes != 1 {
		t.Fatal(p.writes, err)
	}
	for dir, want := range map[string]hub.WorkspaceView{a: v, b: small} {
		got, err := New(dir, false).Bind().Read(ctx, p, "s")
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("layout failed to restore", got, want, err)
		}
	}
	small.Tabs = small.Tabs[:1]
	if _, err = mobile.Save(ctx, p, small); err != nil {
		t.Fatal(err)
	}
	v.Tabs = v.Tabs[:1]
	if _, err = mac.Save(ctx, p, v); !errors.Is(err, hub.ErrWorkspaceViewConflict) {
		t.Fatal("stale write", err)
	}
	restored, err := New(a, true).Bind().Read(ctx, p, "s")
	if err != nil || len(restored.Tabs) != 1 || restored.Active != "a" || restored.Width != 720 {
		t.Fatal("closed tab resurrected", restored, err)
	}
}

func TestLayoutImportAndInvalidCache(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "client")
	p := &sharedPort{v: hub.WorkspaceView{SessionID: "s", Revision: 3, Active: "z", Width: 560, Tabs: []hub.WorkspaceTab{{ID: "z", Kind: "files", BranchID: "b", ScrollX: 42}}}}
	v, err := New(dir, true).Bind().Read(ctx, p, "s")
	if err != nil || !reflect.DeepEqual(v, p.v) {
		t.Fatal(v, err)
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, layoutFile), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err = New(dir, false).Bind().Read(ctx, p, "s")
	if err != nil || v.Width != 0 || v.Tabs[0].ScrollX != 0 || p.writes != 0 {
		t.Fatal(v, err)
	}
}

func TestLocalCacheBound(t *testing.T) {
	s := New("", false)
	for i := range maxSessions + 5 {
		s.put(layout{Session: string(rune(500 + i))})
	}
	if len(s.recent) != maxSessions || slices.ContainsFunc(s.recent, func(l layout) bool { return l.Session == string(rune(500)) }) {
		t.Fatal("cache not bounded")
	}
}
