// Package ailoom manages project-scoped Markdown knowledge bases using Go's
// standard library only. It supports both repo-local `.ailoom/notes/*.md`
// notes and the real AILoom `wiki/*.md` + `.ailoom/wiki.json` layout without
// modifying external repositories or reading outside the explicit root.
package ailoom

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	MaxFiles      = 1024
	MaxFileBytes  = 512 << 10
	MaxSearchHits = 100
	MaxScanDepth  = 2

	defaultNotePath  = ".ailoom/notes/overview.md"
	pinsRelativePath = ".ailoom/pins.json"
)

var (
	ErrInvalidPath = errors.New("ailoom: invalid note path")
	ErrNotFound    = errors.New("ailoom: note not found")
	ErrEmptyRoot   = errors.New("ailoom: explicit root directory required")
)

type Layout string

const (
	LayoutNone   Layout = ""
	LayoutNotes  Layout = "notes"
	LayoutWiki   Layout = "wiki"
	LayoutHybrid Layout = "hybrid"
)

type NoteSummary struct {
	Path        string `json:"path"`
	Title       string `json:"title"`
	Layout      string `json:"layout"`
	Bytes       int64  `json:"bytes"`
	ModTimeUnix int64  `json:"mod_time_unix"`
	Pinned      bool   `json:"pinned"`
}

type Note struct {
	NoteSummary
	Content   string `json:"content"`
	SHA256    string `json:"sha256"`
	Truncated bool   `json:"truncated,omitempty"`
}

type SearchHit struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Line    int    `json:"line"`
	Snippet string `json:"snippet"`
	Pinned  bool   `json:"pinned"`
}

func resolveRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", ErrEmptyRoot
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("ailoom: root is not a directory")
	}
	return abs, nil
}

func isRegularDir(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

func isRegularFile(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0
}

func hasWikiMeta(abs string) bool {
	if isRegularDir(filepath.Join(abs, "wiki")) {
		return true
	}
	return isRegularFile(filepath.Join(abs, ".ailoom", "wiki.json")) ||
		isRegularFile(filepath.Join(abs, ".ailoom", "ailoom.toml"))
}

// DetectLayout reports which AILoom directory layout exists under root.
func DetectLayout(root string) Layout {
	abs, err := resolveRoot(root)
	if err != nil {
		return LayoutNone
	}
	hasNotes := isRegularDir(filepath.Join(abs, ".ailoom", "notes"))
	hasWiki := hasWikiMeta(abs)
	switch {
	case hasNotes && hasWiki:
		return LayoutHybrid
	case hasWiki:
		return LayoutWiki
	case hasNotes:
		return LayoutNotes
	default:
		return LayoutNone
	}
}

func cleanRelPath(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) || strings.ContainsRune(rel, '\\') {
		return "", ErrInvalidPath
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) {
		return "", ErrInvalidPath
	}
	cleaned := path.Clean(strings.TrimSpace(rel))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", ErrInvalidPath
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".md") {
		return "", ErrInvalidPath
	}
	if cleaned == "README.md" || strings.HasPrefix(cleaned, "wiki/") || strings.HasPrefix(cleaned, ".ailoom/notes/") {
		return cleaned, nil
	}
	return "", ErrInvalidPath
}

func noteLayout(rel string) string {
	switch {
	case rel == "README.md":
		return "index"
	case strings.HasPrefix(rel, "wiki/"):
		return "wiki"
	default:
		return "notes"
	}
}

func extractTitle(rel, content string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			title := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if title != "" {
				return title
			}
		}
		if trimmed != "" {
			break
		}
	}
	base := path.Base(rel)
	return strings.TrimSuffix(base, path.Ext(base))
}

func loadPins(abs string) map[string]bool {
	pins := map[string]bool{}
	p := filepath.Join(abs, filepath.FromSlash(pinsRelativePath))
	if !isRegularFile(p) {
		return pins
	}
	f, err := os.Open(p)
	if err != nil {
		return pins
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return pins
	}
	var list []string
	if json.Unmarshal(data, &list) != nil {
		return pins
	}
	for _, item := range list {
		if cleaned, err := cleanRelPath(item); err == nil {
			pins[cleaned] = true
		}
	}
	return pins
}

func savePins(abs string, pins map[string]bool) error {
	list := make([]string, 0, len(pins))
	for k, v := range pins {
		if v {
			list = append(list, k)
		}
	}
	sort.Strings(list)
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(filepath.Join(abs, filepath.FromSlash(pinsRelativePath)), data)
}

func writeFileAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ailoom-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func collectMarkdownPaths(abs string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	add := func(rel string) {
		if len(out) >= MaxFiles || seen[rel] {
			return
		}
		seen[rel] = true
		out = append(out, rel)
	}
	if hasWikiMeta(abs) && isRegularFile(filepath.Join(abs, "README.md")) {
		add("README.md")
	}
	scanDir := func(relBase string) error {
		fullBase := filepath.Join(abs, filepath.FromSlash(relBase))
		if !isRegularDir(fullBase) {
			return nil
		}
		return filepath.WalkDir(fullBase, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if len(out) >= MaxFiles {
				return fs.SkipAll
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			relFromBase, err := filepath.Rel(fullBase, p)
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if relFromBase == "." {
					return nil
				}
				depth := strings.Count(filepath.ToSlash(relFromBase), "/") + 1
				if depth > MaxScanDepth || strings.HasPrefix(d.Name(), ".") {
					return fs.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				return nil
			}
			rel := path.Join(relBase, filepath.ToSlash(relFromBase))
			add(rel)
			return nil
		})
	}
	if err := scanDir(".ailoom/notes"); err != nil {
		return nil, err
	}
	if err := scanDir("wiki"); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func readFileBounded(fullPath string) ([]byte, int64, int64, bool, error) {
	info, err := os.Lstat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, 0, false, ErrNotFound
		}
		return nil, 0, 0, false, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, 0, false, ErrInvalidPath
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, 0, 0, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, 0, 0, false, err
	}
	truncated := len(data) > MaxFileBytes
	if truncated {
		data = data[:MaxFileBytes]
	}
	return data, info.Size(), info.ModTime().Unix(), truncated, nil
}

func openNotePath(abs, rel string) (string, error) {
	cleaned, err := cleanRelPath(rel)
	if err != nil {
		return "", err
	}
	if cleaned == "README.md" && !hasWikiMeta(abs) {
		return "", ErrNotFound
	}
	full := filepath.Join(abs, filepath.FromSlash(cleaned))
	// Reject symlinks on parent directories between abs and full.
	cur := abs
	parts := strings.Split(cleaned, "/")
	for i := 0; i < len(parts)-1; i++ {
		cur = filepath.Join(cur, parts[i])
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return full, nil
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", ErrInvalidPath
		}
	}
	return full, nil
}

// Init creates a repo-local `.ailoom/notes/overview.md` starter note if no
// knowledge base files exist yet under root. It is idempotent.
func Init(root string) (Note, error) {
	abs, err := resolveRoot(root)
	if err != nil {
		return Note{}, err
	}
	existing, err := List(abs)
	if err != nil {
		return Note{}, err
	}
	if len(existing) > 0 {
		return Read(abs, existing[0].Path)
	}
	title := filepath.Base(abs)
	if title == "" || title == "." || title == string(filepath.Separator) {
		title = "项目概览"
	}
	content := "# " + title + " · 项目概览\n\n- 架构边界：\n- 关键入口：\n- 验证命令：\n"
	return Write(abs, defaultNotePath, "", content)
}

