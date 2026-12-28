package hubtui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/platform/system/ghosttyvt"
)

func TestTUIStandaloneNeedsTTY(t *testing.T) {
	err := Run(t.Context(), strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "工作台") {
		t.Fatalf("expected TTY error, got: %v", err)
	}
}

type tuiFixture struct {
	events             chan workbench.Screen
	sent               chan []byte
	controls, releases atomic.Int32
	lost               chan struct{}
	closed             atomic.Int32
}

func (c *tuiFixture) List(context.Context) ([]workbench.Terminal, error) {
	return []workbench.Terminal{{ID: "a"}, {ID: "b", Title: "结算页", Status: "waiting", Identity: "instance#1"}}, nil
}

func (c *tuiFixture) Watch(ctx context.Context, t workbench.Terminal, emit func(workbench.Screen)) error {
	defer c.closed.Add(1)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame, ok := <-c.events:
			if !ok || t.Identity != "instance#1" {
				return errors.New("离线")
			}
			emit(frame)
		}
	}
}

type tuiFastObserver struct {
	tuiFixture
	painted chan struct{}
}

func (o *tuiFastObserver) Watch(ctx context.Context, _ workbench.Terminal, emit func(workbench.Screen)) error {
	for i := range 240 {
		emit(workbench.Screen{Lines: []string{"busy"}, CursorX: i})
	}
	emit(workbench.Screen{Lines: []string{"latest"}, CursorX: 6, CursorVisible: true})
	close(o.painted)
	<-ctx.Done()
	return ctx.Err()
}

func TestTUIWatchKeepsLatestCompleteFrame(t *testing.T) {
	f := &tuiFastObserver{painted: make(chan struct{})}
	u := workbenchTUI{client: f, targets: []workbench.Terminal{{ID: "b"}}}
	u.watch(t.Context())
	defer u.stop()
	select {
	case <-f.painted:
	case <-time.After(2 * time.Second):
		t.Fatal("observer was blocked waiting for a repaint")
	}
	if !u.update() || !u.observing || u.frame.Lines[0] != "latest" || u.frame.CursorX != 6 || u.update() {
		t.Fatal("queued stale frames instead of the latest screen")
	}
}

