package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func (s *CompanionService) knowledgeStore() (hub.CompanionKnowledgeStore, error) {
	ks, ok := s.store.(hub.CompanionKnowledgeStore)
	if !ok {
		return nil, engine.ErrUnsupported
	}
	return ks, nil
}

func knowledgeTextSHA256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func validKnowledgeReceipt(item hub.CompanionGroupKnowledgeItem, owner, groupID, id string) bool {
	return item.Validate() == nil &&
		item.OwnerID == owner &&
		item.GroupID == groupID &&
		item.ID != "" &&
		(id == "" || item.ID == id) &&
		item.Revision > 0 &&
		item.CreatedAt > 0 &&
		item.UpdatedAt >= item.CreatedAt
}

func (s *CompanionService) saveKnowledgeWithReceipt(ctx context.Context, ks hub.CompanionKnowledgeStore, item hub.CompanionGroupKnowledgeItem, expectedGroupRev, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	out, err := ks.SaveCompanionKnowledge(ctx, item, expectedGroupRev, expectedItemRev)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, companionError(err)
	}
	if !validKnowledgeReceipt(out, item.OwnerID, item.GroupID, item.ID) || out.Revision != expectedItemRev+1 {
		return hub.CompanionGroupKnowledgeItem{}, companionReceiptError()
	}
	committed, err := ks.CompanionKnowledgeItem(context.WithoutCancel(ctx), item.OwnerID, item.GroupID, out.ID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, companionError(err)
	}
	if !reflect.DeepEqual(committed, out) {
		return hub.CompanionGroupKnowledgeItem{}, companionReceiptError()
	}
	return out, nil
}

// KnowledgePage lists keyset-paged group knowledge entries with optional status
// and search filtering.
func (s *CompanionService) KnowledgePage(ctx context.Context, owner, groupID string, query hub.CompanionGroupKnowledgeQuery) (hub.CompanionGroupKnowledgePage, error) {
	ctx, done, err := s.operation(ctx)
	if err != nil {
		return hub.CompanionGroupKnowledgePage{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgePage{}, err
	}
	if _, err := s.readGroup(ctx, owner, groupID); err != nil {
		return hub.CompanionGroupKnowledgePage{}, err
	}
	limit := query.Limit
	if limit == 0 {
		limit = hub.DefaultCompanionKnowledgePageLimit
	}
	if limit < 1 || limit > hub.MaxCompanionKnowledgePageLimit || len(query.Before) > 2048 || len(query.Search) > 256 {
		return hub.CompanionGroupKnowledgePage{}, errors.New("invalid companion knowledge page query")
	}
	query.Limit = limit
	page, err := ks.CompanionKnowledgePage(ctx, owner, groupID, query)
	if err != nil {
		return hub.CompanionGroupKnowledgePage{}, companionError(err)
	}
	if !validCompanionPage(len(page.Items), limit, page.HasMore, page.NextBefore, query.Before) {
		return hub.CompanionGroupKnowledgePage{}, companionReceiptError()
	}
	seen := map[string]bool{}
	for _, it := range page.Items {
		if !validKnowledgeReceipt(it, owner, groupID, "") || seen[it.ID] {
			return hub.CompanionGroupKnowledgePage{}, companionReceiptError()
		}
		seen[it.ID] = true
	}
	page.Items = append([]hub.CompanionGroupKnowledgeItem(nil), page.Items...)
	return page, nil
}

// AddKnowledgeNote explicitly creates a confirmed manual note owned by groupID.
func (s *CompanionService) AddKnowledgeNote(ctx context.Context, owner, groupID, title, content string, expectedGroupRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	title = strings.TrimSpace(title)
	if len(content) > hub.MaxCompanionKnowledgeContentBytes || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return hub.CompanionGroupKnowledgeItem{}, errors.New("knowledge note content must be <= 16 KiB valid UTF-8")
	}
	item := hub.CompanionGroupKnowledgeItem{
		OwnerID: owner,
		GroupID: groupID,
		Status:  hub.CompanionKnowledgeConfirmed,
		Title:   title,
		Content: content,
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:   hub.CompanionKnowledgeSourceNote,
			SHA256: knowledgeTextSHA256(content),
			Bytes:  int64(len(content)),
		},
	}
	if err := item.Validate(); err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	return s.saveKnowledgeWithReceipt(ctx, ks, item, expectedGroupRev, 0)
}

