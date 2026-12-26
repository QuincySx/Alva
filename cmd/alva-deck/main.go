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

	"github.com/QuincySx/Alva/apps/artideck"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "alva-deck: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	defaultRoot := "."
	// Allow global --root before the subcommand as well as after.
	for len(args) > 0 {
		switch {
		case args[0] == "--root" && len(args) >= 2:
			defaultRoot = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--root="):
			defaultRoot = strings.TrimPrefix(args[0], "--root=")
			args = args[1:]
		default:
			goto dispatch
		}
	}

dispatch:
	if len(args) == 0 {
		printUsage(stderr)
		return errors.New("subcommand required")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "help", "-h", "--help":
		printUsage(stdout)
		return nil
	case "init-demo":
		return cmdInitDemo(defaultRoot, rest, stdout, stderr)
	case "list":
		return cmdList(defaultRoot, rest, stdout, stderr)
	case "read":
		return cmdRead(defaultRoot, rest, stdout, stderr)
	case "write":
		return cmdWrite(defaultRoot, rest, stdin, stdout, stderr)
	case "feedback":
		return cmdFeedback(ctx, defaultRoot, rest, stdin, stdout, stderr)
	case "panel-view":
		return cmdPanelView(defaultRoot, rest, stdout, stderr)
	case "preview-html":
		return cmdPreviewHTML(defaultRoot, rest, stdout, stderr)
	case "digest":
		return cmdDigest(defaultRoot, rest, stdout, stderr)
	case "mcp":
		return cmdMCP(ctx, defaultRoot, rest, stdin, stdout, stderr)
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown subcommand %q", sub)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: alva-deck [--root <dir>] <command> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintln(w, "  init-demo   Create 4 starter artifacts (artboard, decision, whiteboard, report)")
	fmt.Fprintln(w, "  list        List artifacts in .alva-deck/")
	fmt.Fprintln(w, "  read        Read one artifact by --id")
	fmt.Fprintln(w, "  write       Validate and write an artifact JSON from --file or stdin")
	fmt.Fprintln(w, "  feedback    Read, --save, wait, ack, apply, or list feedback events")
	fmt.Fprintln(w, "  panel-view    Output declarative alva.panel.v1 JSON view")
	fmt.Fprintln(w, "  preview-html  Output self-contained offline HTML5 preview for --id")
	fmt.Fprintln(w, "  digest        Compute SHA-256 digest of .alva-deck/ state")
	fmt.Fprintln(w, "  mcp         Run stdio JSON-RPC 2.0 MCP server")
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func readInput(filePath string, stdin io.Reader) ([]byte, error) {
	if strings.TrimSpace(filePath) != "" {
		return os.ReadFile(filePath)
	}
	return io.ReadAll(io.LimitReader(stdin, artideck.MaxFileSize+1))
}

func cmdInitDemo(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("init-demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	items, err := artideck.InitDemo(*root)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, items)
	}
	for _, it := range items {
		fmt.Fprintf(stdout, "%s\t%s\t%s\n", it.ID, it.Kind, it.Title)
	}
	return nil
}

func cmdList(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	items, err := artideck.List(*root)
	if err != nil {
		return err
	}
	if items == nil {
		items = []artideck.ArtifactSummary{}
	}
	if *asJSON {
		return writeJSON(stdout, items)
	}
	for _, it := range items {
		status := "pending"
		if it.Submitted {
			status = "submitted"
		}
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\n", it.ID, it.Kind, status, it.Title)
	}
	return nil
}

func cmdRead(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	id := fs.String("id", "", "artifact id")
	_ = fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetID := strings.TrimSpace(*id)
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
	}
	if targetID == "" {
		return errors.New("read requires --id <id>")
	}
	a, err := artideck.Read(*root, targetID)
	if err != nil {
		return err
	}
	return writeJSON(stdout, a)
}