func (c *tuiFixture) Control(ctx context.Context, t workbench.Terminal, input <-chan []byte, onReady func()) error {
	if t.Identity != "instance#1" {
		return errors.New("wrong target")
	}
	c.controls.Add(1)
	defer c.releases.Add(1)
	if onReady != nil {
		onReady()
	}
	for {
		select {
		case b := <-input:
			select {
			case c.sent <- b:
			case <-ctx.Done():
				return ctx.Err()
			}
		case <-c.lost:
			return errors.New("控制连接断开")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *tuiFixture) expect(t *testing.T, expected string) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	var got strings.Builder
	for got.Len() < len(expected) {
		select {
		case b := <-c.sent:
			got.Write(b)
		case <-timeout:
			t.Fatalf("timeout after %q, want %q", got.String(), expected)
		}
	}
	if got.String() != expected {
		t.Fatalf("unexpected bytes %q, want %q", got.String(), expected)
	}
}

func tuiPress(t *testing.T, u *workbenchTUI, data string) {
	t.Helper()
	var keys tuiDecoder
	events := append(keys.feed([]byte(data)), keys.feed(nil)...)
	if running, _ := u.input(t.Context(), events, 80, 24); !running {
		t.Fatal("unexpected exit")
	}
}

func TestTUIKeyboardStream(t *testing.T) {
	fixture := &tuiFixture{sent: make(chan []byte), lost: make(chan struct{})}
	u := workbenchTUI{client: fixture, page: tuiView, observing: true,
		targets: []workbench.Terminal{{ID: "b", Identity: "instance#1"}},
		frame:   workbench.Screen{Lines: []string{"hello"}, CursorVisible: true, CursorX: 5, Renderer: "libghostty-vt"}}
	defer u.stop()
	press := func(data string) { tuiPress(t, &u, data) }
	press("i\r")
	initial := u.draw(80, 24)
	if !strings.Contains(initial, "Ctrl+]") || strings.Contains(initial, "F12") || !strings.HasSuffix(initial, "\x1b[2;6H\x1b[?25h") {
		t.Fatalf("lost terminal cursor or wrong key bindings %q", initial)
	}
	// The consumer is deliberately blocked until all events are enqueued.
	raw := "中文 来自键盘 " + strings.Repeat("\x1b[B", 1260) + "\x03\x04\x0b\x05\x10\t\x7f\x1b[Z\x1b[2~\x1b[3~\x1b[5~\x1b[6~\x1bOP\x1b[24~\x1b[1;5D\r\x1b"
	press(raw)
	fixture.expect(t, raw)
	if visual := u.draw(80, 24); visual != initial {
		t.Fatalf("forwarded keys changed local screen %q", visual)
	}
	u.frame.ApplicationCursor = true
	press("\x1b[A\x1b[D\x1b[H\x1b[F")
	fixture.expect(t, "\x1bOA\x1bOD\x1bOH\x1bOF")
	u.frame.BracketedPaste = true
	press("\x1b[200~a\r\nb\tc\x1b[201~")
	fixture.expect(t, "\x1b[200~a\nb\tc\x1b[201~")
	press("\x1d")
	if u.page != tuiView || u.keyboard != nil || fixture.controls.Load() != 1 || fixture.releases.Load() != 1 {
		t.Fatal("Ctrl+] must release a single stream, and keep observing")
	}
	press("i\r")
	close(fixture.lost)
	tuiWait(t, &u, func() bool { return u.page == tuiView })
	if u.notice != "控制连接断开" || u.keyboard != nil || fixture.releases.Load() != 2 {
		t.Fatalf("did not handle control disconnect %q", u.notice)
	}
}

func TestTUIRejectedPasteCannotSubmitPartialInput(t *testing.T) {
	for _, data := range []string{"a\nb", "a\x03b"} {
		fixture := &tuiFixture{sent: make(chan []byte, 8)}
		u := workbenchTUI{client: fixture, page: tuiView, observing: true,
			targets: []workbench.Terminal{{ID: "b", Identity: "instance#1"}}}
		defer u.stop()
		tuiPress(t, &u, "i\r")
		tuiPress(t, &u, "prefix\x1b[200~"+data+"\x1b[201~\ri\rnext\r")
		tuiPress(t, &u, "\r") // A separately delivered Enter cannot clear the error either.
		if u.page != tuiView || u.keyboard != nil || !strings.Contains(u.notice, "粘贴") || fixture.releases.Load() != 1 {
			t.Fatalf("paste failure did not end control: page=%d notice=%q", u.page, u.notice)
		}
		for len(fixture.sent) > 0 {
			if got := string(<-fixture.sent); got != "prefix" {
				t.Fatalf("submitted partial command after rejecting paste: %q", got)
			}
		}
		tuiPress(t, &u, "i\rnew")
		fixture.expect(t, "new")
	}
}

func tuiWait(t *testing.T, u *workbenchTUI, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("TUI stalled", u.page, u.notice)
		}
		if !u.update() {
			time.Sleep(time.Millisecond)
		}
	}
}

