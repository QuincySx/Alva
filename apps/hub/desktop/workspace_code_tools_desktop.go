//go:build desktop

package hubdesktop

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	goformat "go/format"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// codeSearchMatch stores a byte range and 1-based line number for in-view find.
type codeSearchMatch struct {
	Start int
	End   int
	Line  int // 1-based line index for editor.State.ScrollTo
}

// findCodeMatches locates up to limit non-overlapping occurrences of query in text.
// Returns the total match count (even beyond limit) and the collected matches.
func findCodeMatches(text, query string, caseSensitive bool, limit int) (int, []codeSearchMatch) {
	if text == "" || query == "" {
		return 0, nil
	}
	if limit <= 0 {
		limit = 256
	}
	haystack := text
	needle := query
	if !caseSensitive {
		haystack = strings.ToLower(text)
		needle = strings.ToLower(query)
	}
	if len(haystack) != len(text) {
		// Fall back to rune-safe linear scan if Unicode case folding changed byte lengths.
		return findCodeMatchesUnicode(text, query, limit)
	}

	total := 0
	matches := make([]codeSearchMatch, 0, min(limit, 32))
	line := 1
	lastPos := 0
	for at := 0; at <= len(haystack)-len(needle); {
		idx := strings.Index(haystack[at:], needle)
		if idx < 0 {
			break
		}
		start := at + idx
		end := start + len(needle)
		total++
		if len(matches) < limit {
			line += strings.Count(text[lastPos:start], "\n")
			lastPos = start
			matches = append(matches, codeSearchMatch{Start: start, End: end, Line: line})
		}
		at = end
	}
	return total, matches
}

func findCodeMatchesUnicode(text, query string, limit int) (int, []codeSearchMatch) {
	needleRunes := []rune(strings.ToLower(query))
	if len(needleRunes) == 0 {
		return 0, nil
	}
	// Map each rune index to its byte offset in text.
	offsets := make([]int, 0, len(text))
	lowerRunes := make([]rune, 0, len(text))
	for bytePos, r := range text {
		offsets = append(offsets, bytePos)
		lowerRunes = append(lowerRunes, unicode.ToLower(r))
	}
	offsets = append(offsets, len(text))

	total := 0
	matches := make([]codeSearchMatch, 0, min(limit, 32))
	line := 1
	lastByte := 0
	nLen := len(needleRunes)
	for i := 0; i <= len(lowerRunes)-nLen; {
		matched := true
		for j := 0; j < nLen; j++ {
			if lowerRunes[i+j] != needleRunes[j] {
				matched = false
				break
			}
		}
		if !matched {
			i++
			continue
		}
		start := offsets[i]
		end := offsets[i+nLen]
		total++
		if len(matches) < limit {
			line += strings.Count(text[lastByte:start], "\n")
			lastByte = start
			matches = append(matches, codeSearchMatch{Start: start, End: end, Line: line})
		}
		i += nLen
	}
	return total, matches
}

// buildCodeMatchHighlights converts search matches into editor background highlights,
// giving the active match a higher-contrast accent fill so jump navigation is unmistakable.
func buildCodeMatchHighlights(c *ui.Context, matches []codeSearchMatch, active int) []editor.TextBackground {
	if len(matches) == 0 {
		return nil
	}
	t := c.Theme()
	base := workspacePalette(c).selection
	focused := t.Warning.Alpha(0.42)
	if t.Dark {
		focused = t.Warning.Alpha(0.48)
	}
	out := make([]editor.TextBackground, len(matches))
	for i, m := range matches {
		col := base
		if i == active {
			col = focused
		}
		out[i] = editor.TextBackground{Start: m.Start, End: m.End, Color: col}
	}
	return out
}

