// INPUT: Explicit canonical workspace, private product evidence root and optional approved Git owner
// OUTPUT: Bounded content-addressed Turn snapshots, private Git tree refs and shared checked literal undo; out-of-bounds workspaces and full evidence storage report hub.TurnChangesSkip
// POS: [L7 filesystem evidence] No index/HEAD reset, model execution, automatic replay or claim of external-effect reversal
package worktree

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
)

type TurnSnapshots struct {
	mu           sync.Mutex
	root         string
	identity     os.FileInfo
	git          *Manager
	syncEvidence func(*os.Root) error
}

type snapshotFile struct {
	SHA  string `json:"sha"`
	Mode string `json:"mode"`
	Perm uint32 `json:"perm"`
	Size int64  `json:"size"`
}
type turnSnapshot struct {
	Workspace string                  `json:"workspace"`
	Scope     string                  `json:"scope"`
	Files     map[string]snapshotFile `json:"files"`
}

// evidenceFull is the skip reason when savepoint storage reached its caps;
// nothing is ever deleted to make room.
const evidenceFull = "保存点存储已满（最多 1024 个快照、1 GiB），旧保存点不会自动删除"

// reason is the user-facing sentence for a workspace outside savepoint bounds.
func (e *outOfBounds) reason() string {
	path := shownPath(e.path)
	switch e.kind {
	case "files":
		return "工作区文件超过 4096 个"
	case "total":
		return "工作区文件合计超过 128 MiB"
	case "large":
		return "文件超过 20 MiB：" + path
	case "symlink":
		return "工作区包含符号链接：" + path
	case "special":
		return "工作区包含特殊文件（不是普通文件或带特殊权限位）：" + path
	case "git":
		return "工作区包含嵌套的 Git 仓库：" + path
	case "depth":
		return "文件夹层级超过 32 层：" + path
	case "entries":
		if path != "" {
			return "文件夹里的条目超过 4096 个：" + path
		}
		return "工作区文件和文件夹合计超过 8192 个"
	}
	return "工作区包含不支持的文件名：" + path
}

// shownPath keeps a workspace-relative path printable and short (its tail is
// the informative part) so the reason stays inside the 2 KiB record bound.
func shownPath(path string) string {
	quoted := strings.ContainsFunc(path, func(r rune) bool { return r < 0x20 || r == 0x7f || r == utf8.RuneError || r == '\\' })
	if quoted || !utf8.ValidString(path) {
		path = strconv.QuoteToGraphic(path)
	}
	if len(path) > 160 {
		path = path[len(path)-160:]
		for len(path) > 0 && !utf8.RuneStart(path[0]) {
			path = path[1:]
		}
		path = "…" + path
	}
	return path
}

func NewTurnSnapshots(directory string, git *Manager) (*TurnSnapshots, error) {
	root, err := private.EnsureDir(directory)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"blobs", "snapshots"} {
		if _, err = private.EnsureDir(filepath.Join(root, name)); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	result := &TurnSnapshots{root: root, identity: info, git: git, syncEvidence: syncSnapshotDirectories}
	opened, err := result.open()
	if err != nil {
		return nil, err
	}
	err = errors.Join(syncSnapshotDirectories(opened), opened.Close())
	if err != nil {
		return nil, err
	}
	parent, err := os.Open(filepath.Dir(root))
	if err != nil {
		return nil, err
	}
	if err = errors.Join(parent.Sync(), parent.Close()); err != nil {
		return nil, err
	}
	return result, nil
}

func syncSnapshotDirectories(root *os.Root) error {
	for _, name := range []string{"blobs", "snapshots", "."} {
		dir, err := root.Open(name)
		if err != nil {
			return err
		}
		if err = errors.Join(dir.Sync(), dir.Close()); err != nil {
			return err
		}
	}
	return nil
}

func (s *TurnSnapshots) open() (*os.Root, error) {
	info, err := os.Lstat(s.root)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, s.identity) {
		return nil, errors.New("Turn evidence root identity changed")
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"blobs", "snapshots"} {
		info, err = root.Lstat(name)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			root.Close()
			return nil, errors.New("Turn evidence directory replaced")
		}
	}
	return root, nil
}

