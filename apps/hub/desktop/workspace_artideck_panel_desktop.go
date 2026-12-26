//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceArtideckPanelID   = "right.artideck"
	workspaceArtideckPanelName = "协作工件"
	workspaceArtideckViewKind  = "plugin:artideck"

	artideckWatchDebounce = 150 * time.Millisecond
	artideckWatchRetry    = 5 * time.Second
)

type workspaceArtideckPanelState struct {
	tracker workspacePluginAutoOpenTracker

	root       string
	loaded     bool
	deckExists bool
	items      []artideck.ArtifactSummary

	selectedID         string
	current            *artideck.Artifact
	currentFingerprint string
	currentSubmitted   bool
	currentSubmittedAt string

	choices        map[string]string
	dirtyChoices   map[string]bool
	textInputs     map[string]*string
	baseTexts      map[string]string
	noteInputs     map[string]*string
	baseNotes      map[string]string
	activeNoteKey  string
	summaryNote    string
	baseSummary    string
	feedbackStatus string
	syncNotice     string

	loadingList bool
	loadingRead bool
	saving      bool
	problem     string

	listGen    uint64
	readGen    uint64
	writeGen   uint64
	listCancel context.CancelFunc
	readCancel context.CancelFunc

	watchSession string
	watchBranch  string
	watchRoot    string
	watchDirs    []string
	watchGen     uint64
	watchCancel  context.CancelFunc
	watchRetryAt time.Time

	htmlPreview *pluginHTMLPreview
	previewHTML string
	previewKey  string
}

func (s *workspaceArtideckPanelState) cancelOps() {
	if s.listCancel != nil {
		s.listCancel()
		s.listCancel = nil
	}
	if s.readCancel != nil {
		s.readCancel()
		s.readCancel = nil
	}
	s.loadingList = false
	s.loadingRead = false
}

func (s *workspaceArtideckPanelState) stopWatch() {
	if s.watchCancel != nil {
		s.watchCancel()
		s.watchCancel = nil
	}
	s.watchGen++
	s.watchSession = ""
	s.watchBranch = ""
	s.watchRoot = ""
	s.watchDirs = nil
	s.watchRetryAt = time.Time{}
}

func (s *workspaceArtideckPanelState) resetDraft() {
	s.choices = make(map[string]string)
	s.dirtyChoices = make(map[string]bool)
	s.textInputs = make(map[string]*string)
	s.baseTexts = make(map[string]string)
	s.noteInputs = make(map[string]*string)
	s.baseNotes = make(map[string]string)
	s.activeNoteKey = ""
	s.summaryNote = ""
	s.baseSummary = ""
	s.feedbackStatus = ""
	s.syncNotice = ""
}

func (s *workspaceArtideckPanelState) resetWorkspace(root string) {
	s.cancelOps()
	s.stopWatch()
	if s.htmlPreview != nil {
		s.htmlPreview.stop()
	}
	s.previewHTML = ""
	s.previewKey = ""
	s.listGen++
	s.readGen++
	s.writeGen++
	s.root = root
	s.loaded = false
	s.deckExists = false
	s.items = nil
	s.selectedID = ""
	s.current = nil
	s.currentFingerprint = ""
	s.currentSubmitted = false
	s.currentSubmittedAt = ""
	s.saving = false
	s.problem = ""
	s.resetDraft()
}

func (s *workspaceArtideckPanelState) textPtr(key string) *string {
	if s.textInputs == nil {
		s.textInputs = make(map[string]*string)
	}
	ptr, ok := s.textInputs[key]
	if !ok {
		v := ""
		ptr = &v
		s.textInputs[key] = ptr
	}
	return ptr
}

func (s *workspaceArtideckPanelState) notePtr(key string) *string {
	if s.noteInputs == nil {
		s.noteInputs = make(map[string]*string)
	}
	ptr, ok := s.noteInputs[key]
	if !ok {
		v := ""
		ptr = &v
		s.noteInputs[key] = ptr
	}
	return ptr
}

func artideckArtifactFingerprint(a artideck.Artifact) string {
	raw, err := json.Marshal(a)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *workspaceArtideckPanelState) applyFeedback(fb artideck.Feedback, submitted bool) {
	s.resetDraft()
	s.currentSubmitted = submitted
	s.currentSubmittedAt = fb.SubmittedAt
	if !submitted {
		return
	}
	for k, v := range fb.Choices {
		s.choices[k] = v
	}
	for k, v := range fb.TextAnswers {
		*s.textPtr(k) = v
		s.baseTexts[k] = v
	}
	for k, v := range fb.Notes {
		*s.notePtr(k) = v
		s.baseNotes[k] = v
	}
	s.summaryNote = fb.SummaryNote
	s.baseSummary = fb.SummaryNote
}

