package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/QuincySx/Alva/apps/smallpen"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet("alva-smallpen "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)

	root := fs.String("root", ".", "workspace root directory")
	pkg := fs.String("pkg", "", "relative path to *.smallpen package")
	asJSON := fs.Bool("json", false, "output JSON")

	var (
		appearance string
		targetKind string
		target     string
		body       string
		author     string
		reviewID   string
		reopen     bool
		name       string
		pageRel    string
		dark       bool
	)
	switch cmd {
	case "tokens":
		fs.StringVar(&appearance, "appearance", "", "light or dark")
	case "preview-html":
		fs.StringVar(&pageRel, "page", "", "relative page path inside package")
		fs.BoolVar(&dark, "dark", false, "render dark appearance")
	case "review-add":
		fs.StringVar(&targetKind, "target-kind", "page", "page, component, token, or package")
		fs.StringVar(&target, "target", "package", "target identifier")
		fs.StringVar(&body, "body", "", "review note text")
		fs.StringVar(&author, "author", "", "optional author")
	case "review-resolve":
		fs.StringVar(&reviewID, "id", "", "review note ID")
		fs.BoolVar(&reopen, "reopen", false, "reopen instead of resolving")
	case "init":
		fs.StringVar(&name, "name", "design", "starter package name")
	}

	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	switch cmd {
	case "discover":
		pkgs, err := smallpen.Discover(*root)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, pkgs)
		}
		for _, p := range pkgs {
			fmt.Fprintf(stdout, "%s\t%s\tpages=%d components=%d tokens=%d reviews=%d\n", p.RelPath, p.Title, p.PageCount, p.ComponentCount, p.TokenCount, p.OpenReviewCount)
		}
		return 0

	case "inspect":
		detail, err := smallpen.Inspect(*root, *pkg)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, detail)
		}
		fmt.Fprintf(stdout, "%s (%s)\npages=%d components=%d tokens=%d open_reviews=%d\n",
			detail.Summary.Title, detail.Summary.RelPath, detail.Summary.PageCount, detail.Summary.ComponentCount, detail.Summary.TokenCount, detail.Summary.OpenReviewCount)
		return 0

	case "tokens":
		detail, err := smallpen.Inspect(*root, *pkg)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		list := detail.Tokens.Light
		if strings.EqualFold(strings.TrimSpace(appearance), "dark") {
			list = detail.Tokens.Dark
		}
		if *asJSON {
			if strings.TrimSpace(appearance) == "" {
				return writeJSON(stdout, stderr, detail.Tokens)
			}
			return writeJSON(stdout, stderr, list)
		}
		for _, tok := range list {
			fmt.Fprintf(stdout, "%s\t%s\t%s\n", tok.Category, tok.Name, tok.Value)
		}
		return 0

	case "components":
		detail, err := smallpen.Inspect(*root, *pkg)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, detail.Components)
		}
		for _, comp := range detail.Components {
			fmt.Fprintf(stdout, "%s\t%s\tprops=%d variants=%d\n", comp.Name, comp.RelPath, len(comp.Props), len(comp.Variants))
		}
		return 0

	case "pages":
		detail, err := smallpen.Inspect(*root, *pkg)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, detail.Pages)
		}
		for _, pg := range detail.Pages {
			fmt.Fprintf(stdout, "%s\t%s\t%s\n", pg.Group, pg.Name, pg.RelPath)
		}
		return 0

	case "preview-html":
		htmlDoc, err := smallpen.RenderPagePreviewHTML(*root, *pkg, pageRel, dark)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, map[string]string{"html": htmlDoc})
		}
		_, _ = io.WriteString(stdout, htmlDoc)
		return 0

	case "review-list":
		reviews, err := smallpen.ListReviews(*root, *pkg)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, reviews)
		}
		for _, r := range reviews {
			status := "open"
			if r.Resolved {
				status = "resolved"
			}
			fmt.Fprintf(stdout, "%s\t%s\t[%s:%s]\t%s\n", r.ID, status, r.TargetKind, r.Target, r.Body)
		}
		return 0

	case "review-add":
		note, err := smallpen.AddReview(*root, *pkg, targetKind, target, body, author)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, note)
		}
		fmt.Fprintf(stdout, "%s\n", note.ID)
		return 0

	case "review-resolve":
		note, err := smallpen.ResolveReview(*root, *pkg, reviewID, !reopen)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, note)
		}
		fmt.Fprintf(stdout, "%s\tresolved=%v\n", note.ID, note.Resolved)
		return 0

	case "init":
		summary, err := smallpen.InitStarter(*root, name)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, summary)
		}
		fmt.Fprintf(stdout, "%s\n", summary.RelPath)
		return 0

	case "digest":
		d, err := smallpen.Digest(*root)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, stderr, map[string]string{"digest": d})
		}
		fmt.Fprintln(stdout, d)
		return 0

	case "mcp":
		if err := smallpen.ServeMCP(ctx, *root, stdin, stdout); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0

	default:
		printUsage(stderr)
		return 2
	}
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: alva-smallpen <discover|inspect|tokens|components|pages|preview-html|review-list|review-add|review-resolve|init|digest|mcp> [flags]")
}
