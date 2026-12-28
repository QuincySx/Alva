//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/webreader"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceBrowserScreenshots(t *testing.T) {
	if os.Getenv("ALVA_CHAT_SCREENSHOT_DIR") == "" {
		t.Skip("optional website panel captures")
	}
	p, v := browserPanelFixture(t)
	r := &p.webReader
	shot := func(name string) {
		for _, size := range []struct {
			w, h   int
			suffix string
		}{{416, 530, ""}, {294, 440, "-narrow"}, {920, 560, "-wide"}} {
			stem := name + size.suffix
			if stem == "article-narrow" {
				stem = "narrow" // Existing desktop_review.py entry.
			}
			v.SetSize(size.w, size.h)
			v.Frame()
			v.Frame()
			saveChatScreenshot(t, v, stem+"-light.png")
			v.SetDark(true)
			saveChatScreenshot(t, v, stem+"-dark.png")
			v.SetDark(false)
		}
	}
	shot("start")
	p.browseWorkspaceURL("file:///invalid")
	shot("invalid")
	r.addressError = ""
	r.target, r.address = "https://docs.example.test/editor", "https://docs.example.test/editor"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.cancel, r.started = cancel, time.Now().Add(-6*time.Second)
	shot("loading")
	cancel()
	<-ctx.Done()
	r.cancel, r.problem = nil, "网页响应超时"
	shot("timeout")
	r.problem = ""
	r.history = []webreader.Document{{Address: r.target, Title: "项目手册", Text: "正在加载…"}}
	shot("placeholder")
	r.history[0].Text = "每个工作树都有自己的会话和文件视图。在项目栏切换分支时，编辑中的内容会保留在原工作树。\n\n常用操作\n\n在文件树中选择文件，可以预览它的内容。双击文件，会在新标签中打开。"
	r.history[0].Links = []webreader.Link{{Title: "工作树与分支", Address: "https://docs.example.test/branches"}, {Title: "文件快捷键", Address: "https://docs.example.test/keys"}}
	shot("article")
	r.history[0].Address += "/getting-started/working-with-local-and-remote-folders?key=hidden#private"
	r.restore(0)
	shot("browser-long-address")
	r.history = append([]webreader.Document{{Address: "https://docs.example.test/", Title: "首页"}}, r.history...)
	r.index = 1
	shot("history")
	r.inspecting = true
	r.picked = &browserPickedElement{Tag: "p", Selector: "main > p:nth-of-type(1)", Text: strings.Split(r.history[1].Text, "\n\n")[0]}
	shot("selection")
}

func TestWorkspaceBrowserCompactToolbarAndStablePicking(t *testing.T) {
	p, v := browserPanelFixture(t)
	r := &p.webReader
	const address = "https://docs.example.test/editor"
	r.target, r.address = address, address
	r.history = []webreader.Document{{Address: address, Title: "项目手册", Text: "第一段正文\n\n常用操作", Links: []webreader.Link{{Title: "工作树与分支", Address: "https://docs.example.test/branches?token=secret"}}}}
	v.SetSize(294, 440)
	v.Frame()
	v.Frame()
	requireVisible := func(name string) ui.Rect {
		t.Helper()
		rect, ok := v.Find(name)
		if !ok || rect.W <= 0 || rect.H <= 0 || rect.X < 0 || rect.Y < 0 || rect.X+rect.W > 294 || rect.Y+rect.H > 440 {
			t.Fatalf("missing or clipped %q: %+v", name, rect)
		}
		return rect
	}
	if _, ok := v.Find("后退"); ok {
		t.Fatal("no navigation history should take no space")
	}
	location, inspect := requireVisible("Website address"), requireVisible("拾取页面元素")
	if location.W < 160 || inspect.Y >= location.Y+location.H {
		t.Fatal("narrow single-page toolbar should keep a full address and actions on one row", location, inspect)
	}
	connectionClick(t, v, "拾取页面元素")
	para, link := requireVisible("拾取元素 p"), requireVisible("拾取元素 a")
	v.Move(para.X+6, para.Y+para.H/2)
	if after := requireVisible("拾取元素 a"); after != link {
		t.Fatal("hover moved the next click target", link, after)
	}
	connectionClick(t, v, "拾取元素 a")
	v.Frame()
	requireVisible("问选中元素")
	requireVisible("引用选中元素")
	requireVisible("取消选中")
	connectionClick(t, v, "引用选中元素")
	if !strings.Contains(p.model.Draft, "https://docs.example.test/branches") || strings.Contains(p.model.Draft, "secret") || r.inspecting || r.picked != nil || len(v.OpenedURLs()) != 0 {
		t.Fatal("picking a link should stage only the sanitized citation")
	}
}

