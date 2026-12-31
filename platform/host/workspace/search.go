package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	stdpath "path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

func matchPathWithRoot(globMatch func(string) bool, p, rootSlash string) bool {
	if globMatch == nil {
		return true
	}
	if globMatch(p) {
		return true
	}
	if rootSlash != "" && rootSlash != "." {
		if rel, ok := strings.CutPrefix(p, rootSlash+"/"); ok && globMatch(rel) {
			return true
		}
	}
	return false
}

type SearchMatch struct {
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
}
type SearchResult struct {
	Matches      []SearchMatch `json:"matches"`
	Truncated    bool          `json:"truncated"`
	ScannedFiles int           `json:"scanned_files"`
	ScannedBytes int           `json:"scanned_bytes"`
	Literal      bool          `json:"literal"`
}
type SearchOptions struct {
	Query string
	Regex bool
	Glob  string
}
type FindResult struct {
	Paths        []string `json:"paths"`
	Truncated    bool     `json:"truncated"`
	ScannedNodes int      `json:"scanned_nodes"`
}

func compileGlobMatcher(pattern string) (func(string) bool, error) {
	pattern = strings.TrimSpace(filepath.ToSlash(pattern))
	if pattern == "" {
		return nil, nil
	}
	if len(pattern) > 256 || !utf8.ValidString(pattern) || strings.ContainsRune(pattern, 0) {
		return nil, errors.New("glob pattern must be valid UTF-8 of at most 256 bytes")
	}
	// Strip leading "./" so patterns like "./**/*.go" match slash-relative paths.
	for strings.HasPrefix(pattern, "./") {
		pattern = strings.TrimPrefix(pattern, "./")
	}
	if !strings.Contains(pattern, "/") {
		if _, err := stdpath.Match(pattern, "probe"); err != nil {
			return nil, fmt.Errorf("invalid glob pattern: %w", err)
		}
		return func(rel string) bool {
			ok, _ := stdpath.Match(pattern, stdpath.Base(rel))
			return ok
		}, nil
	}
	if !strings.Contains(pattern, "**") {
		if _, err := stdpath.Match(pattern, "probe"); err != nil {
			return nil, fmt.Errorf("invalid glob pattern: %w", err)
		}
		return func(rel string) bool {
			ok, _ := stdpath.Match(pattern, rel)
			return ok
		}, nil
	}
	// Convert glob with "**" into an anchored RE2 expression.
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); {
		switch {
		case strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 3
		case strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i += 2
		case pattern[i] == '*':
			b.WriteString("[^/]*")
			i++
		case pattern[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			b.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
			i++
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, fmt.Errorf("invalid glob pattern: %w", err)
	}
	return re.MatchString, nil
}

func (w *Workspace) Search(ctx context.Context, path, query string, guard *security.Guard) (SearchResult, error) {
	return w.SearchWithOptions(ctx, path, SearchOptions{Query: query}, guard)
}

func (w *Workspace) SearchWithOptions(ctx context.Context, path string, opts SearchOptions, guard *security.Guard) (SearchResult, error) {
	if opts.Query == "" || len(opts.Query) > 1024 || !utf8.ValidString(opts.Query) {
		return SearchResult{}, errors.New("Search requires a nonempty UTF-8 query of at most 1024 bytes")
	}
	var re *regexp.Regexp
	if opts.Regex {
		var err error
		re, err = regexp.Compile("(?m)" + opts.Query)
		if err != nil {
			return SearchResult{}, fmt.Errorf("invalid regex query: %w", err)
		}
	}
	globMatch, err := compileGlobMatcher(opts.Glob)
	if err != nil {
		return SearchResult{}, err
	}
	target, err := w.authorize(ctx, path, abi.AccessRead, guard)
	if err != nil {
		return SearchResult{}, err
	}
	w.mu.RLock()
	locked := true
	defer func() {
		if locked {
			w.mu.RUnlock()
		}
	}()
	if w.closed {
		return SearchResult{}, os.ErrClosed
	}
	root, relative, err := w.locate(target, abi.AccessRead)
	if err != nil {
		return SearchResult{}, err
	}
	var matches []SearchMatch
	nodes, scanned, files := 0, 0, 0
	truncated := false
	stop := errors.New("search budget reached")
	rootSlash := filepath.ToSlash(relative)
	err = fs.WalkDir(root.root.FS(), rootSlash, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			if p != rootSlash && errors.Is(walkErr, os.ErrPermission) {
				truncated = true
				if entry != nil && entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		nodes++
		if nodes > 10000 {
			truncated = true
			return stop
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" {
				truncated = true
				return fs.SkipDir
			}
			return nil
		}
		if !matchPathWithRoot(globMatch, p, rootSlash) {
			return nil
		}
		absolute := filepath.Join(root.path, filepath.FromSlash(p))
		// Release read lock around CheckPath because Guard.CheckPath calls back
		// into Workspace.Resolve, which acquires RLock (reentrant RLock deadlocks
		// in Go if a writer is queued).
		w.mu.RUnlock()
		locked = false
		_, checkErr := guard.CheckPath(ctx, absolute, abi.AccessRead)
		w.mu.RLock()
		locked = true
		if w.closed {
			return os.ErrClosed
		}
		if checkErr != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if p != rootSlash && (errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist)) {
				truncated = true
				return nil
			}
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			truncated = true
			return nil
		}
		if scanned+int(info.Size()) > 16<<20 {
			truncated = true
			return stop
		}
		data, err := readFile(ctx, root.root, filepath.FromSlash(p))
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if p != rootSlash && (errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrTarget)) {
				truncated = true
				return nil
			}
			return err
		}
		scanned += len(data)
		files++
		if !utf8.Valid(data) {
			return nil
		}
		if re != nil {
			remaining := 20 - len(matches)
			locs := re.FindAllIndex(data, remaining+1)
			for i, loc := range locs {
				if i == remaining {
					truncated = true
					return stop
				}
				start := loc[0]
				end := start + 256
				if end > len(data) {
					end = len(data)
				}
				for end < len(data) && end > start && !utf8.RuneStart(data[end]) {
					end--
				}
				line := 1 + bytes.Count(data[:start], []byte{'\n'})
				matches = append(matches, SearchMatch{Path: p, Line: line, Offset: start, Text: string(data[start:end])})
			}
			return nil
		}
		for offset := 0; offset < len(data); {
			index := bytes.Index(data[offset:], []byte(opts.Query))
			if index < 0 {
				break
			}
			start := offset + index
			end := start + 256
			if end > len(data) {
				end = len(data)
			}
			for end < len(data) && end > start && !utf8.RuneStart(data[end]) {
				end--
			}
			line := 1 + bytes.Count(data[:start], []byte{'\n'})
			matches = append(matches, SearchMatch{Path: p, Line: line, Offset: start, Text: string(data[start:end])})
			if len(matches) >= 20 {
				truncated = true
				return stop
			}
			offset = start + len(opts.Query)
		}
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		return SearchResult{}, err
	}
	return SearchResult{Matches: matches, Truncated: truncated, ScannedFiles: files, ScannedBytes: scanned, Literal: !opts.Regex}, nil
}

