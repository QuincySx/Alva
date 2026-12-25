package relay

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

func TestWorkspaceTargetProjection(t *testing.T) {
	h := host{redactTarget: true, label: "one", target: workbench.Terminal{ID: "private-address", Title: "private-title", Identity: "private-instance"}}
	b := h.readyData(false)
	if bytes.Contains(b, []byte("private")) || !bytes.Contains(b, []byte("one")) {
		t.Fatal("private terminal metadata exposed")
	}
}
func TestCompressionByPath(t *testing.T) {
	for path, want := range map[link.Path]bool{link.Direct: false, link.Unix: false, link.Loopback: false, link.LAN: true, link.Relay: true} {
		if path.Compress() != want {
			t.Fatal(path)
		}
	}
}

func TestPreviewTitle(t *testing.T) {
	target := workbench.Terminal{ID: "t1", Title: "Build logs"}
	h := host{target: target, label: terminalLabel(target)}
	if h.label != target.Title || !bytes.Contains(h.readyData(false), []byte(target.Title)) || !bytes.Contains(h.readyData(false), []byte(target.ID)) {
		t.Fatal(h.label)
	}
	target.Title = ""
	if terminalLabel(target) != target.ID {
		t.Fatal("missing ID fallback")
	}
}

// Track deadline ownership even though net.Pipe itself is concurrency-safe.
type tabConn struct {
	net.Conn
	writing   atomic.Bool
	deadlines atomic.Int32
	t         *testing.T
}

func (c *tabConn) SetWriteDeadline(d time.Time) error {
	active := !d.IsZero()
	if active {
		c.deadlines.Add(1)
	}
	if c.writing.Swap(active) == active {
		c.t.Error("overlapping or unmatched write deadline")
	}
	return c.Conn.SetWriteDeadline(d)
}

type tabPipe struct {
	http.ResponseWriter
	conn net.Conn
	rw   *bufio.ReadWriter
}

func (p tabPipe) Hijack() (net.Conn, *bufio.ReadWriter, error) { return p.conn, p.rw, nil }

func TestConcurrentTabFrames(t *testing.T) {
	tx, err := trafficKey(make([]byte, 32), nil, "host")
	if err != nil {
		t.Fatal(err)
	}
	rx := *tx
	done := make(chan struct{})
	server, client := net.Pipe()
	defer func() { client.Close(); <-done }()
	handler := websocket.Handler(func(ws *websocket.Conn) {
		stream := publicStream{ws: ws, tx: tx}
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				if i%2 == 0 {
					tab := host{gui: func(ctx context.Context, _ <-chan GUIAction, send func(syncwire.GUI) bool) {
						for range 16 {
							if !send(syncwire.GUI{Type: "ready", Title: "GUI"}) {
								t.Error("tab send failed")
								return
							}
						}
					}}
					tab.serveTab(t.Context(), ws, func(ctx context.Context) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }, stream.encrypt, false)
					return
				}
				for range 16 {
					msg := map[string]int{"tab": i}
					if err := stream.encrypt(msg); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
		wg.Wait()
	})
	go func() {
		defer close(done)
		defer server.Close()
		rw := bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server))
		req, err := http.ReadRequest(rw.Reader)
		if err != nil {
			t.Error(err)
			return
		}
		conn := &tabConn{Conn: server, t: t}
		handler.ServeHTTP(tabPipe{conn: conn, rw: rw}, req)
		if conn.writing.Load() || conn.deadlines.Load() != 8*16 {
			t.Errorf("unbalanced deadlines for 128 frames: %d", conn.deadlines.Load())
		}
	}()
	cfg, err := websocket.NewConfig("ws://localhost/", "http://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	client.SetDeadline(time.Now().Add(10 * time.Second))
	ws, err := websocket.NewClient(cfg, client)
	if err != nil {
		t.Fatal(err)
	}

	viewer := publicStream{ws: ws, rx: &rx}
	for range 8 * 16 {
		if _, err := viewer.decrypt(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}