func cmdWrite(defaultRoot string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("write", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	filePath := fs.String("file", "", "input JSON file (default stdin)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := readInput(*filePath, stdin)
	if err != nil {
		return err
	}
	var a artideck.Artifact
	if err := json.Unmarshal(raw, &a); err != nil {
		return fmt.Errorf("decode artifact JSON: %w", err)
	}
	written, err := artideck.Write(*root, a)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, written)
	}
	fmt.Fprintf(stdout, "%s\t%s\t%s\n", written.ID, written.Kind, written.Title)
	return nil
}

func cmdPanelView(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("panel-view", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	_ = fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	view, err := artideck.PanelView(*root)
	if err != nil {
		return err
	}
	return writeJSON(stdout, view)
}

func cmdPreviewHTML(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("preview-html", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	id := fs.String("id", "", "artifact id")
	dark := fs.Bool("dark", false, "render dark appearance")
	asJSON := fs.Bool("json", false, "output JSON wrapper")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetID := strings.TrimSpace(*id)
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
	}
	if targetID == "" {
		return errors.New("preview-html requires --id <id>")
	}
	a, err := artideck.Read(*root, targetID)
	if err != nil {
		return err
	}
	htmlDoc, err := artideck.RenderArtifactPreviewHTML(a, *dark)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, map[string]string{"html": htmlDoc})
	}
	_, err = io.WriteString(stdout, htmlDoc)
	return err
}

func cmdFeedback(ctx context.Context, defaultRoot string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "wait":
			return cmdFeedbackWait(ctx, defaultRoot, args[1:], stdout, stderr)
		case "ack":
			return cmdFeedbackAck(defaultRoot, args[1:], stdout, stderr)
		case "apply":
			return cmdFeedbackApply(defaultRoot, args[1:], stdout, stderr)
		case "list":
			return cmdFeedbackList(defaultRoot, args[1:], stdout, stderr)
		}
	}

	fs := flag.NewFlagSet("feedback", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	id := fs.String("id", "", "artifact id")
	save := fs.Bool("save", false, "save feedback JSON from --file or stdin")
	filePath := fs.String("file", "", "feedback JSON file (default stdin when --save)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetID := strings.TrimSpace(*id)
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
	}

	if *save {
		raw, err := readInput(*filePath, stdin)
		if err != nil {
			return err
		}
		var fb artideck.Feedback
		if err := json.Unmarshal(raw, &fb); err != nil {
			return fmt.Errorf("decode feedback JSON: %w", err)
		}
		if strings.TrimSpace(fb.ArtifactID) == "" {
			fb.ArtifactID = targetID
		}
		saved, err := artideck.SaveFeedback(*root, fb)
		if err != nil {
			return err
		}
		summary := ""
		if a, err := artideck.Read(*root, saved.ArtifactID); err == nil {
			summary = artideck.FormatFeedbackSummary(a, saved)
		}
		if *asJSON {
			return writeJSON(stdout, map[string]any{
				"artifact_id": saved.ArtifactID,
				"seq":         saved.Seq,
				"submitted":   true,
				"feedback":    saved,
				"summary":     summary,
			})
		}
		if summary != "" {
			fmt.Fprintln(stdout, summary)
		} else {
			fmt.Fprintf(stdout, "%s\tsubmitted\n", saved.ArtifactID)
		}
		return nil
	}

	if targetID == "" {
		return errors.New("feedback requires --id <id> or subcommand wait|ack|apply|list")
	}
	fb, found, err := artideck.ReadFeedback(*root, targetID)
	if err != nil {
		return err
	}
	summary := ""
	if found {
		if a, err := artideck.Read(*root, targetID); err == nil {
			summary = artideck.FormatFeedbackSummary(a, fb)
		}
	}
	if *asJSON {
		out := map[string]any{
			"artifact_id": targetID,
			"submitted":   found,
		}
		if found {
			out["feedback"] = fb
			out["summary"] = summary
		}
		return writeJSON(stdout, out)
	}
	if !found {
		fmt.Fprintf(stdout, "%s\tpending\n", targetID)
		return nil
	}
	if summary != "" {
		fmt.Fprintln(stdout, summary)
	} else {
		fmt.Fprintf(stdout, "%s\tsubmitted\n", targetID)
	}
	return nil
}

