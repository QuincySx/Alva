package translate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// ContextTurn is one recent conversation turn supplied to the helper model for
// pronoun and terminology disambiguation. Never pass full session history.
type ContextTurn struct {
	Role string // "user" | "assistant"
	Text string
}

// ContextBudget strictly caps how much recent conversation context is sent to
// the helper model so translation and prompt enhancement costs stay predictable.
type ContextBudget struct {
	MaxTurns int // 0..4 recent turns (default 2)
	MaxChars int // 0..2400 UTF-8 runes across all context turns (default 1200)
}

const (
	DefaultContextTurns = 2
	MaxContextTurns     = 4
	DefaultContextChars = 1200
	MaxContextChars     = 2400
)

// Normalized clamps a budget to safe cost ceilings. Zero values select defaults;
// negative MaxTurns explicitly disables context injection.
func (b ContextBudget) Normalized() ContextBudget {
	if b.MaxTurns < 0 {
		return ContextBudget{MaxTurns: 0, MaxChars: 0}
	}
	if b.MaxTurns == 0 && b.MaxChars == 0 {
		return ContextBudget{MaxTurns: DefaultContextTurns, MaxChars: DefaultContextChars}
	}
	if b.MaxTurns > MaxContextTurns {
		b.MaxTurns = MaxContextTurns
	}
	if b.MaxChars <= 0 {
		b.MaxChars = DefaultContextChars
	}
	if b.MaxChars > MaxContextChars {
		b.MaxChars = MaxContextChars
	}
	return b
}

// BuildBoundedContext formats at most budget.MaxTurns most recent turns within
// budget.MaxChars runes. Fenced code blocks inside historical turns are collapsed
// to "[code]" so bulky code snippets never consume the context budget.
func BuildBoundedContext(turns []ContextTurn, budget ContextBudget) string {
	b := budget.Normalized()
	if b.MaxTurns <= 0 || b.MaxChars <= 0 || len(turns) == 0 {
		return ""
	}
	// Take up to MaxTurns*2 messages (user+assistant pairs) from the tail.
	maxMsgs := b.MaxTurns * 2
	start := len(turns) - maxMsgs
	if start < 0 {
		start = 0
	}
	// Avoid starting on a dangling assistant reply from an earlier dropped turn.
	if start > 0 && start < len(turns)-1 && (strings.EqualFold(turns[start].Role, "assistant") || turns[start].Role == "Alva") {
		start++
	}
	tail := turns[start:]
	perMsgCap := min(360, max(120, b.MaxChars/max(1, len(tail))))

	var selected []string
	used := 0
	// Walk newest-to-oldest so the freshest context is always preserved.
	for i := len(tail) - 1; i >= 0; i-- {
		role := "User"
		if strings.EqualFold(tail[i].Role, "assistant") || tail[i].Role == "Alva" {
			role = "Assistant"
		}
		snippet := compactContextText(tail[i].Text, perMsgCap)
		if snippet == "" {
			continue
		}
		line := role + ": " + snippet
		lineRunes := len([]rune(line))
		if used+lineRunes+1 > b.MaxChars {
			remain := b.MaxChars - used - len([]rune(role)) - 4
			if remain < 24 {
				break
			}
			line = role + ": " + truncateRunes(snippet, remain) + "…"
			selected = append(selected, line)
			break
		}
		selected = append(selected, line)
		used += lineRunes + 1
	}
	// Restore chronological order (oldest -> newest).
	for i, j := 0, len(selected)-1; i < j; i, j = i+1, j-1 {
		selected[i], selected[j] = selected[j], selected[i]
	}
	return strings.Join(selected, "\n")
}

func compactContextText(text string, maxRunes int) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	// Collapse fenced code blocks before trimming whitespace.
	lines := strings.Split(text, "\n")
	var out []string
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if !inFence {
			if ch, n := leadingFence(trimmed); n >= 3 {
				inFence = true
				fenceChar, fenceLen = ch, n
				out = append(out, "[code]")
				continue
			}
			out = append(out, line)
			continue
		}
		if ch, n := leadingFence(trimmed); ch == fenceChar && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
			inFence = false
		}
	}
	flat := strings.Join(strings.Fields(strings.Join(out, " ")), " ")
	if len([]rune(flat)) <= maxRunes {
		return flat
	}
	return truncateRunes(flat, maxRunes) + "…"
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

// AssistMode identifies which channel preprocessing operation runs.
type AssistMode string

