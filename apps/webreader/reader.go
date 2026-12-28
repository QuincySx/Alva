package webreader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const maxDocumentBytes = 1 << 20

// Link is a visible hyperlink from a document.
type Link struct {
	Title   string
	Address string
}

// Document is the readable text and links at Address after redirects.
type Document struct {
	Address string
	Title   string
	Text    string
	Links   []Link
}

// NormalizeURL accepts HTTP(S) addresses, defaulting a bare host to HTTPS.
func NormalizeURL(address string) (string, bool) {
	address = strings.TrimSpace(address)
	if address == "" || len(address) > 4096 || strings.ContainsRune(address, '\\') || strings.ContainsFunc(address, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "", false
	}
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	if port := u.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return "", false
		}
	}
	return u.String(), true
}

// Read fetches one bounded HTTP(S) page and returns its final address and readable content.
func Read(ctx context.Context, address string) (Document, error) {
	target, ok := NormalizeURL(address)
	if !ok {
		return Document{}, errors.New("请输入 HTTP 或 HTTPS 网址")
	}
	client := http.Client{Timeout: 18 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if _, ok := NormalizeURL(req.URL.String()); !ok || len(via) >= 8 {
			return errors.New("网页重定向不可用")
		}
		req.Header.Del("Referer")
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Document{}, err
	}
	req.Header.Set("Accept", "text/html, text/plain;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return Document{}, errors.New("无法连接网页，请检查地址或网络")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Document{}, fmt.Errorf("网页返回 HTTP %d", resp.StatusCode)
	}
	contentType := resp.Header.Get("Content-Type")
	kind, _, contentTypeErr := mime.ParseMediaType(contentType)
	if contentType != "" && contentTypeErr != nil {
		return Document{}, errors.New("网页内容类型无效")
	}
	if kind != "" && kind != "text/plain" && kind != "text/html" && kind != "application/xhtml+xml" {
		return Document{}, errors.New("此地址没有返回可阅读的网页或文本")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil {
		return Document{}, errors.New("读取网页失败")
	}
	if len(raw) > maxDocumentBytes {
		return Document{}, errors.New("网页超过 1 MiB 阅读上限")
	}
	source, err := charset.NewReader(bytes.NewReader(raw), contentType)
	if err != nil {
		return Document{}, errors.New("无法读取网页编码")
	}
	data, err := io.ReadAll(io.LimitReader(source, maxDocumentBytes+1))
	if err != nil {
		return Document{}, errors.New("读取网页失败")
	}
	if len(data) > maxDocumentBytes {
		return Document{}, errors.New("网页超过 1 MiB 阅读上限")
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	doc := Document{Address: resp.Request.URL.String()}
	if kind == "text/plain" {
		doc.Text = strings.TrimSpace(string(data))
		return doc, nil
	}
	node, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return doc, errors.New("无法解析网页")
	}
	var body strings.Builder
	var collect func(*html.Node, *strings.Builder)
	collect = func(n *html.Node, b *strings.Builder) {
		if n.Type == html.TextNode {
			b.WriteString(strings.Map(func(r rune) rune {
				if unicode.IsSpace(r) || r == 0 {
					return ' '
				}
				return r
			}, n.Data))
			return
		}
		block := false
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "template", "noscript", "svg", "iframe":
				return
			case "title":
				var title strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					collect(c, &title)
				}
				doc.Title = strings.Join(strings.Fields(title.String()), " ")
				return
			case "p", "br", "div", "li", "article", "h1", "h2", "h3", "h4", "section":
				block = n.Data != "br"
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
			case "a":
				var text strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					collect(c, &text)
				}
				label := strings.Join(strings.Fields(text.String()), " ")
				for _, attr := range n.Attr {
					if b == &body && attr.Key == "href" && label != "" && len(doc.Links) < 128 {
						dest, e := resp.Request.URL.Parse(attr.Val)
						if e != nil || (dest.Scheme != "http" && dest.Scheme != "https") {
							continue
						}
						if link, ok := NormalizeURL(dest.String()); ok {
							doc.Links = append(doc.Links, Link{Title: label, Address: link})
							// Preserve link positions until the whole line is known.
							// Input text cannot contain this marker.
							b.WriteByte(0)
							return
						}
						break
					}
				}
				b.WriteString(text.String())
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collect(c, b)
		}
		if block && b.Len() > 0 {
			b.WriteByte('\n')
		}
	}
	collect(node, &body)
	var lines []string
	nextLink := 0
	for line := range strings.SplitSeq(body.String(), "\n") {
		// Navigation-only lines already have actionable rows. Inline links
		// remain part of their sentence, even when several share one line.
		if count := strings.Count(line, "\x00"); count > 0 {
			first := nextLink
			nextLink += count
			if strings.TrimSpace(strings.ReplaceAll(line, "\x00", "")) == "" {
				continue
			}
			var inline strings.Builder
			for i, part := range strings.Split(line, "\x00") {
				if i > 0 {
					inline.WriteString(doc.Links[first+i-1].Title)
				}
				inline.WriteString(part)
			}
			line = inline.String()
		}
		if t := strings.Join(strings.Fields(line), " "); t != "" {
			lines = append(lines, t)
		}
	}
	doc.Text = strings.Join(lines, "\n\n")
	return doc, nil
}