func (s *workspaceArtideckPanelState) mergeUpdatedArtifact(a artideck.Artifact, fb artideck.Feedback, submitted bool) {
	fp := artideckArtifactFingerprint(a)
	changed := fp != "" && s.currentFingerprint != "" && fp != s.currentFingerprint
	if !changed && s.current != nil && submitted == s.currentSubmitted && fb.SubmittedAt == s.currentSubmittedAt {
		return
	}

	validChoiceOpts := map[string]map[string]bool{}
	validTextIDs := map[string]bool{}
	validNoteIDs := map[string]bool{}

	switch a.Kind {
	case artideck.KindArtboard:
		for _, g := range a.Groups {
			opts := make(map[string]bool, len(g.Options))
			for _, o := range g.Options {
				opts[o.ID] = true
			}
			validChoiceOpts[g.ID] = opts
		}
	case artideck.KindDecision:
		for _, q := range a.Questions {
			opts := make(map[string]bool, len(q.Options))
			for _, o := range q.Options {
				opts[o.ID] = true
			}
			validChoiceOpts[q.ID] = opts
			if q.AllowText {
				validTextIDs[q.ID] = true
			}
		}
	case artideck.KindWhiteboard:
		for _, n := range a.Nodes {
			validNoteIDs[n.ID] = true
		}
	case artideck.KindReport:
		for _, ch := range a.Checks {
			validNoteIDs[ch.ID] = true
		}
	}

	// Merge choices: keep dirty user selections when the group/question and option still exist.
	nextChoices := make(map[string]string)
	nextDirtyChoices := make(map[string]bool)
	for key, opts := range validChoiceOpts {
		if s.dirtyChoices[key] {
			if chosen := s.choices[key]; chosen != "" && opts[chosen] {
				nextChoices[key] = chosen
				nextDirtyChoices[key] = true
				continue
			}
		}
		if submitted {
			if chosen := fb.Choices[key]; chosen != "" && opts[chosen] {
				nextChoices[key] = chosen
			}
		}
	}
	s.choices = nextChoices
	s.dirtyChoices = nextDirtyChoices

	// Merge free-text question inputs: preserve dirty text (value != baseTexts[key]) for surviving IDs.
	nextTexts := make(map[string]*string)
	nextBaseTexts := make(map[string]string)
	for key := range validTextIDs {
		persisted := ""
		if submitted {
			persisted = fb.TextAnswers[key]
		}
		nextBaseTexts[key] = persisted
		if ptr, ok := s.textInputs[key]; ok && ptr != nil {
			if *ptr != s.baseTexts[key] {
				nextTexts[key] = ptr
				continue
			}
			*ptr = persisted
			nextTexts[key] = ptr
			continue
		}
		if persisted != "" {
			v := persisted
			nextTexts[key] = &v
		}
	}
	s.textInputs = nextTexts
	s.baseTexts = nextBaseTexts

	// Merge node/check notes: preserve dirty notes (value != baseNotes[key]) for surviving IDs.
	nextNotes := make(map[string]*string)
	nextBaseNotes := make(map[string]string)
	for key := range validNoteIDs {
		persisted := ""
		if submitted {
			persisted = fb.Notes[key]
		}
		nextBaseNotes[key] = persisted
		if ptr, ok := s.noteInputs[key]; ok && ptr != nil {
			if *ptr != s.baseNotes[key] {
				nextNotes[key] = ptr
				continue
			}
			*ptr = persisted
			nextNotes[key] = ptr
			continue
		}
		if persisted != "" {
			v := persisted
			nextNotes[key] = &v
		}
	}
	s.noteInputs = nextNotes
	s.baseNotes = nextBaseNotes
	if s.activeNoteKey != "" && !validNoteIDs[s.activeNoteKey] {
		s.activeNoteKey = ""
	}

	// Merge summary note: preserve dirty edit, otherwise adopt persisted summary.
	persistedSummary := ""
	if submitted {
		persistedSummary = fb.SummaryNote
	}
	if s.summaryNote == s.baseSummary {
		s.summaryNote = persistedSummary
	}
	s.baseSummary = persistedSummary

	cp := a
	s.current = &cp
	s.currentFingerprint = fp
	s.currentSubmitted = submitted
	s.currentSubmittedAt = fb.SubmittedAt
	if changed {
		s.syncNotice = "已同步新版本"
	}
}

func (s *workspaceArtideckPanelState) buildFeedbackPayload(artifactID string) artideck.Feedback {
	fb := artideck.Feedback{
		ArtifactID:  artifactID,
		SummaryNote: strings.TrimSpace(s.summaryNote),
	}
	if len(s.choices) > 0 {
		fb.Choices = make(map[string]string, len(s.choices))
		for k, v := range s.choices {
			if tv := strings.TrimSpace(v); tv != "" {
				fb.Choices[k] = tv
			}
		}
		if len(fb.Choices) == 0 {
			fb.Choices = nil
		}
	}
	if len(s.textInputs) > 0 {
		fb.TextAnswers = make(map[string]string, len(s.textInputs))
		for k, ptr := range s.textInputs {
			if ptr != nil {
				if tv := strings.TrimSpace(*ptr); tv != "" {
					fb.TextAnswers[k] = tv
				}
			}
		}
		if len(fb.TextAnswers) == 0 {
			fb.TextAnswers = nil
		}
	}
	if len(s.noteInputs) > 0 {
		fb.Notes = make(map[string]string, len(s.noteInputs))
		for k, ptr := range s.noteInputs {
			if ptr != nil {
				if tv := strings.TrimSpace(*ptr); tv != "" {
					fb.Notes[k] = tv
				}
			}
		}
		if len(fb.Notes) == 0 {
			fb.Notes = nil
		}
	}
	return fb
}

type workspaceArtideckPanel struct {
	host RightPanelHost
}

// BindWorkspaceArtideckPanel mounts the Artideck collaboration-artifact right
// panel strictly against the narrow RightPanelHost capability interface.
func BindWorkspaceArtideckPanel(host RightPanelHost) RightPanelPlugin {
	return (workspaceArtideckPanel{host: host}).bindWorkspaceArtideckPanel().asRightPanelPlugin(workspaceArtideckPanelID, workspaceArtideckPanelName)
}

func (p workspaceArtideckPanel) bindWorkspaceArtideckPanel() workspacePanel {
	state := &workspaceArtideckPanelState{
		tracker: workspacePluginAutoOpenTracker{
			kind:  workspaceArtideckViewKind,
			title: workspaceArtideckPanelName,
		},
		htmlPreview: p.host.NewHTMLPreview(nil),
	}
	state.resetDraft()
	return workspacePanel{
		id:   workspaceArtideckPanelID,
		name: workspaceArtideckPanelName,
		entries: []workspacePanelEntry{
			{kind: workspaceArtideckViewKind, title: workspaceArtideckPanelName, icon: kiticon.Sparkles},
		},
		views: []workspacePanelView{
			{
				kind:   workspaceArtideckViewKind,
				icon:   "sparkles",
				reader: false,
				match:  sameWorkspacePanelKind,
				load: func(*hub.WorkspaceTab) {
					p.artideckEnsureLoaded(state)
				},
				build: func(c *ui.Context, _ *hub.WorkspaceTab) {
					p.buildWorkspaceArtideckPanel(c, state)
				},
				describe: func(*hub.WorkspaceTab) workspacePanelTab {
					return workspacePanelTab{label: workspaceArtideckPanelName, icon: "sparkles", kitIcon: kiticon.Sparkles}
				},
			},
		},
		observe: func() {
			p.artideckObserve(state)
		},
		stop: func() {
			state.tracker.stop()
			state.stopWatch()
			state.cancelOps()
			if state.htmlPreview != nil {
				state.htmlPreview.stop()
			}
		},
		reset: func(bool) {
			state.tracker.reset("")
			state.resetWorkspace("")
		},
		forget: func(string) {
			state.tracker.forget()
		},
	}
}

