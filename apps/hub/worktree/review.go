// INPUT: Approved Git Manager with the captured UserGit snapshot, a task workspace and explicit review requests
// OUTPUT: GitReviewStatus/StatusIncluding/StatusWithStats/Diff/Stage/Unstage/Commit on the repository containing a workspace, CurrentUserGit and Chinese summaries of Git stderr
// POS: [L7 Hub product] Desktop review reads status and diffs. Separate backend writes disable repository hooks and filter drivers.
package worktree

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/projectfiles"
)

const (
	reviewStatusBytes = 8 << 20
	reviewFilterLimit = 32
	reviewCommitLimit = 2 * time.Minute
)

func checkedUserGit(user UserGit) (UserGit, error) {
	for _, path := range []string{user.Home, user.ConfigHome} {
		if path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path) {
			return UserGit{}, errors.New("user Git home must be an absolute clean path")
		}
	}
	signing := make(map[string]string, len(user.Signing))
	for key, value := range user.Signing {
		switch key {
		case "SSH_AUTH_SOCK", "GNUPGHOME", "TMPDIR":
		default:
			return UserGit{}, errors.New("user Git signing environment accepts only SSH_AUTH_SOCK, GNUPGHOME and TMPDIR")
		}
		if strings.ContainsRune(value, 0) || len(value) > 4096 {
			return UserGit{}, errors.New("invalid user Git signing environment")
		}
		if value != "" {
			signing[key] = value
		}
	}
	user.Signing = signing
	return user, nil
}

// CurrentUserGit captures the home paths used to read the user's global Git
// configuration and the signing variables used only by backend commits.
func CurrentUserGit() UserGit {
	user := UserGit{Signing: map[string]string{}}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		user.Home = filepath.Clean(home)
	}
	if value := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(value) {
		user.ConfigHome = filepath.Clean(value)
	}
	for _, key := range []string{"SSH_AUTH_SOCK", "GNUPGHOME", "TMPDIR"} {
		if value := os.Getenv(key); value != "" && !strings.ContainsRune(value, 0) && len(value) <= 4096 {
			user.Signing[key] = value
		}
	}
	return user
}

// reviewOperation admits one review call under the owner's life. Exclusive
// calls (index and commit writes) serialize on their own gate, so a signing
// prompt never holds snapshot or adoption operations.
func (m *Manager) reviewOperation(ctx context.Context, exclusive bool, limit time.Duration) (context.Context, func(), error) {
	end, err := m.begin()
	if err != nil {
		return nil, nil, err
	}
	owned, cancel := context.WithTimeout(m.life, limit)
	stop := context.AfterFunc(ctx, cancel)
	if ctx.Err() != nil {
		cancel()
	}
	release := func() { stop(); cancel(); end() }
	if exclusive {
		select {
		case m.reviewGate <- struct{}{}:
			inner := release
			release = func() { <-m.reviewGate; inner() }
		case <-owned.Done():
			release()
			return nil, nil, owned.Err()
		}
	}
	if err = m.checkRoot(); err != nil {
		release()
		return nil, nil, err
	}
	return owned, release, nil
}

type reviewRepository struct {
	top, workspace, operation string
	filters                   []string
}

func (m *Manager) reviewRun(ctx context.Context, repo reviewRepository, args []string, input []byte, maximum int, difference bool) ([]byte, error) {
	return m.execute(ctx, repo.top, args, map[string]string{"GIT_LITERAL_PATHSPECS": "1"}, input, maximum, difference, runOptions{user: true, config: repo.filters, report: true})
}

