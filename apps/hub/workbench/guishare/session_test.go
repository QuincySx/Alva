package guishare

import (
	"context"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

type fakeShareableWorkspace struct {
	mu       sync.Mutex
	client   *fakeSessionClient
	commands hub.RemoteCommandStore
	dataDir  string
	pending  bool
}

func (w *fakeShareableWorkspace) SessionClient() SessionClient         { return w.client }
func (w *fakeShareableWorkspace) RemoteCommands() hub.RemoteCommandStore { return w.commands }
func (w *fakeShareableWorkspace) DataDirectory() string                { return w.dataDir }
func (w *fakeShareableWorkspace) MayHavePendingInteractions(string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pending
}

type fakeSessionClient struct {
	mu          sync.Mutex
	detail      hub.Detail
	active      bool
	execID      string
	pending     []Interaction
	responded   []InteractionResponse
	stoppedExec string
	sent        []string
}

func (c *fakeSessionClient) Detail(context.Context, string) (hub.Detail, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.detail, nil
}
func (c *fakeSessionClient) History(context.Context, string, uint64, int) ([]hub.HistoryEntry, error) {
	return nil, nil
}
func (c *fakeSessionClient) HistoryBefore(context.Context, string, uint64, int) ([]hub.HistoryEntry, error) {
	return nil, nil
}
func (c *fakeSessionClient) Active(string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.execID, c.active
}
func (c *fakeSessionClient) Send(_ context.Context, _, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, text)
	return nil
}
func (c *fakeSessionClient) Stop(_ context.Context, _, execID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stoppedExec = execID
	c.active = false
	c.execID = ""
	return nil
}
func (c *fakeSessionClient) PendingInteractions(context.Context, string) ([]Interaction, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Interaction(nil), c.pending...), nil
}
func (c *fakeSessionClient) SameInteraction(a, b Interaction) bool { return a.Token == b.Token }
func (c *fakeSessionClient) RespondInteraction(_ context.Context, _ string, _ Interaction, resp InteractionResponse) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.responded = append(c.responded, resp)
	c.pending = nil
	return nil
}

func TestBindAndViewerWithPureShareableWorkspacePort(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	// Nil workspace fails closed.
	if _, _, err := bind(ctx, nil, nil, "sess-1", relay.Config{}); err == nil {
		t.Fatal("expected error binding nil ShareableWorkspace")
	}

	client := &fakeSessionClient{
		detail: hub.Detail{
			Session: hub.Session{
				ID:             "sess-1",
				Title:          "Port decoupled session",
				Workspace:      "/tmp/project",
				ActiveBranchID: "branch-1",
			},
			Branches: []hub.Branch{{ID: "branch-1", Target: hub.Target{EngineID: "alva"}}},
		},
		active: true,
		execID: "exec-1",
		pending: []Interaction{{
			Kind:   InteractionKindPermission,
			Name:   "shell",
			Detail: "Allow running unit tests",
			Token:  "perm-1",
		}},
	}
	ws := &fakeShareableWorkspace{
		client:   client,
		commands: &stubRemoteCommandStore{},
		dataDir:  t.TempDir(),
		pending:  true,
	}

	tab, dir, err := bind(ctx, ws, nil, "sess-1", relay.Config{AllowInput: false})
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	if dir != "/tmp/project" || tab.Label != "Port decoupled session" {
		t.Fatalf("unexpected tab metadata: dir=%q label=%q", dir, tab.Label)
	}
	if got := tab.Activity(ctx); got != relay.TabWaiting {
		t.Fatalf("Activity() = %v, want TabWaiting", got)
	}

	// Verify write-enabled viewer projects permission handle and routes Allow back through SessionClient.
	var decisionHandle string
	in := make(chan syncwire.Action, 4)
	in <- syncwire.Action{Type: "attach", Client: [16]byte{9}}
	v := viewer{service: client, id: "sess-1", branch: "branch-1", write: true, send: func(g syncwire.GUI) bool {
		if g.Type == "state" && g.Handle != "" {
			decisionHandle = g.Handle
			in <- syncwire.Action{Type: "allow", Seq: 1, Handle: decisionHandle}
		}
		return g.Type != "receipt"
	}}
	var j journal
	v.run(ctx, in, &j)
	if decisionHandle == "" {
		t.Fatal("viewer never published permission decision handle")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.responded) != 1 || !client.responded[0].Allow {
		t.Fatalf("expected Allow response routed via SessionClient, got %+v", client.responded)
	}
}

func TestGUIShareNonTestFilesRemainDecoupledFromProduct(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	forbidden := []string{
		"github.com/QuincySx/Alva/apps/hub/product",
		"github.com/QuincySx/Alva/apps/hub/sqlite",
		"github.com/QuincySx/Alva/harness",
		"github.com/QuincySx/Alva/integration/llm",
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			for _, prefix := range forbidden {
				if path == prefix || strings.HasPrefix(path, prefix+"/") {
					t.Fatalf("non-test guishare file %s must not import %s", name, path)
				}
			}
		}
	}
}
