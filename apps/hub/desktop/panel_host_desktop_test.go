//go:build desktop

package hubdesktop

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/ailoom"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

type mockRightPanelHost struct {
	ctx       context.Context
	root      string
	sessionID string
	branchID  string
	loaded    bool
	dark      bool
	busy      bool
	canSubmit bool
	unavail   map[string]bool

	mu        sync.Mutex
	drafts    []string
	opened    []hub.WorkspaceTab
	submitted []product.ArtifactFeedbackSubmitRequest
	dispatchC chan func()
}

func newMockRightPanelHost(ctx context.Context, root string) *mockRightPanelHost {
	return &mockRightPanelHost{
		ctx:       ctx,
		root:      root,
		sessionID: "mock-session-1",
		branchID:  "mock-branch-1",
		loaded:    true,
		canSubmit: true,
		dispatchC: make(chan func(), 64),
	}
}

func (m *mockRightPanelHost) Context() context.Context { return m.ctx }
func (m *mockRightPanelHost) Dispatch(fn func()) {
	if fn != nil {
		m.dispatchC <- fn
	}
}
func (m *mockRightPanelHost) Invalidate()           {}
func (m *mockRightPanelHost) WorkspaceRoot() string { return m.root }
func (m *mockRightPanelHost) StageDraft(text string) bool {
	if text == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.drafts = append(m.drafts, text)
	return true
}
func (m *mockRightPanelHost) WatchDirectories(ctx context.Context, _, _ string, _ []string, _ func([]string)) error {
	<-ctx.Done()
	return ctx.Err()
}
func (m *mockRightPanelHost) OpenTab(tab hub.WorkspaceTab, _ bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opened = append(m.opened, tab)
}
func (m *mockRightPanelHost) ResourceSessionLoaded() bool { return m.loaded }
func (m *mockRightPanelHost) Unavailable(kind string) bool {
	if m.unavail == nil {
		return false
	}
	return m.unavail[kind]
}
func (m *mockRightPanelHost) IsDark() bool                               { return m.dark }
func (m *mockRightPanelHost) StaticHTMLPreviewOpener() htmlPreviewOpener { return nil }
func (m *mockRightPanelHost) NewHTMLPreview(open htmlPreviewOpener) *pluginHTMLPreview {
	h := newPluginHTMLPreview(nil, open)
	h.dispatch = m.Dispatch
	return h
}
func (m *mockRightPanelHost) SubmitArtifactFeedback(_ context.Context, req product.ArtifactFeedbackSubmitRequest) (product.ArtifactFeedbackSubmitResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.submitted = append(m.submitted, req)
	return product.ArtifactFeedbackSubmitResult{Routed: "turn"}, nil
}
func (m *mockRightPanelHost) SessionID() string       { return m.sessionID }
func (m *mockRightPanelHost) BranchID() string        { return m.branchID }
func (m *mockRightPanelHost) CanSubmitFeedback() bool { return m.canSubmit }
func (m *mockRightPanelHost) IsBusy() bool            { return m.busy }