// PreviewKnowledgeFile reads a candidate file inside the group's canonical
// workspace via *os.Root without mutating any state, returning bounded content
// and its exact SHA-256 pin for user review before PinKnowledgeFile/RefreshKnowledgeFile.
func (s *CompanionService) PreviewKnowledgeFile(ctx context.Context, owner, groupID, relPath string) (CompanionKnowledgeFilePreview, error) {
	ctx, done, err := s.operation(ctx)
	if err != nil {
		return CompanionKnowledgeFilePreview{}, err
	}
	defer done()
	if _, err := s.knowledgeStore(); err != nil {
		return CompanionKnowledgeFilePreview{}, err
	}
	g, err := s.readGroup(ctx, owner, groupID)
	if err != nil {
		return CompanionKnowledgeFilePreview{}, err
	}
	if g.Deleted {
		return CompanionKnowledgeFilePreview{}, hub.ErrCompanionDisabled
	}
	res, _, err := readCompanionKnowledgeSource(ctx, g.Workspace, relPath)
	if err != nil {
		return CompanionKnowledgeFilePreview{}, err
	}
	return CompanionKnowledgeFilePreview{
		Path:      res.Path,
		Content:   res.Content,
		SHA256:    res.SHA256,
		Bytes:     res.Bytes,
		Truncated: res.Truncated,
	}, nil
}

// PinKnowledgeFile re-reads relPath under the group's canonical workspace via
// *os.Root, verifies its exact SHA-256 matches reviewedSHA256, and saves a
// confirmed file-pinned knowledge item.
func (s *CompanionService) PinKnowledgeFile(ctx context.Context, owner, groupID, title, relPath, reviewedSHA256 string, expectedGroupRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	g, err := s.readGroup(ctx, owner, groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	if g.Deleted {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionDisabled
	}
	if g.Revision != expectedGroupRev {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}
	res, _, err := readCompanionKnowledgeSource(ctx, g.Workspace, relPath)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	if !strings.EqualFold(res.SHA256, strings.TrimSpace(reviewedSHA256)) {
		return hub.CompanionGroupKnowledgeItem{}, fmt.Errorf("%w: file digest changed since preview; preview again before pinning", errKnowledgeSourceChanged)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = path.Base(res.Path)
	}
	item := hub.CompanionGroupKnowledgeItem{
		OwnerID: owner,
		GroupID: groupID,
		Status:  hub.CompanionKnowledgeConfirmed,
		Title:   title,
		Content: res.Content,
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:            hub.CompanionKnowledgeSourceFile,
			Path:            res.Path,
			WorkspaceSHA256: hub.CompanionKnowledgeWorkspaceSHA256(g.Workspace),
			SHA256:          res.SHA256,
			Bytes:           res.Bytes,
		},
	}
	if err := item.Validate(); err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	return s.saveKnowledgeWithReceipt(ctx, ks, item, expectedGroupRev, 0)
}

// ProposeKnowledgeMessage saves a published group message as a candidate
// knowledge entry (explicit user "保存为候选" action; never auto-confirmed).
func (s *CompanionService) ProposeKnowledgeMessage(ctx context.Context, owner, groupID string, scopeRevision uint64, messageID, title string, expectedGroupRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	g, err := s.readGroup(ctx, owner, groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	if g.Deleted {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionDisabled
	}
	if g.Revision != expectedGroupRev {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}
	if scopeRevision == 0 {
		scopeRevision = g.ScopeRevision
	}
	msg, err := ks.CompanionKnowledgeSourceMessage(ctx, owner, groupID, scopeRevision, messageID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, companionError(err)
	}
	content, _ := truncateUTF8Bytes(msg.Text, hub.MaxCompanionKnowledgeContentBytes)
	title = strings.TrimSpace(title)
	if title == "" {
		firstLine := strings.TrimSpace(strings.Split(msg.Text, "\n")[0])
		if firstLine == "" {
			firstLine = msg.Author + " 的发言"
		}
		title, _ = truncateUTF8Bytes(firstLine, 80)
	}
	item := hub.CompanionGroupKnowledgeItem{
		OwnerID: owner,
		GroupID: groupID,
		Status:  hub.CompanionKnowledgeCandidate,
		Title:   title,
		Content: content,
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:          hub.CompanionKnowledgeSourceMessage,
			MessageID:     msg.ID,
			ScopeRevision: msg.GroupRevision,
			SHA256:        knowledgeTextSHA256(msg.Text),
			Bytes:         int64(len(msg.Text)),
		},
	}
	if err := item.Validate(); err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	return s.saveKnowledgeWithReceipt(ctx, ks, item, expectedGroupRev, 0)
}

