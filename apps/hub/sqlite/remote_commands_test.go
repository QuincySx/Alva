package sqlite

import (
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestRemoteCommandMigrationAndConcurrentClaim(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	ctx := t.Context()
	open := func() *Store {
		s, e := Open(ctx, dir)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	old := open()
	for _, q := range []string{"DROP TABLE hub_remote_commands", "PRAGMA user_version=11"} {
		if _, err := old.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s := open()
	key := hub.RemoteCommandKey{Scope: [16]byte{1}, Client: [16]byte{2}}
	for _, seq := range []uint64{1, 2} {
		var wg sync.WaitGroup
		var wins atomic.Int32
		for i := range 16 {
			wg.Go(func() {
				r := hub.RemoteCommand{Seq: seq, Digest: [32]byte{byte(i + 1)}}
				ok, e := s.ClaimRemoteCommand(ctx, key, r)
				if e != nil {
					t.Error(e)
				}
				if ok {
					wins.Add(1)
				}
			})
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatal(seq, wins.Load())
		}
		r, err := s.LastRemoteCommand(ctx, key)
		if err != nil || r.Seq != seq || r.Finished {
			t.Fatal(r, err)
		}
		wrong := r
		wrong.Digest = [32]byte{}
		if s.FinishRemoteCommand(ctx, key, wrong) == nil {
			t.Fatal("conflicting writer finalized")
		}
		r.OK = true
		if err := s.FinishRemoteCommand(ctx, key, r); err != nil {
			t.Fatal(err)
		}
		if s.FinishRemoteCommand(ctx, key, r) == nil {
			t.Fatal("already finalized")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	r, err := s.LastRemoteCommand(ctx, key)
	if err != nil || r.Seq != 2 || !r.Finished || !r.OK {
		t.Fatal(r, err)
	}
}

func TestRemoteCommandSequenceBounds(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	key := hub.RemoteCommandKey{}
	claim := func(seq uint64) (bool, error) { return s.ClaimRemoteCommand(ctx, key, hub.RemoteCommand{Seq: seq}) }
	if ok, err := claim(1); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE hub_remote_commands SET seq=?", math.MaxUint32-1); err != nil {
		t.Fatal(err)
	}
	if ok, err := claim(math.MaxUint32); !ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, seq := range []uint64{0, math.MaxUint32 + 1, math.MaxUint64} {
		if ok, err := claim(seq); ok || err == nil || err.Error() != "invalid remote command sequence" {
			t.Errorf("seq %d: %v %v", seq, ok, err)
		}
	}
}
