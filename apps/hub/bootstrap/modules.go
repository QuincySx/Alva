package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Module describes the explicit lifecycle hooks of one optional Hub module.
// A module captures only its own narrow typed dependencies at construction
// time; it never receives Application, a database handle, or a service locator.
type Module struct {
	// Name uniquely identifies the module in diagnostics and dependency edges.
	Name string
	// After lists module names this module depends on. Dependencies start first
	// and close only after all of their dependents have physically closed.
	After []string
	// Start launches optional background loops when the Application owner calls
	// StartBackground. Nil means the module has no background loop.
	Start func(context.Context) error
	// HasWork is a read-only liveness probe consulted by detached hosts. Nil
	// means the module never retains a detached Hub process.
	HasWork func(context.Context) (bool, error)
	// Close stops accepting new work and waits for physical cleanup. Once Close
	// returns nil, moduleSet will not invoke it again on subsequent retries.
	Close func(context.Context) error
}

type managedModule struct {
	spec    Module
	started bool
	closed  bool
}

type moduleSet struct {
	mu      sync.Mutex
	startMu sync.Mutex
	entries []*managedModule
	byName  map[string]*managedModule
	closing bool
}

func newModuleSet() *moduleSet {
	return &moduleSet{byName: make(map[string]*managedModule)}
}

func (m *moduleSet) register(spec Module) error {
	if spec.Name == "" {
		return errors.New("hub module requires a non-empty name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.byName[spec.Name]; dup {
		return fmt.Errorf("hub module %q registered more than once", spec.Name)
	}
	if slices.Contains(spec.After, spec.Name) {
		return fmt.Errorf("hub module %q cannot depend on itself", spec.Name)
	}
	entry := &managedModule{
		spec: Module{
			Name:    spec.Name,
			After:   slices.Clone(spec.After),
			Start:   spec.Start,
			HasWork: spec.HasWork,
			Close:   spec.Close,
		},
	}
	m.entries = append(m.entries, entry)
	m.byName[spec.Name] = entry
	return nil
}

// validate verifies that every declared dependency exists and is acyclic.
func (m *moduleSet) validate() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.topoOrderLocked()
	return err
}

func (m *moduleSet) topoOrderLocked() ([]*managedModule, error) {
	// 0 = unvisited, 1 = visiting, 2 = visited
	state := make(map[string]uint8, len(m.entries))
	order := make([]*managedModule, 0, len(m.entries))
	var visit func(*managedModule) error
	visit = func(entry *managedModule) error {
		switch state[entry.spec.Name] {
		case 1:
			return fmt.Errorf("hub module %q has a cyclic dependency", entry.spec.Name)
		case 2:
			return nil
		}
		state[entry.spec.Name] = 1
		for _, depName := range entry.spec.After {
			dep, ok := m.byName[depName]
			if !ok {
				return fmt.Errorf("hub module %q requires missing dependency %q", entry.spec.Name, depName)
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[entry.spec.Name] = 2
		order = append(order, entry)
		return nil
	}
	for _, entry := range m.entries {
		if err := visit(entry); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// start launches all registered modules with Start hooks in dependency order.
// Repeated or concurrent calls are idempotent. If a module fails to start, any
// modules started during this call are rolled back in reverse order.
func (m *moduleSet) start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.startMu.Lock()
	defer m.startMu.Unlock()

	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return errors.New("hub background modules are closed")
	}
	order, err := m.topoOrderLocked()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()

	var startedNow []*managedModule
	for _, entry := range order {
		if entry.spec.Start == nil {
			continue
		}
		m.mu.Lock()
		if m.closing {
			m.mu.Unlock()
			err = errors.New("hub background modules are closed")
			break
		}
		already := entry.started
		m.mu.Unlock()
		if already {
			continue
		}
		if startErr := entry.spec.Start(ctx); startErr != nil {
			err = fmt.Errorf("start hub module %q: %w", entry.spec.Name, startErr)
			break
		}
		m.mu.Lock()
		entry.started = true
		m.mu.Unlock()
		startedNow = append(startedNow, entry)
	}
	if err == nil {
		return nil
	}

	rollbackCtx := ctx
	var cancel context.CancelFunc
	if rollbackCtx.Err() != nil {
		rollbackCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
	}
	var rollbackErr error
	for i := len(startedNow) - 1; i >= 0; i-- {
		entry := startedNow[i]
		if entry.spec.Close == nil {
			m.mu.Lock()
			entry.started = false
			m.mu.Unlock()
			continue
		}
		if closeErr := entry.spec.Close(rollbackCtx); closeErr != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("rollback hub module %q: %w", entry.spec.Name, closeErr))
			continue
		}
		m.mu.Lock()
		entry.started = false
		m.mu.Unlock()
	}
	return errors.Join(err, rollbackErr)
}

