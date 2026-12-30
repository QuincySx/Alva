package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// A ReviewPlan is one proposed queue operation. The supervisor and each
// member keep separate scopes, branch bindings and execution permissions.
type ReviewPlan struct {
	SupervisorID string
	Scope        string
	Reports      []ReviewReport
}

type ReviewReport struct {
	WorkerID     string          `json:"worker_id"`
	Scope        string          `json:"scope"`
	Checkpoint   string          `json:"checkpoint"`
	BriefPattern string          `json:"brief_pattern,omitempty"`
	Claims       []ResourceClaim `json:"claims,omitempty"`
}

func (p ReviewPlan) Validate() error {
	if len(p.Reports) < 1 || len(p.Reports) > 16 {
		return errors.New("enqueue_review requires 1..16 reports in the same call")
	}
	if err := ValidateTask(p.Scope, nil); err != nil {
		return fmt.Errorf("supervisor: %w", err)
	}
	if p.SupervisorID == "" || strings.TrimSpace(p.SupervisorID) != p.SupervisorID || len(p.SupervisorID) > 128 {
		return errors.New("worker_id must identify the supervisor")
	}
	seen := map[string]bool{p.SupervisorID: true}
	for i, r := range p.Reports {
		if r.WorkerID == "" || strings.TrimSpace(r.WorkerID) != r.WorkerID || len(r.WorkerID) > 128 || seen[r.WorkerID] {
			return fmt.Errorf("reports[%d].worker_id must identify a distinct member", i)
		}
		seen[r.WorkerID] = true
		if err := ValidateTask(r.Scope, r.Claims); err != nil {
			return fmt.Errorf("reports[%d]: %w", i, err)
		}
		if r.Checkpoint == "" {
			return fmt.Errorf("reports[%d].checkpoint must name the sample to review", i)
		}
		if _, err := ParseWorkerCheckpoint(r.Checkpoint, r.BriefPattern); err != nil {
			return fmt.Errorf("reports[%d]: %w", i, err)
		}
	}
	return nil
}

// Pins are resolved by the service, never accepted from tool arguments.
type WorkerRoutePin struct {
	RouteKey        string
	AuthFingerprint string
}

// TeamReviewPlanStore commits the supervisor first and its reports in order,
// or none of them. A successful enqueue does not start any worker.
type TeamReviewPlanStore interface {
	EnqueueReview(ctx context.Context, lead, team string, plan ReviewPlan, pins map[string]WorkerRoutePin) ([]WorkerTask, error)
}
