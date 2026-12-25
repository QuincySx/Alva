//go:build relaybrowser && !novt

package relay

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/QuincySx/Alva/platform/system/ghosttyvt"
)

// Feed both encoders exactly the same observation. No terminal content,
// credentials or recordings are persisted. Count application bytes only.
func TestRealVTComparison(t *testing.T) {
	if os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("requires isolated hc and CLI installations")
	}
	for _, name := range []string{"sh", "codex", "agy"} {
		t.Run(name, func(t *testing.T) {
			hc, err := exec.LookPath("hc")
			if err != nil {
				t.Fatal(err)
			}
			exe, err := exec.LookPath(name)
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.MkdirTemp("/tmp", "alva-compare-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(root)
			bin := filepath.Join(root, ".local", "bin")
			if err = os.MkdirAll(bin, 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.Symlink(hc, filepath.Join(bin, "hc")); err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(root, "codex")
			if err = os.Mkdir(home, 0700); err != nil {
				t.Fatal(err)
			}
			env := []string{"PATH=" + os.Getenv("PATH"), "SHELL=/bin/sh", "TERM=xterm-256color", "LANG=en_US.UTF-8", "CODEX_HOME=" + home}
			for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "XDG_DATA_HOME"} {
				t.Setenv(k, root)
				env = append(env, k+"="+root)
			}
			run := func(args ...string) {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, hc, args...)
				cmd.Dir = root
				cmd.Env = env
				if err := cmd.Run(); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"run", "--bg", "--no-parent", "--no-notify", "--name", "comparison", "--cwd", root, "--", exe}
			marker := name
			if name == "agy" {
				marker = "antigravity"
			}
			if name == "sh" {
				marker = "vt-workload"
				args = append(args, "-c", `printf 'vt-workload\n\033[7mreverse\033[0m \033[31;7mred\033[0m \033[44;7mblue\033[0m\n'; i=0; while test $i -lt 12; do printf '\rprogress %d' "$i"; sleep .12; i=$((i+1)); done; sleep 15`)
			}
			run(args...)
			defer run("server", "stop")
			c, err := workbench.New(workbench.Config{Backend: "hc"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			list, err := c.List(ctx)
			if err != nil || len(list) != 1 {
				t.Fatal(err, len(list))
			}
			raw, out := make(chan workbench.VTEvent), make(chan workbench.VTEvent)
			done := make(chan error, 1)
			go func() {
				defer close(raw)
				done <- c.(workbench.VTObserver).WatchVT(ctx, list[0], func(e workbench.VTEvent) error {
					select {
					case raw <- e:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
			}()
			go func() { defer close(out); batchVT(ctx, raw, out) }()
			defer func() {
				cancel()
				for range out {
				}
				<-done
			}()
			var vt *ghosttyvt.Terminal
			var r renderStream
			var seq uint64
			var stream, grid, plain, firstStream, firstGrid int
			var replay []workbench.VTEvent
			var seen bool
			var end <-chan time.Time
			defer func() {
				if vt != nil {
					vt.Close()
				}
			}()
			for {
				select {
				case <-end:
					cancel()
					final, err := vt.Screen()
					if err != nil {
						t.Fatal(err)
					}
					compareVTBrowser(t, replay, final)
					t.Logf("verified=%s batches=%d grids=%d vt_payload=%d stream=%d frame=%d first_stream=%d first_frame=%d", marker, seq, r.seq, plain, stream, grid, firstStream, firstGrid)
					return
				case e, ok := <-out:
					if !ok {
						t.Fatal("missing CLI screen", marker)
					}
					if len(replay) >= 4096 || plain+len(e.Data) > 4<<20 {
						t.Fatal("QA capture limit")
					}
					replay = append(replay, e)
					if len(e.Data) == 0 {
						stream += 6
						if vt == nil {
							vt, err = ghosttyvt.New(e.Cols, e.Rows)
						} else {
							err = vt.Resize(e.Cols, e.Rows)
						}
						if err != nil {
							t.Fatal(err)
						}
						continue
					}
					seq++
					plain += len(e.Data)
					if !writeVT(seq, e.Data, true, func(b []byte) bool { stream += len(b); return true }) {
						t.Fatal("stream")
					}
					if err := vt.Feed(e.Data); err != nil {
						t.Fatal(err)
					}
					s, err := vt.Screen()
					if err != nil {
						t.Fatal(err)
					}
					if f := r.next(s, false); f != nil {
						op, b := gridBytes(f, r.gzip)
						if !syncwire.WriteBody(syncwire.Frame, op, f.Seq, b, func(chunk []byte) bool { grid += len(chunk); return true }) {
							t.Fatal("grid")
						}
						r.ack(f.Seq, true)
					}
					if seq == 1 {
						firstStream, firstGrid = stream, grid
					}
					if !seen && strings.Contains(strings.ToLower(strings.Join(s.Lines, " ")), marker) {
						seen = true
						end = time.After(2 * time.Second)
					}
				}
			}
		})
	}
}
