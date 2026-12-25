// Package toolcalling translates explicitly selected model dialects into
// ordinary Alva tool calls. It never runs a tool or grants permissions.
package toolcalling

import (
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"encoding/xml"
	"regexp"
	"strings"

	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const maxMarkup = 128 << 10
const maxCalls = 16

type invocation struct {
	Name      string         `json:"name"`
	Arguments jsontext.Value `json:"arguments"`
}

// Only a complete response consisting entirely of known calls is eligible.
// Never mine arbitrary prose, markdown examples or reasoning for commands.
func parse(text string, tools []wire.ToolDefinition, hermes bool) []wire.ToolCall {
	if len(text) > maxMarkup {
		return nil
	}
	text = strings.TrimSpace(text)
	var items []invocation
	switch {
	case hermes && strings.HasPrefix(text, "<tool_call>"):
		for text != "" {
			if len(items) >= maxCalls || !strings.HasPrefix(text, "<tool_call>") {
				return nil
			}
			body, tail, ok := strings.Cut(text[len("<tool_call>"):], "</tool_call>")
			var item invocation
			if !ok || json.Unmarshal([]byte(body), &item, json.RejectUnknownMembers(true)) != nil {
				return nil
			}
			items = append(items, item)
			text = strings.TrimSpace(tail)
		}
	case strings.HasPrefix(text, "<｜tool▁calls▁begin｜>"):
		const begin = "<｜tool▁calls▁begin｜>"
		const end = "<｜tool▁calls▁end｜>"
		if !strings.HasSuffix(text, end) {
			return nil
		}
		text = strings.TrimSpace(text[len(begin) : len(text)-len(end)])
		for text != "" {
			const start = "<｜tool▁call▁begin｜>function<｜tool▁sep｜>"
			if len(items) >= maxCalls || !strings.HasPrefix(text, start) {
				return nil
			}
			body, tail, ok := strings.Cut(text[len(start):], "<｜tool▁call▁end｜>")
			name, args, found := strings.Cut(strings.TrimSpace(body), "\n")
			args = strings.TrimSpace(args)
			if !ok || !found || !strings.HasPrefix(args, "```json\n") || !strings.HasSuffix(args, "\n```") || len(args) < 12 {
				return nil
			}
			items = append(items, invocation{strings.TrimSpace(name), []byte(strings.TrimSpace(args[8 : len(args)-4]))})
			text = strings.TrimSpace(tail)
		}
	default:
		items = parseDSML(text)
	}
	if len(items) == 0 || len(items) > maxCalls {
		return nil
	}
	known := map[string]bool{}
	for _, d := range tools {
		known[d.Name] = true
	}
	out := make([]wire.ToolCall, 0, len(items))
	seen := map[string]bool{}
	for _, v := range items {
		if !known[v.Name] || v.Arguments.Kind() != '{' || !wire.ValidJSON(v.Arguments) {
			return nil
		}
		if err := v.Arguments.Compact(); err != nil {
			return nil
		}
		key := v.Name + "\x00" + string(v.Arguments)
		if seen[key] {
			return nil
		}
		seen[key] = true
		out = append(out, wire.ToolCall{ID: "call_" + rand.Text(), Name: v.Name, Arguments: v.Arguments})
	}
	return out
}

var tag = regexp.MustCompile(`^[<＜]\s*(/?)\s*[｜|]{1,2}\s*DSML\s*[｜|]{1,2}\s*(calls|function_calls|invoke|parameter)([^<>＜＞]*)[>＞]`)

// Read only the three DSML tags. Parameter text is literal (including "&"
// and comparison operators), not a document to unescape or recursively parse.
func take(s *string, kind string) (map[string]string, bool) {
	m := tag.FindStringSubmatch(*s)
	if m == nil || m[1]+m[2] != kind {
		return nil, false
	}
	if strings.TrimSpace(m[3]) == "" {
		*s = (*s)[len(m[0]):]
		return nil, true
	}
	if kind == "calls" || kind == "function_calls" || strings.HasPrefix(kind, "/") {
		return nil, false
	}
	dec := xml.NewDecoder(strings.NewReader("<x" + m[3] + "/>"))
	tok, err := dec.Token()
	start, ok := tok.(xml.StartElement)
	if err != nil || !ok {
		return nil, false
	}
	attrs := map[string]string{}
	for _, a := range start.Attr {
		if _, seen := attrs[a.Name.Local]; seen || a.Name.Space != "" {
			return nil, false
		}
		attrs[a.Name.Local] = a.Value
	}
	*s = (*s)[len(m[0]):]
	return attrs, true
}

var closeParam = regexp.MustCompile(`[<＜]\s*/\s*[｜|]{1,2}\s*DSML\s*[｜|]{1,2}\s*parameter\s*[>＞]`)

func parseDSML(s string) []invocation {
	root := "calls"
	if _, ok := take(&s, root); !ok {
		root = "function_calls"
		if _, ok := take(&s, root); !ok {
			return nil
		}
	}
	var calls []invocation
	for {
		s = strings.TrimSpace(s)
		if _, ok := take(&s, "/"+root); ok {
			if s != "" {
				return nil
			}
			return calls
		}
		attrs, ok := take(&s, "invoke")
		if !ok || len(attrs) != 1 || attrs["name"] == "" || len(calls) >= maxCalls {
			return nil
		}
		args := map[string]jsontext.Value{}
		for {
			s = strings.TrimSpace(s)
			if _, ok := take(&s, "/invoke"); ok {
				break
			}
			p, ok := take(&s, "parameter")
			name := p["name"]
			if !ok || (len(p) != 1 && (len(p) != 2 || p["string"] == "")) || name == "" || args[name] != nil || len(args) >= 128 {
				return nil
			}
			pos := closeParam.FindStringIndex(s)
			if pos == nil {
				return nil
			}
			value := s[:pos[0]]
			s = s[pos[1]:]
			switch p["string"] {
			case "", "true":
				args[name], _ = json.Marshal(value)
			case "false":
				if !wire.ValidJSON([]byte(value)) {
					return nil
				}
				args[name] = []byte(value)
			default:
				return nil
			}
		}
		b, err := json.Marshal(args, json.Deterministic(true))
		if err != nil {
			return nil
		}
		calls = append(calls, invocation{attrs["name"], b})
	}
}
