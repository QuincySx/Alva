// Package workbench connects a single foreground view to a user-selected
// terminal. It has no Hub execution, model, or persistence side effects.
package workbench

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuincySx/Alva/integration/protocol/herdr"
)

type Config struct {
	Host    string // empty for local, otherwise a trusted SSH host or user@host
	Backend string // herdr or hc
}

type Terminal = herdr.Terminal
type Screen = herdr.Screen
type Run = herdr.Run

// Classic re-encodes visible cells and omits DECCKM. Text snapshots have
// the same limitation. Let the user choose SS3 for these viewers only.
func (cfg Config) ManualCursor(s Screen) bool {
	return cfg.Backend == "herdr" || s.Renderer == ""
}

func CursorModeLabel(application bool) string {
	if application {
		return "方向键 · 应用"
	}
	return "方向键 · 普通"
}

type Client interface {
	List(context.Context) ([]Terminal, error)
	Watch(context.Context, Terminal, func(Screen)) error
	Control(context.Context, Terminal, <-chan []byte, func()) error
}

type client struct {
	remote      Client
	mu          sync.Mutex
	view        context.Context
	target      Terminal
	ready       bool
	stopControl context.CancelFunc
}

// New validates the address only. List is the first explicit connection.
func New(cfg Config) (Client, error) {
	remote, err := herdr.New(cfg.Backend, cfg.Host)
	if err != nil {
		return nil, err
	}
	return &client{remote: remote}, nil
}

func (c *client) List(ctx context.Context) ([]Terminal, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return c.remote.List(ctx)
}

func (c *client) Watch(ctx context.Context, t Terminal, emit func(Screen)) error {
	return c.observe(ctx, t, func(ctx context.Context, ready func()) error {
		return c.remote.Watch(ctx, t, func(s Screen) {
			if ctx.Err() == nil {
				ready()
				emit(s)
			}
		})
	})
}

type VTEvent = herdr.VTEvent
type VTObserver interface {
	WatchVT(context.Context, Terminal, func(VTEvent) error) error
}

var ErrVTUnavailable = errors.New("终端不支持原生流")

func (c *client) WatchVT(ctx context.Context, t Terminal, emit func(VTEvent) error) error {
	v, ok := c.remote.(VTObserver)
	if !ok {
		return ErrVTUnavailable
	}
	return c.observe(ctx, t, func(ctx context.Context, ready func()) error {
		started := false
		err := v.WatchVT(ctx, t, func(e VTEvent) error {
			started = true
			if len(e.Data) > 0 {
				ready()
			}
			return emit(e)
		})
		if !started && herdr.VTUnsupported(err) {
			return ErrVTUnavailable
		}
		return err
	})
}
func (c *client) observe(ctx context.Context, t Terminal, watch func(context.Context, func()) error) error {
	c.mu.Lock()
	if c.view != nil || c.stopControl != nil {
		c.mu.Unlock()
		return errors.New("请等待上一个终端断开")
	}
	ctx, cancel := context.WithCancel(ctx)
	c.view, c.target, c.ready = ctx, t, false
	c.mu.Unlock()
	defer func() {
		cancel()
		c.mu.Lock()
		// A remote EOF must revoke input before Watch returns, even if
		// the callback registered for view cancellation has not run yet.
		if c.stopControl != nil {
			c.stopControl()
		}
		c.view, c.ready = nil, false
		c.mu.Unlock()
	}()
	return watch(ctx, func() { c.mu.Lock(); c.ready = true; c.mu.Unlock() })
}

// Control is scoped to the live observation and its exact terminal identity.
// Losing either the view or the grant terminates the writer.
func (c *client) Control(ctx context.Context, t Terminal, input <-chan []byte, onReady func()) error {
	c.mu.Lock()
	if !c.ready || c.target != t || c.view.Err() != nil || c.stopControl != nil {
		c.mu.Unlock()
		return errors.New("终端尚未就绪、已断开或已在控制中")
	}
	ctx, cancel := context.WithCancel(ctx)
	c.stopControl = cancel
	stop := context.AfterFunc(c.view, cancel)
	c.mu.Unlock()
	defer func() {
		stop()
		cancel()
		c.mu.Lock()
		c.stopControl = nil
		c.mu.Unlock()
	}()
	return c.remote.Control(ctx, t, input, onReady)
}

// StatusLabel only translates reported facts, never infers progress from output.
func StatusLabel(status string) string {
	switch status {
	case "unknown":
		return ""
	case "idle":
		return "空闲"
	case "working":
		return "工作中"
	case "blocked":
		return "等待处理"
	case "done":
		return "已完成"
	case "live":
		return "运行中"
	case "error":
		return "出错"
	default:
		return status
	}
}

// SharedTabs resolves only explicitly selected desktop tab names. Never
// search the default hc profile, and pin identities before publication.
func SharedTabs(ctx context.Context, directory string, names []string) (Client, []Terminal, error) {
	var h Core
	if err := h.Bind(directory); err != nil {
		return nil, nil, err
	}
	if err := h.prepare(); err != nil {
		return nil, nil, err
	}
	hc, err := resolveCorePath()
	if err != nil {
		return nil, nil, err
	}
	c := &client{remote: herdr.PrivateCore(hc, h.dir, h.environment())}
	items, err := c.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	var selected []Terminal
	for _, name := range names {
		if !validCoreName(name) {
			return nil, nil, errors.New("无效终端")
		}
		var found Terminal
		for _, t := range items {
			if t.CoreName == name {
				if found.ID != "" {
					return nil, nil, errors.New("终端重名")
				}
				found = t
			}
		}
		if found.ID == "" {
			return nil, nil, errors.New("终端已关闭")
		}
		selected = append(selected, found)
	}
	return c, selected, nil
}
