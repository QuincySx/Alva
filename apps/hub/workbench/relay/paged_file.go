package relay

import (
	"bufio"
	"errors"
	"os"
	"strings"
)

// PagedFileLine represents one 1-based line inside a paged text view.
type PagedFileLine struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

// PagedFileSlice is a bounded page of a potentially multi-megabyte text file
// for fast mobile/remote browsing with real line numbers.
type PagedFileSlice struct {
	Path       string          `json:"path"`
	StartLine  int             `json:"startLine"`
	EndLine    int             `json:"endLine"`
	TotalLines int             `json:"totalLines"`
	HasMore    bool            `json:"hasMore"`
	Lines      []PagedFileLine `json:"lines"`
}

// ReadPagedFile streams a file line-by-line without loading the entire file into
// memory, returning [startLine, startLine+maxLines-1] with true 1-based line numbers.
func ReadPagedFile(path string, startLine, maxLines int) (PagedFileSlice, error) {
	if strings.TrimSpace(path) == "" {
		return PagedFileSlice{}, errors.New("file path is required")
	}
	if startLine < 1 {
		startLine = 1
	}
	if maxLines <= 0 || maxLines > 500 {
		maxLines = 120
	}
	f, err := os.Open(path)
	if err != nil {
		return PagedFileSlice{}, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	endLine := startLine + maxLines - 1
	var lines []PagedFileLine
	total := 0
	for sc.Scan() {
		total++
		if total >= startLine && total <= endLine {
			lines = append(lines, PagedFileLine{Number: total, Text: sc.Text()})
		}
	}
	if err := sc.Err(); err != nil {
		return PagedFileSlice{}, err
	}
	actualEnd := 0
	if len(lines) > 0 {
		actualEnd = lines[len(lines)-1].Number
	}
	return PagedFileSlice{
		Path:       path,
		StartLine:  startLine,
		EndLine:    actualEnd,
		TotalLines: total,
		HasMore:    total > endLine,
		Lines:      lines,
	}, nil
}

// SearchPagedFile performs case-insensitive cross-page search returning matching
// 1-based line numbers and snippets up to limit matches.
func SearchPagedFile(path, query string, limit int) ([]PagedFileLine, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var hits []PagedFileLine
	lineNo := 0
	for sc.Scan() {
		lineNo++
		text := sc.Text()
		if strings.Contains(strings.ToLower(text), query) {
			hits = append(hits, PagedFileLine{Number: lineNo, Text: text})
			if len(hits) >= limit {
				break
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return hits, nil
}