func (m *mockRightPanelHost) drainDispatch(t *testing.T, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		select {
		case fn := <-m.dispatchC:
			fn()
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func TestRightPanelHostPureMockStageDraftAndAutoOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	root := t.TempDir()
	if _, err := ailoom.Write(root, ".ailoom/notes/intro.md", "Intro", "hello from pure host"); err != nil {
		t.Fatal(err)
	}
	host := newMockRightPanelHost(ctx, root)
	plugin := BindWorkspaceAiloomPanel(host)
	defer plugin.Stop()

	if plugin.ID != workspaceAiloomPanelID || len(plugin.Views) != 1 {
		t.Fatalf("unexpected ailoom plugin descriptor: %+v", plugin)
	}

	// 1) Observe baseline first, then mutate workspace to trigger OpenTab through pure RightPanelHost (zero NativePage!).
	plugin.Observe()
	host.drainDispatch(t, 120*time.Millisecond)
	host.mu.Lock()
	initialOpens := len(host.opened)
	host.mu.Unlock()
	if initialOpens != 0 {
		t.Fatalf("baseline observe unexpectedly opened tabs: %d", initialOpens)
	}

	if _, err := ailoom.Write(root, ".ailoom/notes/updated.md", "Updated", "trigger auto-open"); err != nil {
		t.Fatal(err)
	}
	// Trigger immediate observe after workspace change by resetting poll interval via a second tracker test
	// and verify StageDraft directly by rendering the panel view into a standalone MyGo tester without NativePage.
	tab := &hub.WorkspaceTab{Kind: workspaceAiloomViewKind, Title: workspaceAiloomPanelName, BranchID: host.BranchID()}
	plugin.Views[0].Load(tab)
	host.drainDispatch(t, 200*time.Millisecond)

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		plugin.Views[0].Build(c, tab)
	}, 960, 640)
	if !view.HasText("引用到对话") {
		t.Fatal("expected ailoom panel built on pure mock RightPanelHost to render 引用到对话 button")
	}
	connectionClick(t, view, "引用到对话")
	host.mu.Lock()
	drafts := slices.Clone(host.drafts)
	host.mu.Unlock()
	if len(drafts) != 1 || !strings.Contains(drafts[0], "参考知识库：") {
		t.Fatalf("StageDraft did not receive expected citation through RightPanelHost: %v", drafts)
	}

	// Verify auto-open tracker calls host.OpenTab cleanly without NativePage.
	tracker := panels.NewTracker(workspaceAiloomViewKind, workspaceAiloomPanelName)
	digest := "v1"
	scan := func(_ context.Context, _ string) (string, error) { return digest, nil }
	tracker.Observe(host, scan, nil)
	host.drainDispatch(t, 80*time.Millisecond)
	digest = "v2"
	tracker.Invalidate()
	tracker.Observe(host, scan, nil)
	host.drainDispatch(t, 80*time.Millisecond)
	host.mu.Lock()
	opened := slices.Clone(host.opened)
	host.mu.Unlock()
	if len(opened) != 1 || opened[0].Kind != workspaceAiloomViewKind || opened[0].BranchID != host.BranchID() {
		t.Fatalf("auto-open tracker did not open tab via RightPanelHost: %+v", opened)
	}
}

func TestRightPanelHostMinimalModeOmitsBuiltinFeaturePanels(t *testing.T) {
	p, _ := resourcePageFixture(t)
	p.OmitBuiltinFeaturePanels()

	var ids []string
	for _, desc := range p.RightPanelPlugins() {
		ids = append(ids, desc.ID)
	}
	for _, omitted := range []string{workspaceAiloomPanelID, workspaceSmallPenPanelID, workspaceArtideckPanelID} {
		if slices.Contains(ids, omitted) {
			t.Fatalf("minimal mode retained builtin feature panel %s in %v", omitted, ids)
		}
	}
	for _, core := range []string{"right.files", "right.git", "right.browser", "right.team", "right.activity"} {
		if !slices.Contains(ids, core) {
			t.Fatalf("minimal mode dropped core panel %s from %v", core, ids)
		}
	}
	for _, kind := range []string{workspaceAiloomViewKind, workspaceSmallPenViewKind, workspaceArtideckViewKind} {
		if !p.resourcePanels.unavailable(kind) {
			t.Fatalf("omitted feature view %q should report unavailable", kind)
		}
	}

	// Verify NewMinimalNativePage omits builtin feature panels out of the box.
	minimal := NewMinimalNativePage(p.Service)
	for _, desc := range minimal.RightPanelPlugins() {
		if isBuiltinFeaturePanelID(desc.ID) {
			t.Fatalf("NewMinimalNativePage mounted builtin feature panel %s", desc.ID)
		}
	}
}

func TestRightPanelHostFeatureFilesDoNotReferenceNativePage(t *testing.T) {
	fset := token.NewFileSet()
	for _, name := range []string{
		"internal/panels/knowledge/panel_desktop.go",
		"workspace_smallpen_panel_desktop.go",
		"internal/panels/artifacts/panel_desktop.go",
	} {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if ident, ok := n.(*ast.Ident); ok && ident.Name == "NativePage" {
				t.Errorf("%s still references NativePage at %s", name, fset.Position(ident.Pos()))
			}
			return true
		})
	}
}
