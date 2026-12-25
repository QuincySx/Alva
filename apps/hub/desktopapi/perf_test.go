package desktopapi

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub/product"
	"net"
	"os"
	"testing"
)

type emptyHistory struct{ TranscriptsPort }

func (emptyHistory) Newer(context.Context, string, uint64) (product.TranscriptChunk, error) {
	return product.TranscriptChunk{}, nil
}
func BenchmarkLocalHistory(b *testing.B) {
	root, e := os.MkdirTemp("/tmp", "alva-bench-")
	if e != nil {
		b.Fatal(e)
	}
	defer os.RemoveAll(root)
	path := root + "/h"
	ln, e := net.Listen("unix", path)
	if e != nil {
		b.Fatal(e)
	}
	ctx, cancel := context.WithCancel(b.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{Client: &Client{Operations: &fileFixture{}, Transcripts: emptyHistory{}}, Close: func(context.Context) error { return nil }}, nil
		})
	}()
	l, e := Connect(ctx, path, nil, func(err error) { b.Error(err) })
	if e != nil {
		b.Fatal(e)
	}
	defer func() {
		if _, e := l.Close(ctx); e != nil {
			b.Error(e)
		}
		if e := <-done; e != nil {
			b.Error(e)
		}
	}()
	b.ReportAllocs()
	for b.Loop() {
		if _, e := l.Client.Transcripts.Newer(ctx, "01234567890123456789012345678901", 100); e != nil {
			b.Fatal(e)
		}
	}
}
