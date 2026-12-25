//go:build relaybrowser

package relay

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/chromedp/chromedp"
)

// Browser -> Relay -> hc connect -> actual shell, isolated from user daemons.
func TestRealGridBrowser(t *testing.T)              { realTerminal(t, false, false) }
func TestRealVTBrowser(t *testing.T)                { realTerminal(t, true, false) }
func TestRealVTEncryptedBrowser(t *testing.T)       { realTerminal(t, true, true) }
func TestRealWorkspaceBrowser(t *testing.T)         { realWorkspace(t, false, true, true) }
func realTerminal(t *testing.T, vt, encrypted bool) { realWorkspace(t, vt, encrypted, false) }
func realWorkspace(t *testing.T, vt, encrypted, mux bool) {
	if os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("requires hc")
	}
	hc, err := exec.LookPath("hc")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("/tmp", "alva-vt-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	bin := filepath.Join(root, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(hc, filepath.Join(bin, "hc")); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "XDG_DATA_HOME"} {
		t.Setenv(k, root)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	run := func(ctx context.Context, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, hc, args...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + root, "XDG_CONFIG_HOME=" + root, "XDG_STATE_HOME=" + root, "XDG_RUNTIME_DIR=" + root, "XDG_DATA_HOME=" + root, "PATH=/usr/bin:/bin", "SHELL=/bin/sh"}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		run(shutdown, "server", "stop")
	}()
	run(ctx, "run", "--bg", "--no-parent", "--no-notify", "--name", "grid", "--cwd", root, "--", "/bin/sh", "-c", `printf 'GRID-START\n'; printf '\033[1;31m终端测试\033[0m\n'; while test ! -f next; do sleep 0.1; done; printf 'GRID-UPDATE\n'; while test ! -f flood; do sleep 0.1; done; i=0; while test $i -lt 45; do printf 'full frame %070d\n' "$i"; i=$((i+1)); done; printf 'GRID-END\n'; IFS= read -r line; printf 'INPUT-%s-OK\n' "$line"; sleep 50`)
	client, err := workbench.New(workbench.Config{Backend: "hc"})
	if err != nil {
		t.Fatal(err)
	}
	targets, err := client.List(ctx)
	if err != nil || len(targets) != 1 {
		t.Fatal(err, len(targets))
	}
	h := host{vt: vt, allowInput: true, client: client, target: targets[0], backend: "hc", device: "isolated"}
	closeChat := make(chan struct{})
	if mux {
		chat := host{label: "GUI", gui: func(ctx context.Context, actions <-chan GUIAction, send func(syncwire.GUI) bool) {
			if !send(syncwire.GUI{Type: "ready", Title: "GUI"}) {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-actions:
			}
			for _, g := range []syncwire.GUI{{Type: "attached"}, {Type: "facts", Items: []syncwire.Fact{{Seq: 1, Kind: "message", Text: "CHAT-OK"}}}, {Type: "checkpoint", Through: 1}, {Type: "state"}} {
				if !send(g) {
					return
				}
			}
			select {
			case <-ctx.Done():
			case <-closeChat:
			}
		}}
		h.label = "shell"
		h = host{tabs: []host{h, chat}}
	}
	links, done := make(chan string, 1), make(chan error, 1)
	serving, stop := context.WithCancel(ctx)
	var chrome context.Context
	announce := func(link string) error { links <- link; return nil }
	if encrypted {
		connector, cfg := publicFixture(t)
		_, chrome = secureViewer(t, cfg)
		go func() { done <- connector.share(serving, h, time.Minute, announce) }()
	} else {
		var closeChrome context.CancelFunc
		chrome, closeChrome = chromedp.NewContext(ctx)
		defer closeChrome()
		go func() { done <- serve(serving, h, Config{Lifetime: time.Minute}, nil, announce) }()
	}
	var link string
	select {
	case link = <-links:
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
	wait := func(marker string) {
		t.Helper()
		if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("document.querySelector('#screen').textContent.includes('"+marker+"')")); err != nil {
			t.Fatal(err)
		}
		t.Log(marker)
	}
	wait("GRID-START")
	wait("终端测试")
	if mux {
		for i, script := range []string{`document.querySelector("#conversation").textContent.includes("CHAT-OK") && !document.querySelector("#screen").textContent`, `document.querySelector("#screen").textContent.includes("GRID-START") && !document.querySelector("#conversation").textContent`} {
			if i == 1 {
				close(closeChat)
				if _, err := chromedp.Run(chrome, chromedp.Poll[bool](`document.querySelector("#tabs").selectedIndex===-1 && !document.querySelector("#tabs").disabled`)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{const s=document.querySelector("#tabs");s.selectedIndex=s.selectedIndex===0?1:0;s.dispatchEvent(new Event("change"));return true})()`)); err != nil {
				t.Fatal(err)
			}
			if _, err := chromedp.Run(chrome, chromedp.Poll[bool](script)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if vt {
		if _, err := chromedp.Run(chrome, chromedp.Poll[bool](`document.querySelector("#terminal").dataset.transport==="vt"`)); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []struct{ flag, marker string }{{"next", "GRID-UPDATE"}, {"flood", "GRID-END"}} {
		if err := os.WriteFile(filepath.Join(root, item.flag), nil, 0600); err != nil {
			t.Fatal(err)
		}
		wait(item.marker)
	}
	for _, a := range []chromedp.Action[chromedp.Void]{
		chromedp.Click("#grant"), chromedp.WaitVisible(`#grant[aria-pressed="true"]`), chromedp.KeyEvent("abc"), chromedp.KeyEvent("\r"),
	} {

		if _, err := chromedp.Run(chrome, a); err != nil {
			t.Fatal(err)
		}
	}
	wait("INPUT-abc-OK")
	if _, err := chromedp.Run(chrome, chromedp.Reload()); err != nil {
		t.Fatal(err)
	}
	wait("INPUT-abc-OK")
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool](`document.querySelector('#terminal').getAttribute("aria-readonly")==="true" && document.querySelector("#keys").hidden`)); err != nil {
		t.Fatal(err)
	}
}
