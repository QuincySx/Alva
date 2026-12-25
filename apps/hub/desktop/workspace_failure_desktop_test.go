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

	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

// Start at the HTTP boundary so a changed provider diagnostic cannot silently
// turn the visible message back into a transport error.
func TestWorkspaceModelFailureRecovery(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body, want string
	}{
		{"unauthorized", 401, `{"error":{"message":"private-body"}}`, "密钥"},
		{"context", 400, `{"error":{"code":"context_length_exceeded","message":"private-body"}}`, "超出模型的上下文"},
		{"bad-request", 400, `{"error":{"message":"maximum context length exceeded","type":"invalid_request_error"}}`, "检查模型参数"},
		{"network", 0, "", "检查网络"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			if tc.status == 0 {
				server.Close()
			}
			app, err := bootstrap.Open(t.Context(), bootstrap.Config{OpenStores: bootstrap.LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: server.URL, Model: "fixture", HTTPClient: server.Client()}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := app.Close(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			p := NewNativePage(app.Service)
			x := workspaceShellTester(p, 960, 710)
			connectionClick(t, x, "Message")
			x.Type("整理会议记录")
			connectionClick(t, x, "Send")
			waitWorkspace(t, p, x, func() bool {
				return p.detail.Session.Status == engine.Failed && !p.busy && !app.Runtime.HasActive() && len(p.transcriptRows) >= 2
			})
			x.Frame()
			kittest.Screenshot(t, x, "failure-"+tc.name)
			shown := strings.Join(x.Texts(), " ")
			if !strings.Contains(shown, tc.want) || strings.Contains(shown, "model endpoint") || strings.Contains(shown, "private-body") || strings.Contains(shown, "model HTTP") {
				t.Fatalf("missing actionable error: %s", shown)
			}
			if tc.name == "bad-request" && strings.Contains(shown, "超出模型的上下文") {
				t.Fatal("inferred context limit from untrusted prose")
			}
			before := calls.Load()
			if tc.status == 401 {
				connectionClick(t, x, "模型与连接")
				settleConnections(t, p, x)
				if p.pane != "connections" {
					t.Fatal("did not reach connections")
				}
			} else {
				connectionClick(t, x, "编辑重试")
				if p.thread.editText != "整理会议记录" || p.thread.editTurn == "" {
					t.Fatal("did not restore the failed input for review")
				}
			}
			if calls.Load() != before || app.Runtime.HasActive() {
				t.Fatal("review action replayed a request")
			}
		})
	}
}

func TestWorkspaceModelFailureLeavesNonErrorsAlone(t *testing.T) {
	const raw = "credential: model endpoint returned HTTP 401"
	for _, block := range []product.Block{
		{Kind: product.BlockKindUser, Text: raw},
		{Kind: product.BlockKindReply, Text: raw},
		{Kind: product.BlockKindTool, Name: "error", Text: raw},
		{Kind: product.BlockKindStatus, Name: "notice", Text: raw},
		{Kind: product.BlockKindStatus, Name: "error", Text: raw + "\nadditional cleanup failure"},
	} {
		if text, show := workspaceConversationText(block); !show || text != block.Text {
			t.Fatalf("changed unrelated fact: %q", text)
		}
	}
}
