package relay

import (
	"compress/gzip"
	"context"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

// One batch waiting for the writer. Never replace/drop VT bytes, even if
// a UTF-8 character or control sequence spans multiple hc packets.
func batchVT(ctx context.Context, source <-chan workbench.VTEvent, out chan<- workbench.VTEvent) {
	var batch workbench.VTEvent
	var flush <-chan time.Time
	send := func(e workbench.VTEvent) bool {
		select {
		case out <- e:
			return true
		case <-ctx.Done():
			return false
		}
	}
	drain := func() bool {
		if len(batch.Data) == 0 {
			return true
		}
		ok := send(batch)
		batch = workbench.VTEvent{}
		flush = nil
		return ok
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-flush:
			if !drain() {
				return
			}
		case e, ok := <-source:
			if !ok {
				drain()
				return
			}
			if len(e.Data) == 0 {
				if !drain() || !send(e) {
					return
				}
				continue
			}
			if len(batch.Data)+len(e.Data) > 64<<10 && !drain() {
				return
			}
			if len(e.Data) >= 64<<10 {
				if !send(e) {
					return
				}
				continue
			}
			if flush == nil {
				flush = time.After(6 * time.Millisecond)
				batch = e
			} else {
				batch.Data = append(batch.Data, e.Data...)
			}
		}
	}
}

func writeVT(seq uint64, data []byte, compress bool, send func([]byte) bool) bool {
	op, b := compressBody(data, compress, 320, gzip.DefaultCompression)
	return syncwire.WriteBody(syncwire.Stream, 1+op, seq, b, send)
}
