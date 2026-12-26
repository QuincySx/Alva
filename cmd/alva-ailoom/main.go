package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/QuincySx/Alva/apps/ailoom"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "alva-ailoom:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: alva-ailoom <init|list|search|read|write|pin|digest|mcp> [--root dir] [--json]")
	}
	cmd := args[0]
	fs := flag.NewFlagSet("alva-ailoom "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "explicit project root directory")
	asJSON := fs.Bool("json", false, "output structured JSON")
	title := fs.String("title", "", "note title (write)")
	content := fs.String("content", "", "note content (write; omit to read stdin)")
	unpin := fs.Bool("unpin", false, "unpin instead of pin (pin)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	printJSON := func(v any) error {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	switch cmd {
	case "init":
		note, err := ailoom.Init(*root)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(note)
		}
		_, err = fmt.Fprintf(stdout, "%s\t%s\n", note.Path, note.Title)
		return err
	case "list":
		items, err := ailoom.List(*root)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(items)
		}
		for _, item := range items {
			mark := " "
			if item.Pinned {
				mark = "*"
			}
			if _, err := fmt.Fprintf(stdout, "%s %s\t%s\n", mark, item.Path, item.Title); err != nil {
				return err
			}
		}
		return nil
	case "search":
		if fs.NArg() < 1 {
			return errors.New("search requires query")
		}
		hits, err := ailoom.Search(*root, strings.Join(fs.Args(), " "))
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(hits)
		}
		for _, hit := range hits {
			if _, err := fmt.Fprintf(stdout, "%s:%d\t%s\n", hit.Path, hit.Line, hit.Snippet); err != nil {
				return err
			}
		}
		return nil
	case "read":
		if fs.NArg() != 1 {
			return errors.New("read requires exactly one relative note path")
		}
		note, err := ailoom.Read(*root, fs.Arg(0))
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(note)
		}
		_, err = io.WriteString(stdout, note.Content)
		return err
	case "write":
		if fs.NArg() != 1 {
			return errors.New("write requires exactly one relative note path")
		}
		body := *content
		if body == "" {
			raw, err := io.ReadAll(io.LimitReader(stdin, ailoom.MaxFileBytes+1))
			if err != nil {
				return err
			}
			body = string(raw)
		}
		note, err := ailoom.Write(*root, fs.Arg(0), *title, body)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(note)
		}
		_, err = fmt.Fprintf(stdout, "%s\t%s\n", note.Path, note.SHA256)
		return err
	case "pin":
		if fs.NArg() != 1 {
			return errors.New("pin requires exactly one relative note path")
		}
		if err := ailoom.SetPinned(*root, fs.Arg(0), !*unpin); err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]any{"path": fs.Arg(0), "pinned": !*unpin})
		}
		_, err := fmt.Fprintf(stdout, "%s pinned=%t\n", fs.Arg(0), !*unpin)
		return err
	case "digest":
		digest, err := ailoom.Digest(*root)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]string{"digest": digest})
		}
		_, err = fmt.Fprintln(stdout, digest)
		return err
	case "mcp":
		return ailoom.ServeMCP(ctx, *root, stdin, stdout)
	default:
		return fmt.Errorf("unknown subcommand: %s", cmd)
	}
}
