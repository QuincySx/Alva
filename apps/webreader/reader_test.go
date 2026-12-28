package webreader_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/webreader"
)

func TestNormalizeURL(t *testing.T) {
	for _, address := range []string{"", "file:///tmp/example", "data:text/html,hi", "https://user:password@example.test/", "https://example.test:65536/", "https://example.test/a\u2003b", "https://example.test/a\\b"} {
		if _, ok := webreader.NormalizeURL(address); ok {
			t.Errorf("accepted invalid address %q", address)
		}
	}
	if got, ok := webreader.NormalizeURL(" example.test/文档 "); !ok || got != "https://example.test/%E6%96%87%E6%A1%A3" {
		t.Fatal("missing HTTPS default or Unicode path encoding", got)
	}
	if _, err := webreader.Read(t.Context(), "file:///tmp/example"); err == nil || err.Error() != "请输入 HTTP 或 HTTPS 网址" {
		t.Fatal("direct read accepted an invalid address", err)
	}
}

func TestReadProjectsRedirectedHTMLAndEncodedText(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Accept") != "text/html, text/plain;q=0.9" {
			t.Error("unexpected read request", r.Method, r.Header.Get("Accept"))
		}
		switch r.URL.Path {
		case "/start":
			http.SetCookie(w, &http.Cookie{Name: "private", Value: "fixture"})
			http.Redirect(w, r, "/docs/page", http.StatusFound)
		case "/docs/page":
			if r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" {
				t.Error("redirect carried a Referer or cookie")
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<title>资料页</title><p>你好<strong>世界</strong>！</p><script src="/asset">内部脚本</script><iframe src="/asset">内部网页</iframe>`+
				`<a href="next">下一页</a><a href="javascript:void(0)">脚本链接</a><a href="https://user:password@example.test/">凭据链接</a>`)
			for i := range 130 {
				fmt.Fprintf(w, `<a href="extra/%d">链接 %d</a>`, i, i)
			}
		case "/docs/next":
			w.Header().Set("Content-Type", "text/plain; charset=gbk")
			_, _ = w.Write([]byte{0xc4, 0xe3, 0xba, 0xc3}) // 你好
		default:
			t.Errorf("reader made an extra request to %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	doc, err := webreader.Read(t.Context(), server.URL+"/start")
	if err != nil || doc.Address != server.URL+"/docs/page" || doc.Title != "资料页" || !strings.Contains(doc.Text, "你好世界！") {
		t.Fatalf("redirected document = %+v, error = %v", doc, err)
	}
	if strings.Contains(doc.Text, "内部") || len(doc.Links) != 128 ||
		doc.Links[0] != (webreader.Link{Title: "下一页", Address: server.URL + "/docs/next"}) || doc.Links[1].Address != server.URL+"/docs/extra/0" || requests.Load() != 2 {
		t.Fatal("document included embedded content or lost its bounded resolved links", len(doc.Links), requests.Load())
	}
	next, err := webreader.Read(t.Context(), doc.Links[0].Address)
	if err != nil || next.Text != "你好" || next.Title != "" || len(next.Links) != 0 || requests.Load() != 3 {
		t.Fatalf("plain text document = %+v, error = %v", next, err)
	}
}

func TestReadPreservesLimitsAndUserErrors(t *testing.T) {
	const limit = 1 << 20
	var redirects atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/over-raw":
			w.Header().Set("Content-Type", "text/plain; charset=utf-16le")
			fmt.Fprint(w, strings.Repeat("x\x00", limit/2+1))
		case "/over-decoded":
			w.Header().Set("Content-Type", "text/plain; charset=iso-8859-1")
			fmt.Fprint(w, strings.Repeat("\xe9", limit/2+1))
		case "/binary":
			w.Header().Set("Content-Type", "application/octet-stream")
		case "/wrong-type":
			w.Header().Set("Content-Type", `text/plain; charset="`)
		case "/missing":
			http.NotFound(w, r)
		case "/loop":
			redirects.Add(1)
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/wrong-redirect":
			http.Redirect(w, r, "file:///tmp/example", http.StatusFound)
		}
	}))
	t.Cleanup(server.Close)
	for _, test := range []struct{ path, want string }{
		{"/over-raw", "网页超过 1 MiB 阅读上限"},
		{"/over-decoded", "网页超过 1 MiB 阅读上限"},
		{"/binary", "此地址没有返回可阅读的网页或文本"},
		{"/wrong-type", "网页内容类型无效"},
		{"/missing", "网页返回 HTTP 404"},
		{"/loop", "无法连接网页，请检查地址或网络"},
		{"/wrong-redirect", "无法连接网页，请检查地址或网络"},
	} {
		if doc, err := webreader.Read(t.Context(), server.URL+test.path); err == nil || err.Error() != test.want || doc.Text != "" {
			t.Errorf("reading %s = %+v, error = %v, want %s", test.path, doc, err, test.want)
		}
	}
	if redirects.Load() != 8 {
		t.Fatal("redirect limit changed", redirects.Load())
	}
}

func TestReadCancelsTheRequest(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := webreader.Read(ctx, server.URL)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture did not receive the request")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil || err.Error() != "无法连接网页，请检查地址或网络" {
			t.Fatal("canceled read returned the wrong result", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reader did not return after cancellation")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("server request kept running after reader cancellation")
	}
}

func TestAdjacentNavigationAndInlineLinks(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<p>正文</p><a href="/one">查看文件预览</a><a href="/two"><b>延迟响应</b></a>
		<p>阅读<a href="/guide">指南</a>即可。</p><p>指南</p><a href="javascript:void(0)">不可跳转</a>`)
	}))
	defer s.Close()
	doc, err := webreader.Read(t.Context(), s.URL)
	if err != nil || doc.Text != "正文\n\n阅读指南即可。\n\n指南\n\n不可跳转" || len(doc.Links) != 3 || doc.Links[1].Title != "延迟响应" {
		t.Fatal(doc, err)
	}
}