func (p workspaceArtideckPanel) artideckObserve(s *workspaceArtideckPanelState) {
	root := p.host.WorkspaceRoot()
	if root == "" {
		s.stopWatch()
	}
	s.tracker.observe(p.host, func(_ context.Context, root string) (string, error) {
		return artideck.ArtifactDigest(root)
	}, func(digest string) {
		if cur := p.host.WorkspaceRoot(); cur != "" {
			if digest != "" {
				s.deckExists = true
			}
			if s.root == cur {
				p.artideckRefresh(s, cur, false)
			}
		}
	})
	if root != "" {
		if s.tracker.seen != "" {
			s.deckExists = true
		}
		p.artideckSyncWatch(s, root)
	}
}

func (p workspaceArtideckPanel) artideckSyncWatch(s *workspaceArtideckPanelState, root string) {
	sessionID := p.host.SessionID()
	if root == "" || sessionID == "" {
		s.stopWatch()
		return
	}
	branch := p.host.BranchID()
	if branch == "" {
		s.stopWatch()
		return
	}
	wantDirs := []string{"."}
	if s.deckExists || len(s.items) > 0 {
		wantDirs = []string{".", artideck.DeckDir}
	}
	now := time.Now()
	if s.watchCancel != nil && s.watchSession == sessionID && s.watchBranch == branch && s.watchRoot == root && slices.Equal(s.watchDirs, wantDirs) {
		return
	}
	if s.watchCancel == nil && now.Before(s.watchRetryAt) && s.watchRoot == root && slices.Equal(s.watchDirs, wantDirs) {
		return
	}
	s.stopWatch()
	ctx, cancel := context.WithCancel(p.host.Context())
	s.watchGen++
	gen := s.watchGen
	s.watchSession = sessionID
	s.watchBranch = branch
	s.watchRoot = root
	s.watchDirs = slices.Clone(wantDirs)
	s.watchCancel = cancel

	notifyCh := make(chan struct{}, 1)
	go func() {
		var timer *time.Timer
		var timerCh <-chan time.Time
		stopTimer := func() {
			if timer == nil {
				return
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerCh = nil
		}
		defer stopTimer()
		for {
			select {
			case <-ctx.Done():
				return
			case <-notifyCh:
				if timer == nil {
					timer = time.NewTimer(artideckWatchDebounce)
					timerCh = timer.C
				} else {
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(artideckWatchDebounce)
				}
			case <-timerCh:
				timer = nil
				timerCh = nil
				p.host.Dispatch(func() {
					if ctx.Err() != nil || s.watchGen != gen || p.host.WorkspaceRoot() != root {
						return
					}
					p.artideckOnWatchTriggered(s, root)
				})
			}
		}
	}()

	dirsCopy := slices.Clone(wantDirs)
	go func() {
		err := p.host.WatchDirectories(ctx, sessionID, branch, dirsCopy, func([]string) {
			select {
			case notifyCh <- struct{}{}:
			default:
			}
		})
		cancel()
		p.host.Dispatch(func() {
			if s.watchGen != gen {
				return
			}
			s.watchCancel = nil
			if err != nil && len(dirsCopy) > 1 {
				// .alva-deck/ may not exist yet or was removed; fall back to watching workspace root.
				s.deckExists = false
				s.watchRetryAt = time.Time{}
				p.artideckSyncWatch(s, root)
				return
			}
			s.watchRetryAt = time.Now().Add(artideckWatchRetry)
		})
	}()
}

func (p workspaceArtideckPanel) artideckOnWatchTriggered(s *workspaceArtideckPanelState, root string) {
	if p.host.WorkspaceRoot() != root {
		return
	}
	// Reset poll throttle so observe checks artifact digest immediately (~150ms debounce).
	if s.tracker.baselineSet {
		s.tracker.lastPoll = time.Time{}
	}
	p.artideckObserve(s)
	if s.loaded && s.root == root && !s.loadingList {
		p.artideckRefresh(s, root, false)
	}
}

func (p workspaceArtideckPanel) artideckEnsureLoaded(s *workspaceArtideckPanelState) {
	root := p.host.WorkspaceRoot()
	if root != s.root {
		s.resetWorkspace(root)
	}
	if root != "" {
		p.artideckSyncWatch(s, root)
		if !s.loaded && !s.loadingList {
			p.artideckRefresh(s, root, true)
		}
	}
}

func (p workspaceArtideckPanel) artideckRefresh(s *workspaceArtideckPanelState, root string, autoSelect bool) {
	if root == "" {
		return
	}
	if s.listCancel != nil {
		s.listCancel()
	}
	_, cancel := context.WithCancel(p.host.Context())
	s.listCancel = cancel
	s.listGen++
	gen := s.listGen
	s.loadingList = true
	s.problem = ""
	go func() {
		items, err := artideck.List(root)
		digest, _ := artideck.ArtifactDigest(root)
		p.host.Dispatch(func() {
			cancel()
			if s.listGen != gen || s.root != root {
				return
			}
			s.listCancel = nil
			s.loadingList = false
			s.loaded = true
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.items = items
			s.deckExists = len(items) > 0
			p.artideckSyncWatch(s, root)
			if digest != "" {
				s.tracker.markSeen(digest)
			}
			if len(items) == 0 {
				s.selectedID = ""
				s.current = nil
				s.currentFingerprint = ""
				s.currentSubmitted = false
				s.currentSubmittedAt = ""
				s.resetDraft()
				return
			}
			stillExists := false
			for _, item := range items {
				if item.ID == s.selectedID {
					stillExists = true
					break
				}
			}
			switch {
			case !stillExists:
				p.artideckLoadArtifact(s, root, items[0].ID, false)
			case s.current == nil:
				p.artideckLoadArtifact(s, root, s.selectedID, false)
			default:
				// Live-reload the currently open artifact while preserving dirty user edits.
				p.artideckLoadArtifact(s, root, s.selectedID, true)
			}
		})
	}()
}

func (p workspaceArtideckPanel) artideckLoadArtifact(s *workspaceArtideckPanelState, root, id string, preserveDraft bool) {
	if root == "" || id == "" {
		return
	}
	if s.readCancel != nil {
		s.readCancel()
	}
	_, cancel := context.WithCancel(p.host.Context())
	s.readCancel = cancel
	s.readGen++
	gen := s.readGen
	switching := s.selectedID != id || !preserveDraft
	s.selectedID = id
	s.loadingRead = true
	s.problem = ""
	if switching {
		s.feedbackStatus = ""
		s.syncNotice = ""
	}
	go func() {
		a, err := artideck.Read(root, id)
		var fb artideck.Feedback
		var hasFB bool
		if err == nil {
			fb, hasFB, _ = artideck.ReadFeedback(root, id)
		}
		p.host.Dispatch(func() {
			cancel()
			if s.readGen != gen || s.root != root {
				return
			}
			s.readCancel = nil
			s.loadingRead = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			if preserveDraft && s.current != nil && s.current.ID == a.ID {
				s.mergeUpdatedArtifact(a, fb, hasFB)
				return
			}
			cp := a
			s.current = &cp
			s.currentFingerprint = artideckArtifactFingerprint(a)
			s.applyFeedback(fb, hasFB)
		})
	}()
}

func (p workspaceArtideckPanel) artideckInitDemo(s *workspaceArtideckPanelState) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.saving {
		return
	}
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		items, err := artideck.InitDemo(root)
		digest, _ := artideck.ArtifactDigest(root)
		p.host.Dispatch(func() {
			if s.writeGen != gen || s.root != root {
				return
			}
			s.saving = false
			s.loaded = true
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.items = items
			s.deckExists = len(items) > 0
			p.artideckSyncWatch(s, root)
			if digest != "" {
				s.tracker.markSeen(digest)
			}
			if len(items) > 0 {
				p.artideckLoadArtifact(s, root, items[0].ID, false)
			}
		})
	}()
}

