//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// Translate only complete, fixed diagnostics in saved error rows. FailureKind
// governs fallback, not presentation (e.g. several different errors are all
// "execution"). Never classify a provider body or hide a joined cleanup error.
func workspaceErrorText(text string) string {
	switch text {
	case "Worker prerequisite is missing or did not complete successfully":
		return "前置任务未完成，当前队列已暂停。"
	case "group member returned no publishable answer":
		return "成员没有返回有效正文，本轮已停止。"
	case "model finished reasoning without a visible reply":
		return "模型结束了推理，但没有返回可显示的答复。"
	case "credential: model endpoint returned HTTP 401":
		return "身份验证失败（401）。请检查或更新模型连接的密钥。"
	case "credential: model endpoint returned HTTP 403":
		return "当前账号无权使用该模型（403）。请检查模型权限或切换连接。"
	case "network: model HTTP transport failed before a response was received":
		return "未收到模型服务的响应。请检查网络和服务地址，恢复后再试。"
	case "context_length: model endpoint rejected the request as longer than the model context window (HTTP 400)":
		return "本次请求超出模型的上下文上限。请缩短消息、减少附件或新建对话。"
	case "invalid_argument: model endpoint returned HTTP 400":
		return "模型服务拒绝了请求（400）。请检查模型参数，或缩短消息后再试。"
	case "invalid_argument: model endpoint rejected the request: missing session identifier header (HTTP 400)":
		return "服务要求提供会话标识（400）。请检查连接的服务地址和协议。"
	case "invalid_prompt: model endpoint returned HTTP 413":
		return "请求过大（413）。请缩短消息或减少附件后再试。"
	case "rate_limited: model endpoint returned HTTP 429":
		return "模型服务限制了请求（429）。请稍后再试，或检查账号额度。"
	case "api_call: model endpoint returned HTTP 404":
		return "找不到模型或服务地址（404）。请检查连接地址和模型 ID。"
	case "api_call: model endpoint returned HTTP 408", "api_call: model endpoint returned HTTP 504":
		return "模型服务响应超时。请检查网络或稍后再试。"
	case "api_call: model endpoint returned HTTP 500", "api_call: model endpoint returned HTTP 502", "api_call: model endpoint returned HTTP 503", "api_call: model endpoint returned HTTP 529":
		return "模型服务暂时不可用。请稍后再试或切换模型。"
	}
	return text
}

// Only offer recovery on the current failed turn. Editing opens the existing
// version editor, so a turn that may already have run tools is never replayed
// merely by clicking the recovery action.
func (p *NativePage) buildWorkspaceFailureActions(c *ui.Context, binding workspaceTranscriptBinding, block product.Block) {
	if p.detail.Session.Status != engine.Failed || p.detail.Session.ID != binding.session || p.transcript.MoreAfter() || block.TurnID == "" || p.busy || p.workspaceComposerRunning() || p.thread.working || p.thread.editTurn != "" {
		return
	}
	for i := len(p.transcriptRows) - 1; i >= 0; i-- {
		if id := p.transcriptBlocks[p.transcriptRows[i].ID].TurnID; id != "" {
			if id != block.TurnID {
				return
			}
			break
		}
	}
	if block.Failure == engine.FailureAuth && p.api().Connections() != nil {
		kit.Button(c, "模型与连接", kit.ButtonProps{Key: "connections", Kind: kit.Ghost, OnClick: func() {
			if p.transcriptBindingCurrent(binding) {
				p.openConnections()
			}
		}})
		return
	}
	user, ok := p.workspaceUserBlockOf(block.TurnID)
	if !ok || user.Truncated || p.workspaceVersionReason(user) != "" {
		return
	}
	kit.Button(c, "编辑重试", kit.ButtonProps{Key: "edit-retry", Kind: kit.Ghost, Tooltip: "检查原消息，确认后再发送", OnClick: func() {
		if p.transcriptBindingCurrent(binding) && p.workspaceVersionReason(user) == "" {
			p.startVersionEdit(user)
			p.workspaceScrollToSequence(user.History)
		}
	}})
}