func TestWorkspaceBrowserNarrowRecoveryAndHistory(t *testing.T) {
	p, v := browserPanelFixture(t)
	r := &p.webReader
	first, second := "https://docs.example.test/", "https://docs.example.test/details"
	r.history = []webreader.Document{{Address: first, Text: "首页"}, {Address: second, Text: "第二页"}}
	r.restore(1)
	v.SetSize(244, 320)
	v.Frame()
	v.Frame()
	input, _ := v.Find("Website address")
	back, _ := v.Find("后退")
	if input.W < 176 || back.Y < input.Y+input.H {
		t.Fatal("narrow history controls must leave address on its own line", input, back)
	}
	connectionClick(t, v, "后退")
	connectionClick(t, v, "前进")
	if r.address != second {
		t.Fatal("forward did not restore selected page")
	}
	r.problem = "网页响应超时"
	v.Frame()
	for _, name := range []string{"重试", "在系统浏览器中打开"} {
		rect, ok := v.Find(name)
		if !ok || rect.X < 0 || rect.X+rect.W > 244 || rect.Y+rect.H > 320 {
			t.Fatalf("recovery action %q outside browser: %+v", name, rect)
		}
	}
}

func TestWorkspaceBrowserLongAddressPreviewKeepsNavigationTarget(t *testing.T) {
	p, v := browserPanelFixture(t)
	r := &p.webReader
	const target = "https://docs.example.test/reader?token=secret#private"
	r.history = []webreader.Document{{Address: target, Title: "文档", Text: "正文"}}
	r.restore(0)
	v.SetSize(294, 440)
	v.Frame()
	if !v.HasText("https://docs.example.test/reader…") || r.address != target {
		t.Fatal("resting display should show a safe path while retaining the exact destination")
	}
	connectionClick(t, v, "Website address")
	if !v.Focused("Website address") || v.HasText("https://docs.example.test/reader…") || r.address != target {
		t.Fatal("the display overlay must give way to the native editor")
	}
	connectionClick(t, v, "在系统浏览器中打开")
	if got := v.OpenedURLs(); len(got) != 1 || got[0] != target {
		t.Fatal("external action must preserve the exact authorized address")
	}
}

func TestWorkspaceBrowserStopAndTimeout(t *testing.T) {
	started := make(chan struct{}, 2)
	stopped := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
		stopped <- struct{}{}
	}))
	t.Cleanup(server.Close)
	p, v := browserPanelFixture(t)
	p.browseWorkspaceURL(server.URL)
	settleResource(t, p, v, func() bool { return len(started) == 1 && v.HasText("正在读取网页") })
	connectionClick(t, v, "取消网页读取")
	settleResource(t, p, v, func() bool { return len(stopped) == 1 && v.HasText("已停止读取") })
	p.readWorkspaceURL(server.URL, time.Second)
	settleResource(t, p, v, func() bool { return len(stopped) == 2 && v.HasText("网页响应超时") })
	if p.webReader.cancel != nil || len(p.webReader.history) > 0 {
		t.Fatal("timeout left a pending request or committed a failed page")
	}
}

func TestWorkspaceBrowserEditingWhileReading(t *testing.T) {
	p, v := browserPanelFixture(t)
	r := &p.webReader
	const original = "https://example.test/previous"
	const draft = "https://example.test/new"
	r.history = []webreader.Document{{Address: original, Text: "已读取的正文"}}
	r.address = "https://example.test/pending"
	r.target = r.address
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.cancel, r.started = cancel, time.Now().Add(-3*time.Second)
	v.SetSize(294, 440)
	v.Frame()
	connectionType(t, v, "Website address", draft)
	for _, name := range []string{"取消网页读取", "打开网址", "正在读取网页"} {
		if _, ok := v.Find(name); !ok {
			t.Fatalf("missing %q while replacing an active address: %v", name, v.Texts())
		}
	}
	connectionClick(t, v, "取消网页读取")
	if ctx.Err() != context.Canceled || r.address != draft || r.target != original || !v.HasText("已读取的正文") {
		t.Fatal("cancel should leave the new draft intact while restoring the previous article")
	}
	connectionClick(t, v, "Website address")
	v.Key(0, ui.KeyEscape)
	if r.address != original || len(v.OpenedURLs()) != 0 {
		t.Fatal("Esc should discard the draft without starting another request")
	}
}