func (p workspaceArtideckPanel) artideckStageDraft(s *workspaceArtideckPanelState) {
	if s.current == nil {
		return
	}
	payload := s.buildFeedbackPayload(s.current.ID)
	summary := artideck.FormatFeedbackSummary(*s.current, payload)
	if p.host.StageDraft(summary) {
		s.feedbackStatus = "已写入草稿"
		s.syncNotice = ""
	}
}

func (p workspaceArtideckPanel) artideckSubmitFeedback(s *workspaceArtideckPanelState) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.current == nil || s.saving {
		return
	}
	artifact := *s.current
	payload := s.buildFeedbackPayload(artifact.ID)
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	s.feedbackStatus = ""
	s.syncNotice = ""
	go func() {
		saved, err := artideck.SaveFeedback(root, payload)
		p.host.Dispatch(func() {
			if s.writeGen != gen || s.root != root {
				return
			}
			s.saving = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.currentSubmitted = true
			s.currentSubmittedAt = saved.SubmittedAt
			for i := range s.items {
				if s.items[i].ID == artifact.ID {
					s.items[i].Submitted = true
					s.items[i].SubmittedAt = saved.SubmittedAt
					break
				}
			}
			if s.current != nil && s.current.ID == artifact.ID {
				for k, v := range saved.Choices {
					if s.choices[k] == v {
						delete(s.dirtyChoices, k)
					}
				}
				for k, v := range saved.TextAnswers {
					s.baseTexts[k] = v
				}
				for k, v := range saved.Notes {
					s.baseNotes[k] = v
				}
				s.baseSummary = saved.SummaryNote
			}
			s.feedbackStatus = "已提交"
		})
	}()
}

func artideckRouteStatusLabel(routed string) string {
	switch routed {
	case "waiter":
		return "已唤醒等待方"
	case "interject":
		return "已插入当前轮"
	case "queued":
		return "已加入队列"
	case "turn":
		return "已开启新对话"
	case "published_but_unsent":
		return "已保存（待审批）"
	default:
		return "已提交"
	}
}

func (p workspaceArtideckPanel) artideckSubmitAndSend(s *workspaceArtideckPanelState) {
	root := p.host.WorkspaceRoot()
	sessionID := p.host.SessionID()
	if root == "" || s.current == nil || s.saving || !p.host.CanSubmitFeedback() || sessionID == "" {
		return
	}
	artifact := *s.current
	payload := s.buildFeedbackPayload(artifact.ID)
	req := product.ArtifactFeedbackSubmitRequest{
		SessionID:        sessionID,
		ArtifactID:       artifact.ID,
		ArtifactRevision: artifact.Revision,
		ArtifactSHA256:   artifact.ContentSHA256,
		Choices:          payload.Choices,
		TextAnswers:      payload.TextAnswers,
		Notes:            payload.Notes,
		SummaryNote:      payload.SummaryNote,
	}
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	s.feedbackStatus = ""
	s.syncNotice = ""
	go func() {
		res, err := p.host.SubmitArtifactFeedback(p.host.Context(), req)
		p.host.Dispatch(func() {
			if s.writeGen != gen || s.root != root {
				return
			}
			s.saving = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.currentSubmitted = true
			for i := range s.items {
				if s.items[i].ID == artifact.ID {
					s.items[i].Submitted = true
					break
				}
			}
			if s.current != nil && s.current.ID == artifact.ID {
				for k, v := range payload.Choices {
					if s.choices[k] == v {
						delete(s.dirtyChoices, k)
					}
				}
				for k, v := range payload.TextAnswers {
					s.baseTexts[k] = v
				}
				for k, v := range payload.Notes {
					s.baseNotes[k] = v
				}
				s.baseSummary = payload.SummaryNote
			}
			s.feedbackStatus = artideckRouteStatusLabel(res.Routed)
		})
	}()
}