const (
	ModeTranslateZHToEN  AssistMode = "zh-en"
	ModeTranslateENToZH  AssistMode = "en-zh"
	ModePromptEnhance    AssistMode = "enhance"
	ModeTranslateEnhance AssistMode = "zh-en+enhance"
)

// AssistOptions configures one bounded-context channel preprocessing pass.
type AssistOptions struct {
	Translate     bool
	PromptEnhance bool
	Context       []ContextTurn
	Budget        ContextBudget
}

// ProcessInput runs the unified per-channel preprocessing pipeline (ZH->EN
// translation, prompt enhancement, or both in a single helper model call) while
// preserving all code blocks, inline code, URLs, file paths, and @references.
func (t *Translator) ProcessInput(ctx context.Context, text string, opts AssistOptions) (string, bool, error) {
	if strings.TrimSpace(text) == "" || (!opts.Translate && !opts.PromptEnhance) {
		return text, false, nil
	}
	needsTrans := opts.Translate && NeedsTranslation(text, DirZHToEN)
	var mode AssistMode
	switch {
	case needsTrans && opts.PromptEnhance:
		mode = ModeTranslateEnhance
	case needsTrans:
		mode = ModeTranslateZHToEN
	case opts.PromptEnhance:
		mode = ModePromptEnhance
	default:
		return text, false, nil
	}

	ctxSnippet := BuildBoundedContext(opts.Context, opts.Budget)
	key := assistCacheKey(mode, text, ctxSnippet, t.Glossary)
	if cached, ok := t.Cache.Get(key); ok {
		return cached, true, nil
	}
	if t.Backend == nil {
		return "", false, errors.New("channel assist backend is not configured")
	}

	masked, tokens := Protect(text)
	dir := DirZHToEN
	if mode == ModePromptEnhance {
		dir = Direction(ModePromptEnhance)
	} else if mode == ModeTranslateEnhance {
		dir = Direction(ModeTranslateEnhance)
	}
	out, err := t.Backend.Translate(ctx, Request{
		Direction: dir,
		Text:      masked,
		Context:   ctxSnippet,
		Glossary:  t.Glossary,
	})
	if err != nil {
		return "", false, err
	}
	restored, ok := Restore(out, tokens)
	if !ok {
		return "", false, errors.New("channel assist altered protected code or path placeholders")
	}
	t.Cache.Put(key, restored)
	// Also seed the plain ZH->EN lookup key when translating so user-bubble
	// "查看发给模型的提示词" resolves directly in O(1).
	if mode == ModeTranslateZHToEN || mode == ModeTranslateEnhance {
		t.Cache.Put(CacheKey(DirZHToEN, text, t.Glossary), restored)
	} else if mode == ModePromptEnhance {
		t.Cache.Put(CacheKey(Direction(ModePromptEnhance), text, t.Glossary), restored)
	}
	return restored, true, nil
}

// TranslateOutputWithContext translates an English assistant reply into Chinese
// using a strictly bounded context snippet for terminology consistency.
func (t *Translator) TranslateOutputWithContext(ctx context.Context, text string, contextTurns []ContextTurn, budget ContextBudget) (string, bool, error) {
	if !NeedsTranslation(text, DirENToZH) {
		return text, false, nil
	}
	ctxSnippet := BuildBoundedContext(contextTurns, budget)
	key := CacheKey(DirENToZH, text, t.Glossary)
	if cached, ok := t.Cache.Get(key); ok {
		return cached, true, nil
	}
	if t.Backend == nil {
		return "", false, errors.New("translation backend is not configured")
	}
	masked, tokens := Protect(text)
	chunks := splitMaskedChunks(masked, 2400)
	translatedChunks := make([]string, len(chunks))
	for i, chunk := range chunks {
		if !chunkHasTranslatableProse(chunk, DirENToZH) {
			translatedChunks[i] = chunk
			continue
		}
		out, err := t.Backend.Translate(ctx, Request{
			Direction: DirENToZH,
			Text:      chunk,
			Context:   ctxSnippet,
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

func assistCacheKey(mode AssistMode, text, ctxSnippet string, glossary []string) string {
	h := sha256.New()
	h.Write([]byte(mode))
	h.Write([]byte{0})
	for _, g := range glossary {
		h.Write([]byte(strings.TrimSpace(g)))
		h.Write([]byte{','})
	}
	h.Write([]byte{0})
	h.Write([]byte(ctxSnippet))
	h.Write([]byte{0})
	h.Write([]byte(text))
	return hex.EncodeToString(h.Sum(nil))
}
