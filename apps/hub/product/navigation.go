package product

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func (c *ConversationService) NavigationPage(ctx context.Context, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error) {
	if limit < 1 || limit > 128 || len(query) > 256 || !utf8.ValidString(query) || strings.ContainsRune(query, 0) || cursor.Updated < 0 || len(cursor.ID) > 128 {
		return hub.SessionPage{}, errors.New("bounded session navigation query required")
	}
	port, ok := c.service.Store.(hub.OrdinaryNavigationStore)
	if !ok {
		return hub.SessionPage{}, engine.ErrUnsupported
	}
	page, err := port.PageOrdinarySessions(ctx, query, cursor, limit)
	if err != nil {
		return hub.SessionPage{}, err
	}
	if len(page.Sessions) > limit || len(page.Sessions) == 0 && page.HasMore {
		return hub.SessionPage{}, errors.New("session navigation returned an invalid page")
	}
	seen := make(map[string]bool, len(page.Sessions))
	for _, session := range page.Sessions {
		if session.ID == "" || seen[session.ID] || session.DeletedAt != 0 || session.UpdatedAt <= 0 || cursor.Updated != 0 && (session.UpdatedAt > cursor.Updated || session.UpdatedAt == cursor.Updated && session.ID >= cursor.ID) {
			return hub.SessionPage{}, errors.New("session navigation returned invalid metadata or order")
		}
		seen[session.ID] = true
		cursor = hub.SessionCursor{Updated: session.UpdatedAt, ID: session.ID}
	}
	if len(page.Sessions) != 0 && page.Next != cursor {
		return hub.SessionPage{}, errors.New("session navigation changed its cursor")
	}
	page.Sessions = append([]hub.Session(nil), page.Sessions...)
	return page, nil
}

func (c *ConversationService) NavigationPinned(ctx context.Context) ([]hub.Session, error) {
	port, ok := c.service.Store.(hub.OrdinaryNavigationStore)
	if !ok {
		return nil, engine.ErrUnsupported
	}
	items, err := port.PinnedOrdinarySessions(ctx)
	if err != nil {
		return nil, err
	}
	if len(items) > hub.MaxPinnedSessions {
		return nil, errors.New("pinned navigation exceeds budget")
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if item.ID == "" || !item.Pinned || item.DeletedAt != 0 || seen[item.ID] {
			return nil, errors.New("pinned navigation returned invalid metadata")
		}
		seen[item.ID] = true
	}
	return append([]hub.Session(nil), items...), nil
}

// NavigationAttentionBaseline initializes or reads the cutoff for history that
// predates use of the sidebar read receipts.
func (c *ConversationService) NavigationAttentionBaseline(ctx context.Context) (uint64, error) {
	port, ok := c.service.Store.(hub.NavigationAttentionStore)
	if !ok {
		return 0, engine.ErrUnsupported
	}
	return port.NavigationAttentionBaseline(ctx)
}

// NavigationAttention reads sidebar metadata without opening conversations or tabs.
func (c *ConversationService) NavigationAttention(ctx context.Context, query hub.NavigationAttentionQuery) (hub.NavigationAttentionSnapshot, error) {
	if err := query.Validate(); err != nil {
		return hub.NavigationAttentionSnapshot{}, err
	}
	port, ok := c.service.Store.(hub.NavigationAttentionStore)
	if !ok {
		return hub.NavigationAttentionSnapshot{}, engine.ErrUnsupported
	}
	return port.NavigationAttention(ctx, query)
}

// MarkNavigationRepliesRead saves one bounded batch of actually viewed reply
// identities. Repeating a batch after an uncertain receipt is idempotent.
func (c *ConversationService) MarkNavigationRepliesRead(ctx context.Context, sequences []uint64) error {
	if len(sequences) == 0 || len(sequences) > 512 {
		return errors.New("sidebar reply receipts require 1..512 identities")
	}
	for _, seq := range sequences {
		if seq == 0 || seq > math.MaxInt64 {
			return errors.New("sidebar reply receipts require bounded identities")
		}
	}
	port, ok := c.service.Store.(hub.NavigationAttentionStore)
	if !ok {
		return engine.ErrUnsupported
	}
	return port.MarkNavigationRepliesRead(ctx, sequences)
}

// LastSession is one bounded cold read of the session a window last showed.
// ok is false when nothing is remembered, the store has no such location or
// the session is gone (deleted or missing): the caller stays on a new task.
// Reading it selects, resumes or runs nothing.
func (c *ConversationService) LastSession(ctx context.Context) (session hub.Session, ok bool, err error) {
	port, supported := c.service.Store.(hub.LastSessionStore)
	if !supported {
		return hub.Session{}, false, nil
	}
	id, err := port.LastSession(ctx)
	if err != nil || id == "" {
		return hub.Session{}, false, err
	}
	detail, err := c.Detail(ctx, id)
	if errors.Is(err, hub.ErrNotFound) {
		return hub.Session{}, false, nil
	}
	if err != nil {
		return hub.Session{}, false, err
	}
	return detail.Session, true, nil
}

// RememberSession records the session a window now shows ("" for the
// new-task page). Without a location store it is a no-op.
func (c *ConversationService) RememberSession(ctx context.Context, id string) error {
	port, supported := c.service.Store.(hub.LastSessionStore)
	if !supported {
		return nil
	}
	if !hub.ValidLastSession(id) {
		return errors.New("bounded session ID required")
	}
	return port.SetLastSession(ctx, id)
}

