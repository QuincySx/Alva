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
const DataBlockInstructions = ChartInstructions + "\n\n" + TableInstructions + "\n\n" + MediaInstructions + "\n\n" + HTMLInstructions

// DataBlocksPlugin contributes DataBlockInstructions as a separate system
// prompt part. It never touches the session's own SystemPrompt or its budget.
type DataBlocksPlugin struct{}

func (DataBlocksPlugin) Name() string { return "hub-data-blocks" }
func (DataBlocksPlugin) Register(_ context.Context, r *core.Registrar) error {
	return r.SystemPrompt(DataBlockInstructions)
}
