package herdr

import (
	"context"
	"encoding/json"
	"io"
)

// ExchangeDocument uses the same handshake, bounds and response checks as
// terminal attachments. The caller owns the explicitly selected hc transport.
// A nil update only reads. Writes are conditional on the observed version.
func ExchangeDocument(ctx context.Context, reader io.Reader, writer io.Writer, name string, update json.RawMessage) (json.RawMessage, error) {
	run := streamRunner(reader, writer)
	var doc struct {
		Version uint64
		Value   json.RawMessage
	}
	err := coreConnect(ctx, run, false, func(c *coreConn) error {
		if err := c.call("doc.get", map[string]string{"name": name}, &doc); err != nil {
			return err
		}
		if update == nil {
			return nil
		}
		var result struct{}
		if err := c.call("doc.set", map[string]any{"name": name, "version": doc.Version, "value": update}, &result); err != nil {
			return err
		}
		doc.Value = update
		return nil
	})
	return doc.Value, err
}

func streamRunner(reader io.Reader, writer io.Writer) runner {
	return func(ctx context.Context, _ []string, use func(io.Reader, io.Writer) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return use(reader, writer)
	}
}

// ShellDirectories accepts only the original foreground shell. A subprocess
// such as an editor may have changed its own directory independently.
func ShellDirectories(ctx context.Context, reader io.Reader, writer io.Writer, names []string) (map[string]string, error) {
	dirs := map[string]string{}
	err := coreConnect(ctx, streamRunner(reader, writer), false, func(c *coreConn) error {
		for _, name := range names {
			var t struct {
				Name, State string
				PID         int
				Foreground  struct {
					PID int
					Cwd string
				}
			}
			err := c.call("terminal.get", map[string]string{"terminal": name}, &t)
			if err == errCoreChanged {
				continue
			}
			if err != nil {
				return err
			}
			if t.Name == name && t.State == "live" && t.PID > 0 && t.PID == t.Foreground.PID && t.Foreground.Cwd != "" {
				dirs[name] = t.Foreground.Cwd
			}
		}
		return nil
	})
	return dirs, err
}