// A launch can spell the same private directory differently on a case-insensitive
// volume. Check the application's own directory, never probe saved project paths.
func foldWorkspaceRoot(root string) bool {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return false
	}
	alias, err := os.Lstat(filepath.Join(filepath.Dir(root), "WORKSPACES"))
	return err == nil && os.SameFile(info, alias)
}

func (s *HubService) BrowseWorkspaces(ctx context.Context, query string, cursor hub.WorkspaceCursor, limit int) (hub.WorkspacePage, error) {
	filter := hub.WorkspaceNavigationQuery{Query: query, ExcludeRoot: filepath.Join(s.DataDirectory, "workspaces")}
	if err := hub.ValidateWorkspaceNavigation(filter, cursor, limit); err != nil {
		return hub.WorkspacePage{}, err
	}
	port, ok := s.Store.(hub.WorkspaceNavigationStore)
	if !ok {
		return hub.WorkspacePage{}, engine.ErrUnsupported
	}
	filter.FoldExcludeRoot = foldWorkspaceRoot(filter.ExcludeRoot)
	page, err := port.PageWorkspaces(ctx, filter, cursor, limit)
	if err != nil {
		return hub.WorkspacePage{}, err
	}
	if len(page.Items) > limit || len(page.Items) == 0 && page.HasMore {
		return hub.WorkspacePage{}, errors.New("workspace navigation returned an invalid page")
	}
	page.Items = append([]hub.WorkspaceEntry(nil), page.Items...)
	previous := cursor.Path
	for i := range page.Items {
		entry := &page.Items[i]
		if hub.ValidateWorkspaceNavigation(hub.WorkspaceNavigationQuery{}, hub.WorkspaceCursor{Path: entry.Path}, 1) != nil || entry.Path == "" || entry.Path <= previous || entry.SessionCount <= 0 || entry.LastActiveAt < 0 {
			return hub.WorkspacePage{}, errors.New("workspace navigation returned invalid stored metadata")
		}
		root := filter.ExcludeRoot
		if n := len(root); len(entry.Path) >= n && (len(entry.Path) == n || entry.Path[n] == filepath.Separator) &&
			(entry.Path[:n] == root || filter.FoldExcludeRoot && strings.EqualFold(entry.Path[:n], root)) {
			return hub.WorkspacePage{}, errors.New("workspace navigation included the excluded managed location")
		}
		entry.Name = filepath.Base(entry.Path)
		previous = entry.Path
	}
	if len(page.Items) != 0 && page.Next.Path != previous {
		return hub.WorkspacePage{}, errors.New("workspace navigation changed its cursor")
	}
	return page, nil
}

func (s *HubService) BrowseWorkspaceSessions(ctx context.Context, workspace, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error) {
	if workspace == "" || hub.ValidateWorkspaceNavigation(hub.WorkspaceNavigationQuery{Query: query}, hub.WorkspaceCursor{Path: workspace}, limit) != nil {
		return hub.SessionPage{}, errors.New("workspace session navigation requires an explicit saved workspace")
	}
	port, ok := s.Store.(hub.WorkspaceNavigationStore)
	if !ok {
		return hub.SessionPage{}, engine.ErrUnsupported
	}
	page, err := port.PageWorkspaceSessions(ctx, workspace, query, cursor, limit)
	if err != nil {
		return hub.SessionPage{}, err
	}
	if len(page.Sessions) > limit || len(page.Sessions) == 0 && page.HasMore {
		return hub.SessionPage{}, errors.New("workspace session navigation returned an invalid page")
	}
	previous := cursor
	seen := make(map[string]bool, len(page.Sessions))
	for _, session := range page.Sessions {
		if session.Workspace != workspace || session.ID == "" || seen[session.ID] || session.UpdatedAt <= 0 {
			return hub.SessionPage{}, errors.New("workspace session navigation changed its scope")
		}
		if previous.Updated != 0 && (session.UpdatedAt > previous.Updated || session.UpdatedAt == previous.Updated && session.ID >= previous.ID) {
			return hub.SessionPage{}, errors.New("workspace session navigation changed its keyset order")
		}
		seen[session.ID] = true
		previous = hub.SessionCursor{Updated: session.UpdatedAt, ID: session.ID}
	}
	if len(page.Sessions) != 0 && page.Next != previous {
		return hub.SessionPage{}, errors.New("workspace session navigation changed its cursor")
	}
	page.Sessions = append([]hub.Session(nil), page.Sessions...)
	return page, nil
}

func (s *HubService) BrowseAutomations(ctx context.Context) ([]hub.Automation, error) {
	port, ok := s.Store.(hub.AutomationBrowseStore)
	if !ok {
		return nil, engine.ErrUnsupported
	}
	items, err := port.ListAutomationIndex(ctx)
	if err != nil {
		return nil, err
	}
	if len(items) > 100 {
		return nil, errors.New("automation index exceeds its 100-config budget")
	}
	items = append([]hub.Automation(nil), items...)
	seen := make(map[string]bool, len(items))
	for i := range items {
		item := &items[i]
		if item.ID == "" || item.SessionID == "" || item.BranchID == "" || item.Revision == 0 || seen[item.ID] || item.AutomationDraft.Validate() != nil || item.Target.Validate() != nil {
			return nil, errors.New("automation index returned invalid stored metadata")
		}
		seen[item.ID] = true
		item.Target.RequiredCapabilities = append([]string(nil), item.Target.RequiredCapabilities...)
	}
	return items, nil
}
