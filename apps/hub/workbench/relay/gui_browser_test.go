//go:build relaybrowser

package relay

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"hash/crc32"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/chromedp/chromedp"
)

// Use the embedded browser client, including its binary reader and writer.
func TestGUIBrowserWire(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 25*time.Second)
	links := make(chan string, 1)
	done := make(chan error, 1)
	results := make(chan GUIAction, 2)
	handler := func(ctx context.Context, actions <-chan GUIAction, send func(syncwire.GUI) bool) {
		const start = 1 << 60
		reply := syncwire.Identity{Turn: 1, Attempt: start, Item: 1}
		other := syncwire.Identity{Turn: 1, Attempt: start, Item: 2}
		stable := syncwire.Identity{Item: 44}
		edited := syncwire.Identity{Item: 55}
		prefix := strings.Repeat("A", 4096)
		final := syncwire.Result{Truncated: true, TotalBytes: 4102, BodyCRC: crc32.ChecksumIEEE([]byte(prefix + "尾部"))}
		tool := syncwire.Identity{Turn: 1, Attempt: start, Item: 3}
		if !send(syncwire.GUI{Type: "ready", Write: true, Title: "wire"}) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case a := <-actions:
			if a.Type != "attach" {
				return
			}
			if a.Resume {
				if a.After != start+12 {
					return
				}
				send(syncwire.GUI{Type: "attached", Resumed: true, Seq: 1, OK: true})
				send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{{Seq: start + 13, Kind: "message", Text: "补读成功"}}})
				send(syncwire.GUI{Type: "checkpoint", From: start + 12, Through: start + 13})
				send(syncwire.GUI{Type: "state"})
				select {
				case <-ctx.Done():
				case replay := <-actions:
					results <- replay
				}
				return
			}
		}
		for _, g := range []syncwire.GUI{
			{Type: "attached"},
			{Type: "facts", Items: []syncwire.Fact{
				{Seq: start, Kind: "message_delta", Text: "你好", ID: reply},
				{Seq: start + 1, Kind: "message_delta", Text: "另一条", ID: other},
				{Seq: start + 2, Kind: "tool_start", Name: "read", ID: tool},
				{Seq: start + 3, Kind: "message_delta", Text: "世界", ID: reply},
				{Seq: start + 4, Kind: "message", Text: "第二条", ID: other},
				{Seq: start + 5, Kind: "message_delta", Text: prefix, ID: stable},
				{Seq: start + 6, Kind: "message_delta", Text: "尾部", ID: stable},
				{Seq: start + 7, Kind: "message", Text: prefix + "…", ID: stable, Result: final},
				{Seq: start + 8, Kind: "message_delta", Text: prefix, ID: edited},
				{Seq: start + 9, Kind: "message_delta", Text: "原文", ID: edited},
				{Seq: start + 10, Kind: "message", Text: prefix + "…", ID: edited, Result: final},
				{Seq: start + 12, Kind: "tool_end", Name: "read", ID: tool, Result: syncwire.Result{Tool: "command", Failed: true, Exit: -1, HasExit: true}},
			}},
			{Type: "checkpoint", Through: start + 12},
			{Type: "state", Running: true, Kind: "question", Handle: "test", Questions: []syncwire.Question{{Text: "选择", Options: []string{"A", "B"}, Multiple: true}}},
		} {
			if !send(g) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case a := <-actions:
			if a.Type != "read_body" || a.Seq != start+10 || a.Offset != 4096 {
				return
			}
			if !send(syncwire.GUI{Type: "body", Seq: a.Seq, Offset: a.Offset, Body: "尾部"}) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case a := <-actions:
			results <- a
			// Drop the connection after accepting the answer, before receipt.
			return
		}
	}
	go func() {
		done <- ShareGUI(ctx, Config{Lifetime: time.Minute, AllowInput: true}, handler, func(url string) error { links <- url; return nil })
	}()
	var url string
	select {
	case url = <-links:
	case err := <-done:
		stop()
		t.Fatal(err)
	case <-ctx.Done():
		stop()
		t.Fatal(ctx.Err())
	}
	defer func() { stop(); <-done }()
	chrome, cancel := chromedp.NewContext(ctx)
	defer cancel()
	run := func(a chromedp.Action[chromedp.Void]) {
		t.Helper()
		if _, err := chromedp.Run(chrome, a); err != nil {
			t.Fatal(err)
		}
	}
	run(chromedp.Navigate(url))
	run(chromedp.WaitVisible("#pending button"))
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("document.querySelector('#conversation').textContent.includes('你好世界') && document.querySelector('#conversation').textContent.includes('第二条') && document.querySelector('#conversation').textContent.includes('✗ read · 退出码 -1') && document.querySelector('#conversation').childElementCount === 5 && document.querySelectorAll('#conversation button').length === 1")); err != nil {
		t.Fatal(err)
	}
	run(chromedp.Click("#conversation button"))
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("document.querySelector('#conversation').textContent.split('尾部').length === 3")); err != nil {
		t.Fatal(err)
	}
	run(chromedp.Click("#pending label:nth-of-type(2) input"))
	run(chromedp.Click("#pending button"))
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("!document.querySelector('#send').disabled && document.querySelector('#conversation').textContent.includes('你好世界') && document.querySelector('#conversation').textContent.includes('补读成功')")); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-results:
		if a.Type != "answer" || a.Handle != "test" || a.Seq != 1 || len(a.Answers) != 1 || len(a.Answers[0].Options) != 1 || a.Answers[0].Options[0] != 1 {
			t.Fatal(a)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// Re-authorize the same tab through independent registrations on one WSS origin.
func TestGUIBrowserReauthorize(t *testing.T) {
	_, cfg := publicFixture(t)
	cfg.Lifetime = time.Minute
	cfg.AllowInput = true
	ctx, chrome := secureViewer(t, cfg)
	var first [16]byte
	for i, scope := range [][16]byte{{1}, {1}, {2}} {
		func() {
			share, stop := context.WithCancel(ctx)
			ready := make(chan string, 1)
			ids := make(chan [16]byte, 1)
			done := make(chan error, 1)
			handler := func(ctx context.Context, in <-chan GUIAction, send func(syncwire.GUI) bool) {
				if !send(syncwire.GUI{Type: "ready", Write: true, Scope: scope}) {
					return
				}
				select {
				case <-ctx.Done():
					return
				case a := <-in:
					if a.Type != "attach" || a.Resume {
						return
					}
					ids <- a.Client
				}
				result := syncwire.GUI{Type: "attached"}
				if i == 1 {
					result.Unknown = true
					result.Seq = 1
				}
				send(result)
				send(syncwire.GUI{Type: "checkpoint"})
				send(syncwire.GUI{Type: "state"})
				select {
				case <-ctx.Done():
				case <-in:
					t.Error("unexpected replay")
				}
			}
			go func() { done <- ShareGUI(share, cfg, handler, func(link string) error { ready <- link; return nil }) }()
			var link string
			select {
			case link = <-ready:
			case err := <-done:
				stop()
				t.Fatal(err)
			case <-ctx.Done():
				stop()
				t.Fatal(ctx.Err())
			}
			defer func() { stop(); <-done }()
			if _, err := chromedp.Run(chrome, chromedp.Navigate(link)); err != nil {
				t.Fatal(err)
			}
			select {
			case id := <-ids:
				if i == 0 {
					first = id
				}
				if (id == first) != (i != 2) {
					t.Fatal("client identity scope", i)
				}
			case <-ctx.Done():
				t.Fatal("attach", i)
			}
			if i == 1 {
				if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("document.querySelector('#error').textContent.includes('结果未确认')")); err != nil {
					t.Fatal(err)
				}
			}
		}()
	}
}

func secureViewer(t *testing.T, cfg Config) (context.Context, context.Context) {
	t.Helper()
	data, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	ctx, end := context.WithTimeout(t.Context(), 25*time.Second)
	t.Cleanup(end)
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("ignore-certificate-errors-spki-list", base64.StdEncoding.EncodeToString(hash[:])))
	alloc, cancel := chromedp.NewExecAllocator(ctx, opts...)
	t.Cleanup(cancel)
	chrome, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	return ctx, chrome
}