// detectCodeLanguageFromContent heuristically detects common structured data / code
// languages when a file extension is missing (such as Trace arguments/results or raw outputs).
func detectCodeLanguageFromContent(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	// JSON object / array
	if (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
		(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) {
		if json.Valid([]byte(trimmed)) {
			return "json"
		}
	}
	// JSONL / NDJSON (first non-empty line is valid JSON object/array)
	if nl := strings.IndexByte(trimmed, '\n'); nl > 0 {
		first := strings.TrimSpace(trimmed[:nl])
		if (strings.HasPrefix(first, "{") || strings.HasPrefix(first, "[")) && json.Valid([]byte(first)) {
			return "json"
		}
	}
	// XML / HTML / SVG
	if strings.HasPrefix(trimmed, "<") && strings.HasSuffix(trimmed, ">") {
		low := strings.ToLower(trimmed)
		if strings.HasPrefix(low, "<!doctype html") || strings.HasPrefix(low, "<html") || strings.Contains(low, "<div") || strings.Contains(low, "<body") {
			return "html"
		}
		if strings.HasPrefix(low, "<?xml") || strings.HasPrefix(low, "<svg") || strings.Contains(trimmed, "</") {
			return "xml"
		}
	}
	// SQL heuristic
	if looksLikeSQL(trimmed) {
		return "sql"
	}
	// Go snippet
	if strings.HasPrefix(trimmed, "package ") || strings.HasPrefix(trimmed, "func ") {
		return "go"
	}
	// Shell script
	if strings.HasPrefix(trimmed, "#!/") {
		return "sh"
	}
	// Diff / patch
	if strings.HasPrefix(trimmed, "diff --git ") || strings.HasPrefix(trimmed, "--- ") && strings.Contains(trimmed, "\n+++ ") {
		return "diff"
	}
	return ""
}

func looksLikeSQL(trimmed string) bool {
	up := strings.ToUpper(trimmed)
	for _, prefix := range []string{"SELECT ", "WITH ", "INSERT INTO ", "UPDATE ", "DELETE FROM ", "CREATE TABLE ", "ALTER TABLE ", "DROP TABLE "} {
		if strings.HasPrefix(up, prefix) {
			return true
		}
	}
	return false
}

// formatCodeText pretty-prints JSON, JSONL, XML/HTML, SQL, CSS, and Go code
// without ever mutating disk files. Returns formatted text, detected language,
// and whether the output changed from input.
func formatCodeText(name, text string) (formatted, lang string, changed bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return text, "", false
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))

	// 1. Go source formatting via go/format.
	if ext == ".go" {
		if out, err := goformat.Source([]byte(text)); err == nil {
			s := string(out)
			return s, "go", s != text
		}
	}

	// 2. JSON (object, array, or quoted JSON string that unwraps to JSON).
	if ext == ".json" || ext == ".jsonc" || ext == "" || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if out, ok := formatJSONText(trimmed); ok {
			return out, "json", out != text
		}
	}

	// 3. JSONL / NDJSON (each non-empty line is JSON).
	if ext == ".jsonl" || ext == ".ndjson" || (strings.Contains(trimmed, "\n") && (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "["))) {
		if out, ok := formatJSONLText(trimmed); ok {
			return out, "json", out != text
		}
	}

	// 4. XML / HTML / SVG.
	if ext == ".xml" || ext == ".html" || ext == ".htm" || ext == ".svg" || ext == ".plist" || ext == ".xhtml" ||
		(strings.HasPrefix(trimmed, "<") && strings.HasSuffix(trimmed, ">")) {
		out := formatXMLText(trimmed)
		detected := "xml"
		if ext == ".html" || ext == ".htm" || strings.Contains(strings.ToLower(trimmed), "<html") || strings.Contains(strings.ToLower(trimmed), "<!doctype html") {
			detected = "html"
		}
		return out, detected, out != text
	}

	// 5. SQL.
	if ext == ".sql" || ext == ".psql" || ext == ".pgsql" || looksLikeSQL(trimmed) {
		out := formatSQLText(trimmed)
		return out, "sql", out != text
	}

	// 6. CSS / SCSS / Less.
	if ext == ".css" || ext == ".scss" || ext == ".less" {
		out := formatCSSText(trimmed)
		return out, "css", out != text
	}

	return text, detectCodeLanguageFromContent(text), false
}

func formatJSONText(trimmed string) (string, bool) {
	if !json.Valid([]byte(trimmed)) {
		return "", false
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
		return "", false
	}
	return buf.String(), true
}

