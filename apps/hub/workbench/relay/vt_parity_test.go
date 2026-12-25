//go:build relaybrowser && !novt

package relay

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/chromedp/chromedp"
)

// Replay the isolated QA observation in Chrome at the same byte boundary.
func compareVTBrowser(t *testing.T, events []workbench.VTEvent, want workbench.Screen) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = viewerRoutes(srv.Listener.Addr().String(), false, false, http.NotFoundHandler())
	srv.Start()
	defer srv.Close()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	chrome, cancel := chromedp.NewContext(ctx)
	defer cancel()
	if _, err := chromedp.Run(chrome, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(chrome, chromedp.Evaluate[bool]("RelayVT.open().then(v=>window.qaVT=v);true")); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("!!window.qaVT")); err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		code := fmt.Sprintf("qaVT.resize(%d,%d)", e.Cols, e.Rows)
		if len(e.Data) > 0 {
			code = fmt.Sprintf("qaVT.feed(Uint8Array.from(atob(%q),c=>c.charCodeAt(0)))", base64.StdEncoding.EncodeToString(e.Data))
		}
		if _, err := chromedp.Run(chrome, chromedp.Evaluate[bool](code+";true")); err != nil {
			t.Fatal(err)
		}
	}
	got, err := chromedp.Run(chrome, chromedp.Evaluate[workbench.Screen]("qaVT.screen()"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Lines, want.Lines) || len(got.Runs) != len(want.Runs) || got.CursorX != want.CursorX || got.CursorY != want.CursorY || got.CursorVisible != want.CursorVisible || got.BracketedPaste != want.BracketedPaste || got.ApplicationCursor != want.ApplicationCursor {
		t.Fatal("client and host screen mismatch")
	}
	for i := range want.Runs {
		if !slices.Equal(got.Runs[i], want.Runs[i]) {
			for j := 0; j < min(len(got.Runs[i]), len(want.Runs[i])); j++ {
				a, b := got.Runs[i][j], want.Runs[i][j]
				if a != b {
					a.Text = ""
					b.Text = ""
					t.Fatalf("row %d run %d got %+v want %+v", i, j, a, b)
				}
			}
			t.Fatalf("style mismatch in row %d %d/%d", i, len(got.Runs[i]), len(want.Runs[i]))
		}
	}
	t.Log("Chrome and Go matched text, runs, cursor and input modes")
}
