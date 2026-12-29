package caffeinate

import (
	"sync"
)

// Mode controls whether the power assertion prevents only system idle sleep
// (CLI/TUI/background agents) or also display sleep (privacy veil / virtual screen).
type Mode int

const (
	ModeSystemIdle Mode = iota
	ModeDisplayAwake
)

// Controller reference-counts active agent sleep assertions so macOS never
// falls asleep mid-run and automatically releases the assertion once all leases end.
type Controller struct {
	mu      sync.Mutex
	leases  map[string]Mode
	running bool
	mode    Mode
	stopFn  func()
	startFn func(Mode) (func(), error)
}

func NewController() *Controller {
	return &Controller{
		leases:  make(map[string]Mode),
		startFn: startPlatformAssertion,
	}
}

// Acquire registers a named sleep-prevention lease (idempotent per leaseID).
func (c *Controller) Acquire(leaseID string, mode Mode) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.leases[leaseID] = mode
	return c.reconcileLocked()
}

// Release removes a named lease; when the last lease is released the OS
// assertion is cleanly stopped.
func (c *Controller) Release(leaseID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.leases, leaseID)
	_ = c.reconcileLocked()
}

// Active reports whether any lease is currently held and the strongest active Mode.
func (c *Controller) Active() (bool, Mode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running, c.mode
}

// Close releases all active assertions immediately.
func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.leases)
	if c.stopFn != nil {
		c.stopFn()
		c.stopFn = nil
	}
	c.running = false
}

func (c *Controller) reconcileLocked() error {
	if len(c.leases) == 0 {
		if c.stopFn != nil {
			c.stopFn()
			c.stopFn = nil
		}
		c.running = false
		return nil
	}
	want := ModeSystemIdle
	for _, m := range c.leases {
		if m == ModeDisplayAwake {
			want = ModeDisplayAwake
			break
		}
	}
	if c.running && c.mode == want {
		return nil
	}
	if c.stopFn != nil {
		c.stopFn()
		c.stopFn = nil
		c.running = false
	}
	stop, err := c.startFn(want)
	if err != nil {
		return err
	}
	c.stopFn = stop
	c.mode = want
	c.running = true
	return nil
}
