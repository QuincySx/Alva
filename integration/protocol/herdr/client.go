// Package herdr reads a classic herdr or herdr-core terminal over a local
// process or an explicitly selected OpenSSH connection.
package herdr

import (
	"context"
	"errors"
	"io"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/platform/system/ghosttyvt"
)

type Terminal struct {
	ID, Title, Status string
	CoreName          string // explicit hc name, independent of the mutable screen title
	Identity          string // opaque backend identity, never a display name
}

type Screen = ghosttyvt.Screen
type Run = ghosttyvt.Run

type runner func(context.Context, []string, func(io.Reader, io.Writer) error) error

type Client struct {
	core bool
	run  runner
}

func New(backend, host string) (*Client, error) {
	if backend != "herdr" && backend != "hc" {
		return nil, errors.New("请选择 herdr 或 hc")
	}
	if host != "" && !validHost(host) {
		return nil, errors.New("请输入 SSH 主机别名、主机名或 user@host")
	}
	return &Client{core: backend == "hc", run: commandRunner(backend, host)}, nil
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
}

func (c *Client) List(ctx context.Context) ([]Terminal, error) {
	list := classicList
	if c.core {
		list = coreList
	}
	items, err := list(ctx, c.run)
	if err != nil {
		return nil, err
	}
	for i, t := range items {
		if t.ID == "" || len(t.ID) > 256 || t.ID != clean(t.ID) || t.Identity == "" {
			return nil, errors.New("无法确认终端身份")
		}
		items[i].Title, items[i].Status = clean(t.Title), clean(t.Status)
	}
	return items, nil
}
func (c *Client) Watch(ctx context.Context, t Terminal, emit func(Screen)) error {
	watch := classicWatch
	if c.core {
		watch = coreWatch
	}
	return watch(ctx, c.run, t, func(s Screen) {
		for i, l := range s.Lines {
			s.Lines[i] = clean(l)
		}
		emit(s)
	})
}

// Control keeps one verified input stream open for the duration of a grant.
// When non-nil, onReady runs once after the grant and before the first input.
// The caller owns keyboard encoding. Bytes travel only over the child stdin.
func (c *Client) Control(ctx context.Context, t Terminal, input <-chan []byte, onReady func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input == nil {
		return errors.New("缺少终端输入流")
	}
	if c.core {
		return coreControl(ctx, c.run, t, input, onReady)
	}
	return classicControl(ctx, c.run, t, input, onReady)
}
