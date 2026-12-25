package relay

import (
	"bytes"
	"context"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

func TestVTBatchResizeAndCancellation(t *testing.T) {
	in, out := make(chan workbench.VTEvent, 6), make(chan workbench.VTEvent)
	data := []byte("\x1b[31m中文")
	for _, e := range []workbench.VTEvent{{Cols: 80, Rows: 24}, {Data: data[:6:6]}, {Data: data[6:]}, {Cols: 132, Rows: 43}, {Data: bytes.Repeat([]byte("x"), 65537)}} {
		in <- e
	}
	close(in)
	go func() { defer close(out); batchVT(t.Context(), in, out) }()
	var seen []byte
	sizes := 0
	for e := range out {
		if e.Cols != 0 {
			sizes++
			if sizes == 1 && e.Cols != 80 || sizes == 2 && (!bytes.Equal(seen, data) || e.Cols != 132) {
				t.Fatal(sizes, e.Cols)
			}
		}
		seen = append(seen, e.Data...)
	}
	if sizes != 2 || !bytes.Equal(seen, append(data, bytes.Repeat([]byte("x"), 65537)...)) {
		t.Fatal("lost bytes")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	batchVT(ctx, nil, nil)
}
