package artideck

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	waitPollInterval      = 100 * time.Millisecond
	waitHeartbeatInterval = 5 * time.Second
	waitLeaseTTL          = 15 * time.Second
)

var (
	deckLocksMu sync.Mutex
	deckLocks   = map[string]*sync.Mutex{}

	notifyMu sync.Mutex
	notifyCh = map[string]chan struct{}{}
)

func absWorkspaceRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("workspace root required")
	}
	return filepath.Abs(root)
}

func deckMutex(absRoot string) *sync.Mutex {
	deckLocksMu.Lock()
	defer deckLocksMu.Unlock()
	mu, ok := deckLocks[absRoot]
	if !ok {
		mu = &sync.Mutex{}
		deckLocks[absRoot] = mu
	}
	return mu
}

func feedbackNotifyKey(absRoot, id string) string {
	return absRoot + "\x00" + id
}

func feedbackWaitChan(absRoot, id string) <-chan struct{} {
	key := feedbackNotifyKey(absRoot, id)
	notifyMu.Lock()
	defer notifyMu.Unlock()
	ch, ok := notifyCh[key]
	if !ok {
		ch = make(chan struct{})
		notifyCh[key] = ch
	}
	return ch
}

func broadcastFeedback(absRoot, id string) {
	key := feedbackNotifyKey(absRoot, id)
	notifyMu.Lock()
	if ch, ok := notifyCh[key]; ok {
		close(ch)
		notifyCh[key] = make(chan struct{})
	}
	notifyMu.Unlock()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func openDeckRoot(root string, create bool) (deck *os.Root, absRoot string, err error) {
	absRoot, err = absWorkspaceRoot(root)
	if err != nil {
		return nil, "", err
	}
	ws, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, "", err
	}
	defer ws.Close()
	info, err := ws.Lstat(DeckDir)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil, absRoot, os.ErrNotExist
		}
		if mkErr := ws.Mkdir(DeckDir, 0o755); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
			return nil, absRoot, mkErr
		}
		info, err = ws.Lstat(DeckDir)
	}
	if err != nil {
		return nil, absRoot, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, absRoot, ErrSymlink
	}
	if !info.IsDir() {
		return nil, absRoot, errors.New(".alva-deck is not a directory")
	}
	deck, err = ws.OpenRoot(DeckDir)
	if err != nil {
		return nil, absRoot, err
	}
	return deck, absRoot, nil
}

func openSubRoot(parent *os.Root, name string, create bool) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil, os.ErrNotExist
		}
		if mkErr := parent.Mkdir(name, 0o755); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
			return nil, mkErr
		}
		info, err = parent.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrSymlink
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", name)
	}
	return parent.OpenRoot(name)
}

func readBoundedFromRoot(r *os.Root, name string) ([]byte, error) {
	info, err := r.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrSymlink
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > MaxFileSize {
		return nil, fmt.Errorf("file exceeds %d bytes limit", MaxFileSize)
	}
	f, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		return nil, fmt.Errorf("file exceeds %d bytes limit", MaxFileSize)
	}
	return data, nil
}

func atomicWriteJSONInRoot(r *os.Root, filename string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > MaxFileSize {
		return fmt.Errorf("file exceeds %d bytes limit", MaxFileSize)
	}
	tmpName := ".tmp-" + randomHex(8) + ".json"
	f, err := r.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = r.Remove(tmpName)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := r.Rename(tmpName, filename); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writeExclusiveJSONInRoot(r *os.Root, filename string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > MaxFileSize {
		return fmt.Errorf("file exceeds %d bytes limit", MaxFileSize)
	}
	f, err := r.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = r.Remove(filename)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = r.Remove(filename)
		return err
	}
	return f.Close()
}

func readDirNames(r *os.Root) ([]os.DirEntry, error) {
	f, err := r.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func isArtifactFilename(name string) bool {
	if strings.HasPrefix(name, ".") {
		return false
	}
	return strings.HasSuffix(name, ".json")
}

func isAgentStateFilename(name string) bool {
	return strings.HasSuffix(name, ".agent.json")
}

func agentStateFilename(id string) string {
	return id + ".agent.json"
}

func eventFilename(seq uint64) string {
	return fmt.Sprintf("%06d.json", seq)
}

func parseEventSeq(name string) (uint64, bool) {
	if !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
		return 0, false
	}
	stem := strings.TrimSuffix(name, ".json")
	seq, err := strconv.ParseUint(stem, 10, 64)
	if err != nil || seq == 0 {
		return 0, false
	}
	return seq, true
}