func formatJSONLText(trimmed string) (string, bool) {
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 2 {
		return "", false
	}
	var out strings.Builder
	validCount := 0
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			return "", false
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, []byte(line), "", "  "); err != nil {
			return "", false
		}
		if validCount > 0 {
			out.WriteString("\n\n")
		}
		if i > 0 && validCount == 0 {
			// keep clean start
		}
		out.Write(buf.Bytes())
		validCount++
	}
	if validCount < 2 {
		return "", false
	}
	return out.String(), true
}

func formatXMLText(input string) string {
	// Tokenize into tags and text nodes while respecting comments/CDATA.
	var tokens []string
	i := 0
	n := len(input)
	for i < n {
		if input[i] == '<' {
			end := -1
			switch {
			case strings.HasPrefix(input[i:], "<!--"):
				if k := strings.Index(input[i+4:], "-->"); k >= 0 {
					end = i + 4 + k + 3
				}
			case strings.HasPrefix(input[i:], "<![CDATA["):
				if k := strings.Index(input[i+9:], "]]>"); k >= 0 {
					end = i + 9 + k + 3
				}
			default:
				inQuote := byte(0)
				for j := i + 1; j < n; j++ {
					ch := input[j]
					if inQuote != 0 {
						if ch == inQuote {
							inQuote = 0
						}
						continue
					}
					if ch == '"' || ch == '\'' {
						inQuote = ch
					} else if ch == '>' {
						end = j + 1
						break
					}
				}
			}
			if end < 0 {
				tokens = append(tokens, strings.TrimSpace(input[i:]))
				break
			}
			tokens = append(tokens, strings.TrimSpace(input[i:end]))
			i = end
		} else {
			next := strings.IndexByte(input[i:], '<')
			var chunk string
			if next < 0 {
				chunk = strings.TrimSpace(input[i:])
				i = n
			} else {
				chunk = strings.TrimSpace(input[i : i+next])
				i += next
			}
			if chunk != "" {
				tokens = append(tokens, chunk)
			}
		}
	}
	if len(tokens) == 0 {
		return input
	}
	var out strings.Builder
	indent := 0
	writeIndent := func(level int) {
		for k := 0; k < level; k++ {
			out.WriteString("  ")
		}
	}
	for idx := 0; idx < len(tokens); idx++ {
		tok := tokens[idx]
		if idx > 0 {
			out.WriteByte('\n')
		}
		isClose := strings.HasPrefix(tok, "</")
		isSpecial := strings.HasPrefix(tok, "<?") || strings.HasPrefix(tok, "<!")
		isSelfClose := strings.HasSuffix(tok, "/>")
		isOpen := strings.HasPrefix(tok, "<") && !isClose && !isSpecial && !isSelfClose

		if isClose && indent > 0 {
			indent--
		}
		// Keep simple <tag>short text</tag> on one line for readability.
		if isOpen && idx+2 < len(tokens) && !strings.HasPrefix(tokens[idx+1], "<") && strings.HasPrefix(tokens[idx+2], "</") && len(tokens[idx+1]) <= 64 {
			writeIndent(indent)
			out.WriteString(tok)
			out.WriteString(tokens[idx+1])
			out.WriteString(tokens[idx+2])
			idx += 2
			continue
		}
		writeIndent(indent)
		out.WriteString(tok)
		if isOpen {
			indent++
		}
	}
	return out.String()
}

var sqlClauseKeywords = []string{
	"LEFT OUTER JOIN", "RIGHT OUTER JOIN", "FULL OUTER JOIN",
	"INNER JOIN", "LEFT JOIN", "RIGHT JOIN", "CROSS JOIN", "JOIN",
	"INSERT INTO", "DELETE FROM", "GROUP BY", "ORDER BY", "UNION ALL",
	"SELECT", "FROM", "WHERE", "HAVING", "LIMIT", "OFFSET", "VALUES", "SET", "UPDATE", "UNION", "AND", "OR",
}