func (s *workspaceArtideckPanelState) ensurePreviewHTML(dark bool) string {
	if s.current == nil {
		return ""
	}
	key := s.current.ID + "|" + s.currentFingerprint + "|" + strconv.FormatBool(dark)
	if key == s.previewKey && s.previewHTML != "" {
		return s.previewHTML
	}
	doc, err := artideck.RenderArtifactPreviewHTML(*s.current, dark)
	if err != nil {
		return ""
	}
	s.previewKey = key
	s.previewHTML = doc
	return doc
}

func artideckKindChipColors(pl theme.Palette, kind string) (ui.Color, ui.Color) {
	switch kind {
	case artideck.KindArtboard:
		return theme.UI(pl.AccentSoft), theme.UI(pl.Accent)
	case artideck.KindDecision:
		return theme.UI(pl.WarningBg), theme.UI(pl.Warning)
	case artideck.KindWhiteboard:
		return theme.UI(pl.SuccessBg), theme.UI(pl.Success)
	case artideck.KindReport:
		return theme.UI(pl.Subtle), theme.UI(pl.Text)
	default:
		return theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	}
}

func artideckToneColor(pl theme.Palette, tone string) ui.Color {
	switch tone {
	case "accent":
		return theme.UI(pl.Accent)
	case "success", "pass":
		return theme.UI(pl.Success)
	case "warning", "warn":
		return theme.UI(pl.Warning)
	case "danger", "fail":
		return theme.UI(pl.Danger)
	default:
		return theme.UI(pl.Secondary)
	}
}

func artideckCheckStatusChip(pl theme.Palette, status string) (string, ui.Color, ui.Color) {
	switch status {
	case "pass":
		return "通过", theme.UI(pl.SuccessBg), theme.UI(pl.Success)
	case "warn":
		return "警告", theme.UI(pl.WarningBg), theme.UI(pl.Warning)
	case "fail":
		return "失败", theme.UI(pl.DangerBg), theme.UI(pl.Danger)
	default:
		return status, theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	}
}