func readArtifactFromRoot(deck *os.Root, id string) (Artifact, error) {
	candidates := []string{id + ".json", id + ".deck.json"}
	for _, name := range candidates {
		raw, err := readBoundedFromRoot(deck, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Artifact{}, err
		}
		var a Artifact
		if err := json.Unmarshal(raw, &a); err != nil {
			return Artifact{}, fmt.Errorf("decode artifact %q: %w", id, err)
		}
		if err := a.Validate(); err != nil {
			return Artifact{}, err
		}
		if a.ID != id {
			continue
		}
		if a.ContentSHA256 == "" {
			a.ContentSHA256 = ComputeArtifactSHA256(a)
		}
		return a, nil
	}
	entries, err := readDirNames(deck)
	if err != nil {
		return Artifact{}, err
	}
	count := 0
	for _, entry := range entries {
		if count >= MaxFiles {
			break
		}
		if entry.IsDir() || !entry.Type().IsRegular() || !isArtifactFilename(entry.Name()) {
			continue
		}
		count++
		raw, err := readBoundedFromRoot(deck, entry.Name())
		if err != nil {
			continue
		}
		var a Artifact
		if json.Unmarshal(raw, &a) == nil && a.ID == id && a.Validate() == nil {
			if a.ContentSHA256 == "" {
				a.ContentSHA256 = ComputeArtifactSHA256(a)
			}
			return a, nil
		}
	}
	return Artifact{}, ErrNotFound
}

func readFeedbackFromRoot(deck *os.Root, id string) (Feedback, bool, error) {
	fbRoot, err := openSubRoot(deck, FeedbackDir, false)
	if errors.Is(err, os.ErrNotExist) {
		return Feedback{}, false, nil
	}
	if err != nil {
		return Feedback{}, false, err
	}
	defer fbRoot.Close()
	raw, err := readBoundedFromRoot(fbRoot, id+".json")
	if errors.Is(err, os.ErrNotExist) {
		return Feedback{}, false, nil
	}
	if err != nil {
		return Feedback{}, false, err
	}
	var fb Feedback
	if err := json.Unmarshal(raw, &fb); err != nil {
		return Feedback{}, false, fmt.Errorf("decode feedback %q: %w", id, err)
	}
	return fb, true, nil
}

func readAgentStateFromRoot(deck *os.Root, id string) (AgentFeedbackState, error) {
	empty := AgentFeedbackState{ArtifactID: id}
	fbRoot, err := openSubRoot(deck, FeedbackDir, false)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	defer fbRoot.Close()
	raw, err := readBoundedFromRoot(fbRoot, agentStateFilename(id))
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var st AgentFeedbackState
	if err := json.Unmarshal(raw, &st); err != nil {
		return empty, fmt.Errorf("decode agent feedback state %q: %w", id, err)
	}
	st.ArtifactID = id
	return st, nil
}

func writeAgentStateToRoot(deck *os.Root, st AgentFeedbackState) error {
	fbRoot, err := openSubRoot(deck, FeedbackDir, true)
	if err != nil {
		return err
	}
	defer fbRoot.Close()
	return atomicWriteJSONInRoot(fbRoot, agentStateFilename(st.ArtifactID), st)
}

