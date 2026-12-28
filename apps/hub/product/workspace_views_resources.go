package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/QuincySx/Alva/platform/system/document"
	"image"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
)

const WorkspaceResourcePageBytes = 4096

const (
	// WorkspaceFilePageBytes is one read of a project file: the file view
	// reads from the start and appends each further read.
	WorkspaceFilePageBytes = projectfiles.FilePageBytes
	// WorkspaceFilePreviewBytes is how much of a project file the view
	// reads at most; reads stop there (WorkspaceResourceBody.Limited).
	WorkspaceFilePreviewBytes = projectfiles.FilePreviewBytes
)

// WorkspaceResourceBody is one bounded range of a resource. Processing says
// how it was read, in the pane's words, except an artifact's: that is the
// artifact's own saved record, which models also read, and stays as saved.
// Binary says the content shows as bytes rather than text (decided as
// projectfiles.ClassifyPage does); a text range with more to read ends on a
// whole UTF-8 character, so NextOffset may stop up to three bytes short of
// the page size and the next range starts at the cut character.
//
// A project file reads WorkspaceFilePageBytes at a time, each range ending
// after its last line break when it has one, and stops at
// WorkspaceFilePreviewBytes: Limited says this range reached that preview
// limit and nothing further is read.
type WorkspaceResourceBody struct {
	Title, MediaType, Processing, SHA256 string
	Data                                 []byte
	Offset, NextOffset, TotalBytes       int64
	HasMore, Binary, Limited             bool
}

// workspaceResourceRange preserves the host receipt and applies the same
// bounded text classification as the project viewer.
func workspaceResourceRange(body WorkspaceResourceBody, name string) WorkspaceResourceBody {
	page := projectfiles.ClassifyPage(name, projectfiles.Page{MediaType: body.MediaType, Data: body.Data,
		Offset: body.Offset, NextOffset: body.NextOffset, HasMore: body.HasMore})
	body.MediaType, body.Data, body.Binary, body.NextOffset = page.MediaType, page.Data, page.Binary, page.NextOffset
	return body
}

type WorkspaceResourceEntry struct {
	Location hub.WorkspaceTab
	Detail   string
}

type WorkspaceResourcePage struct {
	Entries         []WorkspaceResourceEntry
	Body            WorkspaceResourceBody
	Next, HighWater uint64
	After           string
	HasMore         bool
	// Processing is a note above the list for the person reading it, empty
	// when there is nothing worth saying (a files list says so only when
	// the bounded scan may have missed files).
	Processing string
	// ToolDiff is a "tool-diff" tab's content; nil for every other kind.
	ToolDiff *WorkspaceToolDiff
	Command  *WorkspaceCommand
}

// WorkspaceToolDiff is what an edit tool call displayed, re-read from
// committed history: Path is its first file and Files how many it touched;
// Diff is nil when the call displayed none. Diff.Partial marks snippets,
// hunks or a clipped prefix, never the whole file.
type WorkspaceToolDiff struct {
	Path  string
	Files int
	Diff  *engine.ToolDiff
	// Changes is loaded on demand from the same call's committed records.
	// It never enters a saved tab or a transcript page.
	Changes []engine.FileChange
}

// workspaceWorkerLabel and workspaceTaskLabel are the states the resource
// pane lists, in the words a person reads; an unknown value shows as saved.
func workspaceWorkerLabel(lifecycle hub.WorkerLifecycle) string {
	switch lifecycle {
	case hub.WorkerActive:
		return "活跃"
	case hub.WorkerHibernated:
		return "休眠"
	case hub.WorkerArchived:
		return "已归档"
	}
	return string(lifecycle)
}

func workspaceTaskLabel(status engine.Outcome) string {
	switch status {
	case hub.TaskQueued:
		return "排队中"
	case hub.Running:
		return "进行中"
	case engine.Succeeded:
		return "已完成"
	case engine.Failed:
		return "失败"
	case engine.Cancelled:
		return "已取消"
	case engine.Interrupted:
		return "已中断"
	case engine.Waiting:
		return "等待中"
	}
	return string(status)
}

func workspaceResourceLabel(value string) string {
	if len(value) <= 160 {
		return value
	}
	value = value[:160]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value + "…"
}