// reviewRepository resolves the work tree containing workspace, the operation
// in progress and the -c overrides that disable every configured filter driver.
func (m *Manager) reviewRepository(ctx context.Context, workspace string) (reviewRepository, error) {
	directory, err := canonicalDirectory(workspace)
	if err != nil {
		return reviewRepository{}, errors.New("任务工作区不存在或无法访问")
	}
	data, err := m.execute(ctx, directory, []string{"rev-parse", "--show-toplevel", "--absolute-git-dir"}, nil, nil, 16<<10, false, runOptions{user: true, report: true})
	if err != nil {
		var failure *commandFailure
		if errors.As(err, &failure) && strings.Contains(strings.ToLower(failure.stderr), "not a git repository") {
			return reviewRepository{}, hub.ErrGitReviewNotRepository
		}
		return reviewRepository{}, reviewError("读取 Git 仓库失败", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 2 {
		return reviewRepository{}, errors.New("读取 Git 仓库失败：Git 返回的仓库位置无效")
	}
	top, err := canonicalDirectory(lines[0])
	if err != nil {
		return reviewRepository{}, errors.New("读取 Git 仓库失败：仓库目录无法访问")
	}
	gitDir, err := canonicalDirectory(lines[1])
	if err != nil {
		return reviewRepository{}, errors.New("读取 Git 仓库失败：Git 目录无法访问")
	}
	repo := reviewRepository{top: top, workspace: directory, operation: reviewOperationInProgress(gitDir)}
	if repo.filters, err = m.reviewFilters(ctx, top); err != nil {
		return reviewRepository{}, err
	}
	return repo, nil
}

func reviewOperationInProgress(gitDir string) string {
	for _, probe := range []struct{ name, operation string }{
		{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"},
	} {
		if _, err := os.Lstat(filepath.Join(gitDir, probe.name)); err == nil {
			return probe.operation
		}
	}
	return ""
}

func operationRefusal(operation string) error {
	names := map[string]string{"merge": "合并", "rebase": "变基", "cherry-pick": "拣选（cherry-pick）", "revert": "还原（revert）"}
	return fmt.Errorf("仓库正在进行%s，请在终端完成或中止后再在 Alva 中暂存或提交", names[operation])
}

// reviewFilters lists every filter driver the user's and repository's
// configuration defines and returns -c pairs that empty its commands. Git then
// hashes literal bytes: clean/smudge/process programs (Git LFS included) never
// start, matching the rule that Alva does not execute repository filters.
func (m *Manager) reviewFilters(ctx context.Context, top string) ([]string, error) {
	data, err := m.execute(ctx, top, []string{"config", "--name-only", "-z", "--get-regexp", `^filter\.`}, nil, nil, 64<<10, true, runOptions{user: true, report: true})
	if err != nil {
		return nil, reviewError("读取过滤器配置失败", err)
	}
	seen := map[string]bool{}
	var config []string
	for _, field := range bytes.FieldsFunc(data, func(r rune) bool { return r == 0 || r == '\n' }) {
		key := strings.TrimPrefix(string(field), "filter.")
		dot := strings.LastIndexByte(key, '.')
		if dot <= 0 || !strings.HasPrefix(string(field), "filter.") {
			continue
		}
		name := key[:dot]
		if seen[name] {
			continue
		}
		if len(name) > 256 || !utf8.ValidString(name) || strings.ContainsAny(name, "=\x00\r\n\t") {
			return nil, errors.New("仓库配置了无法安全停用的过滤器，请在终端中操作")
		}
		seen[name] = true
		if len(seen) > reviewFilterLimit {
			return nil, errors.New("仓库配置的过滤器过多，请在终端中操作")
		}
		for _, setting := range []string{".clean=", ".smudge=", ".process=", ".required=false"} {
			config = append(config, "-c", "filter."+name+setting)
		}
	}
	return config, nil
}

type reviewEntry struct {
	file               hub.GitChangedFile
	kind, x            byte
	mH, mI, mW, hH, hI string
}

type reviewHeader struct {
	head, branch, upstream string
	detached               bool
	ahead, behind          int
}

func gitChange(c byte) hub.GitChange {
	switch c {
	case 'M':
		return hub.GitModified
	case 'T':
		return hub.GitTypeChanged
	case 'A':
		return hub.GitAdded
	case 'D':
		return hub.GitDeleted
	case 'R':
		return hub.GitRenamed
	case 'C':
		return hub.GitCopied
	}
	return hub.GitUnchanged
}

func validMode(mode string) bool {
	return len(mode) == 6 && strings.Trim(mode, "01234567") == ""
}

func validObject(oid string) bool {
	return (len(oid) == 40 || len(oid) == 64) && strings.Trim(oid, "0123456789abcdef") == ""
}

// parseReviewStatus reads `git status --porcelain=v2 -z --branch`.
func parseReviewStatus(data []byte) (reviewHeader, []reviewEntry, error) {
	var header reviewHeader
	var entries []reviewEntry
	corrupt := errors.New("读取 Git 状态失败：无法解析 Git 输出")
	fields := strings.Split(string(data), "\x00")
	for i := 0; i < len(fields); i++ {
		line := fields[i]
		if line == "" {
			continue
		}
		switch line[0] {
		case '#':
			key, value, _ := strings.Cut(strings.TrimPrefix(line, "# "), " ")
			switch key {
			case "branch.oid":
				if value != "(initial)" {
					header.head = value
				}
			case "branch.head":
				if value == "(detached)" {
					header.detached = true
				} else {
					header.branch = value
				}
			case "branch.upstream":
				header.upstream = value
			case "branch.ab":
				var ahead, behind string
				if _, err := fmt.Sscan(value, &ahead, &behind); err != nil {
					return header, nil, corrupt
				}
				a, errA := strconv.Atoi(strings.TrimPrefix(ahead, "+"))
				b, errB := strconv.Atoi(strings.TrimPrefix(behind, "-"))
				if errA != nil || errB != nil || a < 0 || b < 0 {
					return header, nil, corrupt
				}
				header.ahead, header.behind = a, b
			}
		case '1', '2', 'u':
			parts := map[byte]int{'1': 9, '2': 10, 'u': 11}[line[0]]
			split := strings.SplitN(line, " ", parts)
			if len(split) != parts || len(split[1]) != 2 {
				return header, nil, corrupt
			}
			entry := reviewEntry{kind: line[0], x: split[1][0], file: hub.GitChangedFile{Path: split[parts-1], Submodule: strings.HasPrefix(split[2], "S")}}
			switch line[0] {
			case 'u':
				entry.file.Staged, entry.file.Unstaged = hub.GitConflicted, hub.GitConflicted
			default:
				entry.mH, entry.mI, entry.mW, entry.hH, entry.hI = split[3], split[4], split[5], split[6], split[7]
				if !validMode(entry.mH) || !validMode(entry.mI) || !validMode(entry.mW) || !validObject(entry.hH) || !validObject(entry.hI) {
					return header, nil, corrupt
				}
				entry.file.Staged, entry.file.Unstaged = gitChange(split[1][0]), gitChange(split[1][1])
				if line[0] == '2' {
					i++
					if i >= len(fields) || fields[i] == "" {
						return header, nil, corrupt
					}
					entry.file.OrigPath = fields[i]
					if !hub.ValidGitReviewPath(entry.file.OrigPath) {
						return header, nil, errors.New("读取 Git 状态失败：包含无法处理的路径")
					}
				}
			}
			entries = append(entries, entry)
		case '?':
			entries = append(entries, reviewEntry{kind: '?', file: hub.GitChangedFile{Path: strings.TrimPrefix(line, "? "), Unstaged: hub.GitUntracked}})
		case '!':
			continue
		default:
			return header, nil, corrupt
		}
		if line[0] != '#' && !hub.ValidGitReviewPath(entries[len(entries)-1].file.Path) {
			return header, nil, errors.New("读取 Git 状态失败：包含无法处理的路径")
		}
	}
	return header, entries, nil
}

func reviewFingerprint(header reviewHeader, entries []reviewEntry) string {
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00", header.head, header.branch)
	for _, entry := range entries {
		if entry.file.Staged == hub.GitUnchanged {
			continue
		}
		fmt.Fprintf(digest, "%c%c\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\n", entry.kind, entry.x, entry.file.Path, entry.file.OrigPath, entry.mH, entry.mI, entry.hH, entry.hI)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func (m *Manager) reviewStatus(ctx context.Context, repo reviewRepository) (hub.GitReviewStatus, []reviewEntry, error) {
	data, err := m.reviewRun(ctx, repo, []string{"status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all", "--ignore-submodules=dirty"}, nil, reviewStatusBytes, false)
	if err != nil {
		return hub.GitReviewStatus{}, nil, reviewError("读取 Git 状态失败", err)
	}
	header, entries, err := parseReviewStatus(data)
	if err != nil {
		return hub.GitReviewStatus{}, nil, err
	}
	status := hub.GitReviewStatus{
		Toplevel: repo.top, Branch: header.branch, Detached: header.detached, Head: header.head, Upstream: header.upstream,
		Ahead: header.ahead, Behind: header.behind, Operation: repo.operation, Total: len(entries), Fingerprint: reviewFingerprint(header, entries),
	}
	for _, entry := range entries {
		switch {
		case entry.kind == 'u':
			status.Conflicted++
		case entry.kind == '?':
			status.Untracked++
		default:
			if entry.file.Staged != hub.GitUnchanged {
				status.Staged++
			}
			if entry.file.Unstaged != hub.GitUnchanged {
				status.Unstaged++
			}
		}
		if len(status.Files) < hub.MaxGitReviewFiles {
			status.Files = append(status.Files, entry.file)
		}
	}
	return status, entries, nil
}

// GitReviewStatus reads the bounded status of the repository containing workspace.
func (m *Manager) GitReviewStatus(ctx context.Context, workspace string) (hub.GitReviewStatus, error) {
	return m.gitReviewStatus(ctx, workspace, "", false)
}

// GitReviewStatusWithStats adds bounded line counts for the listed changes.
func (m *Manager) GitReviewStatusWithStats(ctx context.Context, workspace string) (hub.GitReviewStatus, error) {
	return m.gitReviewStatus(ctx, workspace, "", true)
}

// GitReviewStatusIncluding reserves space in the bounded status for the
// selected workspace-relative path, including a rename from that path.
func (m *Manager) GitReviewStatusIncluding(ctx context.Context, workspace, path string) (hub.GitReviewStatus, error) {
	if !hub.ValidGitReviewPath(path) || path == "." {
		return hub.GitReviewStatus{}, errors.New("文件路径无效")
	}
	return m.gitReviewStatus(ctx, workspace, path, false)
}

func (m *Manager) gitReviewStatus(ctx context.Context, workspace, selected string, withStats bool) (hub.GitReviewStatus, error) {
	owned, end, err := m.reviewOperation(ctx, false, time.Minute)
	if err != nil {
		return hub.GitReviewStatus{}, reviewError("读取 Git 状态失败", err)
	}
	defer end()
	repo, err := m.reviewRepository(owned, workspace)
	if err != nil {
		return hub.GitReviewStatus{}, err
	}
	status, entries, err := m.reviewStatus(owned, repo)
	if err != nil {
		return status, err
	}
	if withStats {
		m.reviewLineStats(owned, repo, &status, entries[:len(status.Files)])
		return status, owned.Err()
	}
	if selected == "" || status.Hidden() == 0 {
		return status, nil
	}
	relative, err := filepath.Rel(repo.top, filepath.Join(repo.workspace, filepath.FromSlash(selected)))
	if err != nil || !filepath.IsLocal(relative) {
		return hub.GitReviewStatus{}, errors.New("文件路径不在 Git 仓库内")
	}
	includeReviewPath(&status, entries, filepath.ToSlash(relative))
	return status, nil
}

func includeReviewPath(status *hub.GitReviewStatus, entries []reviewEntry, selected string) {
	matches := func(file hub.GitChangedFile) bool {
		return file.Path == selected || file.Staged == hub.GitRenamed && file.OrigPath == selected
	}
	for _, entry := range entries[len(status.Files):] {
		if !matches(entry.file) {
			continue
		}
		for i := len(status.Files) - 1; i >= 0; i-- {
			if !matches(status.Files[i]) {
				status.Files[i] = entry.file
				break
			}
		}
	}
}

type reviewSide struct {
	present, symlink, submodule, large bool
	size                               int64
	data                               []byte
}

// reviewObject reads one blob by its tree or index entry, only when it is small.
func (m *Manager) reviewObject(ctx context.Context, repo reviewRepository, mode, oid string, size int64, limit int) (reviewSide, error) {
	side := reviewSide{present: true, size: size, symlink: mode == "120000"}
	if mode == "160000" {
		side.submodule = true
		side.data = []byte("Subproject commit " + oid + "\n")
		side.size = int64(len(side.data))
		return side, nil
	}
	if size < 0 {
		data, err := m.reviewRun(ctx, repo, []string{"cat-file", "-s", oid}, nil, 64, false)
		if err != nil {
			return side, reviewError("读取文件内容失败", err)
		}
		if side.size, err = strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err != nil || side.size < 0 {
			return side, errors.New("读取文件内容失败：Git 返回的大小无效")
		}
	}
	if side.size > int64(limit) {
		side.large = true
		return side, nil
	}
	if side.size == 0 {
		return side, nil
	}
	data, err := m.reviewRun(ctx, repo, []string{"cat-file", "blob", oid}, nil, limit, false)
	if err != nil {
		return side, reviewError("读取文件内容失败", err)
	}
	side.data = data
	return side, nil
}

func (m *Manager) reviewHeadSide(ctx context.Context, repo reviewRepository, path string, limit int) (reviewSide, error) {
	data, err := m.reviewRun(ctx, repo, []string{"ls-tree", "-l", "-z", "--full-tree", "HEAD", "--", path}, nil, 64<<10, false)
	if err != nil {
		var failure *commandFailure
		if errors.As(err, &failure) && strings.Contains(strings.ToLower(failure.stderr), "not a valid object name") {
			return reviewSide{}, nil // no commit yet
		}
		return reviewSide{}, reviewError("读取已提交版本失败", err)
	}
	for _, record := range strings.Split(string(data), "\x00") {
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || name != path || len(fields) != 4 || !validMode(fields[0]) || !validObject(fields[2]) {
			continue
		}
		if fields[1] == "tree" {
			return reviewSide{}, nil
		}
		size := int64(-1)
		if fields[1] == "blob" {
			if size, err = strconv.ParseInt(fields[3], 10, 64); err != nil {
				return reviewSide{}, errors.New("读取已提交版本失败：Git 返回的大小无效")
			}
		}
		return m.reviewObject(ctx, repo, fields[0], fields[2], size, limit)
	}
	return reviewSide{}, nil
}

func (m *Manager) reviewIndexSide(ctx context.Context, repo reviewRepository, path string, limit int) (reviewSide, error) {
	data, err := m.reviewRun(ctx, repo, []string{"ls-files", "-s", "-z", "--", path}, nil, 64<<10, false)
	if err != nil {
		return reviewSide{}, reviewError("读取暂存版本失败", err)
	}
	for _, record := range strings.Split(string(data), "\x00") {
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || name != path || len(fields) != 3 || fields[2] != "0" || !validMode(fields[0]) || !validObject(fields[1]) {
			continue
		}
		return m.reviewObject(ctx, repo, fields[0], fields[1], -1, limit)
	}
	return reviewSide{}, nil
}

// reviewWorktreeSide reads the literal work tree bytes through a root handle:
// no filter, EOL conversion or textconv applies, and no path escapes the tree.
func reviewWorktreeSide(top, path string, limit int) (reviewSide, error) {
	root, err := os.OpenRoot(top)
	if err != nil {
		return reviewSide{}, errors.New("读取工作区文件失败：仓库目录无法访问")
	}
	defer root.Close()
	return reviewRootedWorktreeSide(root, path, int64(limit))
}

func reviewRootedWorktreeSide(root *os.Root, path string, limit int64) (reviewSide, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return reviewSide{}, nil
	}
	if err != nil {
		return reviewSide{}, errors.New("读取工作区文件失败：" + path)
	}
	side := reviewSide{present: true, size: info.Size()}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := root.Readlink(path)
		if err != nil {
			return reviewSide{}, errors.New("读取工作区文件失败：" + path)
		}
		side.symlink, side.data, side.size = true, []byte(target), int64(len(target))
		return side, nil
	case info.IsDir():
		side.submodule, side.size = true, 0
		return side, nil
	case !info.Mode().IsRegular():
		return reviewSide{}, errors.New("读取工作区文件失败：不是普通文件")
	}
	if side.size > limit {
		side.large = true
		return side, nil
	}
	// A concurrent replacement by a FIFO must not block opening the file.
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return reviewSide{}, errors.New("读取工作区文件失败：" + path)
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return reviewSide{}, errors.New("读取工作区文件失败：" + path)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return reviewSide{}, errors.New("读取工作区文件失败：" + path)
	}
	if int64(len(data)) > limit {
		side.large, side.size = true, int64(len(data))
		return side, nil
	}
	after, err := root.Lstat(path)
	if err != nil || !os.SameFile(opened, after) || !after.ModTime().Equal(opened.ModTime()) || after.Size() != int64(len(data)) {
		return reviewSide{}, errors.New("读取工作区文件失败：" + path)
	}
	side.data, side.size = data, int64(len(data))
	return side, nil
}

func binaryContent(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 || !utf8.Valid(data)
}

// GitReviewDiff returns both bounded sides of one listed file for the shared diff view.
func (m *Manager) GitReviewDiff(ctx context.Context, workspace string, request hub.GitDiffRequest) (hub.GitFileDiff, error) {
	if !hub.ValidGitReviewPath(request.Path) || request.OrigPath != "" && !hub.ValidGitReviewPath(request.OrigPath) || request.Side != hub.GitDiffStaged && request.Side != hub.GitDiffUnstaged {
		return hub.GitFileDiff{}, errors.New("文件路径无效")
	}
	owned, end, err := m.reviewOperation(ctx, false, time.Minute)
	if err != nil {
		return hub.GitFileDiff{}, reviewError("读取改动失败", err)
	}
	defer end()
	repo, err := m.reviewRepository(owned, workspace)
	if err != nil {
		return hub.GitFileDiff{}, err
	}
	limit := hub.MaxGitDiffBytes
	if projectfiles.IsPreviewImage(request.Path, "") || projectfiles.IsPreviewImage(request.OrigPath, "") {
		limit = hub.MaxGitImageDiffBytes
	}
	var old, current reviewSide
	if request.Side == hub.GitDiffStaged {
		source := request.Path
		if request.OrigPath != "" {
			source = request.OrigPath
		}
		if old, err = m.reviewHeadSide(owned, repo, source, limit); err == nil {
			current, err = m.reviewIndexSide(owned, repo, request.Path, limit)
		}
	} else {
		if old, err = m.reviewIndexSide(owned, repo, request.Path, limit); err == nil {
			current, err = reviewWorktreeSide(repo.top, request.Path, limit)
		}
	}
	if err != nil {
		return hub.GitFileDiff{}, err
	}
	diff := hub.GitFileDiff{Path: request.Path, OrigPath: request.OrigPath, Side: request.Side, OldSize: old.size, NewSize: current.size,
		Symlink: old.symlink || current.symlink, Submodule: old.submodule || current.submodule}
	switch {
	case old.large || current.large:
		diff.TooLarge = true
	case !diff.Symlink && !diff.Submodule && (old.present || current.present) && reviewRasterSide(old) && reviewRasterSide(current):
		diff.Binary = true
		diff.Images = &hub.GitImageVersions{Before: old.data, After: current.data}
	case old.size > hub.MaxGitDiffBytes || current.size > hub.MaxGitDiffBytes:
		diff.TooLarge = true
	case binaryContent(old.data) || binaryContent(current.data):
		diff.Binary = true
	default:
		diff.Old, diff.New = string(old.data), string(current.data)
	}
	return diff, nil
}

func reviewRasterSide(side reviewSide) bool {
	return !side.present || len(side.data) > 0 && projectfiles.IsPreviewImage("", projectfiles.DetectFileMediaType(side.data))
}

func nulPaths(paths []string) []byte {
	var buffer bytes.Buffer
	for _, path := range paths {
		buffer.WriteString(path)
		buffer.WriteByte(0)
	}
	return buffer.Bytes()
}

func describePaths(paths []string) string {
	shown := make([]string, 0, 3)
	for _, path := range paths[:min(len(paths), 3)] {
		shown = append(shown, "「"+path+"」")
	}
	text := strings.Join(shown, "、")
	if len(paths) > 3 {
		text += fmt.Sprintf(" 等 %d 个文件", len(paths))
	}
	return text
}

// reviewFiltered names the paths whose filter attribute is set. Staging them
// without their driver would store the wrong bytes (for example a large file
// instead of its Git LFS pointer), so Alva refuses instead of guessing.
func (m *Manager) reviewFiltered(ctx context.Context, repo reviewRepository, paths []string) ([]string, error) {
	data, err := m.reviewRun(ctx, repo, []string{"check-attr", "-z", "--stdin", "filter"}, nulPaths(paths), 4<<20, false)
	if err != nil {
		return nil, reviewError("读取文件属性失败", err)
	}
	fields := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
	if len(data) == 0 {
		fields = nil
	}
	if len(fields)%3 != 0 {
		return nil, errors.New("读取文件属性失败：无法解析 Git 输出")
	}
	var filtered []string
	for i := 0; i+2 < len(fields); i += 3 {
		if value := fields[i+2]; value != "unspecified" && value != "unset" {
			filtered = append(filtered, fields[i])
		}
	}
	return filtered, nil
}

func (m *Manager) reviewMutation(ctx context.Context, workspace string) (context.Context, func(), reviewRepository, []reviewEntry, hub.GitReviewStatus, error) {
	owned, end, err := m.reviewOperation(ctx, true, time.Minute)
	if err != nil {
		return nil, nil, reviewRepository{}, nil, hub.GitReviewStatus{}, err
	}
	repo, err := m.reviewRepository(owned, workspace)
	if err == nil && repo.operation != "" {
		err = operationRefusal(repo.operation)
	}
	var status hub.GitReviewStatus
	var entries []reviewEntry
	if err == nil {
		status, entries, err = m.reviewStatus(owned, repo)
	}
	if err != nil {
		end()
		return nil, nil, reviewRepository{}, nil, hub.GitReviewStatus{}, err
	}
	return owned, end, repo, entries, status, nil
}

// GitReviewStage stages explicit paths, or every unstaged and untracked entry.
func (m *Manager) GitReviewStage(ctx context.Context, workspace string, paths []string, all bool) error {
	if all && len(paths) != 0 {
		return errors.New("全部暂存不接受文件列表")
	}
	if !all {
		if err := hub.ValidateGitReviewPaths(paths); err != nil {
			return err
		}
	}
	owned, end, repo, entries, _, err := m.reviewMutation(ctx, workspace)
	if err != nil {
		return reviewError("暂存失败", err)
	}
	defer end()
	byPath := make(map[string]reviewEntry, len(entries))
	var targets []string
	for _, entry := range entries {
		byPath[entry.file.Path] = entry
		if all && entry.kind != 'u' && entry.file.Unstaged != hub.GitUnchanged {
			targets = append(targets, entry.file.Path)
		}
	}
	if all {
		if len(targets) == 0 {
			return errors.New("暂存失败：没有需要暂存的改动")
		}
		if len(targets) > hub.MaxGitReviewPaths {
			return fmt.Errorf("暂存失败：改动的文件超过 %d 个，请在终端中暂存", hub.MaxGitReviewPaths)
		}
	} else {
		for _, path := range paths {
			entry, ok := byPath[path]
			switch {
			case ok && entry.kind == 'u':
				return fmt.Errorf("暂存失败：「%s」有未解决的冲突，请在编辑器或终端中解决", path)
			case !ok || entry.file.Unstaged == hub.GitUnchanged:
				return fmt.Errorf("暂存失败：「%s」没有未暂存的改动，请刷新后重试", path)
			}
		}
		targets = paths
	}
	filtered, err := m.reviewFiltered(owned, repo, targets)
	if err != nil {
		return err
	}
	if len(filtered) > 0 {
		return fmt.Errorf("暂存失败：%s 使用了仓库过滤器（如 Git LFS）。Alva 不运行过滤器，请在终端中暂存这些文件", describePaths(filtered))
	}
	if _, err = m.reviewRun(owned, repo, []string{"add", "--pathspec-from-file=-", "--pathspec-file-nul"}, nulPaths(targets), 64<<10, false); err != nil {
		return reviewError("暂存失败", err)
	}
	return nil
}

// GitReviewUnstage puts the HEAD entries back into the index for explicit
// paths (removing paths HEAD does not have). The work tree is never touched.
func (m *Manager) GitReviewUnstage(ctx context.Context, workspace string, paths []string) error {
	if err := hub.ValidateGitReviewPaths(paths); err != nil {
		return err
	}
	owned, end, repo, entries, _, err := m.reviewMutation(ctx, workspace)
	if err != nil {
		return reviewError("取消暂存失败", err)
	}
	defer end()
	byPath := make(map[string]reviewEntry, len(entries))
	for _, entry := range entries {
		byPath[entry.file.Path] = entry
	}
	var input bytes.Buffer
	for _, path := range paths {
		entry, ok := byPath[path]
		switch {
		case ok && entry.kind == 'u':
			return fmt.Errorf("取消暂存失败：「%s」有未解决的冲突，请在编辑器或终端中解决", path)
		case !ok || entry.file.Staged == hub.GitUnchanged:
			return fmt.Errorf("取消暂存失败：「%s」没有已暂存的改动，请刷新后重试", path)
		}
		null := strings.Repeat("0", len(entry.hH))
		switch {
		case entry.kind == '2' && entry.x == 'R':
			fmt.Fprintf(&input, "%s %s\t%s\x00", entry.mH, entry.hH, entry.file.OrigPath)
			fmt.Fprintf(&input, "0 %s\t%s\x00", null, entry.file.Path)
		case entry.kind == '2' || entry.mH == "000000":
			fmt.Fprintf(&input, "0 %s\t%s\x00", null, entry.file.Path)
		default:
			fmt.Fprintf(&input, "%s %s\t%s\x00", entry.mH, entry.hH, entry.file.Path)
		}
	}
	if _, err = m.reviewRun(owned, repo, []string{"update-index", "-z", "--index-info"}, input.Bytes(), 64<<10, false); err != nil {
		return reviewError("取消暂存失败", err)
	}
	return nil
}

// GitReviewCommit runs `git commit` with the user's own identity and signing
// configuration when HEAD and the staged set still match what the user saw.
// Repository hooks do not run (core.hooksPath is an empty private directory).
func (m *Manager) GitReviewCommit(ctx context.Context, workspace, message, fingerprint string) (hub.GitCommitReceipt, error) {
	message, err := hub.GitCommitMessage(message)
	if err != nil {
		return hub.GitCommitReceipt{}, err
	}
	if !hub.ValidGitReviewFingerprint(fingerprint) {
		return hub.GitCommitReceipt{}, errors.New("提交失败：请先刷新 Git 状态")
	}
	owned, end, err := m.reviewOperation(ctx, true, reviewCommitLimit+time.Minute)
	if err != nil {
		return hub.GitCommitReceipt{}, reviewError("提交失败", err)
	}
	defer end()
	repo, err := m.reviewRepository(owned, workspace)
	if err != nil {
		return hub.GitCommitReceipt{}, err
	}
	if repo.operation != "" {
		return hub.GitCommitReceipt{}, operationRefusal(repo.operation)
	}
	status, _, err := m.reviewStatus(owned, repo)
	switch {
	case err != nil:
		return hub.GitCommitReceipt{}, err
	case status.Conflicted > 0:
		return hub.GitCommitReceipt{}, errors.New("提交失败：仓库有未解决的冲突")
	case status.Staged == 0:
		return hub.GitCommitReceipt{}, errors.New("提交失败：没有已暂存的改动")
	case status.Fingerprint != fingerprint:
		return hub.GitCommitReceipt{}, errors.New("提交失败：暂存内容或当前提交已经变化，请刷新后确认再提交")
	}
	_, err = m.execute(owned, repo.top, []string{"commit", "--file=-"}, map[string]string{"GIT_LITERAL_PATHSPECS": "1", "GIT_EDITOR": ":"}, []byte(message+"\n"), 64<<10, false,
		runOptions{user: true, signing: true, timeout: reviewCommitLimit, config: repo.filters, report: true})
	switch {
	case err != nil && errors.Is(err, context.Canceled):
		return hub.GitCommitReceipt{}, errors.New("提交已取消。若签名已经完成，提交可能已经写入，请刷新查看")
	case err != nil && errors.Is(err, context.DeadlineExceeded):
		return hub.GitCommitReceipt{}, errors.New("提交超时（签名两分钟内未完成）。提交可能已经写入，请刷新查看")
	case err != nil:
		return hub.GitCommitReceipt{}, reviewError("提交失败", err)
	}
	// The commit happened; reading its identity must not be lost to a late cancel.
	facts, cancel := context.WithTimeout(m.life, 30*time.Second)
	defer cancel()
	receipt := hub.GitCommitReceipt{Branch: status.Branch, Subject: hub.GitCommitSubject(message)}
	if head, err := m.reviewRun(facts, repo, []string{"rev-parse", "--verify", "HEAD^{commit}"}, nil, 256, false); err == nil && validObject(strings.TrimSpace(string(head))) {
		receipt.Commit = strings.TrimSpace(string(head))
	}
	return receipt, nil
}

var credentialURL = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/@\s]+@`)

// summarizeStderr keeps at most three meaningful lines (no hints), redacts
// credentials embedded in URLs and bounds the text.
func summarizeStderr(data []byte) string {
	text := strings.ToValidUTF8(string(data), "")
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "hint:") {
			continue
		}
		kept = append(kept, credentialURL.ReplaceAllString(line, "${1}***@"))
		if len(kept) == 3 {
			break
		}
	}
	result := strings.Join(kept, " ")
	if runes := []rune(result); len(runes) > 240 {
		result = string(runes[:240]) + "…"
	}
	return result
}

// explainStderr leads with a Chinese reason for failures users can act on,
// keeping Git's own summarized words after it.
func explainStderr(text string) string {
	lower := strings.ToLower(text)
	reason := ""
	switch {
	case strings.Contains(lower, "index.lock"):
		reason = "Git 索引正被其他程序使用（index.lock），请稍后重试"
	case strings.Contains(lower, "please tell me who you are"), strings.Contains(lower, "author identity unknown"), strings.Contains(lower, "empty ident"), strings.Contains(lower, "unable to auto-detect email"):
		reason = "Git 还没有设置提交身份，请先在终端设置 user.name 和 user.email"
	case strings.Contains(lower, "gpg failed"), strings.Contains(lower, "failed to sign"), strings.Contains(lower, "signing failed"), strings.Contains(lower, "cannot run gpg"), strings.Contains(lower, "ssh-keygen"), strings.Contains(lower, "error: couldn't sign"):
		reason = "提交签名失败"
	case strings.Contains(lower, "dubious ownership"):
		reason = "Git 拒绝访问这个仓库（目录所有者不同，需要在终端设置 safe.directory）"
	case strings.Contains(lower, "nothing to commit"), strings.Contains(lower, "no changes added to commit"):
		reason = "没有已暂存的改动"
	}
	switch {
	case text == "" && reason == "":
		return "Git 命令失败"
	case text == "":
		return reason
	case reason == "":
		return "Git 报告：" + text
	}
	return reason + "（Git：" + text + "）"
}

func reviewError(action string, err error) error {
	var failure *commandFailure
	switch {
	case err == nil:
		return nil
	case errors.Is(err, hub.ErrGitReviewNotRepository):
		return err
	case errors.Is(err, context.Canceled):
		return errors.New(action + "：已取消")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New(action + "：超时")
	case errors.Is(err, errOutputBudget):
		return errors.New(action + "：输出超过上限，改动的文件可能过多，请在终端查看")
	case errors.As(err, &failure):
		return errors.New(action + "：" + explainStderr(failure.stderr))
	case strings.HasPrefix(err.Error(), action):
		return err
	}
	return errors.New(action + "：" + err.Error())
}

var _ hub.GitReviewSource = (*Manager)(nil)