func TestWorkspaceBrowserPlaceholderAndAddressPrivacy(t *testing.T) {
	for _, text := range []string{"正在加载", "Loading...", "正在加载，请稍候…", "Loading...\n\nPlease wait.", "正在加载，请稍等…", ""} {
		if browserPageStatus(webreader.Document{Text: text}) == "" {
			t.Errorf("missing reader status for %q", text)
		}
	}
	for _, page := range []webreader.Document{
		{Text: "正在加载\n\n请查看日志"},
		{Text: "Loading…", Links: []webreader.Link{{Title: "Loading…", Address: "https://example.test/help"}}},
	} {
		if got := browserPageStatus(page); got != "" {
			t.Errorf("real text or a usable link was hidden: %s", got)
		}
	}
	p, v := browserPanelFixture(t)
	p.browseWorkspaceURL("https://user:secret@example.test/page")
	v.Frame()
	if p.webReader.target != "" || p.webReader.cancel != nil || len(v.OpenedURLs()) != 0 || !v.HasText("请输入 HTTP 或 HTTPS 网址") {
		t.Fatal("invalid URLs must not be requested or handed off")
	}
	if _, found := v.Find("在系统浏览器中打开"); found {
		t.Fatal("exposed external navigation for an invalid address")
	}
	p.citeBrowserElement(webreader.Document{Address: "https://example.test/page?key=secret#private"},
		browserPickedElement{Tag: "a", Href: "https://example.test/help?key=secret#private"}, false)
	if !strings.Contains(p.model.Draft, "https://example.test/help") || strings.Contains(p.model.Draft, "secret") || strings.Contains(p.model.Draft, "private") {
		t.Fatal("citation should keep the page and link paths without forwarding private URL fields")
	}
}

func browserPanelFixture(t *testing.T) (*NativePage, *ui.Tester) {
	t.Helper()
	p, _ := resourcePageFixture(t)
	tab := hub.WorkspaceTab{ID: "website", Kind: "browser", Title: "浏览器"}
	p.webReader.reset(p.selected, tab.ID)
	t.Cleanup(func() {
		p.webReader.stop()
		p.webReader.reads.Wait()
	})
	return p, ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.applyPreferences(c)
		p.drainUpdates()
		ui.Column(c).Fill().Background(c.Theme().Surface).Children(func() {
			p.buildWorkspaceBrowser(c, &tab)
		})
	}, 416, 530)
}

