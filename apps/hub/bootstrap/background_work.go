package bootstrap

import "context"

// ScheduledWorkReader is a read-only liveness probe, never a grant to execute.
// Hosts without a scheduler need not implement it.
type ScheduledWorkReader interface {
	HasScheduledWork(context.Context) (bool, error)
}

func (a *Application) HasScheduledWork(ctx context.Context) (bool, error) {
	if a.Service == nil || a.Service.Automations == nil && a.Service.BotTriggers == nil {
		return false, nil
	}
	if reader, ok := a.Store.(ScheduledWorkReader); ok {
		return reader.HasScheduledWork(ctx)
	}
	return false, nil
}
