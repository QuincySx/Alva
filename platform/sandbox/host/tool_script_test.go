package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestToolScriptCancellationAndIsolation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := RunToolScript(ctx, `callTool("cancel",{});while(true){}`, func(c context.Context, _ []byte) (any, error) { cancel(); <-c.Done(); return nil, c.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	out, err := RunToolScript(t.Context(), `[typeof readFile,typeof fetch,typeof writeFile,typeof process,typeof __alva].join(" ")`, func(context.Context, []byte) (any, error) { t.Fatal("ambient call"); return nil, nil })
	if err != nil || out.Result != strings.TrimSpace(strings.Repeat("undefined ", 5)) {
		t.Fatal(out, err)
	}
}

func TestStandaloneFuel(t *testing.T) {
	_, err := RunToolScript(t.Context(), "for(;;){}", func(context.Context, []byte) (any, error) { return nil, nil })
	if !errors.Is(err, ErrFuelExhausted) {
		t.Fatal(err)
	}
}
func TestScriptHardLink(t *testing.T) {
	j, dir := scriptFixture(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(dir, "inside")
	if err := os.Link(outside, inside); err != nil {
		t.Fatal(err)
	}
	s := scriptState{job: j}
	if _, err := s.writeFile("inside", []byte("bad"), true); err == nil {
		t.Fatal("append allowed")
	}
	if _, err := s.writeFile("inside", []byte("new"), false); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{inside: "new", outside: "old"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatal(path, string(got), err)
		}
	}
}

func TestToolScriptDeadlineDuringCompileWait(t *testing.T) {
	quickJSBuild <- struct{}{}
	defer func() { <-quickJSBuild }()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	_, err := RunToolScript(ctx, "1", func(context.Context, []byte) (any, error) { return nil, nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
