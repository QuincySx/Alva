//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/egoist/mygo/ui"
)

// Render only the reviewable fields. The journal owns the request identity,
// binding and argument digests; a display summary must never replace them.
type waitApproval struct {
	ToolName, InputSummary string
	Effect                 abi.Effect
}

// A single-file write's approval summary contains just its path. Look up the
// matching intent once per checkpoint, only while reviewing waits. Never page
// back through history, read the workspace file or infer content from chat.
func (p *NativePage) readWaitReview(session string, previous product.WaitTarget, cached map[string]string) (product.WaitView, map[string]string, error) {
	view, err := p.api().Waits(p.ctx, session)
	if err != nil || p.api().Traces() == nil || view.Status != engine.Waiting {
		return view, nil, err
	}
	// The native checkpoint can precede the product's waiting event.
	// A nil cache means this revision has not been inspected yet.
	if cached != nil && previous == waitTargetFor(view) {
		return view, cached, nil
	}
	target := product.TraceTarget{SessionID: session, BranchID: view.BranchID}
	var steps []product.TraceStep
	inputs := make(map[string]string)
	for _, r := range view.Snapshot.State.Requests {
		var a waitApproval
		if r.Kind != "approval" || json.Unmarshal(r.Payload, &a) != nil || a.ToolName != "write" || a.Effect.Kind != abi.EffectWrite || len(a.Effect.Resources) != 1 || a.InputSummary != a.Effect.Resources[0].Resource {
			continue
		}
		if steps == nil {
			chunk, err := p.api().Traces().Tail(p.ctx, target)
			if err != nil || chunk.Unsupported || chunk.NativeID == "" {
				break
			}
			window := product.NewTraceWindow(0)
			window.Reset(chunk)
			steps = window.Steps()
			if len(steps) == 0 {
				break
			}
		}
		for _, step := range steps {
			if step.Kind != product.TraceStepTool || step.RunID != r.RunID || step.CallID != r.CallID || step.Name != a.ToolName {
				continue
			}
			d, err := p.api().Traces().Detail(p.ctx, target, step)
			if err == nil && !d.Truncated && len(d.Arguments) <= 16<<10 && r.MatchesApprovalInput(d.NativeID, step.Name, json.RawMessage(d.Arguments)) {
				inputs[r.Binding] = d.Arguments
			}
			break
		}
	}
	return view, inputs, nil
}

func (p *NativePage) buildWaitApproval(c *ui.Context, r durable.Request, enabled bool) {
	var detail waitApproval
	valid := json.Unmarshal(r.Payload, &detail) == nil && detail.ToolName != ""
	if !valid {
		ui.Text(c, "无法读取操作内容，请拒绝或刷新后重试。").TextColor(c.Theme().Danger)
	} else {
		if input, ok := p.wait.WriteInputs[r.Binding]; ok {
			detail.InputSummary = input
		}
		activity := interactionActivity(product.InteractionView{Effect: engine.Effect(detail.Effect.Kind)})
		if detail.ToolName == "execute_shell" {
			activity = "运行命令"
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, workspaceIcon("shield-check")).Size(18, 18).TextColor(c.Theme().Accent)
			ui.Text(c, activity).Bold().FontSize(workspaceFontBody)
			if n := len(detail.Effect.Resources); n > 1 {
				ui.Text(c, fmt.Sprintf("共 %d 项", n)).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
			}
			ui.Text(c, detail.ToolName).MinWidth(0).Shrink(1).Wrap().FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		})
		if detail.Effect.Billable {
			ui.Text(c, "此操作可能产生费用。").TextColor(c.Theme().Danger)
		}
		// Keep the consent actions outside the scrollable, untrusted input.
		ui.Scroll(c.Key("details")).Label("Approval details").MaxHeight(230).Shrink(0).Gap(6).Children(func() {
			detail.buildDetails(c)
		})
	}
	if len(r.Result) != 0 {
		var decision struct{ Allow *bool }
		if json.Unmarshal(r.Result, &decision) != nil || decision.Allow == nil {
			ui.Text(c, "无法读取已保存的决定。").Role(ui.RoleStatus).TextColor(c.Theme().Danger)
			return
		}
		text := "已拒绝"
		if *decision.Allow {
			text = "已允许一次"
		}
		ui.Text(c, text).Role(ui.RoleStatus)
		return
	}
	// For multiple requests the final decision must not silently submit
	// unrelated answers or approvals saved by another window.
	one := len(p.wait.View.Snapshot.State.Requests) == 1
	allow, deny := "仅允许这一次", "拒绝这次操作"
	if one {
		allow, deny = "允许一次并继续", "拒绝并继续"
	}
	target := p.waitTarget()
	ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Wrap().Children(func() {
		workspaceControlButton(c, "deny", deny, "ghost", !enabled).OnClick(func() {
			p.decideWaitApproval(target, r, false, one)
		})
		workspaceControlButton(c, "allow", allow, "primary", !enabled || !valid).OnClick(func() {
			p.decideWaitApproval(target, r, true, one)
		})
	})
}

