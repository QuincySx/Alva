// INPUT: Local HTTP fixture, real workspace views and MyGo headless controls.
// OUTPUT: Browser tab reachability, encoded text, clickable links, history and request cancellation regressions.
// POS: [L7 Hub UI tests] Uses loopback HTTP with no external pages, browser process or native WebView.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkspaceBrowserResourceNavigationAndCancellation(t *testing.T) {
	p, session := resourcePageFixture(t)
	var fetched atomic.Int32
	started, canceled := make(chan struct{}), make(chan struct{})
	// This valid input expands beyond the input limit when its path is escaped.
	initialPath := "/" + strings.Repeat("文", 500)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched.Add(1)
		switch r.URL.Path {
		case initialPath:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<title>资料页</title><p>你好<strong>世界</strong>！</p><a href="/encoded">下一页</a><a href="/slow">慢页面</a><script>内部脚本</script>`)
		case "/encoded":
			w.Header().Set("Content-Type", "text/plain; charset=gbk")
			_, _ = w.Write([]byte{0xc4, 0xe3, 0xba, 0xc3}) // 你好
		case "/slow":
			close(started)
			<-r.Context().Done()
			close(canceled)
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		p.closeWorkspaceResources()
		p.webReader.reads.Wait()
	})
	tester := resourceTester(p, 1240, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.setPane("handoffs")
	connectionClick(t, tester, "Open resource workspace")
	connectionClick(t, tester, "Open resource tab")
	if err := tester.ChooseMenuItem("浏览器"); err != nil {
		t.Fatal(err)
	}
	if fetched.Load() != 0 {
		t.Fatal("opening the reader navigated before an address was supplied")
	}
	if _, ok := tester.Find("Website address"); !ok || tester.HasText("输入网址，查看网页正文和链接。") {
		t.Fatal("empty reader should offer the address control without a helper paragraph", tester.Texts())
	}
	connectionType(t, tester, "Website address", server.URL+initialPath)
	connectionClick(t, tester, "打开网址")
	settleResource(t, p, tester, func() bool { return tester.HasText("你好世界！") })
	if !tester.HasText("资料页") || tester.HasText("内部脚本") || p.pane != "handoffs" || p.selected != session.ID {
		t.Fatal("resource read did not preserve the main pane or returned the wrong visible text", tester.Texts())
	}
	connectionClick(t, tester, "下一页")
	settleResource(t, p, tester, func() bool { return tester.HasText("你好") })
	connectionClick(t, tester, "后退")
	if !tester.HasText("你好世界！") {
		t.Fatal("back did not restore the first page")
	}
	connectionClick(t, tester, "前进")
	if !tester.HasText("你好") || fetched.Load() != 2 {
		t.Fatal("forward did not reuse the previously read page", fetched.Load())
	}
	connectionClick(t, tester, "后退")
	connectionClick(t, tester, "慢页面")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture did not receive the slow read")
	}
	connectionClick(t, tester, "Open resource tab")
	if err := tester.ChooseMenuItem("后台 Agent"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("switching the resource tab left its HTTP request running")
	}
	connectionClick(t, tester, "Select resource 浏览器")
	initialAddress := server.URL + (&url.URL{Path: initialPath}).EscapedPath()
	if !tester.HasText("你好世界！") || len(p.webReader.history) != 2 || p.webReader.cancel != nil || p.webReader.address != initialAddress {
		t.Fatal("returning to the reader lost history or restored a canceled read", tester.Texts())
	}
	connectionClick(t, tester, "Close resource 浏览器")
	if len(p.webReader.history) != 0 || p.webReader.address != "" {
		t.Fatal("closing the reader retained stale history")
	}
}
