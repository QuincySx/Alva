package product

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// WorkspaceExcerpt is an explicit snapshot from a read-only project view.
// Path is a workspace-relative label. It is never resolved or opened.
// The body contains only the selected parts with their source positions.
type WorkspaceExcerpt struct {
	Path    string
	Label   string
	Text    string
	command bool
}

func (e WorkspaceExcerpt) Name() string {
	name := filepath.Base(e.Path)
	if e.command {
		name = "命令输出"
	}
	return name + " " + e.Label + ".txt"
}

const MaxWorkspaceExcerptBytes = 64 << 10

var ErrExcerptScope = errors.New("项目或分支已切换，请重新选择片段")

func workspaceExcerptBinding(session hub.Session) string {
	return workspaceReferenceHash(workspaceReferenceScope(session.ID, session.Workspace) + "\x00" + session.ActiveBranchID)
}

// CaptureWorkspaceExcerpt reuses the private, immutable composer catalog so
// preview, draft restore and submission see the same text after disk changes.
func (s *HubService) CaptureWorkspaceExcerpt(ctx context.Context, observed hub.Session, excerpt WorkspaceExcerpt) (hub.ComposerFile, error) {
	scope := hub.ComposerDraftScope{Kind: "session", ID: observed.ID}
	if scope.Validate() != nil || observed.ActiveBranchID == "" || !filepath.IsAbs(observed.Workspace) {
		return hub.ComposerFile{}, ErrExcerptScope
	}
	if (!excerpt.command && (!workspaceReferencePath(excerpt.Path) || excerpt.Path == "." || strings.ContainsAny(excerpt.Path, "\r\n"))) ||
		len(excerpt.Label) == 0 || len(excerpt.Label) > 96 || !utf8.ValidString(excerpt.Label) || strings.ContainsAny(excerpt.Label, "/\\\r\n\x00") ||
		excerpt.Text == "" || !utf8.ValidString(excerpt.Text) || strings.ContainsRune(excerpt.Text, 0) {
		return hub.ComposerFile{}, errors.New("无法添加这个项目片段")
	}
	if len(excerpt.Text) > MaxWorkspaceExcerptBytes {
		return hub.ComposerFile{}, errors.New("片段超过 64 KiB，请缩小选择范围")
	}
	store, err := s.composerFileStore()
	if err != nil {
		return hub.ComposerFile{}, err
	}
	verify := func() error {
		dir, err := s.workspaceFilesDirectory(ctx, observed.ID, observed.ActiveBranchID)
		if errors.Is(err, ErrWorkspaceReferenceChanged) || err == nil && dir != observed.Workspace {
			return ErrExcerptScope
		}
		return err
	}
	if err = verify(); err != nil {
		return hub.ComposerFile{}, err
	}
	name := excerpt.Name()
	if len(name) > 512 {
		return hub.ComposerFile{}, errors.New("文件名过长")
	}
	body := fmt.Sprintf("Workspace snapshot %q (%s)\n%s", excerpt.Path, excerpt.Label, excerpt.Text)
	if excerpt.command {
		body = fmt.Sprintf("Captured command output (%s)\n%s", excerpt.Label, excerpt.Text)
	}
	return s.captureComposerInput(ctx, store, scope, composerInput{
		name: name,
		size: int64(len(body)), source: strings.NewReader(body), plainText: true,
		binding: workspaceExcerptBinding(observed), verify: verify,
	})
}

// Recheck the catalog inside admission, after selecting the actual branch.
// No file body is read and neither the binding nor a host path enters model input.
func (s *HubService) checkWorkspaceExcerpts(ctx context.Context, session hub.Session, inputs []engine.InputFile) error {
	if len(inputs) == 0 {
		return nil
	}
	store, err := s.composerFileStore()
	if err != nil {
		return err
	}
	for _, input := range inputs {
		file, err := store.ComposerFile(ctx, input.ID)
		if err != nil {
			return err
		}
		if file.SHA256 != input.SHA256 {
			return hub.ErrComposerFileChanged
		}
		if file.WorkspaceBinding != "" && (file.Scope.ID != session.ID || file.WorkspaceBinding != workspaceExcerptBinding(session)) {
			return ErrExcerptScope
		}
	}
	return nil
}
