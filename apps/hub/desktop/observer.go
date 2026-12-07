package hubdesktop

import (
	"context"
	"time"
)

func observePage(ctx context.Context, enqueue func(func()), refresh func(), ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		applied := make(chan struct{})
		enqueue(func() {
			defer close(applied)
			if ctx.Err() == nil {
				refresh()
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-applied:
		}
	}
}