// FindFiles recursively enumerates regular workspace file paths matching an
// optional glob pattern under path, enforcing guard access and node/result bounds.
func (w *Workspace) FindFiles(ctx context.Context, path, pattern string, limit int, guard *security.Guard) (FindResult, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	globMatch, err := compileGlobMatcher(pattern)
	if err != nil {
		return FindResult{}, err
	}
	target, err := w.authorize(ctx, path, abi.AccessRead, guard)
	if err != nil {
		return FindResult{}, err
	}
	w.mu.RLock()
	locked := true
	defer func() {
		if locked {
			w.mu.RUnlock()
		}
	}()
	if w.closed {
		return FindResult{}, os.ErrClosed
	}
	root, relative, err := w.locate(target, abi.AccessRead)
	if err != nil {
		return FindResult{}, err
	}
	var paths []string
	nodes := 0
	truncated := false
	stop := errors.New("find budget reached")
	rootSlash := filepath.ToSlash(relative)
	err = fs.WalkDir(root.root.FS(), rootSlash, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			if p != rootSlash && errors.Is(walkErr, os.ErrPermission) {
				truncated = true
				if entry != nil && entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		nodes++
		if nodes > 10000 {
			truncated = true
			return stop
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" {
				truncated = true
				return fs.SkipDir
			}
			return nil
		}
		if !matchPathWithRoot(globMatch, p, rootSlash) {
			return nil
		}
		absolute := filepath.Join(root.path, filepath.FromSlash(p))
		w.mu.RUnlock()
		locked = false
		_, checkErr := guard.CheckPath(ctx, absolute, abi.AccessRead)
		w.mu.RLock()
		locked = true
		if w.closed {
			return os.ErrClosed
		}
		if checkErr != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		}
		if len(paths) >= limit {
			truncated = true
			return stop
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		return FindResult{}, err
	}
	sort.Strings(paths)
	return FindResult{Paths: paths, Truncated: truncated, ScannedNodes: nodes}, nil
}
