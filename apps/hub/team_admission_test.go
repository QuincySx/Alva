package hub

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

type admissionProbe struct {
	held atomic.Int32
	deny bool
	req  AdmissionRequest
}

func (s *admissionProbe) AcquireAdmission(ctx context.Context, req AdmissionRequest) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req != s.req {
		return nil, errors.New("admission identity changed")
	}
	if s.deny || !s.held.CompareAndSwap(0, 1) {
		return nil, ErrRuntimeCapacity
	}
	return func() { s.held.Add(-1) }, nil
}

func TestAwaitTeamOwnsAndRestoresOnlyTheCurrentSlot(t *testing.T) {
	for _, mode := range []string{"ok", "cancel-owner", "cancel-tool", "deny", "panic"} {
		t.Run(mode, func(t *testing.T) {
			owner, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := &admissionProbe{req: AdmissionRequest{ConnectionID: "same", EngineID: "alva", Background: true}}
			release, e := s.AcquireAdmission(owner, s.req)
			if e != nil {
				t.Fatal(e)
			}
			a := &teamAdmission{session: "member", owner: owner, cancel: cancel, scheduler: s, request: s.req, release: release}
			ctx, endTool := context.WithCancel(context.WithValue(owner, teamAdmissionKey{}, a))
			defer endTool()
			n, e := AwaitTeam(ctx, "different", func() (int32, error) { return s.held.Load(), nil })
			if n != 1 || e != nil {
				t.Fatal(n, e)
			}
			var gotPanic any
			func() {
				defer func() { gotPanic = recover() }()
				n, e = AwaitTeam(ctx, "member", func() (int32, error) {
					if s.held.Load() != 0 {
						t.Fatal("still spending a connection slot")
					}
					switch mode {
					case "cancel-owner":
						cancel()
					case "cancel-tool":
						endTool()
					case "deny":
						s.deny = true
					case "panic":
						panic("unexpected receive failure")
					}
					return 42, ctx.Err()
				})
			}()
			switch mode {
			case "cancel-owner", "deny":
				if e == nil || owner.Err() == nil || s.held.Load() != 0 {
					t.Fatal(e, owner.Err(), s.held.Load())
				}
			default:
				if owner.Err() != nil || s.held.Load() != 1 || (mode == "panic") != (gotPanic != nil) {
					t.Fatal(e, owner.Err(), s.held.Load(), gotPanic)
				}
				if mode != "panic" && (n != 42 || (mode == "cancel-tool") != errors.Is(e, context.Canceled)) {
					t.Fatal(n, e)
				}
			}
			a.close()
			a.close()
			if s.held.Load() != 0 {
				t.Fatal("slot leak")
			}
		})
	}
}
