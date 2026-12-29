package translate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// Request describes one masked prose translation or prompt-assist call.
type Request struct {
	Direction Direction
	Text      string
	Context   string // optional strictly-bounded recent conversation snippet
	Glossary  []string
}

// Backend executes one translation request on already-masked prose.
type Backend interface {
	Translate(ctx context.Context, req Request) (string, error)
}

// ModelBackend implements Backend on top of any portable abi.LanguageModel.
type ModelBackend struct {
	Model abi.LanguageModel
}

func (b ModelBackend) Translate(ctx context.Context, req Request) (string, error) {
	if b.Model == nil {
		return "", errors.New("translation model is not configured")
	}
	system := buildSystemPrompt(req.Direction, req.Glossary)
	userContent := req.Text
	if strings.TrimSpace(req.Context) != "" {
		userContent = "<recent_context>\n" + req.Context + "\n</recent_context>\n\n<input>\n" + req.Text + "\n</input>"
	}
	temp := 0.0
	modelReq := abi.ModelRequest{
		Messages: []wire.Message{
			wire.TextMessage(wire.RoleSystem, system),
			wire.TextMessage(wire.RoleUser, userContent),
		},
		Config: wire.ModelConfig{
			Temperature: &temp,
		},
	}
	var sb strings.Builder
	err := b.Model.Stream(ctx, modelReq, func(chunk wire.StreamChunk) error {
		if chunk.Text != "" {
			sb.WriteString(chunk.Text)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(sb.String())
	if out == "" {
		return "", errors.New("translator returned empty output")
	}
	return out, nil
}

func buildSystemPrompt(dir Direction, glossary []string) string {
	var b strings.Builder
	switch dir {
	case DirZHToEN:
		b.WriteString("You are a precise technical translator for software engineering prompts. Translate the <input> Chinese text into clear, idiomatic, concise English.\n")
	case DirENToZH:
		b.WriteString("You are a precise technical translator for software engineering answers. Translate the <input> English text into clear, idiomatic, concise Simplified Chinese.\n")
	case Direction(ModePromptEnhance):
		b.WriteString("You are a precise prompt editor helping fix voice-IME transcription errors and polish software engineering prompts. Repair homophones/typos (using <recent_context> and glossary for project/technical terms), fix punctuation, remove spoken filler words, and organize <input> into a clear, concise, actionable prompt in the SAME language as <input>, without inventing requirements or changing intent.\n")
	case Direction(ModeTranslateEnhance):
		b.WriteString("You are a senior software engineering prompt editor and translator. Translate the user's <input> into clear, idiomatic, concise, well-structured English ready for a coding agent, clarifying ambiguous pronouns using <recent_context> without inventing new requirements.\n")
	default:
		b.WriteString("Translate the <input> text accurately.\n")
	}
	b.WriteString("Strict rules:\n")
	b.WriteString("1. If <recent_context> is provided, use it ONLY to disambiguate references, pronouns, and terminology; NEVER translate or repeat <recent_context>.\n")
	b.WriteString("2. Preserve every placeholder token like ⟦ALVA_KEEP_0⟧, ⟦ALVA_KEEP_1⟧ EXACTLY character-for-character and keep each token exactly once in its natural position.\n")
	b.WriteString("3. Preserve all Markdown structure (headings, lists, tables, blockquotes, emphasis, line breaks).\n")
	b.WriteString("4. Keep programming identifiers, CLI flags, API names, error codes, and technical terms accurate.\n")
	if len(glossary) > 0 {
		var clean []string
		for _, term := range glossary {
			if t := strings.TrimSpace(term); t != "" {
				clean = append(clean, t)
			}
		}
		if len(clean) > 0 {
			b.WriteString("5. Keep these project terms untranslated verbatim: ")
			b.WriteString(strings.Join(clean, ", "))
			b.WriteString(".\n")
		}
	}
	b.WriteString("Output ONLY the final transformed <input> text with no XML tags, preamble, explanation, or surrounding quotes.")
	return b.String()
}

// Cache stores deterministic SHA-256 keyed translations in memory with optional
// bounded JSON disk persistence so repeated views/turns stay identical and free.
type Cache struct {
	mu      sync.RWMutex
	path    string
	maxSize int
	entries map[string]string
	order   []string
}

type diskCachePayload struct {
	Entries map[string]string `json:"entries"`
	Order   []string          `json:"order,omitempty"`
}

func NewCache(path string, maxSize int) *Cache {
	if maxSize <= 0 {
		maxSize = 512
	}
	c := &Cache{
		path:    path,
		maxSize: maxSize,
		entries: make(map[string]string),
	}
	c.load()
	return c
}

func CacheKey(dir Direction, text string, glossary []string) string {
	h := sha256.New()
	h.Write([]byte(dir))
	h.Write([]byte{0})
	for _, g := range glossary {
		h.Write([]byte(strings.TrimSpace(g)))
		h.Write([]byte{','})
	}
	h.Write([]byte{0})
	h.Write([]byte(text))
	return hex.EncodeToString(h.Sum(nil))
}

func (c *Cache) Get(key string) (string, bool) {
	if c == nil || key == "" {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *Cache) Put(key, value string) {
	if c == nil || key == "" || value == "" {
		return
	}
	c.mu.Lock()
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
	}
	c.entries[key] = value
	for len(c.order) > c.maxSize {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	snap := diskCachePayload{
		Entries: make(map[string]string, len(c.entries)),
		Order:   append([]string(nil), c.order...),
	}
	for k, v := range c.entries {
		snap.Entries[k] = v
	}
	path := c.path
	c.mu.Unlock()
	if path == "" {
		return
	}
	_ = saveDiskCache(path, snap)
}

func (c *Cache) load() {
	if c.path == "" {
		return
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var payload diskCachePayload
	if json.Unmarshal(raw, &payload) != nil || len(payload.Entries) == 0 {
		return
	}
	for k, v := range payload.Entries {
		c.entries[k] = v
	}
	if len(payload.Order) > 0 {
		for _, k := range payload.Order {
			if _, ok := c.entries[k]; ok {
				c.order = append(c.order, k)
			}
		}
	} else {
		for k := range c.entries {
			c.order = append(c.order, k)
		}
	}
}

func saveDiskCache(path string, payload diskCachePayload) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Translator coordinates protection, caching, chunking, and backend invocation.
type Translator struct {
	Backend  Backend
	Cache    *Cache
	Glossary []string
}

// Translate translates text in the given direction while keeping all code
// blocks, inline code, URLs, paths, and @references verbatim. Returns
// (result, translated, err) where translated==false means the text did not
// require translation and was returned unchanged.
func (t *Translator) Translate(ctx context.Context, dir Direction, text string) (string, bool, error) {
	if !NeedsTranslation(text, dir) {
		return text, false, nil
	}
	key := CacheKey(dir, text, t.Glossary)
	if cached, ok := t.Cache.Get(key); ok {
		return cached, true, nil
	}
	if t.Backend == nil {
		return "", false, errors.New("translation backend is not configured")
	}

	masked, tokens := Protect(text)
	// For long responses, split at blank-line boundaries into bounded chunks so
	// translation stays fast and avoids output truncation.
	chunks := splitMaskedChunks(masked, 2400)
	translatedChunks := make([]string, len(chunks))
	for i, chunk := range chunks {
		if !chunkHasTranslatableProse(chunk, dir) {
			translatedChunks[i] = chunk
			continue
		}
		out, err := t.Backend.Translate(ctx, Request{
			Direction: dir,
			Text:      chunk,
			Glossary:  t.Glossary,
		})
		if err != nil {
			return "", false, err
		}
		translatedChunks[i] = out
	}
	joined := strings.Join(translatedChunks, "\n\n")
	restored, ok := Restore(joined, tokens)
	if !ok {
		return "", false, errors.New("translation altered protected code or path placeholders")
	}
	t.Cache.Put(key, restored)
	return restored, true, nil
}

func splitMaskedChunks(masked string, maxBytes int) []string {
	if len(masked) <= maxBytes {
		return []string{masked}
	}
	paras := strings.Split(masked, "\n\n")
	var chunks []string
	var cur strings.Builder
	for _, p := range paras {
		if cur.Len() > 0 && cur.Len()+2+len(p) > maxBytes {
			chunks = append(chunks, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(p)
	}
	if cur.Len() > 0 {
		chunks = append(chunks, cur.String())
	}
	return chunks
}

func chunkHasTranslatableProse(chunk string, dir Direction) bool {
	// Remove placeholder tokens before checking whether this chunk has prose.
	cleaned := chunk
	for {
		start := strings.Index(cleaned, "⟦ALVA_KEEP_")
		if start < 0 {
			break
		}
		end := strings.Index(cleaned[start:], "⟧")
		if end < 0 {
			break
		}
		cleaned = cleaned[:start] + " " + cleaned[start+end+len("⟧"):]
	}
	cjk, latin := countScripts(cleaned)
	if dir == DirZHToEN {
		return cjk > 0
	}
	return latin >= 4 && latin >= cjk
}
