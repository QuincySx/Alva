package herdr

import (
	"context"
	"encoding/binary"
	"errors"
	"time"
)

type coreVTFactory func(cols, rows int) (vtScreen, error)

func coreWatch(ctx context.Context, run runner, t Terminal, emit func(Screen)) error {
	if vtEnabled() {
		err := coreWatchStream(ctx, run, t, emit, newVT)
		// Fall back only when capability negotiation fails, never after
		// disconnecting from a stream (a kept address may now be reused).
		if !errors.Is(err, errCoreUnsupported) || ctx.Err() != nil {
			return err
		}
	}
	return coreWatchText(ctx, run, t, emit)
}

func coreWatchStream(ctx context.Context, run runner, t Terminal, emit func(Screen), open coreVTFactory) error {
	return coreAttach(ctx, run, t, true, func(ctx context.Context, s coreStream) error {
		return s.observe(ctx, emit, open, nil)
	})
}

// A confirmed observer receives the actual grid before each replacement paint.
// Process every byte serially, but coalesce display updates across frame and
// UTF-8 boundaries. A quiet terminal may remain silent indefinitely.
func (s coreStream) observe(ctx context.Context, emit func(Screen), open coreVTFactory, raw func(VTEvent) error) error {
	var sized bool
	var vt vtScreen
	var closed bool
	defer func() {
		if !closed {
			_ = s.writeFrame(s.ch, coreClose, nil)
		}
		if vt != nil {
			vt.Close()
		}
	}()
	var draw <-chan time.Time
	paint := func() error {
		if draw == nil {
			return nil
		}
		draw = nil
		screen, err := vt.Screen()
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		emit(screen)
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-draw:
			if err := paint(); err != nil {
				return err
			}
		case p := <-s.packets:
			if p.err != nil {
				return p.err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			switch p.kind {
			case coreClose:
				closed = true
				if err := paint(); err != nil {
					return err
				}
				return errCoreChanged
			case coreResize:
				if len(p.data) != 4 {
					return errCoreReply
				}
				cols, rows := int(binary.LittleEndian.Uint16(p.data)), int(binary.LittleEndian.Uint16(p.data[2:]))
				if cols == 0 || rows == 0 || cols > 1024 || rows > 512 || cols*rows > 196608 {
					return errCoreReply
				}
				sized = true
				if raw != nil {
					if err := raw(VTEvent{Cols: cols, Rows: rows}); err != nil {
						return err
					}
					continue
				}
				draw = nil
				if vt == nil {
					created, err := open(cols, rows)
					if err != nil {
						return err
					}
					vt = created
				} else if err := vt.Resize(cols, rows); err != nil {
					return err
				}
			case coreData:
				if !sized || len(p.data) == 0 {
					return errCoreReply
				}
				if raw != nil {
					if err := raw(VTEvent{Data: p.data}); err != nil {
						return err
					}
				} else if err := vt.Feed(p.data); err != nil {
					return err
				}
				// Credit is for consumed DATA only. No terminal replies, focus,
				// resize requests or key bytes can leave an observer.
				if err := s.credit(len(p.data)); err != nil {
					return err
				}
				s.timeout.Stop()
				if raw == nil && draw == nil {
					draw = time.After(16 * time.Millisecond)
				}
			default:
				return errCoreReply
			}
		}
	}
}

// VTEvent is either a validated grid size or one ordered chunk of the
// observer's VT paint stream. Data has its own backing storage.
type VTEvent struct {
	Cols, Rows int
	Data       []byte
}

func (c *Client) WatchVT(ctx context.Context, t Terminal, emit func(VTEvent) error) error {
	if !c.core || emit == nil {
		return errCoreUnsupported
	}
	return coreAttach(ctx, c.run, t, true, func(ctx context.Context, s coreStream) error { return s.observe(ctx, nil, nil, emit) })
}
func VTUnsupported(err error) bool { return errors.Is(err, errCoreUnsupported) }