// List returns bounded knowledge base notes sorted pinned-first, then by path.
func List(root string) ([]NoteSummary, error) {
	abs, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	paths, err := collectMarkdownPaths(abs)
	if err != nil {
		return nil, err
	}
	pins := loadPins(abs)
	items := make([]NoteSummary, 0, len(paths))
	for _, rel := range paths {
		full := filepath.Join(abs, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		title := strings.TrimSuffix(path.Base(rel), path.Ext(path.Base(rel)))
		if f, err := os.Open(full); err == nil {
			head, _ := io.ReadAll(io.LimitReader(f, 4096))
			_ = f.Close()
			title = extractTitle(rel, string(head))
		}
		items = append(items, NoteSummary{
			Path:        rel,
			Title:       title,
			Layout:      noteLayout(rel),
			Bytes:       info.Size(),
			ModTimeUnix: info.ModTime().Unix(),
			Pinned:      pins[rel],
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Pinned != items[j].Pinned {
			return items[i].Pinned
		}
		return items[i].Path < items[j].Path
	})
	return items, nil
}

// Read returns one validated Markdown note under root.
func Read(root, relPath string) (Note, error) {
	abs, err := resolveRoot(root)
	if err != nil {
		return Note{}, err
	}
	cleaned, err := cleanRelPath(relPath)
	if err != nil {
		return Note{}, err
	}
	full, err := openNotePath(abs, cleaned)
	if err != nil {
		return Note{}, err
	}
	data, size, modUnix, truncated, err := readFileBounded(full)
	if err != nil {
		return Note{}, err
	}
	content := string(data)
	sum := sha256.Sum256(data)
	pins := loadPins(abs)
	return Note{
		NoteSummary: NoteSummary{
			Path:        cleaned,
			Title:       extractTitle(cleaned, content),
			Layout:      noteLayout(cleaned),
			Bytes:       size,
			ModTimeUnix: modUnix,
			Pinned:      pins[cleaned],
		},
		Content:   content,
		SHA256:    hex.EncodeToString(sum[:]),
		Truncated: truncated,
	}, nil
}

// Write atomically creates or updates a Markdown note under `.ailoom/notes/`
// or `wiki/` (never arbitrary repository files outside AILoom ownership).
func Write(root, relPath, title, content string) (Note, error) {
	abs, err := resolveRoot(root)
	if err != nil {
		return Note{}, err
	}
	cleaned, err := cleanRelPath(relPath)
	if err != nil {
		return Note{}, err
	}
	if cleaned == "README.md" && !hasWikiMeta(abs) {
		return Note{}, fmt.Errorf("%w: README.md requires an existing wiki layout", ErrInvalidPath)
	}
	full, err := openNotePath(abs, cleaned)
	if err != nil {
		return Note{}, err
	}
	if len(content) > MaxFileBytes {
		return Note{}, errors.New("ailoom: note content exceeds 512 KiB limit")
	}
	body := content
	if trimmedTitle := strings.TrimSpace(title); trimmedTitle != "" && !strings.HasPrefix(strings.TrimSpace(body), "#") {
		if body == "" {
			body = "# " + trimmedTitle + "\n"
		} else {
			body = "# " + trimmedTitle + "\n\n" + body
		}
	}
	if err := writeFileAtomic(full, []byte(body)); err != nil {
		return Note{}, err
	}
	return Read(abs, cleaned)
}

// SetPinned persists the pinned flag for an existing note in `.ailoom/pins.json`.
func SetPinned(root, relPath string, pinned bool) error {
	abs, err := resolveRoot(root)
	if err != nil {
		return err
	}
	note, err := Read(abs, relPath)
	if err != nil {
		return err
	}
	pins := loadPins(abs)
	if pinned {
		pins[note.Path] = true
	} else {
		delete(pins, note.Path)
	}
	return savePins(abs, pins)
}

// Search performs a bounded case-insensitive multi-term search across titles
// and note bodies. Pinned notes rank first.
func Search(root, query string) ([]SearchHit, error) {
	abs, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(terms) == 0 {
		return nil, nil
	}
	items, err := List(abs)
	if err != nil {
		return nil, err
	}
	var hits []SearchHit
	for _, item := range items {
		if len(hits) >= MaxSearchHits {
			break
		}
		full := filepath.Join(abs, filepath.FromSlash(item.Path))
		data, _, _, _, err := readFileBounded(full)
		if err != nil {
			continue
		}
		content := string(data)
		haystack := strings.ToLower(item.Title + "\n" + item.Path + "\n" + content)
		matched := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		lineNo, snippet := 1, item.Title
		for i, line := range strings.Split(content, "\n") {
			lower := strings.ToLower(line)
			if strings.Contains(lower, terms[0]) {
				lineNo = i + 1
				snippet = strings.TrimSpace(line)
				break
			}
		}
		if len([]rune(snippet)) > 160 {
			snippet = string([]rune(snippet)[:160]) + "…"
		}
		hits = append(hits, SearchHit{
			Path:    item.Path,
			Title:   item.Title,
			Line:    lineNo,
			Snippet: snippet,
			Pinned:  item.Pinned,
		})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Pinned != hits[j].Pinned {
			return hits[i].Pinned
		}
		return hits[i].Path < hits[j].Path
	})
	return hits, nil
}

// Digest returns a bounded SHA-256 fingerprint of the workspace's knowledge
// base metadata (paths, sizes, mtimes, and pins). Returns "" when no AILoom
// layout exists under root.
func Digest(root string) (string, error) {
	abs, err := resolveRoot(root)
	if err != nil {
		return "", err
	}
	if DetectLayout(abs) == LayoutNone {
		return "", nil
	}
	paths, err := collectMarkdownPaths(abs)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, rel := range paths {
		info, err := os.Lstat(filepath.Join(abs, filepath.FromSlash(rel)))
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", rel, info.Size(), info.ModTime().UnixNano())
	}
	pinsPath := filepath.Join(abs, filepath.FromSlash(pinsRelativePath))
	if info, err := os.Lstat(pinsPath); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		fmt.Fprintf(h, "pins\x00%d\x00%d\n", info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