func TestTUISelectHostAndConfirmLocalStartup(t *testing.T) {
	attempts := 0
	u := workbenchTUI{connect: func(cfg workbench.Config) (workbench.Client, error) {
		attempts++
		if cfg.Host != "" {
			t.Fatalf("local consent retained SSH destination %q", cfg.Host)
		}
		return &tuiFixture{}, nil
	}}
	defer u.stop()
	press := func(data string) { tuiPress(t, &u, data) }
	home := u.draw(80, 24)
	if !strings.Contains(home, "本机") || !strings.Contains(home, "远程 SSH") {
		t.Fatal("expected local and SSH choices", home)
	}
	press("\t\r\r")
	if u.page != tuiAddress || attempts != 0 {
		t.Fatal("an empty SSH host must never select local")
	}
	press("user@dev\r")
	press("\x1b")
	if u.page != tuiAddress || u.config.Host != "user@dev" {
		t.Fatal("Escape should return to the entered SSH host")
	}
	press("\x1b")
	press("\t\r\r")
	consent := u.draw(80, 24)
	if u.page != tuiConsent || attempts != 0 || !strings.Contains(consent, "本机") || strings.Contains(consent, "user@dev") ||
		!strings.Contains(consent, "可能启动 herdr-core") || !strings.Contains(consent, "读取终端列表") {
		t.Fatal("local confirmation missing or a key burst started hc", consent, attempts)
	}
	press("\x1b")
	if u.page != tuiHome || u.index != 0 || attempts != 0 {
		t.Fatal("Escape should return directly to local/SSH selection")
	}
	press("\r\n\x1b")
	if u.page != tuiHome || attempts != 0 {
		t.Fatal("a repeated newline must not grant consent or swallow Escape")
	}
	press("\r")
	press("\r")
	tuiWait(t, &u, func() bool { return u.page == tuiList })
	if attempts != 1 {
		t.Fatal("expected one connection after confirmation", attempts)
	}
}

func TestTUIRemoteConsentReadWriteAndDetach(t *testing.T) {
	fixture := &tuiFixture{events: make(chan workbench.Screen, 1), sent: make(chan []byte, 1)}
	attempts := 0
	u := workbenchTUI{connect: func(cfg workbench.Config) (workbench.Client, error) {
		attempts++
		if cfg.Host != "user@dev" {
			t.Fatalf("target %#v", cfg)
		}
		return fixture, nil
	}}
	defer u.stop()
	press := func(data string) { tuiPress(t, &u, data) }
	press("\x1b[B\ruser@dev\r")
	consent := u.draw(80, 24)
	if u.page != tuiConsent || attempts != 0 || !strings.Contains(consent, "可能启动 herdr-core") || !strings.Contains(consent, "user@dev") {
		t.Fatal("connection before consent")
	}
	press("\r")
	tuiWait(t, &u, func() bool { return u.page == tuiList })
	if attempts != 1 || !strings.Contains(u.draw(80, 24), "结算页") {
		t.Fatal("list missing")
	}
	press("\x1b[B\ri\r")
	if u.page != tuiView || len(fixture.sent) > 0 {
		t.Fatal("input before first frame")
	}
	fixture.events <- workbench.Screen{Lines: []string{"测试界面"}}
	tuiWait(t, &u, func() bool { return u.observing })
	press("abc\r\x1b[A\x1b[200~i\x1b[201~")
	if u.page != tuiView || u.keyboard != nil {
		t.Fatal("input leaked in read-only mode")
	}
	press("i")
	if u.page != tuiGrant || !strings.Contains(u.draw(80, 24), "user@dev") {
		t.Fatal("grant must identify the target")
	}
	press("\r中文 ")
	fixture.expect(t, "中文 ")
	press("\x0b")
	fixture.expect(t, "\x0b")
	if u.applicationCursor {
		t.Fatal("Ctrl+K intercepted")
	}
	press("\x1b[24~")
	if !strings.Contains(u.draw(96, 28), "方向键 · 应用") {
		t.Fatal("missing manual mode on snapshot")
	}
	press("\x1b[A")
	fixture.expect(t, "\x1bOA")
	press("\x1b[O\r")
	if u.page != tuiView || u.keyboard != nil || u.applicationCursor || fixture.releases.Load() != 1 {
		t.Fatal("focus loss must revoke input")
	}
	press("\x1b")
	if u.page != tuiList || fixture.closed.Load() != 1 || u.observing {
		t.Fatal("leaving the view must join the watch")
	}
	press("\r")
	fixture.events <- workbench.Screen{Lines: []string{"only once"}}
	tuiWait(t, &u, func() bool { return u.observing })
	press("i\r")
	close(fixture.events)
	tuiWait(t, &u, func() bool { return u.page == tuiDisconnected })
	press("\r")
	if len(fixture.sent) > 0 || attempts != 1 || !strings.Contains(u.draw(80, 24), "离线") {
		t.Fatal("disconnected view replayed input or lost status")
	}
}

