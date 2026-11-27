// INPUT: Native record metadata and versioned kernel audit vocabulary
// OUTPUT: Group and Visible for current-page native Inspector presentation
// POS: [L6 application shared] Categorization changes only the visible page, never query cursors, model history or native facts.
package inspection

import (
	"strings"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// Group names the Inspector page an entry belongs to.
func Group(entry storage.RecordEntry) string {
	if entry.Namespace == "alva.kernel" && entry.SchemaVersion == 1 {
		switch entry.Kind {
		case abi.RecordModelIntent, abi.RecordModelOutcome:
			return "LLM"
		case abi.RecordToolIntent, abi.RecordToolOutcome:
			return "Tools"
		}
	}
	if entry.Kind == abi.RecordExtension && entry.Namespace == "alva.kernel.audit" && entry.SchemaVersion == 1 {
		if entry.Type == "middleware_hook_batch" {
			return "Middleware"
		}
		if strings.HasPrefix(entry.Type, "llm_") {
			return "LLM"
		}
	}
	return "Other"
}

// Visible reports whether entry belongs to the selected page; empty or All shows everything.
func Visible(entry storage.RecordEntry, group string) bool {
	return group == "" || group == "All" || Group(entry) == group
}
