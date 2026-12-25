package workbench

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestManagedCoreReal(t *testing.T) {
	if os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("requires installed herdr-core")
	}
	t.Setenv("HOME", t.TempDir())
	var core Core
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		c, err := core.Open(dir, CLILaunch{})
		if err != nil {
			t.Fatal(err)
		}
		watch, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		ready := make(chan struct{}, 1)
		seen := make(chan struct{}, 1)
		cmd, marker := "printf 'alva-%d\\n' 42", "alva-42"
		if i == 1 {
			// Exceed a 256 KiB flow-control window even after stripping SGR.
			cmd = `awk 'BEGIN {for(i=1;i<=4096;i++){printf "row%04d-",i;for(j=0;j<12;j++)printf "\033[%dmabcde",31+j%6;print "\033[0m"}print "end-" i-1}'`
			marker = "end-4096"
		}
		go func() {
			done <- c.Watch(watch, c.Terminal(), func(s Screen) {
				select {
				case ready <- struct{}{}:
				default:
				}
				if strings.Contains(strings.Join(s.Lines, "\n"), marker) {
					select {
					case seen <- struct{}{}:
					default:
					}
				}
			})
		}()
		select {
		case <-ready:
		case err := <-done:
			stop()
			t.Fatal("no screen", err)
		case <-ctx.Done():
			stop()
			t.Fatal(ctx.Err())
		}
		k := StartInput(watch, c, c.Terminal())
		defer func() {
			stop()
			k.Wait()
			select {
			case e := <-done:
				t.Log("joined", e)
			case <-time.After(15 * time.Second):
				t.Error("not joined")
			}
		}()
		time.Sleep(350 * time.Millisecond)
		if k.Write([]byte(cmd+"\r")) != nil {
			t.Fatal("not sent")
		}
		select {
		case <-seen:
			t.Log("PTY round trip", i)
			if i == 1 {
				lines, e := c.Scrollback(ctx)
				if e != nil {
					t.Fatal(e)
				}
				next := 1
				for _, line := range lines {
					if strings.HasPrefix(line, "row") {
						if line != fmt.Sprintf("row%04d-", next)+strings.Repeat("abcde", 12) {
							t.Fatal("incomplete line", next)
						}
						next++
					}
				}
				if next != 4097 || !strings.Contains(strings.Join(lines, "\n"), marker) {
					t.Fatal("truncated history", next)
				}
				t.Log("verified all 4096 colored lines and end marker")
			}
		case err := <-done:
			done <- err
			t.Fatal("early exit", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestManagedCoreRecoveryReal(t *testing.T) {
	if os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("requires hc")
	}
	dir := t.TempDir()
	var id string
	for i := 0; i < 3; i++ {
		var h Core
		if err := h.Bind(dir); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		if i == 0 {
			if _, err := h.Workspace(ctx, []byte(`{"GUI":["g1"]}`)); err != nil {
				t.Fatal("save", err)
			}
		} else if b, err := h.Workspace(ctx, nil); err != nil || !strings.Contains(string(b), "g1") {
			t.Fatal("read", i, string(b), err)
		}
		var c *Local
		var err error
		if i == 0 {
			c, err = h.Open(dir, CLILaunch{})
		} else {
			c, err = h.Restore(dir, CLILaunch{}, id)
		}
		if err != nil {
			t.Fatal(err)
		}
		id = c.Terminal().Identity
		seen := make(chan struct{}, 1)
		done := make(chan error, 1)
		want := []string{"start-42", "warm-42", "cold-0"}[i]
		go func() {
			done <- c.Watch(ctx, c.Terminal(), func(s Screen) {
				if strings.Contains(strings.Join(s.Lines, " "), want) {
					select {
					case seen <- struct{}{}:
					default:
					}
				}
			})
		}()
		time.Sleep(700 * time.Millisecond)
		k := StartInput(ctx, c, c.Terminal())
		if err := k.Write([]byte([]string{"export AV=42; printf 'start-%d\\n' $AV\r", "printf 'warm-%d\\n' $AV\r", "printf 'cold-%d\\n' ${AV:-0}\r"}[i])); err != nil {
			t.Fatal(err)
		}
		select {
		case <-seen:
			t.Log(want)
		case e := <-done:
			t.Fatal(i, e)
		case <-ctx.Done():
			t.Fatal(i, ctx.Err())
		}
		if i == 0 {
			_, targets, e := SharedTabs(ctx, dir, []string{id})
			if e != nil || len(targets) != 1 || targets[0].CoreName != id || targets[0].Identity == "" {
				t.Fatal("private terminal grant", e)
			}
			h.Park(id)
		}
		cancel()
		k.Wait()
		t.Log(<-done)
		if err := h.StopIdle(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIResumeIdentifiers(t *testing.T) {
	const id = "12345678-1234-1234-abcd-123456789012"
	for vendor, flag := range map[string]string{"codex": "resume", "claude": "--resume", "antigravity-cli": "--conversation", "pi": "--resume"} {
		cfg := CLILaunch{Vendor: vendor, Resume: true, SessionID: "--last"}
		if _, e := cfg.arguments(); e == nil {
			t.Fatal("accepted option as ID")
		}
		cfg.SessionID = id
		if vendor == "pi" {
			cfg.SessionID = ""
		}
		args, e := cfg.arguments()
		if e != nil || !strings.HasSuffix(strings.Join(args, " "), strings.TrimSpace(flag+" "+cfg.SessionID)) {
			t.Fatal(vendor, args, e)
		}
	}
}
