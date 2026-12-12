//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/extension/telemetry"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
)

func requestTokens(usage wire.Usage) string {
	total := "—"
	if usage.InputTokens <= ^uint64(0)-usage.OutputTokens {
		total = fmt.Sprint(usage.InputTokens + usage.OutputTokens)
	}
	return fmt.Sprintf("输入 %d · 输出 %d · 合计 %s", usage.InputTokens, usage.OutputTokens, total)
}

func requestCache(usage wire.Usage) string {
	var facts []string
	if n := usage.CachedInputTokens; n != nil {
		fact := fmt.Sprintf("命中 %d", *n)
		if usage.InputTokens != 0 && *n <= usage.InputTokens {
			fact += fmt.Sprintf("（%.1f%%）", 100*float64(*n)/float64(usage.InputTokens))
		}
		facts = append(facts, fact)
	}
	if n := usage.CacheWriteInputTokens; n != nil {
		facts = append(facts, fmt.Sprintf("写入 %d", *n))
	}
	if len(facts) == 0 {
		return "未上报"
	}
	return strings.Join(facts, " · ")
}

func requestDifference(q, prev *product.TraceRequest) string {
	var facts []string
	if q.Schema != prev.Schema {
		facts = append(facts, "工具定义变化")
	}
	if q.System != prev.System {
		facts = append(facts, "系统提示变化")
	}
	if q.Base != prev.Base && q.IdentityKnown && prev.IdentityKnown {
		facts = append(facts, "缓存基准变化")
	}
	if len(facts) == 0 {
		facts = append(facts, "工具定义和系统提示一致")
	}
	if delta := q.Messages - prev.Messages; delta != 0 {
		facts = append(facts, fmt.Sprintf("消息 %+d", delta))
	}
	return strings.Join(facts, " · ")
}

func (p *NativePage) buildTraceRequest(c *ui.Context, step product.TraceStep) {
	d := p.trace.detail
	if p.trace.detailBusy || d.StepID != step.ID {
		kit.Text(c, "读取中…", kit.TextProps{Tone: kit.ToneSecondary})
		return
	}
	if u := d.Usage; u != nil {
		traceField(c, "Token", requestTokens(*u))
		traceField(c, "输入缓存", requestCache(*u))
		if u.ReasoningTokens > 0 {
			traceField(c, "输出中推理", fmt.Sprint(u.ReasoningTokens))
		}
	}
	if t := d.Stream; t != nil {
		var values []string
		if t.FirstOutput != nil {
			values = append(values, fmt.Sprintf("首个输出 %d ms", *t.FirstOutput))
		}
		if t.FirstToken != nil {
			values = append(values, fmt.Sprintf("首个文本或推理 %d ms", *t.FirstToken))
		}
		values = append(values, fmt.Sprintf("总计 %d ms", t.Duration))
		traceField(c, "流式响应", strings.Join(values, " · "))
	}
	q := d.Request
	if q == nil {
		traceField(c, "逻辑请求", "无可用记录")
		return
	}
	traceField(c, "逻辑请求", fmt.Sprintf("%d 条消息 · %d 条系统提示 · %d 个工具", q.Messages, q.SystemMessages, q.Tools))
	if prev := d.Previous; prev != nil {
		traceField(c, "对比上次", requestDifference(q, prev))
	}
	if sizes := q.Profile; sizes != nil {
		if len(sizes.Names) > 0 {
			names := strings.Join(sizes.Names, " · ")
			if rest := q.Tools - len(sizes.Names); rest > 0 {
				names += fmt.Sprintf(" · 另 %d 个", rest)
			}
			traceField(c, "工具列表", names)
		}
		var prior telemetry.RequestProfile
		compare := d.Previous != nil && d.Previous.Profile != nil
		if compare {
			prior = *d.Previous.Profile
		}
		for _, field := range []struct {
			label     string
			n, before int
		}{
			{"工具定义", sizes.SchemaBytes, prior.SchemaBytes},
			{"系统文本", sizes.SystemBytes, prior.SystemBytes},
			{"用户文本", sizes.UserBytes, prior.UserBytes},
			{"助手文本", sizes.AssistantBytes, prior.AssistantBytes},
			{"推理文本", sizes.ReasoningBytes, prior.ReasoningBytes},
			{"工具参数", sizes.ArgumentBytes, prior.ArgumentBytes},
			{"工具结果", sizes.ResultBytes, prior.ResultBytes},
		} {
			if field.n == 0 && field.before == 0 {
				continue
			}
			value := workspaceByteSize(int64(field.n))
			if compare && field.n != field.before {
				delta, sign := field.n-field.before, "+"
				if delta < 0 {
					delta, sign = -delta, "−"
				}
				value += "（" + sign + workspaceByteSize(int64(delta)) + "）"
			}
			traceField(c, field.label, value)
		}
		if sizes.References > 0 {
			traceField(c, "引用", fmt.Sprint(sizes.References))
		}
	}
	traceField(c, "系统指纹", excerpt(q.System, 12))
	traceField(c, "工具指纹", excerpt(q.Schema, 12))
	if q.IdentityKnown {
		traceField(c, "缓存基准", excerpt(q.Base, 12))
	}
}