func parseArtideckHexColor(raw string) (ui.Color, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(s) != 6 {
		return ui.Color{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return ui.Color{}, false
	}
	return ui.RGB(uint8(v>>16), uint8((v>>8)&0xff), uint8(v&0xff)), true
}

func (p workspaceArtideckPanel) buildWorkspaceArtideckPanel(c *ui.Context, s *workspaceArtideckPanelState) {
	root := p.host.WorkspaceRoot()
	t := c.Theme()
	pl := theme.Of(c)

	ui.Column(c.Key("artideck-panel")).Fill().Background(t.Background).Children(func() {
		if root == "" {
			ui.Column(c.Key("artideck-no-root")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space2).Padding(theme.Space4).Children(func() {
				kit.Icon(c, kiticon.Sparkles, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, "未关联工作区").FontSize(workspaceFontBody).TextColor(t.TextMuted)
			})
			return
		}
		if root != s.root && !s.loadingList {
			s.resetWorkspace(root)
			p.artideckRefresh(s, root, true)
		}

		// Header bar.
		ui.Row(c.Key("artideck-header")).FillWidth().Height(40).Padding(0, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, workspaceArtideckPanelName).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
			if len(s.items) > 0 {
				workspacePluginChip(c, "artideck-count", strconv.Itoa(len(s.items)), theme.UI(pl.Subtle), theme.UI(pl.Secondary))
			}
			ui.Box(c.Key("artideck-header-spacer")).Grow(1)
			if s.current != nil && s.htmlPreview != nil {
				s.htmlPreview.buildModeToggle(c, "artideck-html-mode", s.ensurePreviewHTML(t.Dark))
			}
			kit.IconButton(c, kiticon.Refresh, "刷新协作工件", kit.IconButtonProps{
				Key:  "artideck-refresh",
				Busy: s.loadingList,
				OnClick: func() {
					p.artideckRefresh(s, root, true)
				},
			})
		})
		ui.Row(c.Key("artideck-header-divider")).FillWidth().Height(1).Background(t.Border)

		if s.problem != "" {
			ui.Row(c.Key("artideck-error")).FillWidth().Padding(theme.Space2, theme.Space3).Background(theme.UI(pl.DangerBg)).Children(func() {
				ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.Danger).FillWidth()
			})
		}

		if s.loaded && len(s.items) == 0 {
			ui.Column(c.Key("artideck-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space3).Padding(theme.Space4).Children(func() {
				kit.Icon(c, kiticon.Sparkles, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, "暂无协作工件").FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
				kit.Button(c, "创建示例工件", kit.ButtonProps{
					Key:     "artideck-init-demo",
					Kind:    kit.Primary,
					Busy:    s.saving,
					OnClick: func() { p.artideckInitDemo(s) },
				})
			})
			return
		}

		// Artifact switcher list.
		ui.Column(c.Key("artideck-list-wrap")).FillWidth().MaxHeight(140).MinHeight(56).Shrink(0).Children(func() {
			ui.Scroll(c.Key("artideck-list-scroll")).Fill().Children(func() {
				ui.Column(c.Key("artideck-list")).FillWidth().Padding(theme.Space1, theme.Space2).Gap(2).Children(func() {
					if len(s.items) == 0 {
						label := "正在加载…"
						if !s.loadingList {
							label = "暂无协作工件"
						}
						ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Padding(theme.Space2)
						return
					}
					for _, item := range s.items {
						item := item
						active := item.ID == s.selectedID
						bg := theme.UI(pl.Transparent)
						if active {
							bg = theme.UI(pl.Subtle)
						}
						row := ui.ButtonBase(c.Key("artifact:" + item.ID)).Label(item.Title).FillWidth().Padding(6, 8).Radius(theme.RadiusSmall).
							Background(bg).AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
						row.OnClick(func() {
							p.artideckLoadArtifact(s, root, item.ID, false)
						})
						row.Children(func() {
							kbg, kfg := artideckKindChipColors(pl, item.Kind)
							workspacePluginChip(c, "kind:"+item.ID, artideck.KindLabel(item.Kind), kbg, kfg)
							ui.Text(c, item.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).
								SingleLine().Grow(1).MinWidth(0)
							if item.Submitted {
								workspacePluginChip(c, "status:"+item.ID, "已提交", theme.UI(pl.SuccessBg), theme.UI(pl.Success))
							} else {
								workspacePluginChip(c, "status:"+item.ID, "待确认", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
							}
						})
					}
				})
			})
		})
		ui.Row(c.Key("artideck-list-divider")).FillWidth().Height(1).Background(t.Border)

		// Active artifact detail body.
		ui.Column(c.Key("artideck-body-wrap")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			if s.current == nil {
				ui.Column(c.Key("artideck-body-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(theme.Space4).Children(func() {
					label := "选择工件"
					if s.loadingRead {
						label = "正在加载…"
					}
					ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
				})
				return
			}
			a := s.current
			ui.Scroll(c.Key("artideck-body-scroll")).Fill().Children(func() {
				ui.Column(c.Key("artideck-body")).FillWidth().Padding(theme.Space3).Gap(theme.Space3).Children(func() {
					// Artifact header block.
					ui.Column(c.Key("artideck-meta")).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Row(c.Key("artideck-meta-top")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							kbg, kfg := artideckKindChipColors(pl, a.Kind)
							workspacePluginChip(c, "cur-kind", artideck.KindLabel(a.Kind), kbg, kfg)
							ui.Text(c, a.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
							if s.syncNotice != "" {
								workspacePluginChip(c, "cur-sync", s.syncNotice, theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
							}
							if s.currentSubmitted {
								workspacePluginChip(c, "cur-status", "已提交", theme.UI(pl.SuccessBg), theme.UI(pl.Success))
							}
						})
						if strings.TrimSpace(a.Summary) != "" {
							ui.Text(c, a.Summary).FontSize(workspaceFontCaption).LineHeight(1.45).TextColor(t.TextMuted).FillWidth()
						}
					})

					if s.htmlPreview != nil && s.htmlPreview.modeHTML {
						s.htmlPreview.buildBody(c, "artideck-html-body", a.Title, s.ensurePreviewHTML(t.Dark))
						return
					}

					switch a.Kind {
					case artideck.KindArtboard:
						p.buildArtideckArtboard(c, s, a, pl)
					case artideck.KindDecision:
						p.buildArtideckDecision(c, s, a, pl)
					case artideck.KindWhiteboard:
						p.buildArtideckWhiteboard(c, s, a, pl)
					case artideck.KindReport:
						p.buildArtideckReport(c, s, a, pl)
					}
				})
			})
		})

		// Bottom feedback bar: host-owned 写入草稿 / 提交反馈 / 提交并发送 strictly outside WebView.
		if s.current != nil {
			ui.Row(c.Key("artideck-footer-divider")).FillWidth().Height(1).Background(t.Border)
			ui.Column(c.Key("artideck-footer")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).Children(func() {
				kit.Input(c, &s.summaryNote, kit.InputProps{
					Key:         "artideck-summary-note",
					Label:       "补充说明",
					Placeholder: "补充说明…",
				})
				ui.Row(c.Key("artideck-footer-actions")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					if s.feedbackStatus != "" {
						workspacePluginChip(c, "artideck-saved-chip", s.feedbackStatus, theme.UI(pl.SuccessBg), theme.UI(pl.Success))
					}
					ui.Box(c.Key("artideck-footer-spacer")).Grow(1)
					kit.Button(c, "写入草稿", kit.ButtonProps{
						Key:      "artideck-stage-draft",
						Kind:     kit.Secondary,
						Disabled: s.saving,
						OnClick:  func() { p.artideckStageDraft(s) },
					})
					kit.Button(c, "提交反馈", kit.ButtonProps{
						Key:     "artideck-submit",
						Kind:    kit.Secondary,
						Busy:    s.saving,
						OnClick: func() { p.artideckSubmitFeedback(s) },
					})
					kit.Button(c, "提交并发送", kit.ButtonProps{
						Key:      "artideck-submit-send",
						Kind:     kit.Primary,
						Busy:     s.saving,
						Disabled: !p.host.CanSubmitFeedback(),
						OnClick:  func() { p.artideckSubmitAndSend(s) },
					})
				})
			})
		}
	})
}