func formatSQLText(input string) string {
	// Collapse redundant whitespace outside quotes/comments, then break on major clauses.
	var normalized strings.Builder
	inSingle, inDouble := false, false
	prevSpace := false
	for i := 0; i < len(input); i++ {
		ch := input[i]
		if inSingle {
			normalized.WriteByte(ch)
			if ch == '\'' {
				if i+1 < len(input) && input[i+1] == '\'' {
					normalized.WriteByte(input[i+1])
					i++
				} else {
					inSingle = false
				}
			}
			continue
		}
		if inDouble {
			normalized.WriteByte(ch)
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if ch == '\'' {
			inSingle = true
			prevSpace = false
			normalized.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inDouble = true
			prevSpace = false
			normalized.WriteByte(ch)
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			if !prevSpace {
				normalized.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		normalized.WriteByte(ch)
	}
	s := strings.TrimSpace(normalized.String())
	if s == "" {
		return input
	}

	var out strings.Builder
	inSingle, inDouble = false, false
	depth := 0
	for i := 0; i < len(s); {
		ch := s[i]
		if inSingle {
			out.WriteByte(ch)
			if ch == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					out.WriteByte(s[i+1])
					i++
				} else {
					inSingle = false
				}
			}
			i++
			continue
		}
		if inDouble {
			out.WriteByte(ch)
			if ch == '"' {
				inDouble = false
			}
			i++
			continue
		}
		if ch == '\'' {
			inSingle = true
			out.WriteByte(ch)
			i++
			continue
		}
		if ch == '"' {
			inDouble = true
			out.WriteByte(ch)
			i++
			continue
		}
		if ch == '(' {
			depth++
			out.WriteByte(ch)
			i++
			continue
		}
		if ch == ')' && depth > 0 {
			depth--
			out.WriteByte(ch)
			i++
			continue
		}
		if depth == 0 && (i == 0 || !isSQLIdentChar(s[i-1])) {
			matched := ""
			for _, kw := range sqlClauseKeywords {
				if len(s)-i >= len(kw) && strings.EqualFold(s[i:i+len(kw)], kw) {
					after := i + len(kw)
					if after == len(s) || !isSQLIdentChar(s[after]) {
						matched = kw
						break
					}
				}
			}
			if matched != "" {
				cur := strings.TrimRight(out.String(), " ")
				out.Reset()
				out.WriteString(cur)
				if out.Len() > 0 {
					out.WriteByte('\n')
					if matched == "AND" || matched == "OR" {
						out.WriteString("  ")
					}
				}
				out.WriteString(matched)
				i += len(matched)
				continue
			}
		}
		if ch == ';' {
			out.WriteByte(';')
			if i+1 < len(s) {
				out.WriteString("\n\n")
				for i+1 < len(s) && s[i+1] == ' ' {
					i++
				}
			}
			i++
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return strings.TrimSpace(out.String())
}

func isSQLIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func formatCSSText(input string) string {
	var out strings.Builder
	indent := 0
	inQuote := byte(0)
	writeIndent := func() {
		for k := 0; k < indent; k++ {
			out.WriteString("  ")
		}
	}
	trimmed := strings.TrimSpace(input)
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if inQuote != 0 {
			out.WriteByte(ch)
			if ch == '\\' && i+1 < len(trimmed) {
				i++
				out.WriteByte(trimmed[i])
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
			out.WriteByte(ch)
		case '{':
			s := strings.TrimRight(out.String(), " \t")
			out.Reset()
			out.WriteString(s)
			out.WriteString(" {\n")
			indent++
			writeIndent()
		case '}':
			if indent > 0 {
				indent--
			}
			s := strings.TrimRight(out.String(), " \t\n")
			out.Reset()
			out.WriteString(s)
			out.WriteString("\n")
			writeIndent()
			out.WriteString("}\n")
			if indent > 0 {
				writeIndent()
			}
		case ';':
			out.WriteString(";\n")
			writeIndent()
		case '\n', '\r':
			// normalize newlines
		default:
			if (ch == ' ' || ch == '\t') && (out.Len() == 0 || strings.HasSuffix(out.String(), "\n") || strings.HasSuffix(out.String(), "  ")) {
				continue
			}
			out.WriteByte(ch)
		}
	}
	return strings.TrimSpace(out.String())
}

// decodedPayload represents one decoded representation produced by decodeTextPayload
// (JWT, escaped JSON, Base64, URL encoding, Unicode escapes, or Hex).
type decodedPayload struct {
	Kind     string // e.g. "JWT", "JSON 转义展开", "Base64", "URL 解码", "Unicode 转义", "Hex"
	Language string // optional syntax highlighting language (e.g. "json", "xml")
	Content  string
	Summary  string
}

// decodeTextPayload inspects raw text (typically selected text or a payload field)
// and returns all meaningful decoded interpretations in priority order.
func decodeTextPayload(raw string) []decodedPayload {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var results []decodedPayload

	// 1. JWT (header.payload.signature).
	if jwtRes, ok := tryDecodeJWT(trimmed); ok {
		results = append(results, jwtRes)
	}

	// 2. Quoted / escaped JSON string (e.g. "{\"a\":1}" or double-encoded JSON).
	if unescaped, ok := tryDecodeEscapedJSON(trimmed); ok {
		results = append(results, unescaped)
	}

	// 3. URL percent-encoding / query parameters.
	if urlRes, ok := tryDecodeURL(trimmed); ok {
		results = append(results, urlRes)
	}

	// 4. Base64 / Base64URL (skip if already handled as JWT).
	if len(results) == 0 || results[0].Kind != "JWT" {
		if b64Res, ok := tryDecodeBase64(trimmed); ok {
			results = append(results, b64Res)
		}
	}

	// 5. Unicode \uXXXX / \n / \t escape sequences.
	if uniRes, ok := tryDecodeUnicodeEscapes(trimmed); ok {
		results = append(results, uniRes)
	}

	// 6. Pure hex byte stream decoding to readable UTF-8.
	if hexRes, ok := tryDecodeHex(trimmed); ok {
		results = append(results, hexRes)
	}

	return results
}

func tryDecodeJWT(token string) (decodedPayload, bool) {
	// Allow optional "Bearer " prefix.
	clean := strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
	clean = strings.TrimSpace(strings.TrimPrefix(clean, "bearer "))
	parts := strings.Split(clean, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
		return decodedPayload{}, false
	}
	hdrBytes, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	payBytes, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	if err1 != nil || err2 != nil || !json.Valid(hdrBytes) || !json.Valid(payBytes) {
		return decodedPayload{}, false
	}
	var hdrAny, payAny any
	if err := json.Unmarshal(hdrBytes, &hdrAny); err != nil {
		return decodedPayload{}, false
	}
	if err := json.Unmarshal(payBytes, &payAny); err != nil {
		return decodedPayload{}, false
	}
	combined := map[string]any{
		"header":  hdrAny,
		"payload": payAny,
	}
	summary := "已解析 Header 与 Payload"
	if claims, ok := payAny.(map[string]any); ok {
		if expVal, ok := claims["exp"].(float64); ok && expVal > 0 {
			expTime := time.Unix(int64(expVal), 0).Local()
			if expTime.Before(time.Now()) {
				summary = "已过期 · " + expTime.Format("2006-01-02 15:04:05")
			} else {
				summary = "有效至 · " + expTime.Format("2006-01-02 15:04:05")
			}
		}
	}
	pretty, err := json.MarshalIndent(combined, "", "  ")
	if err != nil {
		return decodedPayload{}, false
	}
	return decodedPayload{
		Kind:     "JWT",
		Language: "json",
		Content:  string(pretty),
		Summary:  summary,
	}, true
}

func tryDecodeEscapedJSON(trimmed string) (decodedPayload, bool) {
	// Case A: valid JSON string literal whose unquoted content is JSON (double-encoded JSON).
	if strings.HasPrefix(trimmed, "\"") && strings.HasSuffix(trimmed, "\"") {
		var inner string
		if err := json.Unmarshal([]byte(trimmed), &inner); err == nil && inner != trimmed {
			if formatted, ok := formatJSONText(strings.TrimSpace(inner)); ok {
				return decodedPayload{
					Kind:     "JSON 字符串展开",
					Language: "json",
					Content:  formatted,
					Summary:  "已还原转义并格式化 JSON",
				}, true
			}
			if strings.Contains(trimmed, `\n`) || strings.Contains(trimmed, `\t`) || strings.Contains(trimmed, `\u`) || strings.Contains(trimmed, `\"`) {
				return decodedPayload{
					Kind:     "JSON 字符串反转义",
					Language: detectCodeLanguageFromContent(inner),
					Content:  inner,
					Summary:  "已展开转义字符",
				}, true
			}
		}
	}
	// Case B: bare escaped JSON object like {\"foo\":\"bar\"} without outer quotes.
	if strings.Contains(trimmed, `\"`) && (strings.HasPrefix(trimmed, `{\"`) || strings.HasPrefix(trimmed, `[{\"`) || strings.HasPrefix(trimmed, `[\"`)) {
		wrapped := `"` + trimmed + `"`
		var inner string
		if err := json.Unmarshal([]byte(wrapped), &inner); err == nil {
			if formatted, ok := formatJSONText(strings.TrimSpace(inner)); ok {
				return decodedPayload{
					Kind:     "转义 JSON 展开",
					Language: "json",
					Content:  formatted,
					Summary:  "已还原反斜杠转义",
				}, true
			}
		}
	}
	return decodedPayload{}, false
}

func tryDecodeURL(trimmed string) (decodedPayload, bool) {
	hasPercent := strings.Contains(trimmed, "%")
	hasQuery := strings.Contains(trimmed, "=") && (strings.Contains(trimmed, "&") || strings.Contains(trimmed, "?"))
	if !hasPercent && !hasQuery {
		return decodedPayload{}, false
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		u, err := url.Parse(trimmed)
		if err == nil && (u.RawQuery != "" || hasPercent) {
			obj := map[string]any{
				"scheme": u.Scheme,
				"host":   u.Host,
				"path":   u.Path,
			}
			if u.RawQuery != "" {
				q := map[string]any{}
				for k, vals := range u.Query() {
					if len(vals) == 1 {
						q[k] = vals[0]
					} else {
						q[k] = vals
					}
				}
				obj["query"] = q
			}
			if u.Fragment != "" {
				obj["fragment"] = u.Fragment
			}
			if pretty, err := json.MarshalIndent(obj, "", "  "); err == nil {
				return decodedPayload{
					Kind:     "URL 解析",
					Language: "json",
					Content:  string(pretty),
					Summary:  fmt.Sprintf("%d 个查询参数", len(u.Query())),
				}, true
			}
		}
	}
	if hasPercent {
		decoded, err := url.QueryUnescape(trimmed)
		if err != nil {
			decoded, err = url.PathUnescape(trimmed)
		}
		if err == nil && decoded != trimmed && utf8.ValidString(decoded) {
			lang := detectCodeLanguageFromContent(decoded)
			if formatted, fmtLang, changed := formatCodeText("", decoded); changed {
				decoded = formatted
				if fmtLang != "" {
					lang = fmtLang
				}
			}
			return decodedPayload{
				Kind:     "URL 解码",
				Language: lang,
				Content:  decoded,
				Summary:  "已解码百分号转义",
			}, true
		}
	}
	return decodedPayload{}, false
}

func tryDecodeBase64(trimmed string) (decodedPayload, bool) {
	// Strip optional data URI prefix e.g. data:application/json;base64,...
	candidate := trimmed
	if strings.HasPrefix(candidate, "data:") {
		if idx := strings.Index(candidate, ";base64,"); idx >= 0 {
			candidate = candidate[idx+len(";base64,"):]
		}
	}
	candidate = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, candidate)
	if len(candidate) < 8 || len(candidate) > 512*1024 {
		return decodedPayload{}, false
	}
	for _, r := range candidate {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '+' || r == '/' || r == '-' || r == '_' || r == '=') {
			return decodedPayload{}, false
		}
	}
	// Reject plain English words or identifiers without padding/length/mix signals unless they decode cleanly to structured/printable text.
	var decoded []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err = enc.DecodeString(candidate)
		if err == nil && len(decoded) > 0 {
			break
		}
	}
	if err != nil || len(decoded) == 0 || !utf8.Valid(decoded) {
		return decodedPayload{}, false
	}
	text := string(decoded)
	if !isMostlyPrintable(text) {
		return decodedPayload{}, false
	}
	lang := detectCodeLanguageFromContent(text)
	if formatted, fmtLang, changed := formatCodeText("", text); changed {
		text = formatted
		if fmtLang != "" {
			lang = fmtLang
		}
	}
	return decodedPayload{
		Kind:     "Base64 解码",
		Language: lang,
		Content:  text,
		Summary:  fmt.Sprintf("%d 字节", len(decoded)),
	}, true
}

