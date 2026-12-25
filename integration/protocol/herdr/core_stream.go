package herdr

import (
	"context"
	"encoding/binary"
	"errors"
	"sync"
	"time"
)

type corePacket struct {
	kind byte
	data []byte
	err  error
}

type coreStream struct {
	*coreConn
	ch      uint32
	packets <-chan corePacket
	timeout *time.Timer
}

// The reader owns stdout after the attach reply. Only the callback writes
// to stdin so credits, keystrokes and the final detach stay in order.
func coreAttach(ctx context.Context, run runner, t Terminal, observe bool, use func(context.Context, coreStream) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	var reader sync.WaitGroup
	// run owns the pipe. It closes a pending read on return or cancellation.
	defer reader.Wait()
	defer cancel(nil)
	timeout := time.AfterFunc(15*time.Second, func() {
		if observe {
			cancel(errors.New("等待 herdr-core 首屏超时"))
		} else {
			cancel(errors.New("herdr-core 控制连接超时"))
		}
	})
	defer timeout.Stop()
	err := coreConnect(ctx, run, true, func(c *coreConn) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		ch, err := c.attach(t, observe)
		if err != nil {
			return err
		}
		packets := make(chan corePacket, 1)
		reader.Go(func() {
			for {
				kind, data, err := c.readPacket(ch)
				select {
				case packets <- corePacket{kind, data, err}:
				case <-ctx.Done():
					return
				}
				if err != nil || kind == coreClose {
					return
				}
			}
		})
		return use(ctx, coreStream{c, ch, packets, timeout})
	})
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

func (s coreStream) credit(n int) error {
	var credit [4]byte
	binary.LittleEndian.PutUint32(credit[:], uint32(n))
	return s.writeFrame(s.ch, coreCredit, credit[:])
}

// Control and observation use separate viewers. The writable viewer must
// consume paints even when idle so it can still receive a peer CLOSE.
func coreControl(ctx context.Context, run runner, t Terminal, input <-chan []byte, onReady func()) error {
	return coreAttach(ctx, run, t, false, func(ctx context.Context, s coreStream) error {
		s.timeout.Stop()
		if err := ctx.Err(); err != nil {
			return err
		}
		if onReady != nil {
			onReady()
		}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case p := <-s.packets:
				if p.err != nil {
					return p.err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				switch p.kind {
				case coreClose:
					if input != nil || len(p.data) != 0 {
						return errCoreChanged
					}
					return nil
				case coreData:
					if len(p.data) == 0 {
						return errCoreReply
					}
					if input != nil {
						s.timeout.Reset(12 * time.Second)
						if err := s.credit(len(p.data)); err != nil {
							return err
						}
						s.timeout.Stop()
					}
				case coreCredit:
					if len(p.data) != 4 {
						return errCoreReply
					}
				default:
					return errCoreReply
				}
			case keys, ok := <-input:
				// Revocation can race a ready input channel. Never drain the
				// remaining queue after cancellation, or replay a partial write.
				if err := ctx.Err(); err != nil {
					return err
				}
				if !ok {
					input = nil // wait for the peer's empty CLOSE acknowledgment
					s.timeout.Reset(3 * time.Second)
					if err := s.writeFrame(s.ch, coreClose, nil); err != nil {
						return err
					}
				} else if len(keys) != 0 {
					s.timeout.Reset(12 * time.Second)
					if err := s.writeFrame(s.ch, coreData, keys); err != nil {
						return err
					}
					s.timeout.Stop()
				}
			}
		}
	})
}