func (a waitApproval) buildDetails(c *ui.Context) {
	claims := a.Effect.Resources
	summary := a.InputSummary
	switch {
	case a.ToolName == "execute_shell":
		ui.Text(c, "命令将在本机运行，可能修改文件或访问网络。").Wrap().TextColor(c.Theme().Danger)
	case a.ToolName == "write_shell_stdin":
		ui.Text(c, "向本机进程发送输入，可能修改文件或访问网络。").Wrap().TextColor(c.Theme().Danger)
	case a.Effect.Kind == abi.EffectWrite && (a.ToolName == "write" || a.ToolName == "write_file"):
		ui.Text(c, "可能新建文件或覆盖已有内容。").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
	case a.Effect.Description != "" && a.Effect.Description != summary && (a.Effect.Kind == abi.EffectUnknown || a.Effect.Kind == abi.EffectExecute || len(claims) == 0):
		ui.Text(c, a.Effect.Description).Wrap().FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
	}
	for _, claim := range claims {
		verb := "访问"
		switch claim.Access {
		case abi.AccessRead:
			verb = "读取"
		case abi.AccessWrite:
			verb = "写入"
		}
		ui.Text(c, verb+"  "+claim.Resource).Wrap().FontSize(workspaceFontBody)
		if claim.Resource == summary && a.Effect.Kind != abi.EffectExecute {
			summary = ""
		}
	}
	if summary == "" {
		if a.ToolName == "write" && a.Effect.Kind == abi.EffectWrite && len(claims) == 1 {
			ui.Text(c, "无法核实文件改动预览。").FontSize(workspaceFontCaption).TextColor(c.Theme().Danger)
		}
		return
	}
	if a.ToolName == "write" && a.Effect.Kind == abi.EffectWrite {
		summary = waitWritePreview(summary, claims)
	}
	// The guard reserves room for "..." then backs up to a rune boundary.
	const summaryLimit = 4 << 10
	if len(a.InputSummary) >= summaryLimit-(utf8.UTFMax-1) && strings.HasSuffix(a.InputSummary, "...") {
		ui.Text(c, "操作摘要可能不完整。").FontSize(workspaceFontCaption).TextColor(c.Theme().Danger)
	}
	workspaceControlTextArea(c, "summary", &summary).Label("Approval input").ReadOnly(true).Height(100)
}

// Present edits only if they match the declared resources in order.
func waitWritePreview(summary string, claims []abi.ResourceClaim) string {
	type fileChange struct {
		Path    string
		Content *string
		Edits   []struct {
			Old, New string
			All      bool
		}
	}
	var batch struct {
		fileChange
		Files []fileChange
	}
	if json.Unmarshal([]byte(summary), &batch) != nil {
		return "未提供完整的文件改动预览。"
	}
	if len(batch.Files) == 0 && batch.Path != "" {
		batch.Files = []fileChange{batch.fileChange}
	}
	if len(batch.Files) == 0 || len(batch.Files) != len(claims) {
		return "未提供完整的文件改动预览。"
	}
	var b strings.Builder
	for i, f := range batch.Files {
		if f.Path != claims[i].Resource || claims[i].Access != abi.AccessWrite {
			return "文件改动与请求路径不一致。"
		}
		if (f.Content != nil) == (len(f.Edits) > 0) {
			return "未提供完整的文件改动预览。"
		}
		if len(batch.Files) > 1 {
			fmt.Fprintf(&b, "%s\n", f.Path)
		}
		if f.Content != nil {
			fmt.Fprintf(&b, "写入内容\n%s\n", *f.Content)
		}
		for _, edit := range f.Edits {
			label := "替换"
			if edit.All {
				label = "全部替换"
			}
			fmt.Fprintf(&b, "%s\n− %s\n+ %s\n", label, edit.Old, edit.New)
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (p *NativePage) decideWaitApproval(target product.WaitTarget, r durable.Request, allow, resume bool) {
	if !p.wait.Current || p.waitTarget() != target || !time.Now().Before(r.ExpiresAt) {
		return
	}
	result := json.RawMessage(`{"allow":false}`)
	if allow {
		result = json.RawMessage(`{"allow":true}`)
	}
	answer := product.WaitResolution{Target: target, RequestID: r.ID, Binding: r.Binding, Result: result}
	p.runWaitAction(resume, func(session string) error {
		if err := p.api().ResolveWait(p.ctx, session, answer); err != nil {
			return errors.New("未能确认审批结果，请刷新后检查。")
		}
		if !resume {
			return nil
		}
		// Re-read the committed revision, never guess the journal sequence.
		// ResumeWait rechecks that exact target and the original recipe.
		view, err := p.api().Waits(p.ctx, session)
		if err != nil || !sameResolvedApproval(view, answer) {
			return errors.New("审批已保存，任务状态已变化，请刷新后检查。")
		}
		target.Revision = view.Snapshot.Revision
		if _, err = p.api().ResumeWait(p.ctx, session, target); err != nil {
			return errors.New("审批已保存，无法继续这一轮。请刷新后检查任务状态。")
		}
		return nil
	})
}

func sameResolvedApproval(v product.WaitView, a product.WaitResolution) bool {
	if !v.CanResume || v.BranchID != a.Target.BranchID || v.TurnID != a.Target.TurnID || v.Snapshot.Revision <= a.Target.Revision || len(v.Snapshot.State.Requests) != 1 {
		return false
	}
	r := v.Snapshot.State.Requests[0]
	return r.Kind == "approval" && r.ID == a.RequestID && r.Binding == a.Binding && string(r.Result) == string(a.Result)
}
