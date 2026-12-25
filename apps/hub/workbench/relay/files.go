package relay

import (
	"context"
	"path"
	"strings"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
	"github.com/QuincySx/Alva/apps/projectfiles"
)

// The host pins the shared root for the invitation, across reconnections.
// Never serialize a File (contains a host directory) or an OS error.
type fileRow struct {
	Name   string `json:"name"`
	Folder bool   `json:"folder"`
}
type fileReply struct {
	body      []byte
	Type      string    `json:"type"`
	Request   uint64    `json:"request"`
	Revision  string    `json:"revision,omitempty"`
	Rows      []fileRow `json:"rows,omitempty"`
	Text      string    `json:"text,omitempty"`
	More      bool      `json:"more,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	Binary    bool      `json:"binary,omitempty"`
	Unchanged bool      `json:"unchanged,omitempty"`
	Problem   string    `json:"problem,omitempty"`
}

const fileRows = 100

func browse(ctx context.Context, b *projectfiles.Browser, a action) fileReply {
	fail := fileReply{Type: "files", Request: a.Request, Problem: "项目文件不可用"}
	if b == nil || !projectpath.Valid(a.Path) || a.Offset < 0 || a.Offset >= projectfiles.DirectoryReadLimit || a.Offset%fileRows != 0 {
		return fail
	}
	// Hidden files and directories are never part of a relay grant.
	if a.Path != "." && (strings.HasPrefix(a.Path, ".") || strings.Contains(a.Path, "/.")) {
		return fail
	}
	out := fileReply{Type: "files", Request: a.Request}
	if a.Type == "preview" {
		if _, err := b.DirectoryRevision(ctx, path.Dir(a.Path)); err != nil {
			return fail
		}
		pin, err := b.Pin(ctx, a.Path)
		if err != nil {
			return fail
		}
		out.Revision = pin.Revision
		if a.Revision == pin.Revision {
			out.Unchanged = true
			return out
		}
		page, err := b.Read(ctx, pin, 0)
		if err != nil {
			return fail
		}
		out.Binary, out.Truncated = page.Binary, page.HasMore
		if !page.Binary {
			if a.channels {
				out.body = page.Data
			} else {
				out.Text = string(page.Data)
			}
		}
		return out
	}
	rev, err := b.DirectoryRevision(ctx, a.Path)
	if err != nil {
		return fail
	}
	if a.Revision == rev {
		out.Unchanged = true
		return out
	}
	list, err := b.List(ctx, a.Path)
	if err != nil {
		return fail
	}
	out.Revision, out.Truncated = list.Revision, list.Truncated
	skip := a.Offset
	for _, entry := range list.Entries {
		if entry.Unavailable != "" || strings.HasPrefix(entry.Name, ".") {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		if len(out.Rows) == fileRows {
			out.More = true
			break
		}
		out.Rows = append(out.Rows, fileRow{entry.Name, entry.Directory})
	}
	return out
}
