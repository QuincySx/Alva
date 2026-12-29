// Package translate provides an optional, code-safe bidirectional ZH<->EN
// translation layer over any portable abi.LanguageModel.
//
// Fenced code blocks (including alva-ui / mermaid), inline code spans, URLs,
// file paths, and @references are masked with deterministic placeholders before
// translation and verified on restoration so technical syntax is never altered.
package translate

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Direction specifies translation direction.
type Direction string

const (
	DirZHToEN Direction = "zh-en"
	DirENToZH Direction = "en-zh"
)

// ProtectedToken records one verbatim span replaced by a placeholder.
type ProtectedToken struct {
	Placeholder string
	Original    string
}

var (
	// Inline code spans: single or double backtick spans without newlines.
	reInlineCode = regexp.MustCompile("``[^`\r\n]+``|`[^`\r\n]+`")
	// Explicit URLs.
	reURL = regexp.MustCompile(`\b(?:https?|wss?|file)://[^\s<>)\]"'，。！？；：、]+`)
	// @file / @symbol references.
	reAtRef = regexp.MustCompile(`(^|[\s(（\[【])(@[A-Za-z0-9_./:-]+)`)
	// Unix/relative file paths containing at least one slash and a plausible segment.
	reFilePath = regexp.MustCompile(`(^|[\s(（\[【:,，。！？；])((?:\.\.?/|/)?[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+(?:\.[A-Za-z0-9_-]+)?)`)
)

// Protect masks fenced code blocks, inline code, URLs, @references, and file
// paths with opaque placeholders (`⟦ALVA_KEEP_N⟧`) so a translator model only
// sees natural-language prose.
func Protect(text string) (string, []ProtectedToken) {
	if text == "" {
		return "", nil
	}
	var tokens []ProtectedToken
	addToken := func(orig string) string {
		ph := fmt.Sprintf("⟦ALVA_KEEP_%d⟧", len(tokens))
		tokens = append(tokens, ProtectedToken{Placeholder: ph, Original: orig})
		return ph
	}

	// Pass 1: Protect fenced code blocks line-by-line (handles ``` and ~~~).
	lines := strings.Split(text, "\n")
	var outLines []string
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	var fenceBuf []string
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if !inFence {
			if ch, n := leadingFence(trimmed); n >= 3 {
				inFence = true
				fenceChar, fenceLen = ch, n
				fenceBuf = []string{line}
				continue
			}
			outLines = append(outLines, line)
			continue
		}
		fenceBuf = append(fenceBuf, line)
		if ch, n := leadingFence(trimmed); ch == fenceChar && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
			inFence = false
			outLines = append(outLines, addToken(strings.Join(fenceBuf, "\n")))
			fenceBuf = nil
		}
	}
	if inFence && len(fenceBuf) > 0 {
		// Unclosed fence at EOF: still protect it verbatim.
		outLines = append(outLines, addToken(strings.Join(fenceBuf, "\n")))
	}
	masked := strings.Join(outLines, "\n")

	// Pass 2: Protect inline code spans.
	masked = reInlineCode.ReplaceAllStringFunc(masked, func(match string) string {
		return addToken(match)
	})

	// Pass 3: Protect URLs.
	masked = reURL.ReplaceAllStringFunc(masked, func(match string) string {
		return addToken(match)
	})

	// Pass 4: Protect @references.
	masked = reAtRef.ReplaceAllStringFunc(masked, func(match string) string {
		sub := reAtRef.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		return sub[1] + addToken(sub[2])
	})

	// Pass 5: Protect file paths (skip already-created placeholders).
	masked = reFilePath.ReplaceAllStringFunc(masked, func(match string) string {
		sub := reFilePath.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		candidate := sub[2]
		if strings.Contains(candidate, "ALVA_KEEP_") {
			return match
		}
		// Avoid masking simple ratios like "2/3" or dates like "2026/12/29".
		if isAllDigitsAndSlashes(candidate) {
			return match
		}
		return sub[1] + addToken(candidate)
	})

	return masked, tokens
}

func leadingFence(trimmed string) (byte, int) {
	if len(trimmed) < 3 {
		return 0, 0
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	return ch, n
}

func isAllDigitsAndSlashes(s string) bool {
	for _, r := range s {
		if r != '/' && r != '-' && r != '.' && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// Restore substitutes all placeholders back with their exact original spans.
// It returns ok=false if any placeholder was dropped or duplicated by the model.
func Restore(translated string, tokens []ProtectedToken) (string, bool) {
	if len(tokens) == 0 {
		return translated, true
	}
	out := translated
	// Replace in reverse index order so ALVA_KEEP_10 never collides with ALVA_KEEP_1.
	for i := len(tokens) - 1; i >= 0; i-- {
		tok := tokens[i]
		if strings.Count(out, tok.Placeholder) != 1 {
			return "", false
		}
		out = strings.Replace(out, tok.Placeholder, tok.Original, 1)
	}
	return out, true
}

// StripPlaceholders removes placeholder tokens for language-detection heuristics.
func stripPlaceholders(s string, tokens []ProtectedToken) string {
	out := s
	for i := len(tokens) - 1; i >= 0; i-- {
		out = strings.ReplaceAll(out, tokens[i].Placeholder, " ")
	}
	return out
}

// NeedsTranslation reports whether the unprotected natural-language prose of
// text actually needs translation in the requested direction.
func NeedsTranslation(text string, dir Direction) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	masked, tokens := Protect(text)
	prose := stripPlaceholders(masked, tokens)
	cjk, latin := countScripts(prose)
	switch dir {
	case DirZHToEN:
		return cjk > 0
	case DirENToZH:
		// Only translate responses with meaningful English prose where Latin
		// characters clearly dominate over CJK characters.
		return latin >= 12 && latin > cjk*2
	default:
		return false
	}
}

func countScripts(s string) (cjk, latin int) {
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			cjk++
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			latin++
		}
	}
	return cjk, latin
}