func tryDecodeUnicodeEscapes(trimmed string) (decodedPayload, bool) {
	if !strings.Contains(trimmed, `\u`) && !strings.Contains(trimmed, `\n`) && !strings.Contains(trimmed, `\t`) {
		return decodedPayload{}, false
	}
	// If it already contains literal unescaped quotes/newlines inside a multi-line JSON file,
	// unescape \uXXXX sequences safely in place.
	if strings.Contains(trimmed, `\u`) {
		var out strings.Builder
		changed := false
		for i := 0; i < len(trimmed); {
			if i+6 <= len(trimmed) && trimmed[i] == '\\' && trimmed[i+1] == 'u' {
				if code, err := strconv.ParseUint(trimmed[i+2:i+6], 16, 32); err == nil {
					r := rune(code)
					// Handle UTF-16 surrogate pairs \uD800..\uDBFF + \uDC00..\uDFFF.
					if r >= 0xD800 && r <= 0xDBFF && i+12 <= len(trimmed) && trimmed[i+6] == '\\' && trimmed[i+7] == 'u' {
						if low, err2 := strconv.ParseUint(trimmed[i+8:i+12], 16, 32); err2 == nil && low >= 0xDC00 && low <= 0xDFFF {
							combined := 0x10000 + ((r - 0xD800) << 10) + (rune(low) - 0xDC00)
							out.WriteRune(combined)
							i += 12
							changed = true
							continue
						}
					}
					out.WriteRune(r)
					i += 6
					changed = true
					continue
				}
			}
			out.WriteByte(trimmed[i])
			i++
		}
		if changed {
			res := out.String()
			lang := detectCodeLanguageFromContent(res)
			if formatted, fmtLang, fmtChanged := formatCodeText("", res); fmtChanged {
				res = formatted
				if fmtLang != "" {
					lang = fmtLang
				}
			}
			return decodedPayload{
				Kind:     "Unicode 转义解码",
				Language: lang,
				Content:  res,
				Summary:  "已将 \\uXXXX 还原为原文",
			}, true
		}
	}
	return decodedPayload{}, false
}

