package bootstrap

import "context"

// ScheduledWorkReader is a read-only liveness probe, never a grant to execute.
// Hosts without a scheduler need not implement it.
type ScheduledWorkReader interface {
	HasScheduledWork(context.Context) (bool, error)
}

type scheduledAutomationsReader interface {
	HasScheduledAutomations(context.Context) (bool, error)
}

type scheduledBotTriggersReader interface {
	HasScheduledBotTriggers(context.Context) (bool, error)
}

// StartBackground explicitly starts background loops for every mounted module.
// Ordinary Open never starts timers or pollers. Repeated or concurrent calls
// keep a single running scheduler set.
func (a *Application) StartBackground(ctx context.Context) error {
	if a == nil || a.modules == nil {
		return nil
	}
	return a.modules.start(ctx)
}

// HasScheduledWork aggregates the read-only retention probes of all mounted
// background modules under the caller's single context budget. Unmounted
// modules are never queried even if underlying storage holds leftover rows.
func (a *Application) HasScheduledWork(ctx context.Context) (bool, error) {
	if a == nil || a.modules == nil {
		return false, nil
	}
	return a.modules.hasWork(ctx)
}
