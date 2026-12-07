//go:build desktop && e2e

package hubdesktop

import (
	"log/slog"
	"os"
	"sync"
)

// A signed e2e build can run without the debug server, which is exactly when the
// automation harness needs the search phases. Fall back to stderr only under the
// same MYGO_AUTOMATION opt-in MyGo already requires, shared once so concurrent
// windows still write whole lines rather than interleaved fragments.
var workspaceSearchFallbackLogger = sync.OnceValue(func() *slog.Logger {
	if os.Getenv("MYGO_AUTOMATION") == "" {
		return nil
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, nil))
})

func workspaceSearchTraceLogger(existing *slog.Logger) *slog.Logger {
	if existing != nil {
		return existing
	}
	return workspaceSearchFallbackLogger()
}