// hasWork queries all mounted read-only liveness probes under the caller's
// single context budget without triggering execution or mutating state.
func (m *moduleSet) hasWork(ctx context.Context) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	probes := make([]*managedModule, 0, len(m.entries))
	for _, entry := range m.entries {
		if entry.spec.HasWork != nil {
			probes = append(probes, entry)
		}
	}
	m.mu.Unlock()

	var firstErr error
	for _, entry := range probes {
		if err := ctx.Err(); err != nil {
			return false, errors.Join(firstErr, err)
		}
		busy, err := entry.spec.HasWork(ctx)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("probe hub module %q: %w", entry.spec.Name, err)
			}
			continue
		}
		if busy {
			return true, nil
		}
	}
	if firstErr != nil {
		return false, firstErr
	}
	return false, nil
}

// close stops new starts, closes independent modules concurrently, ensures
// dependents finish closing before their dependencies, and marks each
// successfully closed module so retries never double-release resources.
func (m *moduleSet) close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	m.closing = true
	entries := slices.Clone(m.entries)
	dependents := make(map[string][]*managedModule, len(entries))
	// Only enforce dependency wait edges when the graph is acyclic; if Open
	// failed validation on a cyclic module set, fall back to concurrent close
	// without waiting so cleanup never deadlocks.
	if _, topoErr := m.topoOrderLocked(); topoErr == nil {
		for _, entry := range entries {
			for _, depName := range entry.spec.After {
				dependents[depName] = append(dependents[depName], entry)
			}
		}
	}
	m.mu.Unlock()

	type closeResult struct {
		done chan struct{}
		err  error
	}
	results := make(map[string]*closeResult, len(entries))
	for _, entry := range entries {
		results[entry.spec.Name] = &closeResult{done: make(chan struct{})}
	}

	var (
		wg    sync.WaitGroup
		errMu sync.Mutex
		total error
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		total = errors.Join(total, err)
		errMu.Unlock()
	}

	for _, entry := range entries {
		entry := entry
		deps := dependents[entry.spec.Name]
		res := results[entry.spec.Name]
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(res.done)
			var depErr error
			for _, dependent := range deps {
				if depRes, ok := results[dependent.spec.Name]; ok {
					<-depRes.done
					if depRes.err != nil {
						depErr = errors.Join(depErr, depRes.err)
					}
				}
			}
			if depErr != nil {
				// Dependent did not finish closing; retain this dependency for retry.
				res.err = fmt.Errorf("hub module %q retained until dependents close: %w", entry.spec.Name, depErr)
				return
			}
			m.mu.Lock()
			alreadyClosed := entry.closed
			m.mu.Unlock()
			if alreadyClosed || entry.spec.Close == nil {
				m.mu.Lock()
				entry.closed = true
				m.mu.Unlock()
				return
			}
			err := entry.spec.Close(ctx)
			if err != nil {
				wrapped := fmt.Errorf("close hub module %q: %w", entry.spec.Name, err)
				recordErr(wrapped)
				res.err = wrapped
				return
			}
			m.mu.Lock()
			entry.closed = true
			entry.started = false
			m.mu.Unlock()
		}()
	}
	wg.Wait()
	return total
}
