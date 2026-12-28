package sqlite

import "context"

// HasScheduledWork reads only scheduler indexes. A future tick keeps its
// existing owner even when the desktop has no windows or active terminals.
func (s *Store) HasScheduledWork(ctx context.Context) (bool, error) {
	var scheduled bool
	err := s.list.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hub_automations WHERE enabled=1)
 OR EXISTS(SELECT 1 FROM hub_bot_triggers WHERE enabled=1 AND kind='schedule' AND next_run_at>0)`).Scan(&scheduled)
	return scheduled, normalizeStoreError(err)
}
