package toolcalling

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

var declared = []wire.ToolDefinition{{Name: "lookup", Parameters: []byte(`{"type":"object"}`)}}

const hermesCall = `<tool_call>{"name":"lookup","arguments":{"n":3}}</tool_call>`
const dsmlCall = `<｜DSML｜ calls><｜DSML｜ invoke name='lookup'><｜DSML｜ parameter name="n" string="false">3</｜DSML｜ parameter></｜DSML｜ invoke></｜DSML｜ calls>`

func TestDialects(t *testing.T) {
	for _, s := range []string{hermesCall, dsmlCall, strings.ReplaceAll(dsmlCall, "｜", "｜｜"), strings.ReplaceAll(dsmlCall, "｜", " | "), strings.NewReplacer("<", "＜", ">", "＞", "calls", "function_calls").Replace(dsmlCall), "<｜tool▁calls▁begin｜><｜tool▁call▁begin｜>function<｜tool▁sep｜>lookup\n```json\n{\"n\":3}\n```<｜tool▁call▁end｜><｜tool▁calls▁end｜>"} {
		got := parse(s, declared, true)
		if len(got) != 1 || string(got[0].Arguments) != `{"n":3}` || got[0].ID == "" {
			t.Errorf("%s: %+v", s, got)
		}
	}
	more := parse(hermesCall+"\n"+strings.Replace(hermesCall, "3", "4", 1), declared, true)
	if len(more) != 2 || more[0].ID == more[1].ID {
		t.Fatal(more)
	}
	if len(parse(hermesCall, declared, false)) != 0 {
		t.Fatal("Hermes outside requested mode")
	}
}
func TestUntrustedOrBrokenMarkupStaysText(t *testing.T) {
	for _, s := range []string{"Example: " + hermesCall, "```\n" + dsmlCall + "\n```", dsmlCall + " text", dsmlCall[:len(dsmlCall)-1], hermesCall + hermesCall, strings.Replace(hermesCall, `"n":3`, `"n":3,"n":4`, 1), strings.Replace(dsmlCall, "lookup", "shell", 1), strings.Replace(dsmlCall, ">3<", ">NaN<", 1), strings.Repeat(" ", maxMarkup) + hermesCall} {
		if got := parse(s, declared, true); len(got) > 0 {
			t.Fatalf("unexpected tool recovery %.90s", s)
		}
	}
}
func TestStreamPrecedenceAndLimits(t *testing.T) {
	for _, tc := range []string{"native", "reasoning", "truncated", "cancel", "disabled", "split", "ordinary"} {
		t.Run(tc, func(t *testing.T) {
			req := abi.ModelRequest{Tools: declared}
			if tc == "disabled" {
				req.Config.DisableTools = true
			}
			var outputs []wire.StreamChunk
			err := Hermes.WrapModel(t.Context(), abi.RuntimeContext{}, req, func(c wire.StreamChunk) error { outputs = append(outputs, c); return nil }, func(ctx context.Context, rt abi.RuntimeContext, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				if len(r.Tools) != 0 {
					t.Fatal("sent native tools")
				}
				reason := "stop"
				if tc == "truncated" {
					reason = "length"
				}
				if tc == "ordinary" {
					if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "hi"}); err != nil {
						return err
					}
					if len(outputs) != 1 {
						t.Fatal("buffered ordinary text")
					}
				}
				kind := wire.ChunkText
				if tc == "reasoning" {
					kind = wire.ChunkReasoning
				}
				for _, ch := range hermesCall {
					if err := emit(wire.StreamChunk{Kind: kind, Text: string(ch)}); err != nil {
						return err
					}
				}
				if tc == "native" {
					if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{Name: "lookup", ID: "native", Arguments: []byte("{}")}}); err != nil {
						return err
					}
				}
				if tc == "cancel" {
					return context.Canceled
				}
				return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: reason})
			})
			if tc == "cancel" && !errors.Is(err, context.Canceled) || tc != "cancel" && err != nil {
				t.Fatal(err)
			}
			var n int
			for _, out := range outputs {
				if out.Kind == wire.ChunkToolCall {
					n++
					if tc == "native" && out.ToolCall.ID != "native" {
						t.Fatal("recovered duplicate")
					}
				}
			}
			want := 0
			if tc == "native" || tc == "split" {
				want = 1
			}
			if n != want {
				t.Fatal(n)
			}
		})
	}
}

func TestTransactionalDSML(t *testing.T) {
	for kind, bad := range map[string]string{"/invoke": `</|DSML|invoke bogus="1">`, "calls": `<|DSML|calls extra="1">`, "parameter": `<|DSML|parameter name=bad>`} {
		s := bad
		if _, ok := take(&s, kind); ok || s != bad {
			t.Fatal(bad, s)
		}
		raw := strings.Replace(dsmlCall, "<｜DSML｜ parameter", bad+"<｜DSML｜ parameter", 1)
		if kind == "calls" {
			raw = strings.Replace(dsmlCall, "<｜DSML｜ calls>", bad, 1)
		}
		if got := parse(raw, declared, true); len(got) != 0 {
			t.Fatal(got)
		}
	}
}
