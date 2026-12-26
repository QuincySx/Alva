package hub

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Message search bounds. A query is at most MaxMessageSearchQuery bytes of at
// most MaxMessageSearchTerms whitespace-separated words; every word must occur
// in the message (case-insensitive substring). A page holds at most
// MaxMessageSearchPage hits.
const (
	MaxMessageSearchQuery = 256
	MaxMessageSearchTerms = 8
	MaxMessageSearchPage  = 50
	// MinIndexedTermRunes is the shortest word the trigram index can look up.
	// Words with Chinese, Japanese or Korean characters are looked up at any
	// length by a character index instead. Only a query whose words are all
	// shorter and contain no such character (short latin words, digits,
	// punctuation) is answered by a bounded scan of the newest messages, one
	// scan budget per page.
	MinIndexedTermRunes = 3
)

// messageSnippetRunes is the snippet window around the first match, of which
// up to messageSnippetBefore runes precede it.
const (
	messageSnippetRunes  = 120
	messageSnippetBefore = 30
)

// ErrMessageQuery reports a query the search cannot run: empty, invalid UTF-8,
// longer than MaxMessageSearchQuery bytes or with too many words.
var ErrMessageQuery = errors.New("搜索词需为 1–256 字节、最多 8 个词")

// MessageRole says who wrote a matched message.
type MessageRole string

const (
	MessageRoleUser      MessageRole = "user"
	MessageRoleAssistant MessageRole = "assistant"
)

// MessageSearchCursor is the keyset position of the next page: hits strictly
// older (smaller product history sequence) than Before. Zero starts at the
// newest message.
type MessageSearchCursor struct {
	Before uint64 `json:"before,omitempty"`
}

// TextSpan is a byte range [Start, End) of a snippet that matched the query.
type TextSpan struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// MessageHit is one committed message that matched. Sequence is the product
// history sequence of the message, the anchor a transcript window opens
// around. Archived marks a session whose conversation tab was closed.
type MessageHit struct {
	SessionID string      `json:"session_id"`
	Title     string      `json:"title"`
	Workspace string      `json:"workspace,omitempty"`
	Archived  bool        `json:"archived,omitempty"`
	Sequence  uint64      `json:"sequence"`
	TurnID    string      `json:"turn_id,omitempty"`
	Role      MessageRole `json:"role"`
	Snippet   string      `json:"snippet"`
	Matches   []TextSpan  `json:"matches,omitempty"`
	Time      int64       `json:"time"`
}

// MessageSearchPage is one bounded page, newest first. HasMore can be true with
// fewer than the requested hits: the page stopped at its scan budget, and Next
// continues from the last message it examined.
type MessageSearchPage struct {
	Hits     []MessageHit        `json:"hits"`
	Next     MessageSearchCursor `json:"next"`
	HasMore  bool                `json:"has_more"`
	Examined int                 `json:"examined"`
}

// MessageIndexProgress is how far the background backfill of messages written
// before the index existed has come: Scanned of Total product history
// sequences. Messages committed after the index exists are indexed in their
// own transaction regardless.
type MessageIndexProgress struct {
	Scanned uint64 `json:"scanned"`
	Total   uint64 `json:"total"`
	Done    bool   `json:"done"`
}

// MessageSearchStore is the product store's optional search capability.
// SearchMessages reads one bounded page; BackfillMessageIndex indexes at most
// maxEvents further history sequences in one transaction and is resumable
// across restarts; ArchivedSessions marks which of at most 256 sessions sit in
// a closed conversation tab.
type MessageSearchStore interface {
	SearchMessages(ctx context.Context, query string, cursor MessageSearchCursor, limit int) (MessageSearchPage, error)
	BackfillMessageIndex(ctx context.Context, maxEvents int) (MessageIndexProgress, error)
	ArchivedSessions(ctx context.Context, ids []string) (map[string]bool, error)
}

// SearchableMessageEvent is one committed user/assistant message event exported
// from product history for an external rebuildable search index projection.
// Streaming deltas, tool calls/results, reasoning, and timeline entries are excluded.
type SearchableMessageEvent struct {
	Sequence  uint64
	SessionID string
	TurnID    string
	Role      MessageRole
	Text      string
	Time      int64
}

// SearchSessionMeta describes a session's current visibility and active
// version-line sequence ranges for filtering search hits without coupling the
// search projection to core SQL tables.
type SearchSessionMeta struct {
	Visible   bool
	Title     string
	Workspace string
	Lined     bool
	Ranges    [][2]uint64
}

// VisibleSequence reports whether seq sits on the session's active version line.
func (m SearchSessionMeta) VisibleSequence(seq uint64) bool {
	if !m.Visible {
		return false
	}
	if !m.Lined {
		return true
	}
	for _, r := range m.Ranges {
		if seq >= r[0] && seq <= r[1] {
			return true
		}
	}
	return false
}