func openWorkspace(path string) (*os.Root, error) {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path || !filepath.IsAbs(path) {
		return nil, errors.New("canonical real workspace required for Turn snapshot")
	}
	before, err := os.Lstat(path)
	if err != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Turn workspace is not a real directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	f, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	opened, e := f.Stat()
	err = errors.Join(e, f.Close())
	after, e := os.Lstat(path)
	if errors.Join(err, e) != nil || !os.SameFile(before, opened) || !os.SameFile(before, after) {
		root.Close()
		return nil, errors.New("Turn workspace changed while opening")
	}
	return root, nil
}

func (s *TurnSnapshots) current(ctx context.Context, path string) (fileSnapshot, string, error) {
	if rel, err := filepath.Rel(path, s.root); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return nil, "", errors.New("Turn evidence directory must be outside the workspace")
	}
	if rel, err := filepath.Rel(s.root, path); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return nil, "", errors.New("workspace must be outside the Turn evidence directory")
	}
	root, err := openWorkspace(path)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	_, err = root.Lstat(".git")
	if err == nil {
		if s.git == nil {
			return nil, "", &hub.TurnChangesSkip{Reason: "工作区是 Git 仓库，但未启用 Git 访问（设置 › 数据与存储）"}
		}
		owned, end, err := s.git.operation(ctx)
		if err != nil {
			return nil, "", err
		}
		defer end()
		actual, _, err := s.git.repository(owned, path)
		if err != nil || actual != path {
			return nil, "", errors.New("Turn snapshot requires the explicit Git toplevel")
		}
		files, err := s.git.currentSnapshot(owned, path, nil)
		return files, "git-unignored", err
	}
	if !os.IsNotExist(err) {
		return nil, "", err
	}
	names := []string{}
	visited := 0
	var walk func(*os.Root, string, int) error
	walk = func(dir *os.Root, prefix string, depth int) error {
		if depth > 32 {
			return boundsError("depth", prefix, "directory snapshot depth budget exceeded")
		}
		f, e := dir.Open(".")
		if e != nil {
			return e
		}
		entries, e := f.ReadDir(4097)
		e = errors.Join(e, f.Close())
		if e != nil && !errors.Is(e, io.EOF) {
			return e
		}
		if len(entries) > 4096 {
			return boundsError("entries", prefix, "directory snapshot entry budget exceeded")
		}
		for _, entry := range entries {
			if e = ctx.Err(); e != nil {
				return e
			}
			visited++
			if visited > 8192 {
				return boundsError("entries", "", "directory snapshot traversal budget exceeded")
			}
			name := filepath.Join(prefix, entry.Name())
			if entry.Type()&os.ModeSymlink != 0 {
				return boundsError("symlink", name, "directory snapshot contains unsupported path or symlink")
			}
			if !validPath(name) {
				return boundsError(pathBoundsKind(name), name, "directory snapshot contains unsupported path or symlink")
			}
			if entry.IsDir() {
				child, _, e := pinParent(dir, filepath.Join(entry.Name(), "placeholder"), false)
				if e != nil {
					return e
				}
				e = walk(child, name, depth+1)
				e = errors.Join(e, child.Close())
				if e != nil {
					return e
				}
			} else {
				names = append(names, name)
				if len(names) > 4096 {
					return boundsError("files", "", "directory snapshot exceeds4096 files")
				}
			}
		}
		return nil
	}
	err = walk(root, "", 0)
	if err != nil {
		return nil, "", err
	}
	out, total := fileSnapshot{}, 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		state, exists, err := readLiteral(root, name)
		var bounds *outOfBounds
		if errors.As(err, &bounds) {
			return nil, "", err // e.g. a file over 20 MiB, a FIFO or a setuid file
		}
		if err != nil || !exists {
			return nil, "", errors.Join(errors.New("workspace changed during snapshot"), err)
		}
		total += len(state.Data)
		if total > 128<<20 {
			return nil, "", boundsError("total", "", "directory snapshot exceeds128MiB")
		}
		out[name] = state
	}
	return out, "directory", nil
}

func readPrivate(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("private evidence file type/size invalid")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	err = errors.Join(err, f.Close())
	if int64(len(data)) > limit {
		return nil, errors.New("private evidence byte budget exceeded")
	}
	return data, err
}

