// INPUT: html (entity decoding of the title), strings, unicode and unicode/utf8
// OUTPUT: HTMLBlock, ParseHTMLBlock, HTMLPreviewDocument, HTMLPreviewCSP, HTMLPreviewSandbox, HTMLPreviewContentRules, HTMLInstructions and the size limits
// POS: [L7 Hub product] The one HTML block contract: what a model may emit, how it is checked, and the offline document and rules wrapped around it before any WebView sees it
package product

import (
	"errors"
	"fmt"
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

// HTMLInstructions is the only description of the HTML block given to models.
// It sits beside ParseHTMLBlock and HTMLPreviewDocument so the format, its
// limits and what the preview allows change together. The model-side size
// asks for far less than HTMLMaxBytes because a reply's text is itself cut at
// about 60 KiB before it reaches the transcript.
const HTMLInstructions = "HTML pages: only when the user wants an interactive demo or a page to see running, put one self-contained HTML document in a fenced code block tagged html, with a <title>. " +
	"The user starts it in an isolated offline preview: no network, so no external scripts, styles, fonts or images (inline everything; data: URLs are fine); " +
	"no access to files or to Alva; no alert, confirm, prompt, pop-ups, downloads or form submission; storage does not last. " +
	"Keep the whole page under 40 KiB. Use chart or table blocks for plain data."

// Format limits. A source over HTMLMaxBytes is shown as text, never run.
const (
	HTMLMaxBytes      = 256 << 10
	HTMLMaxTitleBytes = 80
)

// HTMLBlock is a checked HTML block. Source is the model's text exactly as
// written; nothing here makes it safe to run outside HTMLPreviewDocument and
// the preview's own isolation.
type HTMLBlock struct {
	Title  string // from the first <title>, plain text, possibly empty
	Source string
	Bytes  int
}

// ParseHTMLBlock checks the text of one ```html block: not empty, at most
// HTMLMaxBytes, valid UTF-8 and without NUL. It does not sanitize: the page
// runs as written inside the offline, isolated preview.
func ParseHTMLBlock(code string) (HTMLBlock, error) {
	if strings.TrimSpace(code) == "" {
		return HTMLBlock{}, errors.New("页面为空")
	}
	if len(code) > HTMLMaxBytes {
		return HTMLBlock{}, fmt.Errorf("页面超过 %d KiB", HTMLMaxBytes>>10)
	}
	if !utf8.ValidString(code) {
		return HTMLBlock{}, errors.New("不是有效的 UTF-8 文本")
	}
	if strings.IndexByte(code, 0) >= 0 {
		return HTMLBlock{}, errors.New("页面包含空字符")
	}
	return HTMLBlock{Title: htmlTitle(code), Source: code, Bytes: len(code)}, nil
}

// htmlTitle reads the first <title> as plain display text: entities decoded,
// white space collapsed, control and bidirectional control characters dropped
// (they could make the card show other text than the page), cut at
// HTMLMaxTitleBytes on a character boundary.
func htmlTitle(code string) string {
	lower := strings.ToLower(code)
	open := strings.Index(lower, "<title")
	if open < 0 {
		return ""
	}
	start := strings.IndexByte(lower[open:], '>')
	if start < 0 {
		return ""
	}
	start += open + 1
	end := strings.Index(lower[start:], "</title")
	if end < 0 {
		return ""
	}
	text := html.UnescapeString(code[start : start+end])
	var b strings.Builder
	space := false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		case unicode.IsControl(r), strings.ContainsRune("؜‎‏‪‫‬‭‮⁦⁧⁨⁩", r):
			continue
		}
		if space {
			if b.Len()+1 > HTMLMaxTitleBytes {
				break
			}
			b.WriteByte(' ')
			space = false
		}
		if b.Len()+utf8.RuneLen(r) > HTMLMaxTitleBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// HTMLPreviewCSP is the content security policy of every preview page: inline
// script and style only, images, fonts and media only from data: and blob:,
// and nothing else — no fetch, XHR, WebSocket, EventSource, beacon, worker,
// frame, object, form submission or <base>. It is sent as a response header
// and repeated as the document's first element.
const HTMLPreviewCSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
	"img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; " +
	"frame-src 'none'; child-src 'none'; worker-src 'none'; object-src 'none'; manifest-src 'none'; " +
	"form-action 'none'; base-uri 'none'"

// HTMLPreviewSandbox is the CSP sandbox directive sent with the preview
// document (a header only: browsers ignore it in a meta element). Without
// allow-modals, allow-popups, allow-forms, allow-downloads, allow-top-navigation
// or allow-pointer-lock, the page and every frame in it cannot open dialogs or
// windows, submit forms, download or navigate other contexts. allow-same-origin
// only keeps the page's own in-memory storage working; its origin is the
// preview's one document and the connect-src above still forbids requests.
const HTMLPreviewSandbox = "sandbox allow-scripts allow-same-origin"

// HTMLPreviewContentRules are WebKit content-blocker rules applied to every
// preview page as a second layer under the CSP: every load is blocked except
// data:, blob: and about: URLs and the preview document itself.
const HTMLPreviewContentRules = `[` +
	`{"trigger":{"url-filter":".*"},"action":{"type":"block"}},` +
	`{"trigger":{"url-filter":"^data:"},"action":{"type":"ignore-previous-rules"}},` +
	`{"trigger":{"url-filter":"^blob:"},"action":{"type":"ignore-previous-rules"}},` +
	`{"trigger":{"url-filter":"^about:"},"action":{"type":"ignore-previous-rules"}},` +
	`{"trigger":{"url-filter":"^alva-html://preview/","resource-type":["document"]},"action":{"type":"ignore-previous-rules"}}` +
	`]`

// htmlPreviewPrefix opens the preview document. The policy is the first thing
// the parser sees, before any of the model's text, so nothing the model writes
// can precede or loosen it (a later policy can only narrow it further). The
// model's text follows inside <body>: a full document's <html>, <head> and
// <!DOCTYPE> there are ignored by the parser while its styles and scripts still
// apply, and its own <meta http-equiv> is ignored outside <head>.
const htmlPreviewPrefix = `<!DOCTYPE html><html><head><meta charset="utf-8">` +
	`<meta http-equiv="Content-Security-Policy" content="` + HTMLPreviewCSP + `">` +
	`<meta name="referrer" content="no-referrer"></head><body>`

// HTMLPreviewDocument wraps a checked block's source in the offline preview
// document. It is the only document a preview page loads.
func HTMLPreviewDocument(source string) string {
	return htmlPreviewPrefix + source + "\n</body></html>"
}