func TestWorkspaceBrowserDynamicPageAndRecovery(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/app":
			fmt.Fprint(w, "<title>本地应用</title><div>正在加载…</div><script src='/asset'></script>")
		case "/article":
			fmt.Fprint(w, "<title>本地资料</title><p>正文内容</p><a href='/missing'>详情</a>")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	p, v := browserPanelFixture(t)
	open := func(path string) {
		connectionType(t, v, "Website address", server.URL+path)
		v.Key(0, ui.KeyEnter)
		settleResource(t, p, v, func() bool { return p.webReader.cancel == nil && p.webReader.address == server.URL+path })
	}
	open("/app")
	if !v.HasText("无法在此预览完整网页") || v.HasText("正在加载…") || len(v.OpenedURLs()) != 0 || requests.Load() != 1 {
		t.Fatal("a static page shell must not masquerade as an active request", v.Texts())
	}
	connectionClick(t, v, "在系统浏览器中打开")
	if opened := v.OpenedURLs(); len(opened) != 1 || opened[0] != server.URL+"/app" {
		t.Fatal("explicit browser handoff lost the validated destination", opened)
	}
	open("/article")
	settleResource(t, p, v, func() bool { return v.HasText("正文内容") })
	connectionClick(t, v, "详情")
	settleResource(t, p, v, func() bool { return p.webReader.problem != "" })
	if v.HasText("正文内容") || !v.HasText("网页返回 HTTP 404") {
		t.Fatal("error must replace the previous page when the location changes", v.Texts())
	}
	connectionClick(t, v, "重试")
	settleResource(t, p, v, func() bool { return p.webReader.problem != "" && requests.Load() == 4 })
	connectionClick(t, v, "后退")
	if !v.HasText("正文内容") || p.webReader.address != server.URL+"/article" {
		t.Fatal("back from a failed request skipped the last successful document", v.Texts())
	}
	connectionClick(t, v, "刷新网页")
	settleResource(t, p, v, func() bool { return requests.Load() == 5 && p.webReader.cancel == nil })
	if len(p.webReader.history) != 2 {
		t.Fatal("refresh appended a history entry")
	}
}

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
	p.setPane("routing")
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
	if !tester.HasText("资料页") || tester.HasText("内部脚本") || p.pane != "routing" || p.selected != session.ID {
		t.Fatal("resource read did not preserve the main pane or returned the wrong visible text", tester.Texts())
	}
	connectionClick(t, tester, "下一页")
	// The first document already contains the second document's text.
	// Wait for the completed navigation, not just a substring of the old page.
	onSecond := func() bool {
		r := &p.webReader
		return r.cancel == nil && len(r.history) == 2 && r.index == 1 && r.history[1].Address == server.URL+"/encoded" && tester.HasText("你好")
	}
	settleResource(t, p, tester, onSecond)
	connectionClick(t, tester, "后退")
	if !tester.HasText("你好世界！") {
		t.Fatal("back did not restore the first page")
	}
	connectionClick(t, tester, "前进")
	if !onSecond() || fetched.Load() != 2 {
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
	connectionClick(t, tester, "刷新网页")
	settleResource(t, p, tester, func() bool { return p.webReader.cancel == nil && fetched.Load() == 4 })
	if p.webReader.problem != "" || p.webReader.address != initialAddress || len(p.webReader.history) != 2 {
		t.Fatal("refresh failed to reuse a previously validated long Unicode URL")
	}
	connectionClick(t, tester, "Close resource 浏览器")
	if len(p.webReader.history) != 0 || p.webReader.address != "" {
		t.Fatal("closing the reader retained stale history")
	}
}

func TestWorkspaceBrowserInvalidDraftKeepsArticle(t *testing.T) {
	p, v := browserPanelFixture(t)
	r := &p.webReader
	const address = "https://example.test/current"
	r.history = []webreader.Document{{Address: address, Text: "当前页面正文"}, {Address: "https://example.test/next", Text: "下一页正文"}}
	r.restore(0)
	v.SetSize(294, 440)
	v.Frame()
	v.Frame()
	const invalid = "file:///invalid"
	connectionType(t, v, "Website address", invalid)
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if !v.HasText("请输入 HTTP 或 HTTPS 网址") || !v.HasText("当前页面正文") || r.address != invalid || r.target != address || r.cancel != nil {
		t.Fatal("invalid draft replaced the document or navigated", v.Texts())
	}
	saveChatScreenshot(t, v, "browser-invalid-draft.png")
	v.Key(0, ui.KeyEscape)
	v.Frame()
	if r.address != address || v.HasText("请输入 HTTP 或 HTTPS 网址") || len(v.OpenedURLs()) != 0 {
		t.Fatal("escape did not restore the current address", v.Texts())
	}
	connectionClick(t, v, "前进")
	if !v.HasText("下一页正文") {
		t.Fatal("validation lost forward history")
	}
}

func TestWorkspaceBrowserInvalidDraftDuringRead(t *testing.T) {
	p, v := browserPanelFixture(t)
	r := &p.webReader
	r.target, r.started = "https://example.test/reading", time.Now()
	r.address = r.target
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.cancel = cancel
	v.Frame()
	connectionType(t, v, "Website address", "file:///invalid")
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if ctx.Err() != nil || !v.HasText("正在读取网页") || !v.HasText("请输入 HTTP 或 HTTPS 网址") {
		t.Fatal("invalid input interrupted the pending read", v.Texts())
	}
	v.Key(0, ui.KeyEscape)
	if ctx.Err() != nil || r.address != r.target || r.addressError != "" {
		t.Fatal("first escape should discard the invalid draft")
	}
	v.Key(0, ui.KeyEscape)
	if ctx.Err() != context.Canceled {
		t.Fatal("second escape should stop the read")
	}
}
