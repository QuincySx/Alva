// INPUT: Explicit saved-workspace paths, bounded metadata queries and existing ordinary-session facts.
// OUTPUT: Optional read-only workspace navigation, global automation browsing and last-shown session location contracts.
// POS: [L7 Hub product] Presentation indexes do not expand ExecutionStore or create projects, sessions or tasks.
package hub

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type WorkspaceCursor struct {
	Path string `json:"path"`
}

type WorkspaceEntry struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	SessionCount int    `json:"session_count"`
	LastActiveAt int64  `json:"last_active_at"`
}

type WorkspacePage struct {
	Items   []WorkspaceEntry `json:"items"`
	Next    WorkspaceCursor  `json:"next"`
	HasMore bool             `json:"has_more"`
}

// ExcludeRoot is a location filter, not evidence of how a workspace was
// originally chosen. The product uses it to omit its managed private tree.
type WorkspaceNavigationQuery struct {
	Query       string
	ExcludeRoot string
}

func ValidateWorkspaceNavigation(query WorkspaceNavigationQuery, cursor WorkspaceCursor, limit int) error {
	if limit < 1 || limit > 128 || len(query.Query) > 256 || !utf8.ValidString(query.Query) || strings.ContainsRune(query.Query, 0) {
		return errors.New("bounded workspace navigation query and limit required")
	}
	for _, path := range []string{query.ExcludeRoot, cursor.Path} {
		if path != "" && (len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) || filepath.Clean(path) != path) {
			return errors.New("workspace navigation requires clean absolute paths")
		}
	}
	return nil
}

// Only saved ordinary-session workspace metadata is indexed. Empty projects,
// filesystem discovery and identity/credential discovery are not implied.
type WorkspaceNavigationStore interface {
	PageWorkspaces(context.Context, WorkspaceNavigationQuery, WorkspaceCursor, int) (WorkspacePage, error)
	PageWorkspaceSessions(context.Context, string, string, SessionCursor, int) (SessionPage, error)
}

// OrdinaryNavigationStore omits developer-tab-owned sessions from the sidebar.
// PageSessions remains the independent global search, including those sessions.
type OrdinaryNavigationStore interface {
	PageOrdinarySessions(context.Context, string, SessionCursor, int) (SessionPage, error)
	PinnedOrdinarySessions(context.Context) ([]Session, error)
}

// The existing global 100-configuration budget also bounds this cold index.
// Listing never ticks the scheduler or changes a pinned execution route.
type AutomationBrowseStore interface {
	ListAutomationIndex(context.Context) ([]Automation, error)
}

// LastSessionStore keeps the one session a desktop window last showed, so a
// cold start can reopen it. It is a view location only: reading it never
// selects, resumes or runs anything, and an ID whose session is gone is simply
// not found by the caller. Empty means the new-task page.
type LastSessionStore interface {
	LastSession(context.Context) (string, error)
	SetLastSession(context.Context, string) error
}

// ValidLastSession bounds a remembered location: empty or a short session ID.
func ValidLastSession(id string) bool {
	return len(id) <= 256 && utf8.ValidString(id) && !strings.ContainsAny(id, "\x00\r\n")
}
