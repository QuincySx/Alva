// INPUT: encoding/json, errors, strings and engine JSONL events
// OUTPUT: Stateful vendor frames, tool displays, inclusive cache-aware usage and journal references with separately verified resume provenance
// POS: [integration / native external-engine adapter] Claude/Codex/Pi dialect mapping without hidden reasoning or raw tool bodies in product events
package process

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
)

type mapper struct {
	vendor, session, journal, failure, pending, current string
	done                                                bool
	piAborted                                           bool
	// Pi RPC must redact a bounded completed aggregate before publishing any
	// derived chunks. Print keeps the shared mapper text contract.
	piWholeMessage bool
	tools          map[string]string
	displays       map[string]*engine.ToolDisplay
	texts          map[string]string
	messageNo      int
	usage          engine.Usage

	// referenceSession is an authorized retained identity, not a native start.
	// It qualifies early failure/cancellation journals before a CLI header arrives.
	referenceSession string
}

func newMapper(vendor, journal string) *mapper {
	return &mapper{vendor: vendor, journal: journal, tools: make(map[string]string), displays: make(map[string]*engine.ToolDisplay), texts: make(map[string]string)}
}
func (m *mapper) reference() *engine.Reference {
	session := m.session
	if session == "" {
		session = m.referenceSession
	}
	return &engine.Reference{SessionID: session, URI: m.journal}
}
func decode(data []byte) map[string]json.RawMessage {
	var value map[string]json.RawMessage
	_ = json.Unmarshal(data, &value)
	return value
}
func str(value map[string]json.RawMessage, key string) string {
	var text string
	_ = json.Unmarshal(value[key], &text)
	return text
}
func boolean(value map[string]json.RawMessage, key string) bool {
	var result bool
	_ = json.Unmarshal(value[key], &result)
	return result
}
func number(value map[string]json.RawMessage, key string) uint64 {
	var result uint64
	_ = json.Unmarshal(value[key], &result)
	return result
}

// optionalNumber is a count the vendor may leave out: nil when the key is
// absent or not a count, so "not reported" stays distinct from zero.
func optionalNumber(value map[string]json.RawMessage, key string) *uint64 {
	raw, exists := value[key]
	if !exists {
		return nil
	}
	var result uint64
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	return &result
}

// inclusiveUsage folds vendor counts whose input excludes cache reads and
// writes (Claude, Pi) into the engine's inclusive usage. An overflowing sum
// keeps the plain counts and reports the cache as unknown.
func inclusiveUsage(input, output uint64, read, write *uint64) engine.Usage {
	usage := engine.Usage{InputTokens: input, OutputTokens: output}
	total := input
	for _, count := range []*uint64{read, write} {
		if count != nil {
			if ^uint64(0)-total < *count {
				return usage
			}
			total += *count
		}
	}
	usage.InputTokens, usage.CachedInputTokens, usage.CacheWriteInputTokens = total, read, write
	return usage
}
func (m *mapper) start(id string) ([]engine.Event, error) {
	if !nativeID.MatchString(id) {
		return nil, errors.New("vendor returned invalid native session identity")
	}
	if m.session != "" {
		if m.session != id {
			return nil, errors.New("vendor changed native session identity")
		}
		return nil, nil
	}
	m.session = id
	return []engine.Event{{Kind: engine.SessionStarted, SessionID: id}}, nil
}
func (m *mapper) messageID() string {
	if m.current == "" {
		m.messageNo++
		m.current = fmt.Sprintf("assistant-%d", m.messageNo)
	}
	return m.current
}
func (m *mapper) text(id, text string, complete bool) ([]engine.Event, error) {
	if id == "" {
		id = m.messageID()
	}
	if len(id) > 256 || len(text) > 1<<20 {
		return nil, errors.New("vendor message exceeds identity/text budget")
	}
	if complete {
		if len(text) > 16<<10 {
			return m.text(id, text, false)
		}
		m.texts[id] = text
		return chunkText(engine.Message, id, text), nil
	}
	previous := m.texts[id]
	if !strings.HasPrefix(text, previous) {
		return nil, errors.New("vendor cumulative message rewrote committed text")
	}
	m.texts[id] = text
	return chunkText(engine.MessageDelta, id, text[len(previous):]), nil
}
func chunkText(kind engine.Kind, id, text string) []engine.Event {
	if kind == engine.Message && len(text) > 16<<10 {
		kind = engine.MessageDelta
	}
	var result []engine.Event
	for len(text) > 0 {
		end := len(text)
		if end > 16<<10 {
			end = 16 << 10
			for end > 0 && (text[end]&0xc0) == 0x80 {
				end--
			}
		}
		result = append(result, engine.Event{Kind: kind, ID: id, Text: text[:end]})
		text = text[end:]
		if kind == engine.Message {
			break
		}
	}
	return result
}

// toolStart opens a call with the vendor's display of it (nil: other).
func (m *mapper) toolStart(id, name string, input json.RawMessage, display *engine.ToolDisplay) ([]engine.Event, error) {
	if id == "" || len(id) > 256 || name == "" || len(name) > 256 {
		return nil, errors.New("vendor tool identity missing or oversized")
	}
	if _, exists := m.tools[id]; exists {
		return nil, nil
	}
	m.tools[id] = name
	if len(input) > 16<<10 || !json.Valid(input) {
		input = nil
	}
	if display == nil {
		display = other()
	}
	m.displays[id] = display
	return []engine.Event{{Kind: engine.ToolStart, ID: id, Name: name, Input: input, Reference: m.reference(), Effect: engine.EffectUnknown, Display: engine.CloneToolDisplay(display)}}, nil
}

// toolEnd settles a call. Without a completed-item display it repeats the
// start display (result bodies are never copied into product history).
func (m *mapper) toolEnd(id, name string, isError bool, display *engine.ToolDisplay) ([]engine.Event, error) {
	var result []engine.Event
	if _, exists := m.tools[id]; !exists {
		start, err := m.toolStart(id, name, nil, nil)
		if err != nil {
			return nil, err
		}
		result = append(result, start...)
	}
	name = m.tools[id]
	if display == nil {
		display = settledDisplay(m.displays[id], isError)
	}
	delete(m.tools, id)
	delete(m.displays, id)
	return append(result, engine.Event{Kind: engine.ToolEnd, ID: id, Name: name, IsError: isError, Reference: m.reference(), Text: "工具的完整输出只保存在引擎的私有日志里，没有复制到对话中。", Display: display}), nil
}
func (m *mapper) mapLine(data []byte) ([]engine.Event, error) {
	if !json.Valid(data) {
		return nil, errors.New("external engine emitted malformed JSONL")
	}
	frame := decode(data)
	kind := str(frame, "type")
	if m.failure != "" {
		return nil, nil
	}
	if mapFrame := processDrivers[m.vendor].mapFrame; mapFrame != nil {
		return mapFrame(m, kind, frame)
	}
	return nil, nil
}

func boundedText(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return "External error exceeded metadata budget; inspect engine journal"
}