func writePrivate(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

func (s *TurnSnapshots) Capture(ctx context.Context, workspace, session, turn, side string) (string, string, error) {
	if side != "before" && side != "after" && side != "check" {
		return "", "", errors.New("fixed snapshot phase required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	files, scope, err := s.current(ctx, workspace)
	var bounds *outOfBounds
	if errors.As(err, &bounds) {
		return "", "", &hub.TurnChangesSkip{Reason: bounds.reason()}
	}
	if err != nil {
		return "", "", err
	}
	root, err := s.open()
	if err != nil {
		return "", "", err
	}
	defer root.Close()
	blobs, err := root.Open("blobs")
	if err != nil {
		return "", "", err
	}
	entries, err := blobs.Readdir(16385)
	err = errors.Join(err, blobs.Close())
	if err != nil && !errors.Is(err, io.EOF) {
		return "", "", err
	}
	if len(entries) >= 16385 {
		return "", "", &hub.TurnChangesSkip{Reason: evidenceFull}
	}
	var total int64
	for _, e := range entries {
		if !e.Mode().IsRegular() {
			return "", "", errors.New("invalid Turn evidence blob")
		}
		total += e.Size()
	}
	dir, err := root.Open("snapshots")
	if err != nil {
		return "", "", err
	}
	names, err := dir.Readdirnames(1025)
	err = errors.Join(err, dir.Close())
	if err != nil && !errors.Is(err, io.EOF) {
		return "", "", err
	}
	if len(names) > 1024 {
		return "", "", &hub.TurnChangesSkip{Reason: evidenceFull}
	}
	manifest := turnSnapshot{Workspace: workspace, Scope: scope, Files: map[string]snapshotFile{}}
	for name, state := range files {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		blob := filepath.Join("blobs", state.SHA256)
		existing, readErr := readPrivate(root, blob, 20<<20)
		if os.IsNotExist(readErr) {
			total += int64(len(state.Data))
			if total > 1<<30 || len(entries) >= 16384 {
				// Blobs already written stay (shared content-addressed evidence);
				// nothing is deleted and no snapshot is published.
				return "", "", &hub.TurnChangesSkip{Reason: evidenceFull}
			}
			if err = writePrivate(root, blob, state.Data); err != nil {
				return "", "", err
			}
			entries = append(entries, nil)
		} else if readErr != nil || sha(existing) != state.SHA256 {
			return "", "", errors.New("existing Turn evidence blob changed")
		}
		manifest.Files[name] = snapshotFile{SHA: state.SHA256, Mode: state.Mode, Perm: uint32(state.Perm), Size: int64(len(state.Data))}
	}
	data, err := json.Marshal(manifest)
	if err != nil || len(data) > 2<<20 {
		return "", "", errors.New("Turn snapshot manifest budget exceeded")
	}
	id := "snapshot-" + sha(data)
	if _, e := root.Lstat(filepath.Join("snapshots", id)); os.IsNotExist(e) && len(names) >= 1024 {
		return "", "", &hub.TurnChangesSkip{Reason: evidenceFull}
	}
	if err = writePrivate(root, filepath.Join("snapshots", id), data); err != nil && !os.IsExist(err) {
		return "", "", err
	}
	if _, err = s.read(root, id, workspace); err != nil {
		return "", "", err
	}
	// File fsync alone cannot publish a durable filename. The Turn's database
	// receipt and Execute must follow both blob and manifest directory fsync.
	if err = s.syncEvidence(root); err != nil {
		return "", "", err
	}
	// Re-read bytes and membership before publishing; this remains optimistic
	// filesystem evidence, not an atomic snapshot against outside editors.
	again, againScope, err := s.current(ctx, workspace)
	if err != nil || scope != againScope || files.digestWithPermissions() != again.digestWithPermissions() {
		return "", "", errors.New("workspace changed during Turn capture; no stable evidence published")
	}
	if scope == "git-unignored" && side != "check" {
		if err = s.git.saveTurnTree(ctx, workspace, s.root, manifest, session, turn, side); err != nil {
			return "", "", err
		}
	}
	return id, scope, nil
}

func (s *TurnSnapshots) read(root *os.Root, id, workspace string) (turnSnapshot, error) {
	var v turnSnapshot
	if !strings.HasPrefix(id, "snapshot-") || len(id) != 73 || strings.Trim(id[9:], "0123456789abcdef") != "" {
		return v, errors.New("invalid Turn snapshot ID")
	}
	f, err := root.Open(filepath.Join("snapshots", id))
	if err != nil {
		return v, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 2<<20+1))
	err = errors.Join(err, f.Close())
	if err != nil || len(data) > 2<<20 || "snapshot-"+sha(data) != id || json.Unmarshal(data, &v) != nil || v.Workspace != workspace || len(v.Files) > 4096 {
		return v, errors.New("private Turn manifest failed identity/hash/budget validation")
	}
	for name, file := range v.Files {
		if !validPath(name) || len(file.SHA) != 64 || strings.Trim(file.SHA, "0123456789abcdef") != "" || file.Size < 0 || file.Size > 20<<20 || file.Perm > 0777 || (file.Mode != "100644" && file.Mode != "100755") {
			return v, errors.New("private Turn file metadata invalid")
		}
	}
	return v, nil
}

func changedFiles(a, b turnSnapshot) ([]hub.TurnFileChange, error) {
	names := map[string]bool{}
	for n := range a.Files {
		names[n] = true
	}
	for n := range b.Files {
		names[n] = true
	}
	var changes []hub.TurnFileChange
	for name := range names {
		before, after := a.Files[name], b.Files[name]
		if before == after {
			continue
		}
		changes = append(changes, hub.TurnFileChange{Path: name, BeforeSHA: before.SHA, AfterSHA: after.SHA, BeforeMode: before.Perm, AfterMode: after.Perm, BeforeSize: before.Size, AfterSize: after.Size})
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	if len(changes) > 128 {
		return nil, errors.New("Turn exceeds128 changed paths; snapshots retained for inspection, undo unavailable")
	}
	return changes, nil
}

func (s *TurnSnapshots) Difference(workspace, before, after string) ([]hub.TurnFileChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.open()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	a, err := s.read(root, before, workspace)
	if err != nil {
		return nil, err
	}
	b, err := s.read(root, after, workspace)
	if err != nil {
		return nil, err
	}
	if a.Scope != b.Scope {
		return nil, errors.New("Turn snapshot coverage changed")
	}
	return changedFiles(a, b)
}

func (s *TurnSnapshots) state(root *os.Root, snapshot turnSnapshot, name string) (fileState, bool, error) {
	f, exists := snapshot.Files[name]
	if !exists {
		return fileState{}, false, nil
	}
	file, err := root.Open(filepath.Join("blobs", f.SHA))
	if err != nil {
		return fileState{}, false, err
	}
	data, err := io.ReadAll(io.LimitReader(file, 20<<20+1))
	err = errors.Join(err, file.Close())
	if err != nil || int64(len(data)) != f.Size || sha(data) != f.SHA {
		return fileState{}, false, errors.New("private Turn original/result blob changed")
	}
	return fileState{SHA256: f.SHA, Mode: f.Mode, Perm: os.FileMode(f.Perm), Data: data}, true, nil
}

func (s *TurnSnapshots) Restore(ctx context.Context, v hub.TurnChanges, apply bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, pair := range [][2]string{{s.root, v.Workspace}, {v.Workspace, s.root}} {
		if rel, e := filepath.Rel(pair[0], pair[1]); e == nil && (rel == "." || filepath.IsLocal(rel)) {
			return errors.New("workspace and private evidence must not overlap")
		}
	}
	root, err := s.open()
	if err != nil {
		return err
	}
	defer root.Close()
	before, err := s.read(root, v.Before, v.Workspace)
	if err != nil {
		return err
	}
	after, err := s.read(root, v.After, v.Workspace)
	if err != nil {
		return err
	}
	files, err := changedFiles(before, after)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(files, v.Files) {
		return errors.New("reviewed Turn file list differs from private snapshots")
	}
	workspace, err := openWorkspace(v.Workspace)
	if err != nil {
		return err
	}
	defer workspace.Close()
	shared := fileSnapshot{}
	changes := []hub.WorktreeChange{}
	for _, f := range files {
		if err = ctx.Err(); err != nil {
			return err
		}
		current, exists, e := readLiteral(workspace, f.Path)
		if e != nil || exists != (f.AfterSHA != "") || (exists && (current.SHA256 != f.AfterSHA || uint32(current.Perm) != f.AfterMode)) {
			return errors.New("文件已在本轮之后改变，未撤销任何路径：" + f.Path)
		}
		shared[f.Path] = current
		changes = append(changes, hub.WorktreeChange{Path: f.Path, BeforeSHA256: f.AfterSHA, AfterSHA256: f.BeforeSHA, BeforeMode: after.Files[f.Path].Mode, AfterMode: before.Files[f.Path].Mode})
		for _, snap := range []turnSnapshot{before, after} {
			if _, _, err = s.state(root, snap, f.Path); err != nil {
				return err
			}
		}
	}
	if !apply {
		return nil
	}
	return applyLiteralChanges(ctx, workspace, sha([]byte(v.TurnID))[:32], changes, shared, func(side, name string) (fileState, bool, error) {
		if side == "old" {
			return s.state(root, after, name)
		}
		return s.state(root, before, name)
	}, func(_ fileState, _ bool, after fileState) os.FileMode { return after.Perm })
}

// ReadFile returns a bounded page from one reviewed snapshot, never current
// workspace bytes; binary pages are represented by the product as metadata.
func (s *TurnSnapshots) ReadFile(v hub.TurnChanges, path, side string, offset int) ([]byte, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if offset < 0 || offset > 20<<20 || (side != "before" && side != "after") {
		return nil, 0, errors.New("bounded snapshot side/offset required")
	}
	root, err := s.open()
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	id := v.Before
	if side == "after" {
		id = v.After
	}
	snapshot, err := s.read(root, id, v.Workspace)
	if err != nil {
		return nil, 0, err
	}
	state, exists, err := s.state(root, snapshot, path)
	if err != nil {
		return nil, 0, err
	}
	if !exists {
		return nil, 0, nil
	}
	start := min(offset, len(state.Data))
	end := min(start+8192, len(state.Data))
	if utf8.Valid(state.Data) {
		for end > start && end < len(state.Data) && !utf8.RuneStart(state.Data[end]) {
			end--
		}
	}
	return bytes.Clone(state.Data[start:end]), int64(len(state.Data)), nil
}

func (m *Manager) saveTurnTree(ctx context.Context, workspace, root string, snapshot turnSnapshot, session, turn, side string) error {
	owned, end, err := m.operation(ctx)
	if err != nil {
		return err
	}
	defer end()
	if side != "before" && side != "after" {
		return errors.New("fixed Turn snapshot side required")
	}
	names := make([]string, 0, len(snapshot.Files))
	for name := range snapshot.Files {
		names = append(names, name)
	}
	slices.Sort(names)
	var input strings.Builder
	for _, name := range names {
		path := filepath.Join(root, "blobs", snapshot.Files[name].SHA)
		if strings.ContainsAny(path, "\r\n\x00") {
			return errors.New("private blob path cannot be framed for Git")
		}
		input.WriteString(path)
		input.WriteByte('\n')
	}
	data, err := m.run(owned, workspace, []string{"hash-object", "-w", "--no-filters", "--stdin-paths"}, nil, []byte(input.String()), 1<<20)
	if err != nil {
		return err
	}
	oids := strings.Fields(string(data))
	if len(oids) != len(names) {
		return errors.New("Git snapshot blob receipt count mismatch")
	}
	type tree struct {
		files map[string]string
		dirs  map[string]*tree
	}
	newTree := func() *tree { return &tree{files: map[string]string{}, dirs: map[string]*tree{}} }
	top := newTree()
	for i, name := range names {
		if !validOID(oids[i]) {
			return errors.New("invalid Git snapshot blob receipt")
		}
		node := top
		parts := strings.Split(filepath.ToSlash(name), "/")
		for _, part := range parts[:len(parts)-1] {
			if node.dirs[part] == nil {
				node.dirs[part] = newTree()
			}
			node = node.dirs[part]
		}
		node.files[parts[len(parts)-1]] = snapshot.Files[name].Mode + " blob " + oids[i]
	}
	var build func(*tree) (string, error)
	build = func(node *tree) (string, error) {
		entries := map[string]string{}
		for name, value := range node.files {
			entries[name] = value
		}
		for name, child := range node.dirs {
			oid, e := build(child)
			if e != nil {
				return "", e
			}
			entries[name] = "040000 tree " + oid
		}
		keys := make([]string, 0, len(entries))
		for key := range entries {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		var in bytes.Buffer
		for _, key := range keys {
			fmt.Fprintf(&in, "%s\t%s%c", entries[key], key, 0)
		}
		out, e := m.run(owned, workspace, []string{"mktree", "-z"}, nil, in.Bytes(), 256)
		oid := strings.TrimSpace(string(out))
		if e != nil {
			return "", e
		}
		if !validOID(oid) {
			return "", errors.New("invalid Git snapshot tree receipt")
		}
		return oid, nil
	}
	oid, err := build(top)
	if err != nil {
		return err
	}
	ref := "refs/alva/turns/" + sha([]byte(session+"\x00"+turn)) + "/" + side
	// A tree ref saves dirty/untracked literal bytes without a commit, staging,
	// checkout, hooks, filters or changes to the user's branch/index.
	_, err = m.run(owned, workspace, []string{"update-ref", ref, oid}, nil, nil, 256)
	return err
}