func TestTUIJobCancellationDiscardsLateResults(t *testing.T) {
	finished := false
	j := startTUIJob(t.Context(), func(ctx context.Context) func() {
		<-ctx.Done()
		finished = true
		return func() { t.Fatal("late result applied") }
	})
	j.stop()
	if !finished || j.update() {
		t.Fatal("worker not joined")
	}
}

func TestTUIControlSequencesAndPaste(t *testing.T) {
	var keys tuiDecoder
	if len(keys.feed([]byte("\x1b["))) != 0 {
		t.Fatal("decoded partial key")
	}
	if got := keys.feed([]byte("B")); len(got) != 1 || got[0].name != "Down" {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		raw  string
		want tuiKey
	}{
		{"\x1b[200~你好\x1b[201~", tuiKey{name: "Paste", text: "你好"}},
		{"\x1b[200~a\rb\n\x1b[201~", tuiKey{name: "Paste", text: "a\rb\n"}},
		{"\x1b[200~\x03\x1b[201~", tuiKey{name: "InvalidPaste"}},
		{"\x1b[200~" + strings.Repeat("z", 16384) + "\x1b[201~", tuiKey{name: "InvalidPaste"}},
		{"你", tuiKey{text: "你"}},
	} {
		var got []tuiKey
		for i := 0; i < len(tc.raw); i++ {
			got = append(got, keys.feed([]byte{tc.raw[i]})...)
		}
		if len(got) != 1 || got[0] != tc.want {
			t.Fatalf("got %#v, want %#v", got, tc.want)
		}
	}
	text := "中\x1b]52;c;x\a\r\n\u009b\u202e"
	if got := tuiLine(text, 0, 40); got != "中]52;c;x" || tuiLine("中英", 0, 3) != "中" {
		t.Fatalf("unsafe frame %q", got)
	}
}

func TestTUITerminalTracksOutputAndCanScroll(t *testing.T) {
	u := workbenchTUI{page: tuiView, observing: true, targets: []workbench.Terminal{{ID: "t1"}},
		frame: workbench.Screen{Lines: []string{"first", "2", "3", "4", "5", "6", "7", "latest", "", "", ""}}}
	got := u.draw(60, 8)
	if !strings.Contains(got, "latest") || strings.Contains(got, "first") {
		t.Fatalf("did not follow the last non-empty line %q", got)
	}
	var keys tuiDecoder
	for _, key := range keys.feed([]byte("\x1b[5~")) {
		u.key(t.Context(), key)
	}
	if got = u.draw(60, 8); !strings.Contains(got, "first") || strings.Contains(got, "latest") {
		t.Fatalf("cannot see first page %q", got)
	}
	for _, key := range keys.feed([]byte("\x1b[6~")) {
		u.key(t.Context(), key)
	}
	if got = u.draw(60, 8); !strings.Contains(got, "latest") {
		t.Fatal("scroll back failed")
	}
	u.frame.CursorVisible = true
	u.frame.CursorY = 2
	if got = u.draw(60, 8); !strings.Contains(got, "first") || !strings.HasSuffix(got, "\x1b[4;1H\x1b[?25h") {
		t.Fatalf("cursor not followed %q", got)
	}
}

func TestTUIEmojiCellClipping(t *testing.T) {
	for _, glyph := range []string{"❤️", "🏳️‍🌈", "🇨🇳", "👩‍💻"} {
		if tuiLine(glyph+"X", 0, 2) != glyph || tuiLine(glyph+"X", 2, 1) != "X" {
			t.Errorf("split glyph %q", glyph)
		}
	}
}

