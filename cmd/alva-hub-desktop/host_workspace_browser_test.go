//go:build desktop && relaybrowser && !smoke && unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/chromedp/chromedp"
)

// Both the Hub and the shell run in private, real hc namespaces. The browser
// receives only the invitation and has no access to the desktop lease.
func TestHostedMixedBrowser(t *testing.T) {
	exe := os.Getenv("ALVA_HOST_BINARY")
	if exe == "" {
		t.Skip("requires built desktop, Chrome and hc")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	dir := t.TempDir()
	p := hostProfile{Directory: filepath.Join(dir, "data")}
	h, err := launchHost(ctx, p, exe, func(e error) { t.Error(e) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := h.close(ctx); e != nil {
			t.Error(e)
		}
	}()
	c := h.lease.Client
	a, e := c.Create(ctx, "Mixed acceptance", dir)
	if e != nil {
		t.Fatal(e)
	}
	var core workbench.Core
	if e := core.Bind(p.Directory); e != nil {
		t.Fatal(e)
	}
	term, e := core.Open(dir, workbench.CLILaunch{})
	if e != nil {
		t.Fatal(e)
	}
	watch, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	screen := make(chan struct{}, 1)
	ready := make(chan struct{}, 1)
	go func() {
		done <- term.Watch(watch, term.Terminal(), func(s workbench.Screen) {
			select {
			case screen <- struct{}{}:
			default:
			}
			if strings.Contains(strings.Join(s.Lines, " "), "SHELL-42") {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		})
	}()
	defer func() {
		stop()
		<-done
		if e := core.StopIdle(); e != nil {
			t.Error(e)
		}
	}()
	select {
	case <-screen:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	k := workbench.StartInput(watch, term, term.Terminal())
	defer func() { k.Cancel(); k.Wait() }()
	select {
	case <-k.Ready():
	case <-k.Done():
		t.Fatal(k.Wait())
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if e := k.Write([]byte("printf 'SHELL-%d\\n' 42\r")); e != nil {
		t.Fatal(e)
	}
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	inv, e := c.Invitations.OpenWorkspace(ctx, []string{a.ID}, []string{term.Terminal().Identity}, false)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := c.Invitations.Revoke(ctx, inv.ID); e != nil {
			t.Error(e)
		}
	}()
	chrome, closeChrome := chromedp.NewContext(ctx)
	defer closeChrome()
	if _, e := chromedp.Run(chrome, chromedp.Navigate(inv.Link)); e != nil {
		t.Fatal(e)
	}
	for i, check := range []string{
		`!document.querySelector("#conversation").hidden && document.querySelector("#tabs").options.length===2 && document.querySelector("#compose").hidden`,
		`document.querySelector("#screen").textContent.includes("SHELL-42") && document.querySelector("#grant").hidden`,
		`!document.querySelector("#conversation").hidden && document.querySelector("#screen").textContent===""`,
	} {
		if i > 0 {
			if _, e := chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{const s=document.querySelector("#tabs");s.selectedIndex=1-s.selectedIndex;s.dispatchEvent(new Event("change"));return true})()`)); e != nil {
				t.Fatal(e)
			}
		}
		if _, e := chromedp.Run(chrome, chromedp.Poll[bool](check)); e != nil {
			t.Fatal(i, e)
		}
		t.Log("read-only view", i)
	}
}