func readEventsFromRoot(deck *os.Root, id string, agent AgentFeedbackState) ([]FeedbackEvent, uint64, error) {
	fbRoot, err := openSubRoot(deck, FeedbackDir, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer fbRoot.Close()
	evBase, err := openSubRoot(fbRoot, FeedbackEventsDir, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer evBase.Close()
	evRoot, err := openSubRoot(evBase, id, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer evRoot.Close()
	entries, err := readDirNames(evRoot)
	if err != nil {
		return nil, 0, err
	}
	type seqEntry struct {
		seq  uint64
		name string
	}
	var seqs []seqEntry
	for _, entry := range entries {
		if entry.IsDir() || !entry.Type().IsRegular() {
			continue
		}
		if seq, ok := parseEventSeq(entry.Name()); ok {
			seqs = append(seqs, seqEntry{seq: seq, name: entry.Name()})
		}
	}
	slices.SortFunc(seqs, func(a, b seqEntry) int {
		if a.seq < b.seq {
			return -1
		}
		if a.seq > b.seq {
			return 1
		}
		return 0
	})
	if len(seqs) > MaxFiles {
		seqs = seqs[len(seqs)-MaxFiles:]
	}
	var events []FeedbackEvent
	var latest uint64
	for _, se := range seqs {
		raw, err := readBoundedFromRoot(evRoot, se.name)
		if err != nil {
			continue
		}
		var ev FeedbackEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			continue
		}
		if ev.Seq == 0 {
			ev.Seq = se.seq
		}
		if ev.Seq > latest {
			latest = ev.Seq
		}
		events = append(events, ev)
	}
	for i := range events {
		switch {
		case events[i].Seq <= agent.AppliedSeq:
			events[i].State = FeedbackStateApplied
		case events[i].Seq <= agent.AckedSeq:
			events[i].State = FeedbackStateDelivered
		case events[i].Seq < latest:
			events[i].State = FeedbackStateSuperseded
		default:
			events[i].State = FeedbackStatePending
		}
	}
	return events, latest, nil
}

// List returns summaries of all valid artifacts in <root>/.alva-deck/.
func List(root string) ([]ArtifactSummary, error) {
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer deck.Close()
	entries, err := readDirNames(deck)
	if err != nil {
		return nil, err
	}
	var out []ArtifactSummary
	seen := map[string]bool{}
	count := 0
	for _, entry := range entries {
		if count >= MaxFiles {
			break
		}
		if entry.IsDir() || !entry.Type().IsRegular() || !isArtifactFilename(entry.Name()) {
			continue
		}
		count++
		raw, err := readBoundedFromRoot(deck, entry.Name())
		if err != nil {
			continue
		}
		var a Artifact
		if err := json.Unmarshal(raw, &a); err != nil || a.Validate() != nil {
			continue
		}
		if seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		if a.ContentSHA256 == "" {
			a.ContentSHA256 = ComputeArtifactSHA256(a)
		}
		fb, hasFB, _ := readFeedbackFromRoot(deck, a.ID)
		agent, _ := readAgentStateFromRoot(deck, a.ID)
		_, latestSeq, _ := readEventsFromRoot(deck, a.ID, agent)
		if latestSeq == 0 && fb.Seq > 0 {
			latestSeq = fb.Seq
		}
		out = append(out, ArtifactSummary{
			ID:            a.ID,
			Kind:          a.Kind,
			Title:         a.Title,
			Summary:       a.Summary,
			UpdatedAt:     a.UpdatedAt,
			Revision:      a.Revision,
			ContentSHA256: a.ContentSHA256,
			Submitted:     hasFB || latestSeq > 0,
			SubmittedAt:   fb.SubmittedAt,
			LatestSeq:     latestSeq,
			AckedSeq:      agent.AckedSeq,
			AppliedSeq:    agent.AppliedSeq,
		})
	}
	slices.SortFunc(out, func(a, b ArtifactSummary) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Read loads a single artifact by id from <root>/.alva-deck/.
func Read(root, id string) (Artifact, error) {
	if !ValidID(id) {
		return Artifact{}, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return Artifact{}, ErrNotFound
	}
	if err != nil {
		return Artifact{}, err
	}
	defer deck.Close()
	return readArtifactFromRoot(deck, id)
}

// Write validates and atomically writes an artifact to <root>/.alva-deck/<id>.json,
// incrementing Revision and enforcing ExpectedRevision CAS when provided.
func Write(root string, artifact Artifact) (Artifact, error) {
	if err := artifact.Validate(); err != nil {
		return Artifact{}, err
	}
	absRoot, err := absWorkspaceRoot(root)
	if err != nil {
		return Artifact{}, err
	}
	mu := deckMutex(absRoot)
	mu.Lock()
	defer mu.Unlock()
	unlockFile, err := lockDeckFile(absRoot)
	if err != nil {
		return Artifact{}, err
	}
	defer unlockFile()

	deck, _, err := openDeckRoot(absRoot, true)
	if err != nil {
		return Artifact{}, err
	}
	defer deck.Close()

	var currentRev uint64
	if existing, err := readArtifactFromRoot(deck, artifact.ID); err == nil {
		currentRev = existing.Revision
	} else if !errors.Is(err, ErrNotFound) {
		return Artifact{}, err
	}
	if artifact.ExpectedRevision > 0 && currentRev != artifact.ExpectedRevision {
		return Artifact{}, fmt.Errorf("%w: current=%d expected=%d", ErrRevisionConflict, currentRev, artifact.ExpectedRevision)
	}

	artifact.ExpectedRevision = 0
	artifact.Revision = currentRev + 1
	artifact.ContentSHA256 = ComputeArtifactSHA256(artifact)
	if strings.TrimSpace(artifact.UpdatedAt) == "" {
		artifact.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := atomicWriteJSONInRoot(deck, artifact.ID+".json", artifact); err != nil {
		return Artifact{}, err
	}
	return artifact, nil
}

// ReadFeedback loads the compatibility feedback snapshot for artifact id.
// Returns (zero, false, nil) if absent.
func ReadFeedback(root, id string) (Feedback, bool, error) {
	if !ValidID(id) {
		return Feedback{}, false, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return Feedback{}, false, nil
	}
	if err != nil {
		return Feedback{}, false, err
	}
	defer deck.Close()
	fb, ok, err := readFeedbackFromRoot(deck, id)
	if err != nil || !ok {
		return fb, ok, err
	}
	if agent, aErr := readAgentStateFromRoot(deck, id); aErr == nil && fb.Seq > 0 {
		switch {
		case fb.Seq <= agent.AppliedSeq:
			fb.State = FeedbackStateApplied
		case fb.Seq <= agent.AckedSeq:
			fb.State = FeedbackStateDelivered
		default:
			fb.State = FeedbackStatePending
		}
	}
	return fb, true, nil
}

// ListFeedbackEvents returns immutable feedback events for artifact id sorted by seq.
func ListFeedbackEvents(root, id string) ([]FeedbackEvent, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer deck.Close()
	agent, err := readAgentStateFromRoot(deck, id)
	if err != nil {
		return nil, err
	}
	events, _, err := readEventsFromRoot(deck, id, agent)
	return events, err
}

// ReadAgentState reads agent acknowledgement, apply watermarks, and waiter lease.
func ReadAgentState(root, id string) (AgentFeedbackState, error) {
	if !ValidID(id) {
		return AgentFeedbackState{}, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return AgentFeedbackState{ArtifactID: id}, nil
	}
	if err != nil {
		return AgentFeedbackState{}, err
	}
	defer deck.Close()
	return readAgentStateFromRoot(deck, id)
}

// SaveFeedback atomically appends an immutable FeedbackEvent under
// .alva-deck/feedback/events/<id>/<seq>.json and updates the compatibility
// snapshot .alva-deck/feedback/<id>.json.
func SaveFeedback(root string, fb Feedback) (Feedback, error) {
	if !ValidID(fb.ArtifactID) {
		return Feedback{}, fmt.Errorf("%w: %q", ErrInvalidID, fb.ArtifactID)
	}
	absRoot, err := absWorkspaceRoot(root)
	if err != nil {
		return Feedback{}, err
	}
	mu := deckMutex(absRoot)
	mu.Lock()
	unlockFile, err := lockDeckFile(absRoot)
	if err != nil {
		mu.Unlock()
		return Feedback{}, err
	}
	deck, _, err := openDeckRoot(absRoot, true)
	if err != nil {
		unlockFile()
		mu.Unlock()
		return Feedback{}, err
	}
	if a, aErr := readArtifactFromRoot(deck, fb.ArtifactID); aErr == nil {
		if fb.ArtifactRevision == 0 {
			fb.ArtifactRevision = a.Revision
		}
		if fb.ArtifactSHA256 == "" {
			fb.ArtifactSHA256 = a.ContentSHA256
		}
	}
	agent, _ := readAgentStateFromRoot(deck, fb.ArtifactID)
	_, latestSeq, err := readEventsFromRoot(deck, fb.ArtifactID, agent)
	if err != nil {
		_ = deck.Close()
		unlockFile()
		mu.Unlock()
		return Feedback{}, err
	}
	if prev, ok, _ := readFeedbackFromRoot(deck, fb.ArtifactID); ok && prev.Seq > latestSeq {
		latestSeq = prev.Seq
	}
	seq := latestSeq + 1
	now := time.Now().UTC().Format(time.RFC3339)
	fb.Seq = seq
	fb.SubmittedAt = now
	fb.State = FeedbackStatePending
	fb.Choices = sanitizeMap(fb.Choices, MaxFeedbackEntries, 256)
	fb.TextAnswers = sanitizeMap(fb.TextAnswers, MaxFeedbackEntries, MaxFeedbackAnnotationLen)
	fb.Notes = sanitizeMap(fb.Notes, MaxFeedbackEntries, MaxFeedbackAnnotationLen)
	fb.SummaryNote = truncateRunes(fb.SummaryNote, MaxFeedbackAnnotationLen)

	ev := FeedbackEvent{
		Seq:              seq,
		ArtifactID:       fb.ArtifactID,
		ArtifactRevision: fb.ArtifactRevision,
		ArtifactSHA256:   fb.ArtifactSHA256,
		Choices:          fb.Choices,
		TextAnswers:      fb.TextAnswers,
		Notes:            fb.Notes,
		SummaryNote:      fb.SummaryNote,
		SubmittedAt:      now,
		State:            FeedbackStatePending,
	}

	fbRoot, err := openSubRoot(deck, FeedbackDir, true)
	if err != nil {
		_ = deck.Close()
		unlockFile()
		mu.Unlock()
		return Feedback{}, err
	}
	evBase, err := openSubRoot(fbRoot, FeedbackEventsDir, true)
	if err != nil {
		_ = fbRoot.Close()
		_ = deck.Close()
		unlockFile()
		mu.Unlock()
		return Feedback{}, err
	}
	evRoot, err := openSubRoot(evBase, fb.ArtifactID, true)
	if err != nil {
		_ = evBase.Close()
		_ = fbRoot.Close()
		_ = deck.Close()
		unlockFile()
		mu.Unlock()
		return Feedback{}, err
	}
	err = writeExclusiveJSONInRoot(evRoot, eventFilename(seq), ev)
	_ = evRoot.Close()
	_ = evBase.Close()
	if err == nil {
		err = atomicWriteJSONInRoot(fbRoot, fb.ArtifactID+".json", fb)
	}
	_ = fbRoot.Close()
	_ = deck.Close()
	unlockFile()
	mu.Unlock()
	if err != nil {
		return Feedback{}, err
	}
	broadcastFeedback(absRoot, fb.ArtifactID)
	return fb, nil
}

// AckFeedback idempotently advances AckedSeq for artifact id up to seq.
func AckFeedback(root, id string, seq uint64, by string) (AgentFeedbackState, error) {
	if !ValidID(id) {
		return AgentFeedbackState{}, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	if seq == 0 {
		return AgentFeedbackState{}, fmt.Errorf("%w: must be >= 1", ErrInvalidSeq)
	}
	absRoot, err := absWorkspaceRoot(root)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	mu := deckMutex(absRoot)
	mu.Lock()
	defer mu.Unlock()
	unlockFile, err := lockDeckFile(absRoot)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	defer unlockFile()
	deck, _, err := openDeckRoot(absRoot, false)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	defer deck.Close()
	st, err := readAgentStateFromRoot(deck, id)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	_, latestSeq, err := readEventsFromRoot(deck, id, st)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	if seq > latestSeq {
		return AgentFeedbackState{}, fmt.Errorf("%w: seq %d exceeds latest %d", ErrInvalidSeq, seq, latestSeq)
	}
	if seq <= st.AckedSeq {
		return st, nil
	}
	st.AckedSeq = seq
	st.AckedBy = truncateRunes(by, 128)
	st.AckedAt = time.Now().UTC().Format(time.RFC3339)
	if err := writeAgentStateToRoot(deck, st); err != nil {
		return AgentFeedbackState{}, err
	}
	return st, nil
}

// ApplyFeedback idempotently advances AppliedSeq (and AckedSeq) for artifact id up to seq.
func ApplyFeedback(root, id string, seq uint64, by string) (AgentFeedbackState, error) {
	if !ValidID(id) {
		return AgentFeedbackState{}, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	if seq == 0 {
		return AgentFeedbackState{}, fmt.Errorf("%w: must be >= 1", ErrInvalidSeq)
	}
	absRoot, err := absWorkspaceRoot(root)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	mu := deckMutex(absRoot)
	mu.Lock()
	defer mu.Unlock()
	unlockFile, err := lockDeckFile(absRoot)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	defer unlockFile()
	deck, _, err := openDeckRoot(absRoot, false)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	defer deck.Close()
	st, err := readAgentStateFromRoot(deck, id)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	_, latestSeq, err := readEventsFromRoot(deck, id, st)
	if err != nil {
		return AgentFeedbackState{}, err
	}
	if seq > latestSeq {
		return AgentFeedbackState{}, fmt.Errorf("%w: seq %d exceeds latest %d", ErrInvalidSeq, seq, latestSeq)
	}
	changed := false
	now := time.Now().UTC().Format(time.RFC3339)
	actor := truncateRunes(by, 128)
	if seq > st.AckedSeq {
		st.AckedSeq = seq
		st.AckedBy = actor
		st.AckedAt = now
		changed = true
	}
	if seq > st.AppliedSeq {
		st.AppliedSeq = seq
		st.AppliedBy = actor
		st.AppliedAt = now
		changed = true
	}
	if !changed {
		return st, nil
	}
	if err := writeAgentStateToRoot(deck, st); err != nil {
		return AgentFeedbackState{}, err
	}
	return st, nil
}

func markFeedbackDelivered(absRoot, id string, seq uint64) {
	if seq == 0 {
		return
	}
	mu := deckMutex(absRoot)
	mu.Lock()
	defer mu.Unlock()
	unlockFile, err := lockDeckFile(absRoot)
	if err != nil {
		return
	}
	defer unlockFile()
	deck, _, err := openDeckRoot(absRoot, false)
	if err != nil {
		return
	}
	defer deck.Close()
	st, err := readAgentStateFromRoot(deck, id)
	if err != nil {
		return
	}
	if seq > st.DeliveredSeq {
		st.DeliveredSeq = seq
		_ = writeAgentStateToRoot(deck, st)
	}
}

func setWaiterLease(absRoot, id string, lease *WaiterLease, clearOnlyID string) {
	mu := deckMutex(absRoot)
	mu.Lock()
	defer mu.Unlock()
	unlockFile, err := lockDeckFile(absRoot)
	if err != nil {
		return
	}
	defer unlockFile()
	deck, _, err := openDeckRoot(absRoot, lease != nil)
	if err != nil {
		return
	}
	defer deck.Close()
	st, err := readAgentStateFromRoot(deck, id)
	if err != nil {
		return
	}
	if clearOnlyID != "" {
		if st.Waiter == nil || st.Waiter.WaiterID != clearOnlyID {
			return
		}
		st.Waiter = nil
	} else {
		st.Waiter = lease
	}
	_ = writeAgentStateToRoot(deck, st)
}

func checkFeedbackReady(absRoot, id string, minSeq uint64, autoAck bool, by string) (WaitResult, bool, error) {
	deck, _, err := openDeckRoot(absRoot, false)
	if errors.Is(err, os.ErrNotExist) {
		return WaitResult{Status: "timeout", ArtifactID: id}, false, nil
	}
	if err != nil {
		return WaitResult{}, false, err
	}
	agent, err := readAgentStateFromRoot(deck, id)
	if err != nil {
		_ = deck.Close()
		return WaitResult{}, false, err
	}
	events, latestSeq, err := readEventsFromRoot(deck, id, agent)
	if err != nil {
		_ = deck.Close()
		return WaitResult{}, false, err
	}
	var artifact Artifact
	haveArtifact := false
	if a, aErr := readArtifactFromRoot(deck, id); aErr == nil {
		artifact = a
		haveArtifact = true
	}
	_ = deck.Close()

	threshold := agent.AckedSeq + 1
	if minSeq > 0 {
		threshold = minSeq
	}
	var match *FeedbackEvent
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Seq >= threshold {
			ev := events[i]
			match = &ev
			break
		}
	}
	if match == nil {
		return WaitResult{
			Status:     "timeout",
			ArtifactID: id,
			LatestSeq:  latestSeq,
			AckedSeq:   agent.AckedSeq,
			AppliedSeq: agent.AppliedSeq,
		}, false, nil
	}
	markFeedbackDelivered(absRoot, id, match.Seq)
	acked := agent.AckedSeq
	if autoAck && match.Seq > acked {
		if updated, ackErr := AckFeedback(absRoot, id, match.Seq, by); ackErr == nil {
			acked = updated.AckedSeq
			match.State = FeedbackStateDelivered
		}
	}
	_, env := FormatFeedbackEnvelope(*match)
	summary := ""
	if haveArtifact {
		summary = FormatFeedbackSummary(artifact, Feedback{
			ArtifactID:       match.ArtifactID,
			Seq:              match.Seq,
			ArtifactRevision: match.ArtifactRevision,
			ArtifactSHA256:   match.ArtifactSHA256,
			Choices:          match.Choices,
			TextAnswers:      match.TextAnswers,
			Notes:            match.Notes,
			SummaryNote:      match.SummaryNote,
			SubmittedAt:      match.SubmittedAt,
			State:            match.State,
		})
	}
	return WaitResult{
		Status:     "submitted",
		ArtifactID: id,
		LatestSeq:  latestSeq,
		AckedSeq:   acked,
		AppliedSeq: agent.AppliedSeq,
		Event:      match,
		Summary:    summary,
		Envelope:   &env,
	}, true, nil
}

// WaitFeedback waits for a matching FeedbackEvent using read -> register lease
// -> re-read -> wait (no missed wakeups), 100ms cross-process poll, immediate
// in-process wakeup, heartbeat lease refresh, and clean lease removal on cancel.
func WaitFeedback(ctx context.Context, req WaitRequest) (WaitResult, error) {
	if !ValidID(req.ArtifactID) {
		return WaitResult{}, fmt.Errorf("%w: %q", ErrInvalidID, req.ArtifactID)
	}
	absRoot, err := absWorkspaceRoot(req.Root)
	if err != nil {
		return WaitResult{}, err
	}
	timeoutMS := req.TimeoutMS
	if timeoutMS < 0 {
		timeoutMS = 0
	}
	if timeoutMS > MaxWaitTimeoutMS {
		timeoutMS = MaxWaitTimeoutMS
	}
	res, ready, err := checkFeedbackReady(absRoot, req.ArtifactID, req.MinSeq, req.AutoAck, req.By)
	if err != nil || ready || timeoutMS == 0 {
		return res, err
	}

	waiterID := strings.TrimSpace(req.WaiterID)
	if waiterID == "" {
		waiterID = "w-" + randomHex(6)
	}
	updateLease := func() {
		setWaiterLease(absRoot, req.ArtifactID, &WaiterLease{
			WaiterID:       waiterID,
			MinSeq:         req.MinSeq,
			TargetRevision: req.TargetRevision,
			ExpiresAt:      time.Now().UTC().Add(waitLeaseTTL).Format(time.RFC3339),
		}, "")
	}
	ch := feedbackWaitChan(absRoot, req.ArtifactID)
	updateLease()
	defer setWaiterLease(absRoot, req.ArtifactID, nil, waiterID)

	// Re-read after lease registration and channel capture to close races.
	res, ready, err = checkFeedbackReady(absRoot, req.ArtifactID, req.MinSeq, req.AutoAck, req.By)
	if err != nil || ready {
		return res, err
	}

	deadline := time.NewTimer(time.Duration(timeoutMS) * time.Millisecond)
	defer deadline.Stop()
	poll := time.NewTicker(waitPollInterval)
	defer poll.Stop()
	heartbeat := time.NewTicker(waitHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			return WaitResult{}, ctx.Err()
		case <-deadline.C:
			finalRes, finalReady, finalErr := checkFeedbackReady(absRoot, req.ArtifactID, req.MinSeq, req.AutoAck, req.By)
			if finalErr != nil {
				return WaitResult{}, finalErr
			}
			if finalReady {
				return finalRes, nil
			}
			finalRes.Status = "timeout"
			return finalRes, nil
		case <-heartbeat.C:
			updateLease()
		case <-ch:
			ch = feedbackWaitChan(absRoot, req.ArtifactID)
			r, ok, rErr := checkFeedbackReady(absRoot, req.ArtifactID, req.MinSeq, req.AutoAck, req.By)
			if rErr != nil || ok {
				return r, rErr
			}
		case <-poll.C:
			r, ok, rErr := checkFeedbackReady(absRoot, req.ArtifactID, req.MinSeq, req.AutoAck, req.By)
			if rErr != nil || ok {
				return r, rErr
			}
		}
	}
}

// ArtifactDigest computes a bounded SHA-256 over .alva-deck/*.json artifact files
// only (ignoring feedback files). Returns "" when no artifacts exist.
func ArtifactDigest(root string) (string, error) {
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer deck.Close()
	records, err := collectArtifactDigestRecords(deck)
	if err != nil || len(records) == 0 {
		return "", err
	}
	slices.Sort(records)
	sum := sha256.Sum256([]byte(strings.Join(records, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

// FeedbackDigest computes a bounded SHA-256 over feedback snapshots, event files,
// and agent ack/apply watermarks (excluding volatile waiter heartbeats).
func FeedbackDigest(root string) (string, error) {
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer deck.Close()
	records, err := collectFeedbackDigestRecords(deck)
	if err != nil || len(records) == 0 {
		return "", err
	}
	slices.Sort(records)
	sum := sha256.Sum256([]byte(strings.Join(records, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

func collectArtifactDigestRecords(deck *os.Root) ([]string, error) {
	entries, err := readDirNames(deck)
	if err != nil {
		return nil, err
	}
	var records []string
	count := 0
	for _, entry := range entries {
		if count >= MaxFiles {
			break
		}
		if entry.IsDir() || !entry.Type().IsRegular() || !isArtifactFilename(entry.Name()) {
			continue
		}
		info, err := deck.Lstat(entry.Name())
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		count++
		records = append(records, fmt.Sprintf("a:%s:%d:%d", entry.Name(), info.Size(), info.ModTime().UnixNano()))
	}
	return records, nil
}

func collectFeedbackDigestRecords(deck *os.Root) ([]string, error) {
	fbRoot, err := openSubRoot(deck, FeedbackDir, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer fbRoot.Close()
	var records []string
	entries, err := readDirNames(fbRoot)
	if err != nil {
		return nil, err
	}
	count := 0
	for _, entry := range entries {
		if count >= MaxFiles {
			break
		}
		if entry.IsDir() || !entry.Type().IsRegular() || !isArtifactFilename(entry.Name()) {
			continue
		}
		if isAgentStateFilename(entry.Name()) {
			raw, rErr := readBoundedFromRoot(fbRoot, entry.Name())
			if rErr != nil {
				continue
			}
			var st AgentFeedbackState
			if json.Unmarshal(raw, &st) != nil {
				continue
			}
			count++
			// Exclude volatile waiter lease heartbeats (and zero watermarks) from digest.
			if st.AckedSeq > 0 || st.AppliedSeq > 0 {
				records = append(records, fmt.Sprintf("s:%s:%d:%d", st.ArtifactID, st.AckedSeq, st.AppliedSeq))
			}
			continue
		}
		info, err := fbRoot.Lstat(entry.Name())
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		count++
		records = append(records, fmt.Sprintf("f:%s:%d:%d", entry.Name(), info.Size(), info.ModTime().UnixNano()))
	}
	if evBase, err := openSubRoot(fbRoot, FeedbackEventsDir, false); err == nil {
		defer evBase.Close()
		dirs, _ := readDirNames(evBase)
		for _, d := range dirs {
			if !d.IsDir() || !ValidID(d.Name()) {
				continue
			}
			evDir, err := openSubRoot(evBase, d.Name(), false)
			if err != nil {
				continue
			}
			evEntries, _ := readDirNames(evDir)
			evDir.Close()
			for _, e := range evEntries {
				if count >= MaxFiles*4 {
					break
				}
				if e.IsDir() || !e.Type().IsRegular() {
					continue
				}
				if seq, ok := parseEventSeq(e.Name()); ok {
					count++
					records = append(records, fmt.Sprintf("e:%s:%d", d.Name(), seq))
				}
			}
		}
	}
	return records, nil
}

// Digest computes a bounded SHA-256 over .alva-deck/ artifact and feedback state.
// Returns "" when no artifacts exist.
func Digest(root string) (string, error) {
	deck, _, err := openDeckRoot(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer deck.Close()
	aRecords, err := collectArtifactDigestRecords(deck)
	if err != nil || len(aRecords) == 0 {
		return "", err
	}
	fRecords, err := collectFeedbackDigestRecords(deck)
	if err != nil {
		return "", err
	}
	all := append(aRecords, fRecords...)
	slices.Sort(all)
	sum := sha256.Sum256([]byte(strings.Join(all, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

// InitDemo writes 4 starter artifacts (artboard, decision, whiteboard, report)
// into <root>/.alva-deck/ and returns the resulting artifact list.
func InitDemo(root string) ([]ArtifactSummary, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	demos := []Artifact{
		{
			ID:        "ui-artboard",
			Kind:      KindArtboard,
			Title:     "工作台视觉方案",
			Summary:   "对比工作台外观基调与信息密度",
			UpdatedAt: now,
			Groups: []OptionGroup{
				{
					ID:     "palette",
					Title:  "外壳色温",
					Prompt: "选择默认浅色外壳风格",
					Options: []ArtboardOption{
						{
							ID:          "calm-neutral",
							Label:       "冷静中性灰",
							Subtitle:    "低饱和灰蓝底板配纯白会话卡",
							Accent:      "#4D5CCE",
							Recommended: true,
							Preview:     []string{"Canvas #ECEFF5 · Sidebar #F5F6FA", "1px 细边框轻抬主卡片"},
							Tags:        []string{"耐看", "高对比"},
						},
						{
							ID:       "warm-paper",
							Label:    "暖白纸感",
							Subtitle: "柔和米灰底板配自然阅读节奏",
							Accent:   "#B26B2C",
							Preview:  []string{"Canvas #F2EFEA · Sidebar #F7F5F0", "适合长文阅读与审阅"},
							Tags:     []string{"柔和", "长文"},
						},
						{
							ID:       "forest-slate",
							Label:    "青灰极简",
							Subtitle: "克制冷绿点缀配紧凑工具条",
							Accent:   "#2F7A59",
							Preview:  []string{"Canvas #ECF2F0 · Sidebar #F4F8F6", "代码与终端辨识度高"},
							Tags:     []string{"工程感"},
						},
					},
				},
				{
					ID:     "density",
					Title:  "阅读密度",
					Prompt: "选择默认会话行距与间距",
					Options: []ArtboardOption{
						{
							ID:          "standard",
							Label:       "标准",
							Subtitle:    "1.62 行高 · 820px 单栏宽度",
							Recommended: true,
							Tags:        []string{"默认"},
						},
						{
							ID:       "compact",
							Label:    "紧凑",
							Subtitle: "1.50 行高 · 同屏展示更多工具步骤",
							Tags:     []string{"高密度"},
						},
					},
				},
			},
		},
		{
			ID:        "plugin-decision",
			Kind:      KindDecision,
			Title:     "协作插件集成评审",
			Summary:   "确认独立 CLI、跨 Agent Skill 与 Alva 原生面板的边界",
			UpdatedAt: now,
			Sections: []Section{
				{
					Title: "核心约束",
					Body:  "所有工件数据落在项目目录 .alva-deck/，通过纯 JSON 与本地 CLI/MCP 交换。",
					Bullets: []string{
						"不改动 sdk/* 内核边界，不引入 WebView RPC",
						"用户提交反馈时保留显式确认与结构化事件",
					},
				},
			},
			Questions: []Question{
				{
					ID:          "q1",
					Prompt:      "新工件生成后的右栏打开策略",
					Recommended: "auto-open-no-resize",
					AllowText:   true,
					Options: []QuestionOption{
						{ID: "auto-open-no-resize", Label: "自动打开但不改动分栏宽度", Description: "检测到新摘要时展开右栏，严格保持当前宽度"},
						{ID: "badge-only", Label: "仅显示提示徽标", Description: "由用户手动点击右栏打开"},
					},
				},
				{
					ID:          "q2",
					Prompt:      "反馈落盘与回传方式",
					Recommended: "persist-and-stage",
					AllowText:   true,
					Options: []QuestionOption{
						{ID: "persist-and-stage", Label: "保存 JSON 并写入输入框草稿", Description: "MCP 可读且对话上下文透明"},
						{ID: "stage-only", Label: "仅写入输入框草稿", Description: "不在磁盘保留历史反馈"},
					},
				},
			},
		},
		{
			ID:        "agent-whiteboard",
			Kind:      KindWhiteboard,
			Title:     "Agent 协作流白板",
			Summary:   "梳理 Agent 产出工件、用户审阅与双向反馈闭环",
			UpdatedAt: now,
			Nodes: []BoardNode{
				{ID: "agent", Label: "Agent CLI / MCP", Group: "产出端", Tone: "accent", Note: "调用 deck_write 与 deck_wait_feedback"},
				{ID: "store", Label: ".alva-deck/ 工件库", Group: "存储层", Tone: "neutral", Note: "*os.Root 沙箱 + 不可变事件日志"},
				{ID: "panel", Label: "Alva 右栏协作工件", Group: "交互层", Tone: "success", Note: "原生 MyGo 渲染，不抢焦点不改宽度"},
				{ID: "composer", Label: "会话输入框草稿", Group: "反馈闭环", Tone: "warning", Note: "支持写入草稿、提交反馈与提交并发送"},
			},
			Edges: []BoardEdge{
				{From: "agent", To: "store", Label: "deck_write"},
				{From: "store", To: "panel", Label: "digest 变更触发刷新"},
				{From: "panel", To: "store", Label: "写入 events/<id>/<seq>.json"},
				{From: "store", To: "agent", Label: "deck_wait_feedback 唤醒"},
				{From: "composer", To: "agent", Label: "提交并发送"},
			},
		},
		{
			ID:        "release-report",
			Kind:      KindReport,
			Title:     "发布前自检报告",
			Summary:   "汇总编译、竞态测试与架构边界检查结果",
			UpdatedAt: now,
			Metrics: []ReportMetric{
				{Label: "通过项", Value: "3 / 4", Tone: "success"},
				{Label: "待关注", Value: "1", Tone: "warning"},
				{Label: "阻塞项", Value: "0", Tone: "neutral"},
			},
			Checks: []ReportCheck{
				{ID: "arch", Name: "依赖边界测试", Status: "pass", Detail: "sdk/* 与 apps/artideck 零越界依赖", Evidence: "tests/architecture/boundaries_test.go"},
				{ID: "race", Name: "竞态回归测试", Status: "pass", Detail: "核心存储、CLI 与 MCP 全量通过 -race", Evidence: "apps/artideck/artideck_test.go"},
				{ID: "ui", Name: "右栏宽度稳定检查", Status: "pass", Detail: "自动打开与切换工件均保持 432px 分栏宽度", Evidence: "apps/hub/desktop/workspace_artideck_panel_desktop_test.go"},
				{ID: "copy", Name: "文案规范复核", Status: "warn", Detail: "需人工抽检窄屏下徽标与按钮截断表现", Evidence: "build/qa/screenshots/"},
			},
		},
	}
	for _, d := range demos {
		if _, err := Write(root, d); err != nil {
			return nil, err
		}
	}
	return List(root)
}
