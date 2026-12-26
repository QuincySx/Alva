package sqlite

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestRemoteCommandDBConcurrentClaimCoexistenceAndCoreOpenWithoutRemoteTable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := t.TempDir()
	remoteDir := filepath.Join(dataDir, "remote")

	// Core product.sqlite holds its exclusive .lock file AND must open cleanly
	// even if hub_remote_commands is absent at user_version=13 (no remote hard-fail).
	prodDir := filepath.Join(dataDir, "product")
	prod, err := Open(ctx, prodDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prod.db.ExecContext(ctx, `DROP TABLE IF EXISTS hub_remote_commands`); err != nil {
		t.Fatal(err)
	}
	if err := prod.Close(); err != nil {
		t.Fatal(err)
	}
	prod, err = Open(ctx, prodDir)
	if err != nil {
		t.Fatalf("core product.sqlite failed to open without hub_remote_commands: %v", err)
	}
	defer func() { _ = prod.Close() }()

	// Two concurrent RemoteCommandDB handles coexist cleanly without a .lock file.
	dbA, err := OpenRemoteCommandStore(ctx, remoteDir)
	if err != nil {
		t.Fatalf("OpenRemoteCommandStore A: %v", err)
	}
	defer func() { _ = dbA.Close() }()

	dbB, err := OpenRemoteCommandStore(ctx, remoteDir)
	if err != nil {
		t.Fatalf("OpenRemoteCommandStore B while A open: %v", err)
	}
	defer func() { _ = dbB.Close() }()

	if _, err := os.Stat(filepath.Join(remoteDir, "commands.sqlite")); err != nil {
		t.Fatalf("commands.sqlite missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(remoteDir, "commands.sqlite.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("commands.sqlite must not hold an exclusive .lock file (stat err=%v)", err)
	}

	key := hub.RemoteCommandKey{Scope: [16]byte{9}, Client: [16]byte{4}}
	for _, seq := range []uint64{1, 2} {
		var wg sync.WaitGroup
		var wins atomic.Int32
		for i := range 16 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				target := dbA
				if idx%2 == 1 {
					target = dbB
				}
				r := hub.RemoteCommand{Seq: seq, Digest: [32]byte{byte(idx + 1)}}
				ok, err := target.ClaimRemoteCommand(ctx, key, r)
				if err != nil {
					t.Errorf("seq %d claim error: %v", seq, err)
					return
				}
				if ok {
					wins.Add(1)
				}
			}(i)
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("seq %d expected exactly 1 winner, got %d", seq, wins.Load())
		}
		r, err := dbB.LastRemoteCommand(ctx, key)
		if err != nil || r.Seq != seq || r.Finished {
			t.Fatalf("seq %d LastRemoteCommand = %+v err=%v", seq, r, err)
		}
		wrong := r
		wrong.Digest = [32]byte{}
		if dbA.FinishRemoteCommand(ctx, key, wrong) == nil {
			t.Fatal("conflicting writer finalized remote command")
		}
		r.OK = true
		if err := dbA.FinishRemoteCommand(ctx, key, r); err != nil {
			t.Fatalf("FinishRemoteCommand: %v", err)
		}
		if dbB.FinishRemoteCommand(ctx, key, r) == nil {
			t.Fatal("already-finalized remote command accepted second finish")
		}
	}

	// Sequence bounds enforced identically.
	for _, bad := range []uint64{0, math.MaxUint32 + 1, math.MaxUint64} {
		if ok, err := dbA.ClaimRemoteCommand(ctx, key, hub.RemoteCommand{Seq: bad}); ok || err == nil {
			t.Fatalf("invalid seq %d accepted: ok=%v err=%v", bad, ok, err)
		}
	}

	// Reopen persists final state.
	if err := dbA.Close(); err != nil {
		t.Fatal(err)
	}
	if err := dbB.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenRemoteCommandStore(ctx, remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	last, err := reopened.LastRemoteCommand(ctx, key)
	if err != nil || last.Seq != 2 || !last.Finished || !last.OK {
		t.Fatalf("reopened remote command state mismatch: %+v err=%v", last, err)
	}
}
