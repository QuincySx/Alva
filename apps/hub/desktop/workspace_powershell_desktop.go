// INPUT: A line of PowerShell source and the previous line's lexer state.
// OUTPUT: Native MyGo syntax tokens, including multiline strings and block comments.
// POS: Read-only workspace highlighting for scripts, modules and data manifests.
//go:build desktop

package hubdesktop

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
)

var workspacePowerShell = &editor.Language{Name: "PowerShell", LineComment: "#", BlockComment: [2]string{"<#", "#>"}, Tokenizer: editor.TokenizerFunc(tokenizePowerShell)}

const (
	psNormal uint64 = iota
	psComment
	psSingle
	psDouble
	psHereSingle
	psHereDouble
)

func tokenizePowerShell(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
	add := func(end int, kind editor.TokenKind) { tokens = append(tokens, editor.Token{End: end, Kind: kind}) }
	for i := 0; i < len(line); {
		start := i
		switch state {
		case psComment:
			end := strings.Index(line[i:], "#>")
			if end < 0 {
				add(len(line), editor.TokenComment)
				return tokens, state
			}
			i += end + 2
			state = psNormal
			add(i, editor.TokenComment)
			continue
		case psHereSingle, psHereDouble:
			closing := "'@"
			if state == psHereDouble {
				closing = "\"@"
			}
			if i == 0 && strings.HasPrefix(line, closing) {
				i += 2
				state = psNormal
				add(i, editor.TokenString)
				continue
			}
			add(len(line), editor.TokenString)
			return tokens, state
		case psNormal:
			switch {
			case strings.HasPrefix(line[i:], "<#"):
				i += 2
				state = psComment
				add(i, editor.TokenComment)
				continue
			case line[i] == '#':
				add(len(line), editor.TokenComment)
				return tokens, state
			case line[i] == '@' && (strings.TrimRight(line[i:], " \t\r") == "@'" || strings.TrimRight(line[i:], " \t\r") == "@\""):
				if line[i+1] == '\'' {
					state = psHereSingle
				} else {
					state = psHereDouble
				}
				add(len(line), editor.TokenString)
				return tokens, state
			case line[i] == '\'' || line[i] == '"':
				if line[i] == '\'' {
					state = psSingle
				} else {
					state = psDouble
				}
				i++
			default:
				r, n := utf8.DecodeRuneInString(line[i:])
				i += n
				kind := editor.TokenText
				if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$' || r == '-' {
					for i < len(line) {
						r, n = utf8.DecodeRuneInString(line[i:])
						if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == ':') {
							break
						}
						i += n
					}
					kind = powerShellWord(line[start:i])
				}
				add(i, kind)
				continue
			}
		}
		quote := byte('\'')
		if state == psDouble {
			quote = '"'
		}
		for i < len(line) {
			ch := line[i]
			i++
			if ch == 0x60 && state == psDouble && i < len(line) {
				_, n := utf8.DecodeRuneInString(line[i:])
				i += n
				continue
			}
			if ch != quote {
				continue
			}
			if i < len(line) && line[i] == quote {
				i++
				continue
			}
			state = psNormal
			break
		}
		add(i, editor.TokenString)
	}
	return tokens, state
}

func powerShellWord(word string) editor.TokenKind {
	switch strings.ToLower(word) {
	case "begin", "break", "catch", "class", "continue", "data", "do", "dynamicparam", "else", "elseif", "end", "enum", "exit", "filter", "finally", "for", "foreach", "from", "function", "if", "in", "param", "process", "return", "switch", "throw", "trap", "try", "until", "using", "while":
		return editor.TokenKeyword
	case "$true", "$false", "$null":
		return editor.TokenConstant
	}
	switch {
	case word[0] == '$':
		return editor.TokenVariable
	case word[0] == '-':
		return editor.TokenAttribute
	case word[0] >= '0' && word[0] <= '9':
		return editor.TokenNumber
	case strings.ContainsRune(word, '-'):
		return editor.TokenFunction
	}
	return editor.TokenText
}
