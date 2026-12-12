//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/telemetry"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestWorkspaceTraceRequestBreakdown(t *testing.T) {
	seed := newTraceSeed(t)
	seed.turn(t, 0, "", false)
	hash := strings.Repeat("d8c046a3", 8)
	request := product.TraceRequest{System: hash, Schema: strings.Repeat("fed20e4a", 8), Base: strings.Repeat("b8a3de99", 8), IdentityKnown: true, Version: 1, Messages: 4, SystemMessages: 2, Tools: 4, Profile: &telemetry.RequestProfile{
		Names: []string{"read", "write", "list_directory", "search_files"}, SchemaBytes: 2860, SystemBytes: 1520, UserBytes: 87, AssistantBytes: 129, ArgumentBytes: 96, ResultBytes: 412,
	}}
	cache, write := uint64(1536), uint64(0)
	usage := wire.Usage{InputTokens: 2048, OutputTokens: 112, ReasoningTokens: 70, CachedInputTokens: &cache, CacheWriteInputTokens: &write}
	for _, id := range []string{"open", "finish"} {
		request.ID = id
		seed.append(t, abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: id}})
		data, _ := json.Marshal(request)
		stream := json.RawMessage(`{"request_id":"` + id + `","time_to_first_output_ms":482,"time_to_first_token_ms":493,"stream_duration_ms":875}`)
		if _, err := seed.log.AppendRecords(t.Context(), []abi.SessionRecord{
			{Kind: abi.RecordExtension, Namespace: "alva.kernel.audit", Type: "llm_call_start", SchemaVersion: 1, Payload: data},
			{Kind: abi.RecordExtension, Namespace: "alva.kernel.audit", Type: "llm_stream_summary", SchemaVersion: 1, Payload: stream},
		}); err != nil {
			t.Fatal(err)
		}
		seed.append(t, abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: id, Status: abi.OutcomeSucceeded, Usage: &usage}})
		request.Messages += 2
		request.Profile.ResultBytes += 4380
	}
	p, tester := seed.page(t)
	openTraceView(t, tester, p)
	connectionClick(t, tester, "Trace step model/finish")
	settleTrace(t, tester, p)
	connectionClick(t, tester, "Trace detail 请求")
	for _, text := range []string{"输入 2048 · 输出 112 · 合计 2160", "命中 1536（75.0%） · 写入 0", "6 条消息 · 2 条系统提示 · 4 个工具", "工具定义和系统提示一致 · 消息 +2", "read · write · list_directory · search_files", "输出中推理", "4792 字节（+4380 字节）", "首个输出 482 ms"} {
		if !strings.Contains(strings.Join(tester.Texts(), "\n"), text) {
			t.Fatal("missing", text, tester.Texts())
		}
	}
	if got := requestCache(wire.Usage{}); got != "未上报" {
		t.Fatal("missing cache became zero", got)
	}
	if got := requestCache(wire.Usage{CachedInputTokens: &write}); got != "命中 0" {
		t.Fatal("zero cache became missing", got)
	}
	saveChatScreenshot(t, tester, "ade-model-request.png")
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "ade-model-request-dark.png")
}