// ConfirmKnowledge re-verifies source integrity and transitions candidate -> confirmed.
func (s *CompanionService) ConfirmKnowledge(ctx context.Context, owner, groupID, itemID string, expectedGroupRev, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	g, err := s.readGroup(ctx, owner, groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	if g.Deleted {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionDisabled
	}
	if g.Revision != expectedGroupRev {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}
	cur, err := ks.CompanionKnowledgeItem(ctx, owner, groupID, itemID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, companionError(err)
	}
	if cur.Revision != expectedItemRev || cur.Status != hub.CompanionKnowledgeCandidate {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}

	// Re-verify source integrity before confirming.
	if reason, verifyErr := verifyKnowledgeItemSource(ctx, ks, g, cur); verifyErr != nil {
		if reason != "" {
			_, _ = ks.MarkCompanionKnowledgeStale(context.WithoutCancel(ctx), owner, groupID, itemID, expectedItemRev, reason)
		}
		return hub.CompanionGroupKnowledgeItem{}, verifyErr
	}

	next := cur
	next.Status = hub.CompanionKnowledgeConfirmed
	next.StaleReason = ""
	return s.saveKnowledgeWithReceipt(ctx, ks, next, expectedGroupRev, expectedItemRev)
}

// EditKnowledge updates a knowledge item's title and reviewed content (recomputing
// source digest for manual notes; preserving provenance pins for file/message entries).
func (s *CompanionService) EditKnowledge(ctx context.Context, owner, groupID, itemID, title, content string, expectedGroupRev, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	cur, err := ks.CompanionKnowledgeItem(ctx, owner, groupID, itemID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, companionError(err)
	}
	if cur.Revision != expectedItemRev || cur.Status == hub.CompanionKnowledgeArchived {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}
	next := cur
	next.Title = strings.TrimSpace(title)
	next.Content = content
	if next.Source.Kind == hub.CompanionKnowledgeSourceNote {
		next.Source.SHA256 = knowledgeTextSHA256(content)
		next.Source.Bytes = int64(len(content))
	}
	if err := next.Validate(); err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	return s.saveKnowledgeWithReceipt(ctx, ks, next, expectedGroupRev, expectedItemRev)
}

// RefreshKnowledgeFile re-pins a file-backed knowledge item against the group's
// current canonical workspace after user preview/review, clearing any stale status.
func (s *CompanionService) RefreshKnowledgeFile(ctx context.Context, owner, groupID, itemID, reviewedSHA256 string, expectedGroupRev, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	g, err := s.readGroup(ctx, owner, groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	if g.Deleted {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionDisabled
	}
	if g.Revision != expectedGroupRev {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}
	cur, err := ks.CompanionKnowledgeItem(ctx, owner, groupID, itemID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, companionError(err)
	}
	if cur.Revision != expectedItemRev || cur.Source.Kind != hub.CompanionKnowledgeSourceFile || cur.Status == hub.CompanionKnowledgeArchived {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}
	res, _, err := readCompanionKnowledgeSource(ctx, g.Workspace, cur.Source.Path)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	if !strings.EqualFold(res.SHA256, strings.TrimSpace(reviewedSHA256)) {
		return hub.CompanionGroupKnowledgeItem{}, fmt.Errorf("%w: file digest changed since preview; preview again before refreshing", errKnowledgeSourceChanged)
	}
	next := cur
	next.Status = hub.CompanionKnowledgeConfirmed
	next.StaleReason = ""
	next.Content = res.Content
	next.Source.WorkspaceSHA256 = hub.CompanionKnowledgeWorkspaceSHA256(g.Workspace)
	next.Source.SHA256 = res.SHA256
	next.Source.Bytes = res.Bytes
	if err := next.Validate(); err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	return s.saveKnowledgeWithReceipt(ctx, ks, next, expectedGroupRev, expectedItemRev)
}

// ArchiveKnowledge moves an item to archived status (excluding it from retrieval
// while retaining provenance).
func (s *CompanionService) ArchiveKnowledge(ctx context.Context, owner, groupID, itemID string, expectedGroupRev, expectedItemRev uint64) (hub.CompanionGroupKnowledgeItem, error) {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, err
	}
	cur, err := ks.CompanionKnowledgeItem(ctx, owner, groupID, itemID)
	if err != nil {
		return hub.CompanionGroupKnowledgeItem{}, companionError(err)
	}
	if cur.Revision != expectedItemRev {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrCompanionConflict
	}
	next := cur
	next.Status = hub.CompanionKnowledgeArchived
	next.StaleReason = ""
	return s.saveKnowledgeWithReceipt(ctx, ks, next, expectedGroupRev, expectedItemRev)
}

// DeleteKnowledge permanently removes the SQLite knowledge entry without ever
// modifying or deleting external files in the group workspace.
func (s *CompanionService) DeleteKnowledge(ctx context.Context, owner, groupID, itemID string, expectedGroupRev, expectedItemRev uint64) error {
	ctx, done, err := s.operation(ctx, owner+"\x00"+groupID)
	if err != nil {
		return err
	}
	defer done()
	ks, err := s.knowledgeStore()
	if err != nil {
		return err
	}
	return companionError(ks.DeleteCompanionKnowledge(ctx, owner, groupID, itemID, expectedGroupRev, expectedItemRev))
}

func verifyKnowledgeItemSource(ctx context.Context, ks hub.CompanionKnowledgeStore, g hub.CompanionGroup, item hub.CompanionGroupKnowledgeItem) (string, error) {
	switch item.Source.Kind {
	case hub.CompanionKnowledgeSourceNote:
		if knowledgeTextSHA256(item.Content) != item.Source.SHA256 {
			return hub.CompanionKnowledgeStaleSourceChanged, errKnowledgeSourceChanged
		}
		return "", nil
	case hub.CompanionKnowledgeSourceFile:
		if hub.CompanionKnowledgeWorkspaceSHA256(g.Workspace) != item.Source.WorkspaceSHA256 {
			return hub.CompanionKnowledgeStaleWorkspaceChanged, errors.New("group workspace changed since file was pinned")
		}
		res, reason, err := readCompanionKnowledgeSource(ctx, g.Workspace, item.Source.Path)
		if err != nil {
			if reason == "" {
				reason = hub.CompanionKnowledgeStaleSourceDenied
			}
			return reason, err
		}
		if res.SHA256 != item.Source.SHA256 {
			return hub.CompanionKnowledgeStaleSourceChanged, errKnowledgeSourceChanged
		}
		return "", nil
	case hub.CompanionKnowledgeSourceMessage:
		msg, err := ks.CompanionKnowledgeSourceMessage(ctx, item.OwnerID, item.GroupID, item.Source.ScopeRevision, item.Source.MessageID)
		if errors.Is(err, hub.ErrNotFound) {
			return hub.CompanionKnowledgeStaleSourceMissing, errKnowledgeSourceMissing
		}
		if err != nil {
			return hub.CompanionKnowledgeStaleSourceDenied, err
		}
		if knowledgeTextSHA256(msg.Text) != item.Source.SHA256 {
			return hub.CompanionKnowledgeStaleSourceChanged, errKnowledgeSourceChanged
		}
		return "", nil
	default:
		return hub.CompanionKnowledgeStaleSourceDenied, errKnowledgeSourceDenied
	}
}