// MessageSearchSource is the narrow read-only feed an external rebuildable
// search index tails from product history in bounded batches.
type MessageSearchSource interface {
	SearchableMessagesAfter(ctx context.Context, afterSeq uint64, maxEvents int) (events []SearchableMessageEvent, examinedTo uint64, total uint64, err error)
	SearchSessionMeta(ctx context.Context, sessionID string) (SearchSessionMeta, error)
	ArchivedSessions(ctx context.Context, ids []string) (map[string]bool, error)
}

// ParseMessageQuery splits a query into its words. Control and format
// characters are dropped; repeated words (ignoring case) count once.
func ParseMessageQuery(query string) ([]string, error) {
	if len(query) > MaxMessageSearchQuery || !utf8.ValidString(query) {
		return nil, ErrMessageQuery
	}
	var terms []string
	seen := map[string]bool{}
	for _, field := range strings.FieldsFunc(query, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		term := strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Cf, r) {
				return -1
			}
			return r
		}, field)
		key, _ := lowerWithOffsets(term)
		if term == "" || seen[key] {
			continue
		}
		seen[key] = true
		terms = append(terms, term)
	}
	if len(terms) == 0 || len(terms) > MaxMessageSearchTerms {
		return nil, ErrMessageQuery
	}
	return terms, nil
}

// lowerWithOffsets lowercases s rune by rune and maps every byte of the result
// back to the start of the original rune; the extra last entry is len(s).
func lowerWithOffsets(s string) (string, []int) {
	var b strings.Builder
	b.Grow(len(s))
	offsets := make([]int, 0, len(s)+1)
	for i, r := range s {
		lower := unicode.ToLower(r)
		n := utf8.RuneLen(lower)
		if n < 0 {
			lower, n = utf8.RuneError, utf8.RuneLen(utf8.RuneError)
		}
		for range n {
			offsets = append(offsets, i)
		}
		b.WriteRune(lower)
	}
	return b.String(), append(offsets, len(s))
}

// MatchMessage reports whether every term occurs in text, ignoring case.
func MatchMessage(text string, terms []string) bool {
	if len(terms) == 0 {
		return false
	}
	lowered, _ := lowerWithOffsets(text)
	for _, term := range terms {
		key, _ := lowerWithOffsets(term)
		if !strings.Contains(lowered, key) {
			return false
		}
	}
	return true
}

// occurrences lists every match of the terms in text as original byte spans,
// sorted and merged.
func occurrences(text string, terms []string) []TextSpan {
	lowered, offsets := lowerWithOffsets(text)
	var spans []TextSpan
	for _, term := range terms {
		key, _ := lowerWithOffsets(term)
		if key == "" {
			continue
		}
		for from := 0; from < len(lowered); {
			at := strings.Index(lowered[from:], key)
			if at < 0 {
				break
			}
			start := from + at
			spans = append(spans, TextSpan{Start: offsets[start], End: offsets[start+len(key)]})
			from = start + len(key)
		}
	}
	if len(spans) < 2 {
		return spans
	}
	for i := 1; i < len(spans); i++ { // insertion sort: spans per snippet are few
		for j := i; j > 0 && (spans[j].Start < spans[j-1].Start || spans[j].Start == spans[j-1].Start && spans[j].End > spans[j-1].End); j-- {
			spans[j], spans[j-1] = spans[j-1], spans[j]
		}
	}
	merged := spans[:1]
	for _, span := range spans[1:] {
		last := &merged[len(merged)-1]
		if span.Start <= last.End {
			last.End = max(last.End, span.End)
			continue
		}
		merged = append(merged, span)
	}
	return merged
}

// MessageSnippet cuts a short single-line excerpt around the first match of
// the terms and reports where each match sits in it. Line breaks and runs of
// whitespace become one space, control and format characters are dropped, and
// an ellipsis marks text cut at either end. ok is false when nothing matched;
// the snippet is then the start of the text.
func MessageSnippet(text string, terms []string) (snippet string, matches []TextSpan, ok bool) {
	first := occurrences(text, terms)
	start, end := 0, 0
	if len(first) > 0 {
		start, end, ok = first[0].Start, first[0].End, true
	}
	// Walk back up to messageSnippetBefore runes, then forward to fill the
	// window; a match near the end borrows the unused room from before it.
	from := start
	for i := 0; i < messageSnippetBefore && from > 0; i++ {
		_, size := utf8.DecodeLastRuneInString(text[:from])
		from -= size
	}
	used := utf8.RuneCountInString(text[from:end])
	to := end
	for used < messageSnippetRunes && to < len(text) {
		_, size := utf8.DecodeRuneInString(text[to:])
		to += size
		used++
	}
	for used < messageSnippetRunes && from > 0 {
		_, size := utf8.DecodeLastRuneInString(text[:from])
		from -= size
		used++
	}
	var b strings.Builder
	if from > 0 {
		b.WriteString("…")
	}
	space := false
	for _, r := range text[from:to] {
		switch {
		case unicode.IsSpace(r) || unicode.IsControl(r):
			space = true
			continue
		case unicode.Is(unicode.Cf, r):
			continue
		}
		if space && b.Len() > 0 && !strings.HasSuffix(b.String(), "…") {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	if to < len(text) {
		b.WriteString("…")
	}
	snippet = b.String()
	return snippet, occurrences(snippet, terms), ok
}
