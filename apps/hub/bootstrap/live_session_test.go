package bootstrap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
)

// createLive creates a session and turns durable waits off so a test can
// exercise the in-process approval and question path.
func createLive(service *product.HubService, ctx context.Context, title, workspace string) (hub.Session, error) {
	session, err := service.Create(ctx, title, workspace)
	if err != nil {
		return session, err
	}
	return session, service.EnableDurableWaits(ctx, session.ID, false)
}

func TestNewSessionsDefaultToDurableWaits(t *testing.T) {
	t.Parallel()
	a, err := Open(t.Context(), waitConfig(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()
	session, err := a.Service.Create(t.Context(), "default waits", "")
	if err != nil {
		t.Fatal(err)
	}
	settings, err := a.Service.Store.Settings(t.Context(), session.ID)
	if err != nil || !settings.DurableWaits {
		t.Fatal("a new session must start with durable waits on", err)
	}
	view, err := a.Service.Waits(t.Context(), session.ID)
	if err != nil || !view.Enabled {
		t.Fatal("the wait view must report the default", err)
	}
}

func TestNewSessionsDefaultToBuiltInShellWithAskApproval(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	workspace := t.TempDir()
	marker := filepath.Join(workspace, "ran.txt")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			waitReply(w, "execute_shell", `{"command":"printf ran > ran.txt"}`, "")
			return
		}
		waitReply(w, "", "", "done")
	}))
	defer server.Close()
	a, err := Open(ctx, waitConfig(t, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()
	session, err := a.Service.Create(ctx, "default shell", workspace)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := a.Service.EffectiveSettings(ctx, session.ID)
	if err != nil || !effective.Tools.Shell.Enabled || !effective.Tools.Shell.HostAccessApproved || effective.Tools.Shell.Executable != "" {
		t.Fatalf("new session did not resolve built-in default shell: %+v err=%v", effective.Tools.Shell, err)
	}
	if _, err = a.Service.Submit(ctx, session.ID, "run a shell command", nil); err != nil {
		t.Fatal(err)
	}
	view := waitStatus(t, a, session.ID, engine.Waiting)
	if len(view.Snapshot.State.Requests) != 1 || view.Snapshot.State.Requests[0].Kind != "approval" {
		t.Fatalf("default shell did not ask for approval: %+v", view)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("default shell executed command before approval")
	}
	if _, err = a.Service.Settings.SetEnabled(ctx, product.SettingsScope{App: true}, hub.CapabilityShell, "", false); err != nil {
		t.Fatal(err)
	}
	disabled, err := a.Service.EffectiveSettings(ctx, session.ID)
	if err != nil || disabled.Tools.Shell.Enabled || disabled.Tools.Shell.HostAccessApproved {
		t.Fatalf("disabling built-in shell did not take effect: %+v err=%v", disabled.Tools.Shell, err)
	}
}
