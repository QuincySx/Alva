package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

// EnqueueReview never publishes a partial roster, even when the last member
// has left the team, switched routes, or exhausted its queue.
func (s *Store) EnqueueReview(ctx context.Context, lead, team string, plan hub.ReviewPlan, pins map[string]hub.WorkerRoutePin) ([]hub.WorkerTask, error) {
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	tasks := make([]hub.WorkerTask, 0, 1+len(plan.Reports))
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		enqueue := func(id string, a hub.WorkerAssignment) error {
			pin, ok := pins[id]
			if !ok || pin.RouteKey == "" {
				return errors.New("review requires a route for every worker")
			}
			task, err := enqueueWorkerTx(ctx, tx, lead, team, id, "", a, nil, pin)
			if err != nil {
				return err
			}
			tasks = append(tasks, task)
			return nil
		}
		if err := enqueue(plan.SupervisorID, hub.WorkerAssignment{Scope: plan.Scope, Supervise: true, ReviewCount: len(plan.Reports)}); err != nil {
			return err
		}
		for _, r := range plan.Reports {
			if err := enqueue(r.WorkerID, hub.WorkerAssignment{
				Scope: r.Scope, Claims: r.Claims, Checkpoint: r.Checkpoint, BriefPattern: r.BriefPattern, SupervisorTaskID: tasks[0].ID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, normalizeStoreError(err)
	}
	return tasks, nil
}
