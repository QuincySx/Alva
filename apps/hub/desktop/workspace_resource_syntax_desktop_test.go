// INPUT: Real project source files, read-only resource tabs, MyGo tokenizers, and headless frames.
// OUTPUT: Coverage of source highlighting for common extensions, special names, shebangs, and plain text fallback.
// POS: [L7 Hub UI test] Exercises the actual project tree and source viewer with disposable files.
//go:build desktop

package hubdesktop

import (
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestWorkspaceProjectSourceUsesNativeLanguage(t *testing.T) {
	cases := []struct {
		path, source, language, word string
		token                        editor.TokenKind
	}{
		{"build.ps1", "function Build { Get-Item $Path }\n", "PowerShell", "function", editor.TokenKeyword},
		{"view.m", "#import <Foundation/Foundation.h>\n", "C++", "#import", editor.TokenMeta},
		{"main.GO", "package main\n", "Go", "package", editor.TokenKeyword},
		{"types.ts", "type Item = { count: number };\n", "TypeScript", "number", editor.TokenType},
		{"Widget.tsx", "export const Widget = () => <div/>;\n", "TypeScript", "export", editor.TokenKeyword},
		{"tool.MJS", "const tool = 'open';\n", "JavaScript", "const", editor.TokenKeyword},
		{"build.py", "def build():\n    return True\n", "Python", "def", editor.TokenKeyword},
		{"Main.java", "public class Main {}\n", "Java", "class", editor.TokenKeyword},
		{"module.c", "int module(void) { return 2; }\n", "C", "return", editor.TokenKeyword},
		{"module.h", "typedef struct Module Module;\n", "C", "typedef", editor.TokenKeyword},
		{"tree.cpp", "namespace tree { class Node {}; }\n", "C++", "namespace", editor.TokenKeyword},
		{"tree.hpp", "template<class T> class Node {};\n", "C++", "template", editor.TokenKeyword},
		{"query.sql", "select name from catalog;\n", "SQL", "select", editor.TokenKeyword},
		{"schema.pgsql", "SELECT count(*) FROM example;\n", "SQL", "SELECT", editor.TokenKeyword},
		{"main.rs", "pub fn main() { let value = 42; }\n", "Rust", "fn", editor.TokenKeyword},
		{"build.kts", "val count = 1\n", "Kotlin", "val", editor.TokenKeyword},
		{"main.scala", "object Main extends App {}\n", "Scala", "object", editor.TokenKeyword},
		{"main.swift", "func work() {}\n", "Swift", "func", editor.TokenKeyword},
		{"main.dart", "import 'dart:math';\n", "Dart", "import", editor.TokenKeyword},
		{"Main.cs", "namespace Sample { class Main {} }\n", "C#", "namespace", editor.TokenKeyword},
		{"build.sh", "export NAME=sample\n", "Shell", "export", editor.TokenKeyword},
		{"data.R", "adjust <- function(x) x + 1\n", "R", "function", editor.TokenKeyword},
		{"Gemfile", "require 'bundler'\n", "Ruby", "require", editor.TokenKeyword},
		{"init.lua", "local value = 2\n", "Lua", "local", editor.TokenKeyword},
		{"index.php", "<?php echo 'example';\n", "PHP", "echo", editor.TokenKeyword},
		{"data.jsonc", "{\"enabled\": true}\n", "JSON", "true", editor.TokenConstant},
		{"data.xml", "<record value=\"example\"/>\n", "XML", "record", editor.TokenTag},
		{"index.html", "<article>Example</article>\n", "HTML", "article", editor.TokenTag},
		{"icon.svg", "<svg><path d=\"M0 0\"/></svg>\n", "XML", "path", editor.TokenTag},
		{"view.svelte", "<script>let active = true;</script>\n", "Svelte", "let", editor.TokenKeyword},
		{"style.scss", "main { display: block; }\n", "CSS", "display", editor.TokenProperty},
		{"config.yml", "ready: true\n", "YAML", "true", editor.TokenConstant},
		{".clangd", "Enabled: true\n", "YAML", "true", editor.TokenConstant},
		{"settings.ini", "enabled=true\n", "TOML", "true", editor.TokenConstant},
		{"settings.toml", "threads = 8\n", "TOML", "8", editor.TokenNumber},
		{"service.proto", "syntax = \"proto3\";\n", "Protobuf", "syntax", editor.TokenKeyword},
		{"schema.gql", "query Example { name }\n", "GraphQL", "query", editor.TokenKeyword},
		{"main.zig", "pub fn main() void {}\n", "Zig", "pub", editor.TokenKeyword},
		{"package.nix", "let example = true; in example\n", "Nix", "let", editor.TokenKeyword},
		{"main.tf", "resource \"example\" \"test\" {}\n", "HCL", "resource", editor.TokenKeyword},
		{"README", "# Heading in source\n", "Markdown", "Heading", editor.TokenHeading},
		{"change.patch", "@@ -1,1 +1,1 @@\n-old text\n+new text\n", "Diff", "new text", editor.TokenInserted},
		{"view.html.erb", "<% if enabled %>ready<% end %>\n", "ERB", "if", editor.TokenKeyword},
		{"render.yaml.j2", "{% if enabled %}\nready: true\n{% endif %}\n", "Jinja", "if", editor.TokenKeyword},
		{"Dockerfile.dev", "FROM alpine\nRUN echo test\n", "Dockerfile", "FROM", editor.TokenKeyword},
		{"Containerfile.prod", "FROM alpine\n", "Dockerfile", "FROM", editor.TokenKeyword},
		{"Makefile.local", "include rules.mk\n", "Makefile", "include", editor.TokenKeyword},
		{"go.mod", "module example.org/test\n\ngo 1.27\n", "Go module", "module", editor.TokenKeyword},
		{"probe", "#!/usr/bin/env -S python3 -u\nreturn '你好'\n", "Python", "return", editor.TokenKeyword},
		{"scratch.unknown", "\t未知格式\r\n\n保留最后一行", "", "", editor.TokenText},
	}
	p, session := resourcePageFixture(t)
	files := make(map[string]string, len(cases))
	for _, item := range cases {
		files[item.path] = item.source
	}
	writeResourceFiles(t, session.Workspace, files)
	tester := resourceTester(p, 880, 160+len(cases)*30)
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == len(cases) })
	for _, item := range cases {
		t.Run(item.path, func(t *testing.T) {
			connectionClick(t, tester, "Open resource "+item.path)
			settleResource(t, p, tester, func() bool {
				return !p.resources.loading && p.resources.page.Body.Title == item.path && p.resources.code != nil
			})
			code := p.resources.code
			var shown strings.Builder
			if _, err := code.Buffer.WriteTo(&shown); err != nil || shown.String() != item.source ||
				!code.ReadOnly || code.LineNumbers != editor.LineNumbersOn {
				t.Fatalf("source viewer changed loaded text: got %q (%v)", shown.String(), err)
			}
			lang := code.Buffer.Language()
			if item.language == "" {
				if lang != nil {
					t.Fatalf("unknown source unexpectedly highlighted as %s", lang.Name)
				}
				return
			}
			if lang == nil || lang.Name != item.language || lang.Tokenizer == nil {
				t.Fatalf("source language = %v, want %s with tokenizer", lang, item.language)
			}
			var state uint64
			for line := range strings.SplitSeq(item.source, "\n") {
				var tokens []editor.Token
				tokens, state = lang.Tokenizer.Tokenize(line, state, nil)
				start := 0
				for _, token := range tokens {
					if token.Kind == item.token && strings.Contains(line[start:token.End], item.word) {
						fg := code.Theme.TokenColor(token.Kind)
						bounds, found := tester.Find("Actual resource bytes")
						if fg == code.Theme.TokenColor(editor.TokenText) || !found ||
							!workspaceFileCodeColorPresent(tester, bounds, color.RGBA{R: fg.R, G: fg.G, B: fg.B, A: fg.A}) {
							t.Fatalf("%q token did not paint with a distinct color in the source reader", item.word)
						}
						return
					}
					start = token.End
				}
			}
			t.Fatalf("%q did not have expected native token kind %v", item.word, item.token)
		})
	}
}

func TestWorkspacePowerShellHighlightsAcrossLines(t *testing.T) {
	var state uint64
	for _, row := range []struct {
		line, word string
		kind       editor.TokenKind
	}{
		{"<# a", " a", editor.TokenComment},
		{"b #> Get-Item $Path", "Get-Item", editor.TokenFunction},
		{"@'", "@'", editor.TokenString},
		{"$literal", "$literal", editor.TokenString},
		{"'@", "'@", editor.TokenString},
		{"IF ($true) { return $env:HOME }", "$env:HOME", editor.TokenVariable},
	} {
		tokens, next := workspacePowerShell.Tokenizer.Tokenize(row.line, state, nil)
		state = next
		want := strings.Index(row.line, row.word)
		start := 0
		matched := false
		for _, tok := range tokens {
			if start <= want && tok.End >= want+len(row.word) && tok.Kind == row.kind {
				matched = true
			}
			start = tok.End
		}
		if !matched {
			t.Fatalf("no %v at %q in %q: %+v", row.kind, row.word, row.line, tokens)
		}
	}
	if state != 0 {
		t.Fatal("reader stayed inside a closed string")
	}
}
