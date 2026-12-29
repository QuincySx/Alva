//go:build desktop

package hubdesktop

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceMemoryUsesLauncherProfile(t *testing.T) {
	profile := t.TempDir()
	client := &desktopapi.Client{Description: desktopapi.Description{DataDirectory: t.TempDir()}}
	page := &NativePage{client: client, resourceWindows: &nativeWindows{profileDirectory: profile}}
	if got := page.modesDir(); got != filepath.Join(profile, "modes") {
		t.Fatalf("local profile changed by host description: %s", got)
	}
}

func TestWorkspaceMemoryKeepsUnicodeTitlesAndFollowsSelectedDirectory(t *testing.T) {
	s := defaultModelFixture(t)
	saveDefaultModelConnection(t, s, "fixture", "test")
	first, err := s.CreateWithRoute(t.Context(), "春季", t.TempDir(), s.NewTaskRoute().Target)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateWithRoute(t.Context(), "秋季", t.TempDir(), s.NewTaskRoute().Target)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.ctx = t.Context()
	u := ui.NewTester(workspaceStaticView(p), 1280, 860)
	u.Frame()
	selectTask := func(id string) {
		t.Helper()
		p.selectSession(id)
		waitWorkspace(t, p, u, func() bool { return p.detail.Session.ID == id && !p.busy })
		if !p.modes.memoryOpen {
			connectionClick(t, u, "记忆管理")
		}
		connectionClick(t, u, "Switch memory scope 项目记忆")
	}
	add := func(title, value string) {
		t.Helper()
		connectionType(t, u, "记忆标题", title)
		connectionType(t, u, "记忆内容", value)
		connectionClick(t, u, "添加")
		u.Frame()
	}
	selectTask(first.ID)
	add("交接代号", "A-345")
	add("集合地点", "T-125")
	if !u.HasText("交接代号") || !u.HasText("集合地点") {
		t.Fatal("adding a Chinese title replaced an unrelated entry")
	}
	connectionType(t, u, "记忆标题", "未保存的标题")
	connectionClick(t, u, "Switch memory scope 个人记忆")
	if p.modes.memoryTitle != "" {
		t.Fatal("draft crossed memory scope")
	}
	add("饮品偏好", "TEA-819")
	add("座位偏好", "WINDOW-486")
	connectionClick(t, u, "Switch memory scope 项目记忆")
	selectTask(other.ID)
	if u.HasText("交接代号") || p.modes.memoryTitle != "" || len(p.modes.memory.List(product.MemoryScopeProject)) != 0 {
		t.Fatal("project entries or draft crossed to another workspace")
	}
	connectionClick(t, u, "Switch memory scope 个人记忆")
	if !u.HasText("饮品偏好") || !u.HasText("座位偏好") {
		t.Fatal("personal entries lost")
	}
	selectTask(first.ID)
	if p.modes.memoryTitle != "未保存的标题" || !u.HasText("交接代号") {
		t.Fatal("return did not restore original memory and draft")
	}
	connectionClick(t, u, "删除记忆 交接代号")
	idx, err := product.OpenWorkspaceMemoryIndex(p.modesDir(), first.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	if snap := idx.StartupSnapshot(first.ID, true); strings.Contains(snap, "A-345") || !strings.Contains(snap, "T-125") || !strings.Contains(snap, "TEA-819") || !strings.Contains(snap, "WINDOW-486") {
		t.Fatalf("unexpected snapshot after reopening: %s", snap)
	}
}
