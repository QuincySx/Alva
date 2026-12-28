//go:build desktop && e2e && darwin && !smoke

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	hubdesktop "github.com/QuincySx/Alva/apps/hub/desktop"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/egoist/mygo"
)

func TestMain(m *testing.M) {
	if os.Getenv("ALVA_HOST_WINDOW") == "" {
		os.Exit(m.Run())
	}
	os.Exit(hostWindow(m))
}
func hostWindow(m *testing.M) int {
	dir, e := os.MkdirTemp("", "alva-hosted-window-")
	if e != nil {
		panic(e)
	}
	defer os.RemoveAll(dir)
	os.Setenv("ALVA_DEV_WINDOW_STATE", filepath.Join(dir, "state.json"))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	h, e := launchHost(ctx, hostProfile{Directory: filepath.Join(dir, "profile")}, os.Getenv("ALVA_HOST_BINARY"), func(e error) { panic(e) })
	if e != nil {
		panic(e)
	}
	s, e := h.lease.Client.Create(ctx, "Hub IPC", dir)
	if e != nil {
		panic(e)
	}
	if e = h.lease.Client.Conversations.RememberSession(ctx, s.ID); e != nil {
		panic(e)
	}
	result := make(chan int, 1)
	mygo.App.WhenReady(func() { go func() { result <- m.Run(); mygo.App.Quit() }() })
	if e := hubdesktop.RunClient(h.lease.Client, filepath.Join(dir, "profile"), nil, relay.Config{}); e != nil {
		fmt.Println(e)
		return 1
	}
	if e = h.close(ctx); e != nil {
		fmt.Println(e)
		return 1
	}
	return <-result
}
func TestHostedNativeWindow(t *testing.T) {
	out := os.Getenv("ALVA_HOST_WINDOW")
	if out == "" {
		t.Skip("explicit inactive desktop acceptance")
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		windows := mygo.Windows()
		if len(windows) == 0 {
			continue
		}
		w := windows[0]
		w.SetIgnoreMouseEvents(true)
		for range 4 {
			if _, e := w.CapturePage(); e != nil {
				t.Fatal(e)
			}
			time.Sleep(300 * time.Millisecond)
		}
		if w.IsFocused() || !w.IsVisible() {
			t.Fatal("expected inactive window")
		}
		png, e := w.CapturePage()
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(out, "hosted-window.png"), png, 0600); e != nil {
			t.Fatal(e)
		}
		t.Log("MyGo inactive window, private hc hosted Hub", w.Bounds())
		w.Close()
		return
	}
	t.Fatal("no native window")
}