// WorkspaceResource is a cold, bounded observation. The independent view owner
// tracks every actual read through completion so application shutdown can join
// it before releasing the supplied repositories.
func (s *HubService) WorkspaceResource(ctx context.Context, id string, tab hub.WorkspaceTab) (WorkspaceResourcePage, error) {
	var result WorkspaceResourcePage
	if s.WorkspaceViews == nil {
		return result, errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return result, err
	}
	defer end()
	if err = (hub.WorkspaceView{SessionID: id, Tabs: []hub.WorkspaceTab{tab}, Active: tab.ID}).Validate(); err != nil {
		return result, err
	}
	detail, err := s.Store.Detail(ctx, id)
	if err != nil {
		return result, err
	}
	var branch hub.Branch
	for _, candidate := range detail.Branches {
		if candidate.ID == tab.BranchID {
			branch = candidate
			break
		}
	}
	if branch.ID == "" && (tab.ChildPath[0] != 0 || tab.Kind == "command-output" && tab.Cursor == 0) {
		branch, err = s.inspectionBranch(ctx, id, tab.BranchID, true)
		if err != nil {
			return result, err
		}
	}
	if branch.ID == "" {
		return result, hub.ErrNotFound
	}
	if hub.ValidWorkspacePluginKind(tab.Kind) {
		return result, nil
	}
	switch tab.Kind {
	case "file":
		f := tab.File
		result.Body, err = s.ReadWorkspaceFile(ctx, id, WorkspaceReferenceSelection{ID: f.ID, BranchID: f.BranchID, WorkspaceID: f.WorkspaceID, Path: f.Path, Name: f.Name, Kind: f.Kind, Revision: f.Revision, Bytes: f.Bytes}, tab.Offset)
	case "artifact":
		result.Body, err = s.ReadWorkspaceArtifact(ctx, id, tab.BranchID, tab.URI, tab.Offset)
		result.Body = workspaceResourceRange(result.Body, result.Body.Title)
	case "record":
		page, e := s.InspectorRead(ctx, id, tab.BranchID, tab.URI, tab.Offset)
		err = e
		result.Body = workspaceResourceRange(WorkspaceResourceBody{Title: tab.Title, MediaType: "text/plain", Data: []byte(page.Text), Offset: page.Offset, NextOffset: page.NextOffset, TotalBytes: page.TotalBytes, HasMore: page.Truncated, Processing: "只读取了这条已提交记录的一段，不会恢复或运行智能体。"}, tab.Title)
	case "task":
		result.Body, err = s.WorkspaceTask(ctx, id, tab.TeamID, tab.WorkerID, tab.TaskID, tab.TaskSequence, tab.Offset)
		result.Body = workspaceResourceRange(result.Body, "task.json")
	case "tool-diff", "command-output":
		source := workspaceToolSource{scope: engine.InspectionScope{OwnerID: id, NativeID: branch.NativeSessionID}}
		if tab.ChildPath[0] != 0 {
			if source.scope.NativeID == "" {
				return result, hub.ErrNotFound
			}
			var path []ChildHop
			for _, link := range tab.ChildPath {
				if link == 0 {
					break
				}
				path = append(path, ChildHop{LinkSequence: link})
			}
			source.child, source.scope, err = s.followInspectionPath(ctx, id, branch, path)
			if err != nil {
				return result, err
			}
		}
		if tab.Kind == "tool-diff" {
			result.ToolDiff, err = s.workspaceToolDiff(ctx, source, tab)
		} else if branch.Target.EngineID == applicationShellEngineID && source.scope.NativeID != "" {
			result.Command, err = s.workspaceCommand(ctx, source, tab)
			if err == nil {
				result.HighWater = result.Command.HighWater
			}
		} else {
			return result, hub.ErrNotFound
		}
	case "git", "browser", "trace", "processes", "agents":
		// These tabs use their own content sources in the desktop.
	case "files":
		if detail.Session.ActiveBranchID != tab.BranchID {
			return result, ErrWorkspaceReferenceChanged
		}
		page, e := s.SearchWorkspaceReferences(ctx, id, tab.Query, tab.After, 16)
		err = e
		result.After, result.HasMore = page.Next, page.HasMore
		// Say something only when the list may miss files: the skipped .git
		// and node_modules directories are not a partial list.
		if page.Limited {
			result.Processing = fmt.Sprintf("项目文件较多，只查找了前 %d 项，有些文件可能不在列表里。", page.Scanned)
		}
		for _, f := range page.Entries {
			if f.Kind == "file" {
				file := hub.WorkspaceFileSource{ID: f.ID, BranchID: f.BranchID, WorkspaceID: f.WorkspaceID, Path: f.Path, Name: f.Name, Kind: f.Kind, Revision: f.Revision, Bytes: f.Bytes}
				result.Entries = append(result.Entries, WorkspaceResourceEntry{Location: hub.WorkspaceTab{Kind: "file", Title: f.Name, BranchID: tab.BranchID, File: &file}, Detail: f.Path})
			}
		}
	case "artifacts", "media":
		var page storage.ArtifactIndexPage
		if tab.Kind == "media" {
			if _, err = s.workspaceArtifactBranch(ctx, id, tab.BranchID); err != nil {
				return result, err
			}
			page, err = s.MediaSources(ctx, id, tab.BranchID, tab.Cursor, tab.HighWater)
		} else {
			page, err = s.WorkspaceArtifacts(ctx, id, tab.BranchID, tab.Cursor, tab.HighWater)
		}
		result.Next, result.HighWater, result.HasMore = page.Next, page.HighWater, page.HasMore
		for _, entry := range page.Entries {
			result.Entries = append(result.Entries, WorkspaceResourceEntry{Location: hub.WorkspaceTab{Kind: "artifact", Title: entry.Info.Name, BranchID: tab.BranchID, URI: entry.Info.Reference().URI}, Detail: entry.Info.MediaType + " · " + entry.Info.Kind})
		}
	case "inspector":
		page, e := s.Inspector(ctx, id, tab.BranchID, tab.Query, tab.Cursor, tab.HighWater)
		err = e
		result.Next, result.HighWater, result.HasMore = page.Next, page.HighWater, page.HasMore
		// The Inspector page keeps its own record note; the pane says only
		// what a search covers.
		if tab.Query != "" {
			result.Processing = "只在当前这一页记录里查找文字；翻到下一范围可以继续查找。"
		}
		for _, entry := range page.Entries {
			if entry.Value.URI != "" {
				title := strings.TrimSpace(entry.Namespace + " / " + entry.Type)
				result.Entries = append(result.Entries, WorkspaceResourceEntry{Location: hub.WorkspaceTab{Kind: "record", Title: workspaceResourceLabel(title), BranchID: tab.BranchID, URI: entry.Value.URI}, Detail: workspaceResourceLabel(entry.Summary)})
			}
		}
	case "tasks":
		if s.Teams == nil {
			return result, errors.New("task service is unavailable")
		}
		team, e := s.Teams.Store.TeamForLead(ctx, id)
		if e != nil {
			if tab.WorkerID == "" && errors.Is(e, hub.ErrNotFound) {
				return result, ctx.Err()
			}
			return result, e
		}
		if tab.WorkerID == "" {
			for _, worker := range team.Workers {
				result.Entries = append(result.Entries, WorkspaceResourceEntry{Location: hub.WorkspaceTab{Kind: "tasks", Title: workspaceResourceLabel(worker.Name), BranchID: tab.BranchID, TeamID: team.Team.ID, WorkerID: worker.ID}, Detail: workspaceWorkerLabel(worker.Lifecycle)})
			}
		} else {
			if tab.TeamID != team.Team.ID {
				return result, hub.ErrNotFound
			}
			page, e := s.Teams.Store.WorkerTasks(ctx, id, tab.TeamID, tab.WorkerID, tab.Cursor, 16)
			err = e
			result.Next, result.HasMore = page.Next, page.HasMore
			for _, task := range page.Tasks {
				result.Entries = append(result.Entries, WorkspaceResourceEntry{Location: hub.WorkspaceTab{Kind: "task", Title: workspaceResourceLabel(task.Scope), BranchID: tab.BranchID, TeamID: tab.TeamID, WorkerID: tab.WorkerID, TaskID: task.ID, TaskSequence: task.Sequence}, Detail: workspaceTaskLabel(task.Status)})
			}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return WorkspaceResourcePage{}, err
	}
	return result, nil
}

// A root block uses Hub history. A child block uses a single native event
// reached through the parent's typed links, never the parent's timeline.
type workspaceToolSource struct {
	scope engine.InspectionScope
	child engine.Inspector
}

func (s *HubService) workspaceToolBlock(ctx context.Context, source workspaceToolSource, tab hub.WorkspaceTab, kind engine.ToolKind) (Block, error) {
	var chunk TranscriptChunk
	if source.child != nil {
		reader, err := eventInspector(source.child, nil)
		if err != nil {
			return Block{}, err
		}
		page, err := reader.Events(ctx, source.scope, engine.InspectionQuery{After: tab.Cursor - 1, Limit: 1})
		if err != nil {
			return Block{}, err
		}
		if page.First != tab.Cursor || page.Last != tab.Cursor || len(page.Events) != 1 || page.Events[0].Sequence != tab.Cursor {
			return Block{}, hub.ErrNotFound
		}
		chunk.entries, _ = subagentEntries(source.scope.OwnerID, source.scope.NativeID, page)
	} else {
		if s.Transcripts == nil {
			return Block{}, errors.New("transcript history is unavailable")
		}
		var err error
		chunk, err = s.Transcripts.Around(ctx, source.scope.OwnerID, tab.Cursor)
		if err != nil {
			return Block{}, err
		}
	}
	window := NewTranscriptWindow(0)
	window.Reset(chunk)
	for _, b := range window.Blocks() {
		if b.ID == tab.URI && b.Kind == BlockKindTool && b.Tool != nil && b.Tool.Kind == kind {
			if source.child != nil && (b.Ref == nil || b.Ref.SessionID != source.scope.NativeID || b.Ref.Sequence != tab.Cursor) {
				return Block{}, hub.ErrNotFound
			}
			return b, nil
		}
	}
	return Block{}, hub.ErrNotFound
}

func (s *HubService) workspaceToolDiff(ctx context.Context, source workspaceToolSource, tab hub.WorkspaceTab) (*WorkspaceToolDiff, error) {
	b, err := s.workspaceToolBlock(ctx, source, tab, engine.ToolEdit)
	if err != nil {
		return nil, err
	}
	change := &WorkspaceToolDiff{Path: b.Tool.Path, Files: b.Tool.Files}
	if b.Tool.Diff != nil {
		diff := *b.Tool.Diff
		change.Diff = &diff
	}
	if b.Ref != nil && b.Ref.RecordID != "" && b.Ref.Sequence != 0 && s.Runtime != nil {
		inspector, scope := source.child, source.scope
		if inspector == nil {
			inspector, scope, err = s.inspectionTarget(ctx, scope.OwnerID, tab.BranchID, nil)
		}
		if err != nil && !errors.Is(err, engine.ErrUnsupported) {
			return nil, err
		}
		if reader, ok := inspector.(engine.FileChangeInspector); ok {
			if b.NativeSessionID != scope.NativeID || b.Ref.SessionID != scope.NativeID {
				return nil, hub.ErrNotFound
			}
			callID := strings.TrimPrefix(b.ID, b.AttemptID+"/")
			change.Changes, err = reader.FileChanges(ctx, scope, *b.Ref, callID)
			if err != nil {
				return nil, err
			}
			if len(change.Changes) != 0 {
				change.Path, change.Files = change.Changes[0].Path, len(change.Changes)
			}
		}
	}
	return change, nil
}

func (s *HubService) ReadWorkspaceFile(ctx context.Context, id string, selection WorkspaceReferenceSelection, offset int64) (WorkspaceResourceBody, error) {
	return s.readWorkspaceFile(ctx, id, selection, offset, false)
}

// ReadWorkspaceFileBytes reads a bounded range after an explicit request to
// inspect a binary file's bytes. Ordinary previews do not read known binaries.
// The observation owner tracks cancellation and shutdown through completion.
func (s *HubService) ReadWorkspaceFileBytes(ctx context.Context, id string, selection WorkspaceReferenceSelection, offset int64) (WorkspaceResourceBody, error) {
	if s.WorkspaceViews == nil {
		return WorkspaceResourceBody{}, errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return WorkspaceResourceBody{}, err
	}
	defer end()
	return s.readWorkspaceFile(ctx, id, selection, offset, true)
}

// ReadWorkspaceFileImage resolves a session-owned pin and derives an image
// preview. The observer owns the read and decode until both finish.
func (s *HubService) ReadWorkspaceFileImage(ctx context.Context, id string, selection WorkspaceReferenceSelection) (image.Image, error) {
	if s.WorkspaceViews == nil {
		return nil, errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	browser, file, err := s.openWorkspaceFile(ctx, id, selection)
	if err != nil {
		return nil, err
	}
	defer browser.Close()
	return browser.ReadImage(ctx, file)
}

// ReadWorkspaceMedia returns a bounded snapshot of the pinned local file for
// playback. The player receives bytes and never reopens the project path.
func (s *HubService) ReadWorkspaceMedia(ctx context.Context, id string, selection WorkspaceReferenceSelection) ([]byte, error) {
	if s.WorkspaceViews == nil {
		return nil, errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	browser, file, err := s.openWorkspaceFile(ctx, id, selection)
	if err != nil {
		return nil, err
	}
	defer browser.Close()
	return browser.ReadMedia(ctx, file)
}

// ReadWorkspacePDFPage renders one page of the current session's pinned project file.
func (s *HubService) ReadWorkspacePDFPage(ctx context.Context, id string, selection WorkspaceReferenceSelection, page int) ([]byte, int, error) {
	var data []byte
	var pages int
	err := s.withWorkspaceDocument(ctx, id, selection, func(ctx context.Context, source *os.File, _ int64) (err error) {
		data, pages, err = s.Documents.RenderPDFPage(ctx, source, page)
		return
	})
	if err != nil {
		return nil, 0, err
	}
	return data, pages, nil
}

func (s *HubService) ReadWorkspaceWorkbook(ctx context.Context, id string, selection WorkspaceReferenceSelection) ([]document.Worksheet, error) {
	var sheets []document.Worksheet
	err := s.withWorkspaceDocument(ctx, id, selection, func(ctx context.Context, source *os.File, _ int64) (err error) {
		sheets, err = s.Documents.PreviewWorkbook(ctx, source, strings.ToLower(filepath.Ext(selection.Path)))
		return
	})
	if err != nil {
		return nil, err
	}
	return sheets, nil
}

func (s *HubService) withWorkspaceDocument(ctx context.Context, id string, selection WorkspaceReferenceSelection, read func(context.Context, *os.File, int64) error) error {
	if s.WorkspaceViews == nil {
		return errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	browser, file, err := s.openWorkspaceFile(ctx, id, selection)
	if err != nil {
		return err
	}
	defer browser.Close()
	return browser.WithPinnedFile(ctx, file, func(source *os.File, size int64) error { return read(ctx, source, size) })
}

func (s *HubService) openWorkspaceFile(ctx context.Context, id string, selection WorkspaceReferenceSelection) (*projectfiles.Browser, projectfiles.File, error) {
	if !workspaceReferencePath(selection.Path) || selection.Kind != "file" {
		return nil, projectfiles.File{}, errors.New("pinned project file required")
	}
	detail, err := s.Store.Detail(ctx, id)
	if err != nil {
		return nil, projectfiles.File{}, err
	}
	var branch hub.Branch
	for _, b := range detail.Branches {
		if b.ID == selection.BranchID {
			branch = b
		}
	}
	if branch.ID == "" || selection.WorkspaceID != workspaceReferenceScope(id, detail.Session.Workspace) {
		return nil, projectfiles.File{}, ErrWorkspaceReferenceChanged
	}
	if selection.ID != workspaceReferenceHash(selection.WorkspaceID+"\x00"+selection.Path) {
		return nil, projectfiles.File{}, ErrWorkspaceReferenceChanged
	}
	browser, err := projectfiles.Open(detail.Session.Workspace)
	if err != nil {
		return nil, projectfiles.File{}, err
	}
	file := projectfiles.File{Directory: detail.Session.Workspace, Path: selection.Path, Name: selection.Name, Revision: selection.Revision, Bytes: selection.Bytes}
	return browser, file, nil
}

func (s *HubService) readWorkspaceFile(ctx context.Context, id string, selection WorkspaceReferenceSelection, offset int64, raw bool) (WorkspaceResourceBody, error) {
	if offset < 0 {
		return WorkspaceResourceBody{}, errors.New("pinned project file and nonnegative offset required")
	}
	browser, file, err := s.openWorkspaceFile(ctx, id, selection)
	if err != nil {
		return WorkspaceResourceBody{}, err
	}
	defer browser.Close()
	read := browser.Read
	if raw {
		read = browser.ReadBytes
	}
	page, err := read(ctx, file, offset)
	if err != nil {
		return WorkspaceResourceBody{}, err
	}
	var processing string
	if raw || !page.Binary || len(page.Data) > 0 {
		processing = "从文件开头起每次读取最多 64 KiB、最多 1 MiB；读取前后都核对过项目和文件没有变化。不会发给模型，也不会运行命令。"
	}
	return WorkspaceResourceBody{Title: file.Path, MediaType: page.MediaType, Data: page.Data, Offset: page.Offset,
		NextOffset: page.NextOffset, TotalBytes: page.TotalBytes, HasMore: page.HasMore, Binary: page.Binary, Limited: page.Limited, Processing: processing}, nil
}

// WorkspaceFileTab pins the file a tool block names as a resource-panel file
// tab of the session's active branch. The path may be absolute inside the
// saved workspace or relative to it; anything outside it, missing or not a
// regular file is ErrWorkspaceReferenceChanged. Pinning reads metadata only
// and grants nothing: opening the tab revalidates the source as usual.
func (s *HubService) WorkspaceFileTab(ctx context.Context, id, path string) (hub.WorkspaceTab, error) {
	if path == "" || len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return hub.WorkspaceTab{}, errors.New("tool file path must be bounded UTF-8")
	}
	detail, err := s.Store.Detail(ctx, id)
	if err != nil {
		return hub.WorkspaceTab{}, err
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		return hub.WorkspaceTab{}, err
	}
	directory := detail.Session.Workspace
	browser, err := projectfiles.Open(directory)
	if err != nil {
		return hub.WorkspaceTab{}, err
	}
	defer browser.Close()
	pin, err := browser.Pin(ctx, path)
	if err != nil {
		return hub.WorkspaceTab{}, err
	}
	scope := workspaceReferenceScope(id, directory)
	file := hub.WorkspaceFileSource{ID: workspaceReferenceHash(scope + "\x00" + pin.Path), BranchID: branch.ID, WorkspaceID: scope,
		Path: pin.Path, Name: pin.Name, Kind: "file", Revision: pin.Revision, Bytes: pin.Bytes}
	return hub.WorkspaceTab{Kind: "file", Title: workspaceResourceLabel(pin.Name), BranchID: branch.ID, File: &file}, nil
}

func (s *HubService) workspaceArtifactBranch(ctx context.Context, id, branchID string) (hub.Branch, error) {
	branch, err := s.boundBranch(ctx, id, branchID)
	if err == nil && branch.Target.EngineID != "alva" {
		err = errors.New("native artifacts are available only on their Alva branch")
	}
	return branch, err
}

func (s *HubService) WorkspaceArtifacts(ctx context.Context, id, branchID string, after, high uint64) (storage.ArtifactIndexPage, error) {
	branch, err := s.workspaceArtifactBranch(ctx, id, branchID)
	if err != nil {
		return storage.ArtifactIndexPage{}, err
	}
	return s.Repository.PageArtifacts(ctx, id, branch.NativeSessionID, "", "", after, high, 16)
}

func (s *HubService) ReadWorkspaceArtifact(ctx context.Context, id, branchID, uri string, offset int64) (WorkspaceResourceBody, error) {
	branch, err := s.workspaceArtifactBranch(ctx, id, branchID)
	if err != nil {
		return WorkspaceResourceBody{}, err
	}
	page, err := s.Repository.ReadArtifact(ctx, id, branch.NativeSessionID, uri, offset, WorkspaceResourcePageBytes)
	if err != nil {
		return WorkspaceResourceBody{}, err
	}
	return WorkspaceResourceBody{Title: page.Info.Name, MediaType: page.Info.MediaType, SHA256: page.Info.SHA256, Processing: page.Info.Processing, Data: page.Data, Offset: page.Offset, NextOffset: page.NextOffset, TotalBytes: page.Info.Bytes, HasMore: page.Truncated}, nil
}

// WorkspaceTask reads exactly the selected committed queue identity. Paging to
// a task never dispatches the queue or resumes its worker.
func (s *HubService) WorkspaceTask(ctx context.Context, lead, team, worker, task string, sequence uint64, offset int64) (WorkspaceResourceBody, error) {
	if s.Teams == nil || sequence == 0 || offset < 0 {
		return WorkspaceResourceBody{}, errors.New("owned task identity and nonnegative position required")
	}
	page, err := s.Teams.Store.WorkerTasks(ctx, lead, team, worker, sequence-1, 1)
	if err != nil {
		return WorkspaceResourceBody{}, err
	}
	if len(page.Tasks) != 1 || page.Tasks[0].ID != task || page.Tasks[0].Sequence != sequence {
		return WorkspaceResourceBody{}, hub.ErrNotFound
	}
	data, err := json.MarshalIndent(page.Tasks[0], "", "  ")
	if err != nil {
		return WorkspaceResourceBody{}, err
	}
	if offset > int64(len(data)) {
		return WorkspaceResourceBody{}, errors.New("task position exceeds current committed result; refresh from start")
	}
	end := min(offset+WorkspaceResourcePageBytes, int64(len(data)))
	return WorkspaceResourceBody{Title: "Task " + task, MediaType: "application/json", Data: append([]byte(nil), data[offset:end]...), Offset: offset, NextOffset: end, TotalBytes: int64(len(data)), HasMore: end < int64(len(data)), Processing: "已提交的协作任务和它的实际结果。查看不会派发、停止或重新运行这个任务。"}, nil
}