func (p workspaceArtideckPanel) buildArtideckArtboard(c *ui.Context, s *workspaceArtideckPanelState, a *artideck.Artifact, pl theme.Palette) {
	t := c.Theme()
	for _, g := range a.Groups {
		g := g
		ui.Column(c.Key("group:" + g.ID)).FillWidth().Gap(theme.Space2).Children(func() {
			ui.Row(c.Key("group-head:" + g.ID)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				ui.Text(c, g.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
				if strings.TrimSpace(g.Prompt) != "" {
					ui.Text(c, g.Prompt).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
				}
			})
			for _, opt := range g.Options {
				opt := opt
				selected := s.choices[g.ID] == opt.ID
				bg := theme.UI(pl.Surface)
				border := theme.UI(pl.Border)
				if selected {
					bg = theme.UI(pl.AccentSoft)
					border = theme.UI(pl.Accent)
				}
				card := ui.ButtonBase(c.Key("opt:" + g.ID + ":" + opt.ID)).Label(opt.Label).FillWidth().
					Padding(theme.Space2, theme.Space3).Radius(theme.RadiusCtrl).
					Background(bg).Border(1, border).AlignItems(ui.Stretch).Justify(ui.Start)
				card.OnClick(func() {
					if s.choices == nil {
						s.choices = make(map[string]string)
					}
					if s.dirtyChoices == nil {
						s.dirtyChoices = make(map[string]bool)
					}
					s.choices[g.ID] = opt.ID
					s.dirtyChoices[g.ID] = true
					s.feedbackStatus = ""
					s.syncNotice = ""
				})
				card.Children(func() {
					ui.Column(c.Key("opt-col:" + g.ID + ":" + opt.ID)).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Row(c.Key("opt-top:" + g.ID + ":" + opt.ID)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							if dot, ok := parseArtideckHexColor(opt.Accent); ok {
								ui.Box(c.Key("dot:" + g.ID + ":" + opt.ID)).Size(10, 10).Radius(theme.RadiusPill).Background(dot).Shrink(0)
							}
							ui.Text(c, opt.Label).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
							if opt.Recommended {
								workspacePluginChip(c, "rec:"+g.ID+":"+opt.ID, "推荐", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
							}
							if selected {
								kit.Icon(c, kiticon.Check, kit.IconProps{Small: true, Tone: kit.ToneAccent})
							}
						})
						if strings.TrimSpace(opt.Subtitle) != "" {
							ui.Text(c, opt.Subtitle).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).FillWidth()
						}
						if len(opt.Preview) > 0 {
							ui.Column(c.Key("prev:" + g.ID + ":" + opt.ID)).FillWidth().Padding(theme.Space1, theme.Space2).
								Radius(theme.RadiusSmall).Background(theme.UI(pl.Subtle)).Gap(2).Children(func() {
								for i, line := range opt.Preview {
									ui.Text(c, line).Key("l-" + strconv.Itoa(i)).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(theme.UI(pl.Secondary)).FillWidth()
								}
							})
						}
						if len(opt.Tags) > 0 {
							ui.Row(c.Key("tags:" + g.ID + ":" + opt.ID)).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
								for i, tag := range opt.Tags {
									workspacePluginChip(c, "tag:"+g.ID+":"+opt.ID+":"+strconv.Itoa(i), tag, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
								}
							})
						}
					})
				})
			}
		})
	}
}

func (p workspaceArtideckPanel) buildArtideckDecision(c *ui.Context, s *workspaceArtideckPanelState, a *artideck.Artifact, pl theme.Palette) {
	t := c.Theme()
	for i, sec := range a.Sections {
		sec := sec
		ui.Column(c.Key("sec:" + strconv.Itoa(i))).FillWidth().Padding(theme.Space2, theme.Space3).
			Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Gap(theme.Space1).Children(func() {
			if strings.TrimSpace(sec.Title) != "" {
				ui.Text(c, sec.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
			}
			if strings.TrimSpace(sec.Body) != "" {
				ui.Text(c, sec.Body).FontSize(workspaceFontCaption).LineHeight(1.45).TextColor(t.Text).FillWidth()
			}
			for j, b := range sec.Bullets {
				ui.Text(c, "• "+b).Key("b-" + strconv.Itoa(j)).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(theme.UI(pl.Secondary)).FillWidth()
			}
		})
	}

	for _, q := range a.Questions {
		q := q
		ui.Column(c.Key("q:" + q.ID)).FillWidth().Padding(theme.Space2, theme.Space3).
			Radius(theme.RadiusCtrl).Background(theme.UI(pl.Surface)).Border(1, theme.UI(pl.Border)).Gap(theme.Space2).Children(func() {
			ui.Text(c, q.Prompt).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).FillWidth()
			for _, opt := range q.Options {
				opt := opt
				selected := s.choices[q.ID] == opt.ID
				bg := theme.UI(pl.Subtle)
				border := theme.UI(pl.Border)
				if selected {
					bg = theme.UI(pl.AccentSoft)
					border = theme.UI(pl.Accent)
				}
				btn := ui.ButtonBase(c.Key("qopt:" + q.ID + ":" + opt.ID)).Label(opt.Label).FillWidth().
					Padding(theme.Space2, theme.Space2).Radius(theme.RadiusSmall).
					Background(bg).Border(1, border).AlignItems(ui.Stretch).Justify(ui.Start)
				btn.OnClick(func() {
					if s.choices == nil {
						s.choices = make(map[string]string)
					}
					if s.dirtyChoices == nil {
						s.dirtyChoices = make(map[string]bool)
					}
					s.choices[q.ID] = opt.ID
					s.dirtyChoices[q.ID] = true
					s.feedbackStatus = ""
					s.syncNotice = ""
				})
				btn.Children(func() {
					ui.Column(c.Key("qopt-col:" + q.ID + ":" + opt.ID)).FillWidth().Gap(2).Children(func() {
						ui.Row(c.Key("qopt-top:" + q.ID + ":" + opt.ID)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							ui.Text(c, opt.Label).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
							if q.Recommended == opt.ID {
								workspacePluginChip(c, "qrec:"+q.ID+":"+opt.ID, "推荐", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
							}
							if selected {
								kit.Icon(c, kiticon.Check, kit.IconProps{Small: true, Tone: kit.ToneAccent})
							}
						})
						if strings.TrimSpace(opt.Description) != "" {
							ui.Text(c, opt.Description).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(t.TextMuted).FillWidth()
						}
					})
				})
			}
			if q.AllowText {
				kit.Input(c, s.textPtr(q.ID), kit.InputProps{
					Key:         "qtext:" + q.ID,
					Label:       q.Prompt + "补充回复",
					Placeholder: "补充回复…",
				})
			}
		})
	}
}