func tryDecodeHex(trimmed string) (decodedPayload, bool) {
	clean := strings.TrimPrefix(strings.TrimPrefix(trimmed, "0x"), "0X")
	clean = strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, clean)
	if len(clean) < 12 || len(clean)%2 != 0 || len(clean) > 256*1024 {
		return decodedPayload{}, false
	}
	decoded, err := hex.DecodeString(clean)
	if err != nil || len(decoded) == 0 || !utf8.Valid(decoded) {
		return decodedPayload{}, false
	}
	text := string(decoded)
	if !isMostlyPrintable(text) {
		return decodedPayload{}, false
	}
	lang := detectCodeLanguageFromContent(text)
	if formatted, fmtLang, changed := formatCodeText("", text); changed {
		text = formatted
		if fmtLang != "" {
			lang = fmtLang
		}
	}
	return decodedPayload{
		Kind:     "Hex 解码",
		Language: lang,
		Content:  text,
		Summary:  fmt.Sprintf("%d 字节", len(decoded)),
	}, true
}

func isMostlyPrintable(s string) bool {
	if s == "" {
		return false
	}
	total, printable := 0, 0
	for _, r := range s {
		total++
		if unicode.IsPrint(r) || r == '\n' || r == '\r' || r == '\t' {
			printable++
		}
	}
	return total > 0 && printable*100 >= total*92
}
