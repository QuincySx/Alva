// INPUT: Bounded porcelain status entries, verified Git object IDs and the repository root
// OUTPUT: Optional actual text line counts for staged and unstaged Git review rows
// POS: [L7 Hub product] Opt-in statistics through the approved Git owner, with rooted literal reads for untracked text
package worktree

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

const (
	reviewStatsTimeout = 3 * time.Second
	reviewStatsBytes   = 16 << 20
	reviewStatsArgs    = 64 << 10
)

type reviewStatPath struct {
	path, original string
}

type reviewStatEntry struct {
	oldMode, newMode, oldOID, newOID string
	change                           hub.GitChange
	file                             *hub.GitChangedFile
}

func reviewRegularMode(mode string) bool { return mode == "100644" || mode == "100755" }

func reviewBlobSize(sizes map[string]int64, mode, oid string) (int64, bool) {
	if mode == "000000" {
		return 0, true
	}
	size, ok := sizes[oid]
	return size, ok && reviewRegularMode(mode) && size <= hub.MaxGitDiffBytes
}

func (m *Manager) reviewStatRun(ctx context.Context, repo reviewRepository, args []string, input []byte, limit int) ([]byte, error) {
	env := map[string]string{"GIT_LITERAL_PATHSPECS": "1", "GIT_NO_LAZY_FETCH": "1"}
	return m.execute(ctx, repo.top, args, env, input, limit, false, runOptions{user: true, config: repo.filters, report: true})
}

// Query sizes before asking Git to diff, so an oversized blob is never selected
// for statistics just because its path fits the status list.
func (m *Manager) reviewStatSizes(ctx context.Context, repo reviewRepository, entries []reviewEntry) map[string]int64 {
	seen := make(map[string]bool)
	var input strings.Builder
	for _, entry := range entries {
		for _, side := range []struct{ mode, oid string }{{entry.mH, entry.hH}, {entry.mI, entry.hI}} {
			if !reviewRegularMode(side.mode) || seen[side.oid] {
				continue
			}
			seen[side.oid] = true
			input.WriteString(side.oid)
			input.WriteByte('\n')
		}
	}
	if input.Len() == 0 {
		return nil
	}
	data, err := m.reviewStatRun(ctx, repo, []string{"cat-file", "--batch-check"}, []byte(input.String()), 128<<10)
	if err != nil {
		return nil
	}
	sizes := make(map[string]int64, len(seen))
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[1] != "blob" || !seen[fields[0]] {
			continue
		}
		if size, err := strconv.ParseInt(fields[2], 10, 64); err == nil && size >= 0 {
			sizes[fields[0]] = size
		}
	}
	return sizes
}

func (m *Manager) reviewLineStats(ctx context.Context, repo reviewRepository, status *hub.GitReviewStatus, entries []reviewEntry) {
	if len(entries) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, reviewStatsTimeout)
	defer cancel()
	root, _ := os.OpenRoot(repo.top)
	if root != nil {
		defer root.Close()
	}
	sizes := m.reviewStatSizes(ctx, repo, entries)
	m.reviewSideStats(ctx, repo, nil, status, entries, sizes, true)
	m.reviewSideStats(ctx, repo, root, status, entries, sizes, false)
}

func (m *Manager) reviewSideStats(ctx context.Context, repo reviewRepository, root *os.Root, status *hub.GitReviewStatus, entries []reviewEntry, sizes map[string]int64, staged bool) {
	var paths []string
	targets := make(map[reviewStatPath]reviewStatEntry)
	argumentBytes, budget := 0, int64(reviewStatsBytes)
	renameFlag := "--no-renames"
	for i, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		file := &status.Files[i]
		if file.Conflicted() || file.Submodule {
			continue
		}
		change := file.Unstaged
		if staged {
			change = file.Staged
		}
		if change == hub.GitUnchanged || change == hub.GitTypeChanged {
			continue
		}
		if change == hub.GitUntracked {
			if root != nil {
				file.UnstagedStats = reviewUntrackedStats(root, file.Path, &budget)
			}
			continue
		}
		pair := reviewStatPath{path: file.Path}
		if change == hub.GitRenamed || change == hub.GitCopied {
			pair.original = file.OrigPath
		}
		meta, size, ok := reviewStatCandidate(root, entry, sizes, change, staged)
		pathBytes := len(pair.path) + len(pair.original) + 2
		if !ok || size > budget || pathBytes > reviewStatsArgs-argumentBytes {
			continue
		}
		budget -= size
		argumentBytes += pathBytes
		paths = append(paths, pair.path)
		if pair.original != "" {
			paths = append(paths, pair.original)
			if change == hub.GitCopied {
				renameFlag = "--find-copies"
			} else if renameFlag == "--no-renames" {
				renameFlag = "--find-renames"
			}
		}
		meta.file = file
		targets[pair] = meta
	}
	if len(paths) == 0 {
		return
	}
	args := []string{"diff", "--raw", "--numstat", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--diff-filter=ACDMR", renameFlag}
	if staged {
		args = append(args, "--cached")
		if validObject(status.Head) {
			args = append(args, status.Head)
		}
	}
	data, err := m.reviewStatRun(ctx, repo, append(append(args, "--"), paths...), nil, 1<<20)
	if err != nil {
		return
	}
	for pair, stats := range parseReviewNumstat(string(data), targets) {
		if staged {
			targets[pair].file.StagedStats = &stats
		} else {
			targets[pair].file.UnstagedStats = &stats
		}
	}
}

