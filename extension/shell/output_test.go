package shell

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadOutputMergesOnlyOneJobWithFixedHighWater(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	const job = "test-job"
	put := func(kind, name string, value []byte) {
		t.Helper()
		if _, err := f.p.retain(ctx, "shell-"+kind, name, value); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < outputPageFrames+3; i++ {
		put([]string{"stdout", "stderr"}[i%2], job, []byte(fmt.Sprintf("out %02d\n", i)))
	}
	put("input", job, []byte("private stdin"))
	put("stdout", "another", []byte("foreign"))
	first, err := ReadOutput(ctx, f.repo, "owner", "native", job, 0, 0)
	if err != nil || !first.More || len(first.Lines) != outputPageFrames {
		t.Fatal("first page", first, err)
	}
	put("stdout", job, []byte("after snapshot"))
	next, err := ReadOutput(ctx, f.repo, "owner", "native", job, first.Next, first.HighWater)
	if err != nil || next.More || len(next.Lines) != 3 || next.HighWater != first.HighWater {
		t.Fatal("next", next, err)
	}
	for i, line := range append(first.Lines, next.Lines...) {
		if line.Stream != []string{"stdout", "stderr"}[i%2] || line.Text != fmt.Sprintf("out %02d", i) {
			t.Fatal(i, line)
		}
	}
	if _, err := ReadOutput(ctx, f.repo, "another", "native", job, 0, 0); err == nil {
		t.Fatal("foreign owner")
	}
	if _, err := ReadOutput(ctx, f.repo, "owner", "native", "", 0, 0); err == nil {
		t.Fatal("empty job disclosed unrestricted stream")
	}
	if _, err := ReadOutput(ctx, f.repo, "owner", "native", job, first.HighWater+1, first.HighWater); err == nil {
		t.Fatal("invalid continuation")
	}
}

func TestReadOutputUsesRedactedFramesAndFlagsOmissions(t *testing.T) {
	f := newFixture(t)
	for _, b := range [][]byte{[]byte("Authorization: Bearer fixture-value"), {0xff, 0xfe}, []byte(strings.Repeat("行", 1000)), []byte(strings.Repeat("x", outputFrameBytes+1)), []byte(strings.Repeat("\x1b", outputLineBytes))} {
		if _, err := f.p.retain(t.Context(), "shell-stderr", "test", b); err != nil {
			t.Fatal(err)
		}
	}
	p, err := ReadOutput(t.Context(), f.repo, "owner", "native", "test", 0, 0)
	if err != nil || len(p.Lines) != 5 || p.Lines[0].Text != "[REDACTED]" || !p.Lines[1].Binary || p.Lines[1].Text != "" || !p.Lines[3].Limited || p.Lines[3].Text != "" {
		t.Fatalf("wrong output %v (%d lines)", err, len(p.Lines))
	}
	for _, i := range []int{2, 4} {
		if !p.Lines[i].Limited || !utf8.ValidString(p.Lines[i].Text) || len(p.Lines[i].Text) > outputLineBytes {
			t.Fatalf("unbounded or malformed text at %d", i)
		}
	}
}

func TestJobReceiptRequiresTaskAndToolIdentities(t *testing.T) {
	f := newFixture(t)
	result, err := callInRun(t, f, f.runtime.RunID, "execute_shell", map[string]any{"command": "printf 'check failed\\n' >&2; exit 7"})
	if err != nil || !result.IsError || len(result.Content) != 1 {
		t.Fatal(err, result)
	}
	receipt := result.Content[0].Text
	status, ok := JobReceipt(receipt, result.CallID)
	if !ok || !status.Reaped || status.ExitCode == nil || *status.ExitCode != 7 {
		t.Fatal(receipt)
	}
	if _, ok := JobReceipt(receipt, "other"); ok {
		t.Fatal("accepted other call")
	}
	page, err := ReadOutput(t.Context(), f.repo, "owner", "native", status.Task.ID, 0, 0)
	if err != nil || len(page.Lines) != 1 || page.Lines[0].Stream != "stderr" || page.Lines[0].Text != "check failed" {
		t.Fatal(page, err)
	}
}
