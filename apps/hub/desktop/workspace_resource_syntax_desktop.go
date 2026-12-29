//go:build desktop

package hubdesktop

import (
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func workspaceSourceLanguage(name, text string) *editor.Language {
	if projectfiles.IsMarkdown(name, "") {
		return editor.LanguageNamed("markdown")
	}
	base := strings.ToLower(filepath.Base(name))
	switch base {
	case "go.mod", "go.work":
		return workspaceGoModuleLanguage
	case "go.sum", "go.work.sum":
		return editor.LanguageNamed("go")
	case ".clang-tidy", ".clangd", ".yamllint":
		return editor.LanguageNamed("yaml")
	case ".gitmodules":
		return editor.LanguageNamed("ini")
	case ".zprofile", ".zshenv", ".bash_login", ".bash_logout":
		return editor.LanguageNamed("sh")
	}
	switch {
	case base == "dockerfile", base == "containerfile", strings.HasPrefix(base, "dockerfile."), strings.HasPrefix(base, "containerfile."):
		return editor.LanguageNamed("dockerfile")
	case base == "makefile", base == "gnumakefile", strings.HasPrefix(base, "makefile."):
		return editor.LanguageNamed("makefile")
	}
	switch filepath.Ext(base) {
	case ".ps1", ".psm1", ".psd1":
		return workspacePowerShell
	case ".psql", ".pgsql":
		return editor.LanguageNamed("sql")
	}
	if lang := editor.LanguageForText(name, text); lang != nil {
		return lang
	}
	switch filepath.Ext(base) {
	case ".jsonl", ".ndjson", ".jsonc":
		return editor.LanguageNamed("json")
	case ".svg", ".plist", ".xhtml":
		return editor.LanguageNamed("xml")
	case ".astro":
		return editor.LanguageNamed("html")
	case ".env":
		return editor.LanguageNamed("sh")
	}
	if detected := detectCodeLanguageFromContent(text); detected != "" {
		return editor.LanguageNamed(detected)
	}
	return nil
}

var workspaceGoModuleLanguage = &editor.Language{
	Name: "Go module", LineComment: "//", TabSize: 4, HardTabs: true,
	Tokenizer: editor.TokenizerFunc(tokenizeWorkspaceGoModule),
}

func tokenizeWorkspaceGoModule(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
	goLexer := editor.LanguageNamed("go").Tokenizer
	trimmed := strings.TrimLeft(line, " \t")
	word := trimmed
	if i := strings.IndexAny(trimmed, " \t("); i >= 0 {
		word = trimmed[:i]
	}
	if state != 0 {
		return goLexer.Tokenize(line, state, tokens)
	}
	switch word {
	case "module", "go", "toolchain", "godebug", "require", "exclude", "replace", "retract", "use", "tool", "ignore":
		start := len(line) - len(trimmed)
		if start > 0 {
			tokens = append(tokens, editor.Token{End: start, Kind: editor.TokenText})
		}
		end := start + len(word)
		tokens = append(tokens, editor.Token{End: end, Kind: editor.TokenKeyword})
		rest, next := goLexer.Tokenize(line[end:], state, nil)
		for _, token := range rest {
			token.End += end
			tokens = append(tokens, token)
		}
		return tokens, next
	default:
		return goLexer.Tokenize(line, state, tokens)
	}
}

func workspaceSyntaxTheme(t *ui.Theme, id string) *editor.Theme {
	style := editor.DefaultTheme(t)
	for kind := range style.Tokens {
		style.Tokens[kind].Color = t.Text
	}
	for _, kind := range []editor.TokenKind{editor.TokenKeyword, editor.TokenType, editor.TokenConstant, editor.TokenTag, editor.TokenMeta, editor.TokenLink, editor.TokenHeading, editor.TokenProperty} {
		style.Tokens[kind].Color = t.Accent
	}
	for _, kind := range []editor.TokenKind{editor.TokenString, editor.TokenRegexp, editor.TokenInserted, editor.TokenCode} {
		style.Tokens[kind].Color = t.Success
	}
	for _, kind := range []editor.TokenKind{editor.TokenNumber, editor.TokenEscape, editor.TokenAttribute} {
		style.Tokens[kind].Color = t.Warning
	}
	style.Tokens[editor.TokenComment].Color = t.TextMuted
	style.Tokens[editor.TokenPunctuation].Color = t.TextMuted
	style.Tokens[editor.TokenDeleted].Color = t.Danger
	style.Tokens[editor.TokenInvalid].Color = t.Danger
	if v, ok := codePalettes[id]; ok {
		colors := v.light
		if t.Dark {
			colors = v.dark
		}
		for i, kinds := range [][]editor.TokenKind{
			{editor.TokenKeyword, editor.TokenTag, editor.TokenMeta, editor.TokenLink, editor.TokenHeading},
			{editor.TokenString, editor.TokenRegexp, editor.TokenCode},
			{editor.TokenNumber, editor.TokenEscape, editor.TokenAttribute},
			{editor.TokenType, editor.TokenConstant, editor.TokenProperty},
		} {
			color := ui.Hex(colors[i])
			for _, kind := range kinds {
				style.Tokens[kind].Color = color
			}
		}
	}
	return style
}