func cmdFeedbackWait(ctx context.Context, defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("feedback wait", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	id := fs.String("id", "", "artifact id")
	minSeq := fs.Uint64("min-seq", 0, "minimum feedback sequence")
	targetRev := fs.Uint64("target-revision", 0, "optional target artifact revision")
	timeoutMS := fs.Int("timeout-ms", artideck.DefaultWaitTimeoutMS, "wait timeout ms (0..20000)")
	autoAck := fs.Bool("auto-ack", false, "auto-acknowledge matched event")
	by := fs.String("by", "", "actor name")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetID := strings.TrimSpace(*id)
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
	}
	if targetID == "" {
		return errors.New("feedback wait requires --id <id>")
	}
	res, err := artideck.WaitFeedback(ctx, artideck.WaitRequest{
		Root:           *root,
		ArtifactID:     targetID,
		MinSeq:         *minSeq,
		TargetRevision: *targetRev,
		TimeoutMS:      *timeoutMS,
		AutoAck:        *autoAck,
		By:             *by,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "%s\t%s\tlatest=%d\tacked=%d\tapplied=%d\n", res.ArtifactID, res.Status, res.LatestSeq, res.AckedSeq, res.AppliedSeq)
	return nil
}

func cmdFeedbackAck(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("feedback ack", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	id := fs.String("id", "", "artifact id")
	seq := fs.Uint64("seq", 0, "feedback sequence")
	by := fs.String("by", "", "actor name")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetID := strings.TrimSpace(*id)
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
	}
	if targetID == "" || *seq == 0 {
		return errors.New("feedback ack requires --id <id> and --seq <n>")
	}
	st, err := artideck.AckFeedback(*root, targetID, *seq, *by)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, st)
	}
	fmt.Fprintf(stdout, "%s\tacked=%d\tapplied=%d\n", st.ArtifactID, st.AckedSeq, st.AppliedSeq)
	return nil
}

func cmdFeedbackApply(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("feedback apply", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	id := fs.String("id", "", "artifact id")
	seq := fs.Uint64("seq", 0, "feedback sequence")
	by := fs.String("by", "", "actor name")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetID := strings.TrimSpace(*id)
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
	}
	if targetID == "" || *seq == 0 {
		return errors.New("feedback apply requires --id <id> and --seq <n>")
	}
	st, err := artideck.ApplyFeedback(*root, targetID, *seq, *by)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, st)
	}
	fmt.Fprintf(stdout, "%s\tacked=%d\tapplied=%d\n", st.ArtifactID, st.AckedSeq, st.AppliedSeq)
	return nil
}

func cmdFeedbackList(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("feedback list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	id := fs.String("id", "", "artifact id")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetID := strings.TrimSpace(*id)
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
	}
	if targetID == "" {
		return errors.New("feedback list requires --id <id>")
	}
	events, err := artideck.ListFeedbackEvents(*root, targetID)
	if err != nil {
		return err
	}
	if events == nil {
		events = []artideck.FeedbackEvent{}
	}
	if *asJSON {
		return writeJSON(stdout, events)
	}
	for _, ev := range events {
		fmt.Fprintf(stdout, "%s\tseq=%d\t%s\t%s\n", ev.ArtifactID, ev.Seq, ev.State, ev.SubmittedAt)
	}
	return nil
}

func cmdDigest(defaultRoot string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("digest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := artideck.Digest(*root)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, map[string]string{"digest": d})
	}
	fmt.Fprintln(stdout, d)
	return nil
}

func cmdMCP(ctx context.Context, defaultRoot string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", defaultRoot, "workspace root directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return artideck.ServeMCP(ctx, *root, stdin, stdout)
}
