// INPUT: context, errors, reflect, testing, kernel/abi, llm/wire
// OUTPUT: Conversation-log identity and cancellation cleanup regressions
// POS: [L2 kernel runtime] Accepts value logs with dynamically noncomparable fields without panicking during final settlement.
package core

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type configuredValueLog struct {
	config  any
	flushes *int
}

func (configuredValueLog) ID() string { return "value-log" }
func (configuredValueLog) Messages(context.Context) ([]wire.Message, error) {
	return nil, nil
}
func (configuredValueLog) AppendRecords(_ context.Context, records []abi.SessionRecord) ([]abi.SessionRecord, error) {
	return records, nil
}
func (log configuredValueLog) Flush(context.Context) error {
	*log.flushes++
	return nil
}

func TestLoopSettlesValueLogWithDynamicConfiguration(t *testing.T) {
	for _, config := range []any{"comparable", map[string]string{"backend": "custom"}, []string{"custom"}} {
		name := reflect.TypeOf(config).String()
		t.Run(name, func(t *testing.T) {
			defer func() {
				if value := recover(); value != nil {
					t.Errorf("valid value log panicked during cleanup: %v", value)
				}
			}()
			flushes := 0
			log := configuredValueLog{config: config, flushes: &flushes}
			state, err := abi.NewAgentState(fixtureModel{}, log, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			err = (DefaultAgentLoop{}).Run(ctx, RunConfig{State: state}, nil, func(abi.Event) error { return nil })
			if !errors.Is(err, context.Canceled) || flushes == 0 {
				t.Fatal("cancelled run failed to settle actual log", flushes, err)
			}
			if reflect.ValueOf(log).Comparable() && flushes != 1 {
				t.Fatal("comparable actual log was not deduplicated", flushes)
			}
		})
	}
}

type multiTurnProbeModel struct {
	turns int
}

func (m *multiTurnProbeModel) Stream(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	m.turns++
	if m.turns < 5 {
		call := wire.ToolCall{ID: "call", Name: "unknown_tool", Arguments: []byte(`{}`)}
		if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &call}); err != nil {
			return err
		}
	} else {
		if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "done"}); err != nil {
			return err
		}
	}
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
}

func TestLoopFlushesNonComparableValueLogOnceAcrossTurns(t *testing.T) {
	flushes := 0
	log := configuredValueLog{config: map[string]string{"backend": "custom"}, flushes: &flushes}
	state, err := abi.NewAgentState(&multiTurnProbeModel{}, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := (DefaultAgentLoop{}).Run(t.Context(), RunConfig{State: state}, nil, func(abi.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if flushes != 1 {
		t.Fatalf("expected 1 flush for unchanged non-comparable value log across 5 turns, got %d", flushes)
	}
}

func TestSameLogIdentityHandlesNilLogs(t *testing.T) {
	var empty *configuredValueLog
	if !sameLogIdentity(nil, nil) || sameLogIdentity(nil, empty) || sameLogIdentity(empty, nil) {
		t.Fatal("nil log identity mismatch")
	}
}
