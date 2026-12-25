package herdr

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const coreRecord = `{"address":"t1","pid":739,"created_ms":815,"state":"live","cols":91,"rows":22,"status":{"state":"working","title":"检查更新"}}`

func coreRunner(t *testing.T, replies string, sent *bytes.Buffer) runner {
	t.Helper()
	return func(ctx context.Context, args []string, use func(io.Reader, io.Writer) error) error {
		if !slices.Equal(args, []string{"connect"}) {
			t.Fatalf("unexpected hc arguments %q", args)
		}
		return use(strings.NewReader(replies), sent)
	}
}

func coreLine(id int, result string) string {
	return fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", id, result)
}

func coreFrame(channel uint32, kind byte, data string) string {
	var b [9]byte
	binary.LittleEndian.PutUint32(b[:], channel)
	b[4] = kind
	binary.LittleEndian.PutUint32(b[5:], uint32(len(data)))
	return string(b[:]) + data
}

func coreHello(write bool) string {
	hello := coreLine(1, fmt.Sprintf(`{"core":{"id":"mac1"},"generation":1,"methods":["terminal.attach"],"framed":%t}`, write))
	status := coreLine(2, `{"pid":85}`)
	if write {
		status = coreFrame(0, 0, status)
	}
	return hello + status
}

func listedCore(t *testing.T) Terminal {
	t.Helper()
	var b bytes.Buffer
	other := strings.Replace(coreRecord, "t1", "other/t1", 1)
	ended := strings.Replace(coreRecord, "live", "finished", 1)
	lost := strings.Replace(coreRecord, "739", "null", 1)
	list := coreLine(3, `{"terminals":[`+strings.Join([]string{other, ended, lost, coreRecord}, ",")+`]}`)
	terms, err := coreList(t.Context(), coreRunner(t, coreHello(false)+list, &b))
	if err != nil || len(terms) != 1 || terms[0].ID != "t1" || terms[0].Title != "检查更新" || terms[0].Status != "working" || terms[0].Identity == "" {
		t.Fatalf("list: %+v, %v", terms, err)
	}
	return terms[0]
}

func TestCoreWatchReadOnlyAndReplacement(t *testing.T) {
	term := listedCore(t)
	synctest.Test(t, func(t *testing.T) {
		var b bytes.Buffer
		replacement := strings.Replace(coreRecord, "739", "740", 1)
		screen := `{"text":"你好🌊\n第二行\n"}`
		replies := coreHello(false) + coreLine(3, coreRecord) + coreLine(4, screen) + coreLine(5, coreRecord) +
			coreLine(6, screen) + coreLine(7, coreRecord) + coreLine(8, `{"text":"wrong program"}`) + coreLine(9, replacement)
		var frames []Screen
		err := coreWatchText(t.Context(), coreRunner(t, replies, &b), term, func(s Screen) { frames = append(frames, s) })
		if !errors.Is(err, errCoreChanged) || len(frames) != 1 || !slices.Equal(frames[0].Lines, []string{"你好🌊", "第二行"}) {
			t.Fatalf("frames: %#v, err: %v", frames, err)
		}
		for line := range strings.Lines(b.String()) {
			var rpc struct {
				Method string
				Params map[string]any
			}
			if err := json.Unmarshal([]byte(line), &rpc); err != nil {
				t.Fatal(err)
			}
			switch rpc.Method {
			case "hello", "server.status", "terminal.get":
			case "terminal.read":
				if rpc.Params["lines"] != float64(0) || rpc.Params["terminal"] != "t1" {
					t.Fatal(rpc)
				}
			default:
				t.Fatalf("unexpected observer operation %q", rpc.Method)
			}
		}
	})
}

func TestCoreRejectBadResponses(t *testing.T) {
	for _, wire := range []string{coreLine(1, `{"generation":2,"core":{"id":"x"}}`), coreHello(false) + coreLine(6, `{"terminals":[]}`), strings.Repeat("x", coreMessageLimit+1)} {
		if _, err := coreList(t.Context(), coreRunner(t, wire, new(bytes.Buffer))); err == nil {
			t.Fatal("accepted invalid core response")
		}
	}
}

func TestCoreWatchTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stalled := func(ctx context.Context, _ []string, _ func(io.Reader, io.Writer) error) error {
			<-ctx.Done()
			return ctx.Err()
		}
		start := time.Now()
		err := coreWatchText(t.Context(), stalled, Terminal{}, func(Screen) { t.Fatal("unexpected frame") })
		if err == nil || !strings.Contains(err.Error(), "超时") || time.Since(start) != 15*time.Second {
			t.Fatalf("timeout error: %v", err)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		term := listedCore(t)
		slow := func(ctx context.Context, _ []string, use func(io.Reader, io.Writer) error) error {
			first := coreHello(false) + coreLine(3, coreRecord) + coreLine(4, `{"text":"hello"}`) + coreLine(5, coreRecord)
			r, w := io.Pipe()
			defer r.Close()
			go func() {
				<-ctx.Done()
				w.Close()
			}()
			return use(io.MultiReader(strings.NewReader(first), r), io.Discard)
		}
		var latest time.Time
		err := coreWatchText(t.Context(), slow, term, func(Screen) { latest = time.Now() })
		if err == nil || !strings.Contains(err.Error(), "超时") || time.Since(latest) != 12*time.Second {
			t.Fatalf("watchdog not reset after first read: %v", err)
		}
	})
}
