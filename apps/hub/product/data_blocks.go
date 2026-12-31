package product

import (
	"context"

	"github.com/QuincySx/Alva/sdk/agent/core"
)

// DataBlockInstructions describes every content block a model may emit:
// charts and tables (data drawn natively) and HTML pages (run in the isolated
// preview). Alva receives it through DataBlocksPlugin; external engines only
// through a channel verified to append to the user's own configuration (today
// Claude; see integration/engine/process Config.ProductInstructions).
const DataBlockInstructions = ChartInstructions + "\n\n" + TableInstructions + "\n\n" + MediaInstructions + "\n\n" + ActionInstructions + "\n\n" + HTMLInstructions

// DataBlocksPlugin contributes DataBlockInstructions as a separate system
// prompt part. It never touches the session's own SystemPrompt or its budget.
type DataBlocksPlugin struct{}

func (DataBlocksPlugin) Name() string { return "hub-data-blocks" }
func (DataBlocksPlugin) Register(_ context.Context, r *core.Registrar) error {
	return r.SystemPrompt(DataBlockInstructions)
}

// ActionInstructions describes data only. Host controls decide how to act.
const ActionInstructions = "Omit alva-ui on routine code edits, debugging, or direct Q&A; use it only when an interactive comparison or decision truly helps. For a useful interactive comparison or follow-up, end the reply with one fenced alva-ui block. Example lines:\nv1|review|Review\nfact|Tests|Passed\nchoose|Branch|main|feature\nask|Review changes\nask|Run tests\nReuse the same lowercase ID for updates. Use the user’s language for labels. Prefer native alva-ui over HTML for simple choices. Keep titles short, align comparable facts, use choose for mutually exclusive values and concise verb-first ask labels for distinct next steps. Prefer 1–2 actions. No decorative emoji, icons, markup, button instructions or repeated controls. The host owns layout, colors, selection and disabled states. At most 8 optional facts, one optional choose with 2–6 options, 1–4 ask lines. Labels are plain visible text (64 UTF-8 bytes each, no pipes). Actions only prepare a draft. Never represent approvals or tool execution with this block. An alva-visual page may set data-alva-draft on body to one plain follow-up label (64 UTF-8 bytes) for a native draft button."
