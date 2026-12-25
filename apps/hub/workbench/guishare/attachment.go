package guishare

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

// Only the command stream survives a new invitation. Never reuse its cursor or handles.
func commandScope(session, branch, line string) [16]byte {
	h := sha256.New()
	for _, v := range []string{session, branch, line} {
		h.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(v))))
		h.Write([]byte(v))
	}
	return [16]byte(h.Sum(nil)[:16])
}

type journal struct {
	store   hub.RemoteCommandStore
	scope   [16]byte
	mu      sync.Mutex
	clients map[[16]byte]*attachment
}
type attachment struct {
	store          hub.RemoteCommandStore
	key            hub.RemoteCommandKey
	unknown        bool
	bodies         []uint64
	busy           bool
	initialized    bool
	floor, through uint64
	last           uint64
	digest         [32]byte
	ok             bool
}

func (j *journal) acquire(id [16]byte) (*attachment, func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.clients == nil {
		j.clients = make(map[[16]byte]*attachment)
	}
	c := j.clients[id]
	if c == nil {
		if len(j.clients) >= 128 {
			return nil, nil
		}
		c = &attachment{store: j.store, key: hub.RemoteCommandKey{Scope: j.scope, Client: id}}
		j.clients[id] = c
	}
	if c.busy {
		return nil, nil
	}
	c.busy = true
	return c, func() { j.mu.Lock(); c.busy = false; j.mu.Unlock() }
}

func (c *attachment) restore(ctx context.Context) bool {
	if c.store == nil {
		return true
	}
	r, err := c.store.LastRemoteCommand(ctx, c.key)
	if err != nil {
		return false
	}
	c.last, c.digest, c.ok, c.unknown = r.Seq, r.Digest, r.OK, r.Seq != 0 && !r.Finished
	return true
}

// One outstanding command per client. Save its result before attempting to
// deliver the receipt. A lost response never triggers execution on attach.
func (c *attachment) execute(ctx context.Context, a syncwire.Action, apply func() bool) (syncwire.GUI, bool) {
	b, err := syncwire.EncodeAction(a)
	if err != nil || a.Seq == 0 {
		return syncwire.GUI{}, false
	}
	digest := sha256.Sum256(b)
	switch {
	case a.Seq == c.last+1:
		r := hub.RemoteCommand{Seq: a.Seq, Digest: digest}
		if c.store != nil {
			won, err := c.store.ClaimRemoteCommand(ctx, c.key, r)
			if err != nil || !won {
				return syncwire.GUI{}, false
			}
		}
		c.last, c.digest, c.ok, c.unknown = a.Seq, digest, false, true
		r.OK = apply()
		if c.store != nil {
			// The connection may disappear during execution. Finish the local
			// commit before releasing this writer, with a bounded cleanup deadline.
			finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if c.store.FinishRemoteCommand(finish, c.key, r) != nil {
				return syncwire.GUI{}, false
			}
		}
		c.ok, c.unknown = r.OK, false
	case a.Seq == c.last && digest == c.digest && !c.unknown:
	default:
		return syncwire.GUI{}, false
	}
	return syncwire.GUI{Type: "receipt", Seq: c.last, OK: c.ok}, true
}

func nextPoll(previous time.Duration, active, progress, more, hidden bool) time.Duration {
	switch {
	case hidden:
		return 15 * time.Second
	case more:
		return 0
	case active && progress:
		return 80 * time.Millisecond
	case active:
		return min(500*time.Millisecond, max(120*time.Millisecond, previous*2))
	case progress:
		return 250 * time.Millisecond
	default:
		return min(3*time.Second, max(450*time.Millisecond, previous*2))
	}
}