func (p workspaceArtideckPanel) buildArtideckWhiteboard(c *ui.Context, s *workspaceArtideckPanelState, a *artideck.Artifact, pl theme.Palette) {
	t := c.Theme()
	var groupOrder []string
	grouped := map[string][]artideck.BoardNode{}
	nodeLabels := make(map[string]string, len(a.Nodes))
	for _, n := range a.Nodes {
		nodeLabels[n.ID] = n.Label
		g := strings.TrimSpace(n.Group)
		if g == "" {
			g = "节点"
		}
		if _, exists := grouped[g]; !exists {
			groupOrder = append(groupOrder, g)
		}
		grouped[g] = append(grouped[g], n)
	}

	for _, gName := range groupOrder {
		gName := gName
		ui.Column(c.Key("wb-group:" + gName)).FillWidth().Gap(theme.Space2).Children(func() {
			ui.Text(c, gName).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
			for _, n := range grouped[gName] {
				n := n
				notePtr := s.notePtr(n.ID)
				expanded := s.activeNoteKey == n.ID
				hasNote := strings.TrimSpace(*notePtr) != ""
				border := theme.UI(pl.Border)
				if expanded || hasNote {
					border = theme.UI(pl.Accent)
				}
				ui.Column(c.Key("wb-node:" + n.ID)).FillWidth().Padding(theme.Space2, theme.Space3).
					Radius(theme.RadiusCtrl).Background(theme.UI(pl.Surface)).Border(1, border).Gap(theme.Space1).Children(func() {
					row := ui.ButtonBase(c.Key("wb-node-btn:" + n.ID)).Label(n.Label).FillWidth().
						AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
					row.OnClick(func() {
						if s.activeNoteKey == n.ID {
							s.activeNoteKey = ""
						} else {
							s.activeNoteKey = n.ID
						}
					})
					row.Children(func() {
						ui.Box(c.Key("wb-dot:" + n.ID)).Size(8, 8).Radius(theme.RadiusPill).Background(artideckToneColor(pl, n.Tone)).Shrink(0)
						ui.Text(c, n.Label).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
						if hasNote {
							workspacePluginChip(c, "wb-noted:"+n.ID, "已批注", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
						}
					})
					if strings.TrimSpace(n.Note) != "" {
						ui.Text(c, n.Note).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).FillWidth()
					}
					if expanded {
						kit.Input(c, notePtr, kit.InputProps{
							Key:         "wb-note-input:" + n.ID,
							Label:       n.Label + "批注",
							Placeholder: "输入节点批注…",
						})
					} else if hasNote {
						ui.Text(c, *notePtr).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(theme.UI(pl.Accent)).FillWidth()
					}
				})
			}
		})
	}

	if len(a.Edges) > 0 {
		ui.Column(c.Key("wb-edges")).FillWidth().Gap(theme.Space1).Children(func() {
			ui.Text(c, "连接关系").FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
			for i, e := range a.Edges {
				fromLabel := nodeLabels[e.From]
				if fromLabel == "" {
					fromLabel = e.From
				}
				toLabel := nodeLabels[e.To]
				if toLabel == "" {
					toLabel = e.To
				}
				ui.Row(c.Key("wb-edge:" + strconv.Itoa(i))).FillWidth().Padding(theme.Space1, theme.Space2).
					Radius(theme.RadiusSmall).Background(theme.UI(pl.Subtle)).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fromLabel+" → "+toLabel).FontSize(workspaceFontCaption).TextColor(t.Text).Grow(1).MinWidth(0)
					if strings.TrimSpace(e.Label) != "" {
						workspacePluginChip(c, "wb-elabel:"+strconv.Itoa(i), e.Label, theme.UI(pl.Surface), theme.UI(pl.Secondary))
					}
				})
			}
		})
	}
}

func (p workspaceArtideckPanel) buildArtideckReport(c *ui.Context, s *workspaceArtideckPanelState, a *artideck.Artifact, pl theme.Palette) {
	t := c.Theme()
	if len(a.Metrics) > 0 {
		ui.Row(c.Key("rep-metrics")).FillWidth().Gap(theme.Space2).Children(func() {
			for i, m := range a.Metrics {
				m := m
				ui.Column(c.Key("rep-m:" + strconv.Itoa(i))).Grow(1).MinWidth(0).Padding(theme.Space2).
					Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Gap(2).Children(func() {
					ui.Text(c, m.Label).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
					ui.Text(c, m.Value).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(artideckToneColor(pl, m.Tone)).SingleLine()
				})
			}
		})
	}

	if len(a.Checks) > 0 {
		ui.Column(c.Key("rep-checks")).FillWidth().Gap(theme.Space2).Children(func() {
			for _, ch := range a.Checks {
				ch := ch
				notePtr := s.notePtr(ch.ID)
				expanded := s.activeNoteKey == ch.ID
				hasNote := strings.TrimSpace(*notePtr) != ""
				border := theme.UI(pl.Border)
				if expanded || hasNote {
					border = theme.UI(pl.Accent)
				}
				label, sbg, sfg := artideckCheckStatusChip(pl, ch.Status)
				ui.Column(c.Key("rep-ch:" + ch.ID)).FillWidth().Padding(theme.Space2, theme.Space3).
					Radius(theme.RadiusCtrl).Background(theme.UI(pl.Surface)).Border(1, border).Gap(theme.Space1).Children(func() {
					row := ui.ButtonBase(c.Key("rep-ch-btn:" + ch.ID)).Label(ch.Name).FillWidth().
						AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
					row.OnClick(func() {
						if s.activeNoteKey == ch.ID {
							s.activeNoteKey = ""
						} else {
							s.activeNoteKey = ch.ID
						}
					})
					row.Children(func() {
						workspacePluginChip(c, "rep-st:"+ch.ID, label, sbg, sfg)
						ui.Text(c, ch.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
						if hasNote {
							workspacePluginChip(c, "rep-noted:"+ch.ID, "已批注", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
						}
					})
					if strings.TrimSpace(ch.Detail) != "" {
						ui.Text(c, ch.Detail).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.Text).FillWidth()
					}
					if strings.TrimSpace(ch.Evidence) != "" {
						ui.Text(c, ch.Evidence).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().FillWidth()
					}
					if expanded {
						kit.Input(c, notePtr, kit.InputProps{
							Key:         "rep-note-input:" + ch.ID,
							Label:       ch.Name + "批注",
							Placeholder: "输入跟进意见…",
						})
					} else if hasNote {
						ui.Text(c, *notePtr).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(theme.UI(pl.Accent)).FillWidth()
					}
				})
			}
		})
	}
}
