package product

import (
	"strings"
	"sync"
)

// ImageContextFilter tracks per-session excluded historical image IDs so the UI
// continues rendering all screenshots/attachments while subsequent model
// requests omit excluded ones (saving vision tokens without losing history).
type ImageContextFilter struct {
	mu       sync.RWMutex
	excluded map[string]map[string]bool
}

func NewImageContextFilter() *ImageContextFilter {
	return &ImageContextFilter{excluded: make(map[string]map[string]bool)}
}

// Exclude marks an image attachment ID as omitted from future model requests.
func (f *ImageContextFilter) Exclude(sessionID, imageID string) {
	sessionID = strings.TrimSpace(sessionID)
	imageID = strings.TrimSpace(imageID)
	if sessionID == "" || imageID == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.excluded[sessionID] == nil {
		f.excluded[sessionID] = make(map[string]bool)
	}
	f.excluded[sessionID][imageID] = true
}

// Include re-enables a previously excluded image attachment ID.
func (f *ImageContextFilter) Include(sessionID, imageID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if set := f.excluded[strings.TrimSpace(sessionID)]; set != nil {
		delete(set, strings.TrimSpace(imageID))
	}
}

// RestoreAll puts every excluded image back into the session's model context.
func (f *ImageContextFilter) RestoreAll(sessionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.excluded, strings.TrimSpace(sessionID))
}

// KeepLatest keeps only the newest keepCount IDs from orderedIDs (oldest→newest)
// in model context and marks all older IDs excluded.
func (f *ImageContextFilter) KeepLatest(sessionID string, orderedIDs []string, keepCount int) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	if keepCount < 0 {
		keepCount = 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	set := make(map[string]bool)
	cutoff := len(orderedIDs) - keepCount
	if cutoff < 0 {
		cutoff = 0
	}
	for i := 0; i < cutoff; i++ {
		if id := strings.TrimSpace(orderedIDs[i]); id != "" {
			set[id] = true
		}
	}
	if len(set) == 0 {
		delete(f.excluded, sessionID)
		return
	}
	f.excluded[sessionID] = set
}

// IsExcluded reports whether imageID is excluded from model requests.
func (f *ImageContextFilter) IsExcluded(sessionID, imageID string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.excluded[strings.TrimSpace(sessionID)][strings.TrimSpace(imageID)]
}

// FilterIDs returns the subset of orderedIDs still active for model requests.
func (f *ImageContextFilter) FilterIDs(sessionID string, orderedIDs []string) []string {
	f.mu.RLock()
	set := f.excluded[strings.TrimSpace(sessionID)]
	f.mu.RUnlock()
	out := make([]string, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		if !set[id] {
			out = append(out, id)
		}
	}
	return out
}