func TestTUIStyledRowsAndPlainFallback(t *testing.T) {
	u := workbenchTUI{
		page: tuiView, observing: true, targets: []workbench.Terminal{{ID: "t1"}},
		frame: workbench.Screen{
			Renderer: "libghostty-vt",
			Lines:    []string{"中文   X", "fallback"},
			Runs: [][]workbench.Run{{
				{Text: "中文", Width: 4, FG: 0x1278ff, BG: 0x000901, Bold: true, Italic: true, Underline: true, Strike: true},
				{X: 4, Width: 3, FG: -1, BG: 0},
				{X: 7, Text: "X", Width: 1, FG: -1, BG: -1},
			}},
		},
	}
	screen := u.draw(60, 8)
	want := "\x1b[2;1H\x1b[1m\x1b[3m\x1b[4m\x1b[9m\x1b[38;2;18;120;255m\x1b[48;2;0;9;1m中文\x1b[0m" +
		"\x1b[2;5H\x1b[48;2;0;0;0m   \x1b[0m\x1b[2;8HX\x1b[0m\x1b[3;1Hfallback"
	if !strings.Contains(screen, want) || strings.Contains(screen, u.frame.Renderer) {
		t.Fatalf("unexpected styled frame %q", screen)
	}
}

func TestTUIStyledViewportClipsAtCells(t *testing.T) {
	frame := workbench.Screen{Lines: []string{"one", "中👩‍💻abc中Z"}, Runs: [][]workbench.Run{nil, {
		{Text: "中👩‍💻", Width: 4, FG: -1, BG: -1},
		{X: 4, Text: "abc", Width: 3, FG: 0xff0000, BG: -1},
		{X: 7, Text: "中", Width: 2, FG: -1, BG: 0x80},
		{X: 9, Text: "Z", Width: 1, FG: -1, BG: -1},
	}}}
	var out strings.Builder
	tuiScreenRow(&out, frame, 1, 2, 1, 7)
	want := "\x1b[2;1H 👩‍💻\x1b[0m\x1b[2;4H\x1b[38;2;255;0;0mabc\x1b[0m\x1b[2;7H\x1b[48;2;0;0;128m \x1b[0m"
	if out.String() != want {
		t.Fatalf("styled clip %q want %q", out.String(), want)
	}
}

func TestTUIStyledRunCannotForwardTerminalCommands(t *testing.T) {
	run := workbench.Run{Text: "\x1b]52;c;clip\a\x1b[2J\u009b3m\r\n\x9b4m\u202e", Width: 32, FG: 0x1000000, BG: -1}
	var out strings.Builder
	tuiRun(&out, run, 0, run.Width)
	text, ok := strings.CutSuffix(out.String(), "\x1b[0m")
	if !ok || strings.ContainsAny(text, "\x1b\a\r\n\u009b\u202e") || strings.Contains(text, "\x9b") {
		t.Fatalf("remote control sequence escaped into output %q", out.String())
	}
}

func TestTUILibghosttyScreen(t *testing.T) {
	if !ghosttyvt.Enabled {
		t.Skip("built without libghostty-vt")
	}
	vt, err := ghosttyvt.New(60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer vt.Close()
	if err := vt.Feed([]byte("a\x1b[38;2;41;91;143;48;2;7;8;9;1m中\x1b[0;38;2;1;2;3mZ\x1b[0m\x1b]52;c;dGVzdA==\a")); err != nil {
		t.Fatal(err)
	}
	frame, err := vt.Screen()
	if err != nil {
		t.Fatal(err)
	}
	u := workbenchTUI{page: tuiView, observing: true, targets: []workbench.Terminal{{ID: "t1"}}, frame: frame}
	got := u.draw(80, 24)
	// The first CJK glyph starts at column 2 and occupies two cells.
	want := "\x1b[2;2H\x1b[1m\x1b[38;2;41;91;143m\x1b[48;2;7;8;9m中\x1b[0m" +
		"\x1b[2;4H\x1b[38;2;1;2;3mZ\x1b[0m"
	if !strings.Contains(got, want) || !strings.HasSuffix(got, "\x1b[2;5H\x1b[?25h") || strings.Contains(got, "dGVzdA==") {
		t.Fatalf("unexpected VT to TUI frame %q", got)
	}
}