func reviewStatCandidate(root *os.Root, entry reviewEntry, sizes map[string]int64, change hub.GitChange, staged bool) (reviewStatEntry, int64, bool) {
	meta := reviewStatEntry{oldMode: entry.mI, newMode: entry.mW, oldOID: entry.hI, change: change}
	if staged {
		meta.oldMode, meta.newMode, meta.oldOID, meta.newOID = entry.mH, entry.mI, entry.hH, entry.hI
	}
	old, oldOK := reviewBlobSize(sizes, meta.oldMode, meta.oldOID)
	if staged || meta.newMode == "000000" {
		newSize, newOK := reviewBlobSize(sizes, meta.newMode, meta.newOID)
		return meta, old + newSize, oldOK && newOK
	}
	if !oldOK || root == nil || !reviewRegularMode(meta.newMode) {
		return meta, 0, false
	}
	info, err := root.Lstat(entry.file.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > hub.MaxGitDiffBytes {
		return meta, 0, false
	}
	return meta, old + info.Size(), true
}

func reviewUntrackedStats(root *os.Root, path string, budget *int64) *hub.GitLineStats {
	side, err := reviewRootedWorktreeSide(root, path, min(hub.MaxGitDiffBytes, *budget))
	if err != nil || !side.present || side.symlink || side.submodule || side.large {
		return nil
	}
	*budget -= side.size
	if binaryContent(side.data) {
		return nil
	}
	added := bytes.Count(side.data, []byte{'\n'})
	if len(side.data) > 0 && side.data[len(side.data)-1] != '\n' {
		added++
	}
	return &hub.GitLineStats{Added: added}
}

// --raw --numstat -z emits raw identity records first. Numstat uses an empty
// path field followed by two NUL-terminated paths for renames and copies.
// Matching the raw identity prevents combining stats with an unrelated index
// entry if a path, rename pair, mode or staged blob changed between reads.
func parseReviewNumstat(data string, expected map[reviewStatPath]reviewStatEntry) map[reviewStatPath]hub.GitLineStats {
	next := func() string {
		field, rest, ok := strings.Cut(data, "\x00")
		if !ok {
			data = ""
			return ""
		}
		data = rest
		return field
	}
	matched := make(map[reviewStatPath]bool, len(expected))
	for strings.HasPrefix(data, ":") {
		fields := strings.Fields(strings.TrimPrefix(next(), ":"))
		if len(fields) != 5 {
			return nil
		}
		change := gitChange(fields[4][0])
		pair := reviewStatPath{path: next()}
		if change == hub.GitRenamed || change == hub.GitCopied {
			pair.original, pair.path = pair.path, next()
		}
		if meta, ok := expected[pair]; ok && change == meta.change && fields[0] == meta.oldMode &&
			fields[1] == meta.newMode && fields[2] == meta.oldOID && (meta.newOID == "" || fields[3] == meta.newOID) {
			matched[pair] = true
		}
	}
	result := make(map[reviewStatPath]hub.GitLineStats, len(matched))
	for data != "" {
		fields := strings.SplitN(next(), "\t", 3)
		if len(fields) != 3 {
			return nil
		}
		pair := reviewStatPath{path: fields[2]}
		if pair.path == "" {
			pair.original, pair.path = next(), next()
		}
		added, addErr := strconv.Atoi(fields[0])
		removed, removeErr := strconv.Atoi(fields[1])
		if matched[pair] && addErr == nil && removeErr == nil && added >= 0 && removed >= 0 {
			result[pair] = hub.GitLineStats{Added: added, Removed: removed}
		}
	}
	return result
}
