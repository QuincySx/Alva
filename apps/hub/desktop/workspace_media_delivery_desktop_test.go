//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/egoist/mygo/ui"
)

func TestMediaPreviewAndAdmissionUseSameRecipient(t *testing.T) {
	for _, tc := range []struct {
		name                string
		launch, image, home bool
	}{
		{name: "saved account"},
		{name: "home to session", home: true},
		{name: "explicit provider", launch: true},
		{name: "explicit vision provider", launch: true, image: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a, b, main atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/A":
					a.Add(1)
				case "/B":
					b.Add(1)
				case "/main":
					main.Add(1)
				default:
					t.Error("unexpected recipient", r.URL.Path)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"blue\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			ctx := t.Context()
			config := bootstrap.Config{OpenStores: bootstrap.LocalStores, DataDirectory: filepath.Join(t.TempDir(), "data"), Demo: !tc.launch}
			if tc.launch {
				config.ProviderKind = provider.OpenAIChatKind
				config.Provider = provider.Config{Model: "main", Endpoint: server.URL + "/main"}
				config.ImageCapable = tc.image
			}
			app, err := bootstrap.Open(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := app.Close(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			svc := app.Service
			save := func(account string) hub.ModelConnection {
				entry, err := svc.Connections.Save(ctx, hub.ConnectionUpdate{Name: account, Protocol: "openai_chat", Endpoint: server.URL + "/" + account, Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "shared", Enabled: true, ImageCapable: account != "main"}}})
				if err != nil {
					t.Fatal(err)
				}
				return entry
			}
			target := svc.DefaultTarget
			if !tc.launch {
				c := save("main")
				target = c.Target(c.Models[0])
			}
			first, second := save("A"), save("B")
			reader := func(c hub.ModelConnection) {
				scope := product.SettingsScope{App: true}
				view, err := svc.Settings.Load(ctx, scope)
				if err != nil {
					t.Fatal(err)
				}
				want := view.Capabilities
				want.MediaFallback.Image = c.Reader(c.Models[0])
				if _, err := svc.Settings.Save(ctx, scope, product.SectionMedia, view.Fingerprints[product.SectionMedia], want); err != nil {
					t.Fatal(err)
				}
			}
			reader(first)
			p := NewNativePage(svc)
			tester := ui.NewTester(workspaceStaticView(p), 1100, 820)
			if tc.home {
				p.loadWorkspaceDraft()
				waitWorkspace(t, p, tester, func() bool { return p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known })
				p.composer.target = target
			} else {
				sess, err := svc.CreateWithRoute(ctx, "图像", t.TempDir(), target)
				if err != nil {
					t.Fatal(err)
				}
				p.selectSession(sess.ID)
				waitWorkspace(t, p, tester, func() bool {
					return p.detail.Session.ID == sess.ID && p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known && !p.polling
				})
			}
			if err := tester.Click("Message"); err != nil {
				t.Fatal(err)
			}
			tester.Type("看这张图")
			file, err := svc.CaptureComposerImage(ctx, p.workspaceComposerDraftScope(), workspaceTransferPNG(t))
			if err != nil {
				t.Fatal(err)
			}
			p.retainWorkspaceComposerFiles(p.selected, []hub.ComposerFile{file})
			waitWorkspace(t, p, tester, func() bool { return p.mediaPreview == nil || !p.mediaPreview.loading })
			if tc.image {
				if routes := p.composerMediaRoutes(); len(routes) != 0 {
					t.Fatal("capable route has a reader", routes)
				}
				return
			}
			visible := func(name string) bool { _, ok := tester.Find("图片识别 · " + name + " · shared"); return ok }
			if !visible("A") {
				t.Fatal("missing disclosure for the original reader", p.composerMediaRoutes())
			}
			// A different settings editor changes the reader to a second account
			// with the same model ID. No tap on Send approved that new destination.
			reader(second)
			if err := tester.Click("Send"); err != nil {
				t.Fatal(err)
			}
			waitWorkspace(t, p, tester, func() bool {
				return !p.busy && !app.Runtime.HasActive() && (p.problem != "" || len(p.composerFiles[p.selected]) == 0)
			})
			if a.Load() != 0 || b.Load() != 0 || main.Load() != 0 || p.model.Draft != "看这张图" || len(p.composerFiles[p.selected]) != 1 || !strings.Contains(p.problem, "已变更") {
				t.Fatal("reader change consumed draft or sent attachment", a.Load(), b.Load(), main.Load(), p.problem)
			}
			waitWorkspace(t, p, tester, func() bool { return visible("B") })
			if err := tester.Click("Send"); err != nil {
				t.Fatal(err)
			}
			waitWorkspace(t, p, tester, func() bool { return !p.busy && !app.Runtime.HasActive() && len(p.composerFiles[p.selected]) == 0 })
			if a.Load() != 0 || b.Load() != 1 || main.Load() != 1 {
				t.Fatal("fresh confirmation did not send exactly once", a.Load(), b.Load(), main.Load(), p.problem)
			}
		})
	}
}
