package sqlite

import "context"

// HasScheduledAutomations reads only the ordinary-automation index.
func (s *Store) HasScheduledAutomations(ctx context.Context) (bool, error) {
	var scheduled bool
	err := s.list.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hub_automations WHERE enabled=1 AND next>0)`).Scan(&scheduled)
	return scheduled, normalizeStoreError(err)
}

// HasScheduledBotTriggers reads only the scheduled Bot trigger index.
// Webhook triggers never retain a detached desktop Hub on their own.
func (s *Store) HasScheduledBotTriggers(ctx context.Context) (bool, error) {
	var scheduled bool
	err := s.list.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hub_bot_triggers WHERE enabled=1 AND kind='schedule' AND next_run_at>0)`).Scan(&scheduled)
	return scheduled, normalizeStoreError(err)
}

// HasScheduledWork reads only scheduler indexes. A future tick keeps its
// existing owner even when the desktop has no windows or active terminals.
func (s *Store) HasScheduledWork(ctx context.Context) (bool, error) {
	ok, err := s.HasScheduledAutomations(ctx)
	if err != nil || ok {
		return ok, err
	}
	return s.HasScheduledBotTriggers(ctx)
}
