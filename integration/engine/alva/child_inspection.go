// INPUT: Typed native child-link index, parent tool intent/outcome and the child's lifecycle record
// OUTPUT: RepositoryInspector.ChildFacts with redacted tasks and observed child status
// POS: [L7 Alva product adapter] Reads committed native child relationships without reading unrelated conversation or process output.
package alva

import (
	"context"
	"encoding/json"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// ChildFacts reads native children even after their live owner has gone.
func (i *RepositoryInspector) ChildFacts(ctx context.Context, scope engine.InspectionScope, after uint64, limit int) ([]engine.ChildFact, error) {
	lister, ok := i.repository.(storage.ChildLinkLister)
	if !ok {
		return nil, engine.ErrUnsupported
	}
	links, err := lister.PageChildLinks(ctx, scope.OwnerID, scope.NativeID, after, limit)
	if err != nil || len(links) == 0 {
		return nil, err
	}
	backend, err := i.repository.BoundReferences(ctx, scope.OwnerID, scope.NativeID)
	if err != nil {
		return nil, err
	}
	redactor, _ := redaction.NewRedactor()
	present := eventPresenter{inspector: i, scope: scope, backend: backend, redactor: redactor, tools: map[string]openTool{}}
	facts := make([]engine.ChildFact, 0, len(links))
	for _, link := range links {
		fact := engine.ChildFact{Child: engine.InspectionChild{ParentID: link.ParentID, ChildID: link.ChildID,
			Link: engine.InspectionRecordReference{SessionID: link.Link.SessionID, RecordID: link.Link.RecordID, Sequence: link.Link.Sequence}},
			CallID: link.CallID, Intent: link.IntentSequence}
		intent, err := i.childCallRecord(ctx, scope, link.IntentSequence)
		if err != nil {
			return nil, err
		}
		start, _, err := present.toolStart(ctx, intent)
		if err != nil {
			return nil, err
		}
		if display := start.Event.Display; display != nil {
			fact.Task = display.Task
		}
		if link.OutcomeSequence != 0 {
			fact.Settled = true
			outcome, err := i.childCallRecord(ctx, scope, link.OutcomeSequence)
			if err != nil {
				return nil, err
			}
			fact.StartedAt, fact.EndedAt = outcome.StartedAt, outcome.EndedAt
			switch abi.OutcomeStatus(outcome.Status) {
			case abi.OutcomeSucceeded:
				fact.State = engine.ChildCompleted
			case abi.OutcomeFailed:
				fact.State = engine.ChildFailed
				// A cancellation or timeout can be delivered as a failed
				// parent tool result. The typed child receipt is more exact.
				end, _, err := present.toolEnd(ctx, outcome)
				if err != nil {
					return nil, err
				}
				if display := end.Event.Display; display != nil && (display.Status == "cancelled" || display.Status == "timed_out") {
					fact.State = engine.ChildCancelled
				} else {
					lifecycle := fact
					if err := i.observeChildLifecycle(ctx, scope.OwnerID, &lifecycle); err != nil {
						return nil, err
					}
					if lifecycle.State == engine.ChildCancelled {
						fact.State = engine.ChildCancelled
					}
				}
			case abi.OutcomeCancelled:
				fact.State = engine.ChildCancelled
			}
		} else if err := i.observeChildLifecycle(ctx, scope.OwnerID, &fact); err != nil {
			return nil, err
		}
		facts = append(facts, fact)
	}
	return facts, nil
}

func (i *RepositoryInspector) childCallRecord(ctx context.Context, scope engine.InspectionScope, sequence uint64) (engine.InspectionEntry, error) {
	page, err := i.Page(ctx, scope, engine.InspectionQuery{After: sequence - 1, Limit: 1})
	if err != nil {
		return engine.InspectionEntry{}, err
	}
	if len(page.Entries) != 1 || page.Entries[0].Sequence != sequence {
		return engine.InspectionEntry{}, storage.ErrNotFound
	}
	return page.Entries[0], nil
}

func (i *RepositoryInspector) observeChildLifecycle(ctx context.Context, owner string, fact *engine.ChildFact) error {
	entry, found, err := i.repository.LatestRecord(ctx, owner, fact.Child.ChildID, "alva.agent", "child_lifecycle")
	if err != nil || !found {
		return err
	}
	backend, err := i.repository.BoundReferences(ctx, owner, fact.Child.ChildID)
	if err != nil {
		return err
	}
	present := eventPresenter{backend: backend}
	status, err := childLifecycleStatus(ctx, &present, inspectionEntry(entry))
	if err != nil {
		return err
	}
	// Resource cleanup follows the SDK outcome. Use the immediately
	// preceding lifecycle fact when the newest fact only says "closed".
	if status == "closed" {
		before := entry.Sequence
		for before > 1 && status == "closed" {
			page, err := i.repository.PageBefore(ctx, owner, fact.Child.ChildID, before, 20, 0)
			if err != nil {
				return err
			}
			for n := len(page.Entries) - 1; n >= 0; n-- {
				previous := page.Entries[n]
				if previous.Namespace != "alva.agent" || previous.Type != "child_lifecycle" {
					continue
				}
				status, err = childLifecycleStatus(ctx, &present, inspectionEntry(previous))
				if err != nil {
					return err
				}
				entry = previous
				break
			}
			if !page.HasEarlier || page.Before == 0 || page.Before >= before {
				break
			}
			before = page.Before
		}
	}
	switch status {
	case "started":
		fact.State, fact.StartedAt = engine.ChildRunning, entry.Time
	case "completed":
		fact.State, fact.EndedAt = engine.ChildCompleted, entry.Time
	case "prepare_failed", "failed", "cleanup_failed":
		fact.State, fact.EndedAt = engine.ChildFailed, entry.Time
	case "cancelled":
		fact.State, fact.EndedAt = engine.ChildCancelled, entry.Time
	}
	return nil
}

func childLifecycleStatus(ctx context.Context, present *eventPresenter, entry engine.InspectionEntry) (string, error) {
	record, ok, err := present.record(ctx, entry)
	if err != nil || !ok {
		return "", err
	}
	var lifecycle struct {
		Status string
	}
	err = json.Unmarshal(record.Payload, &lifecycle)
	return lifecycle.Status, err
}

var _ engine.ChildFactInspector = (*RepositoryInspector)(nil)
