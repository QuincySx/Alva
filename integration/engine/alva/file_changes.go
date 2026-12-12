package alva

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// Detail is requested for one specific write. The normal event and transcript
// budgets stay small even when the user opens a whole batch.
const writeRecordBytes = (2 << 20) + (64 << 10)

var _ engine.FileChangeInspector = (*RepositoryInspector)(nil)

// FileChanges resolves the exact event in the branch the product authorized.
// The model-supplied paths are labels only. This never opens a workspace file.
func (i *RepositoryInspector) FileChanges(ctx context.Context, scope engine.InspectionScope, ref engine.Reference, callID string) ([]engine.FileChange, error) {
	if ref.SessionID != scope.NativeID || ref.Sequence == 0 || ref.RecordID == "" || callID == "" {
		return nil, errors.New("invalid native write reference")
	}
	page, err := i.Page(ctx, scope, engine.InspectionQuery{After: ref.Sequence - 1, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(page.Entries) != 1 {
		return nil, errors.New("native write record unavailable")
	}
	entry := page.Entries[0]
	if entry.Sequence != ref.Sequence || entry.ID != ref.RecordID || entry.CallID != callID || entry.RunID == "" {
		return nil, errors.New("native write record mismatch")
	}
	backend, err := i.repository.BoundReferences(ctx, scope.OwnerID, scope.NativeID)
	if err != nil {
		return nil, err
	}
	redactor, _ := redaction.NewRedactor()
	e := eventPresenter{inspector: i, scope: scope, backend: backend, redactor: redactor, highWater: page.HighWater}
	var result string
	switch abi.RecordKind(entry.Kind) {
	case abi.RecordToolOutcome:
		outcome, ok, err := e.record(ctx, entry)
		if err != nil {
			return nil, err
		}
		if ok && outcome.ToolOutcome != nil && outcome.ToolOutcome.RunID == entry.RunID && outcome.ToolOutcome.CallID == callID {
			result = toolResultText(redactResult(outcome.ToolOutcome.Result, redactor))
		}
		entry, ok, err = e.findIntent(ctx, entry)
		if err != nil || !ok {
			return nil, err
		}
	case abi.RecordToolIntent:
		// A call waiting for approval has no outcome.
	default:
		return nil, errors.New("reference is not a native tool record")
	}
	record, ok, err := e.boundedRecord(ctx, entry, writeRecordBytes)
	if err != nil || !ok || record.ToolIntent == nil {
		return nil, err
	}
	intent := record.ToolIntent
	if intent.RunID != entry.RunID || intent.Call.ID != callID {
		return nil, errors.New("native write intent mismatch")
	}
	if intent.Call.Name != "write" {
		return nil, nil
	}
	arguments, err := redactor.JSON(intent.Call.Arguments)
	if err != nil {
		return nil, err
	}
	return writeChanges(arguments, result, redactor), nil
}

// Decode only display fields, never the backups or other receipt contents.
// A malformed, unavailable or unpaired receipt never turns a request into
// evidence that a file changed.
func writeChanges(arguments json.RawMessage, result string, redactor *redaction.Redactor) []engine.FileChange {
	type edit struct {
		Old, New *string
		All      bool
	}
	type file struct {
		Path    string
		Content *string
		Edits   []edit
	}
	var input struct {
		file
		Files []file
	}
	if json.Unmarshal(arguments, &input) != nil {
		return nil
	}
	files := input.Files
	if files == nil {
		files = []file{input.file}
	} else if input.Path != "" || input.Content != nil || input.Edits != nil || len(files) > 32 {
		return nil
	}
	changes := make([]engine.FileChange, 0, len(files))
	for _, f := range files {
		if f.Path == "" || len(f.Path) > 4096 || (f.Content == nil) == (f.Edits == nil) || len(f.Edits) > 64 {
			return nil
		}
		change := engine.FileChange{Path: redactor.Text(f.Path)}
		if f.Content != nil {
			change.Fragments = []engine.FileChangeFragment{{Whole: true, ToolDiff: engine.ToolDiff{New: redactor.Text(*f.Content)}}}
		} else {
			if len(f.Edits) == 0 {
				return nil
			}
			for _, edit := range f.Edits {
				if edit.Old == nil || *edit.Old == "" || edit.New == nil {
					return nil
				}
				change.Fragments = append(change.Fragments, engine.FileChangeFragment{
					ToolDiff: engine.ToolDiff{Old: redactor.Text(*edit.Old), New: redactor.Text(*edit.New), Partial: true}, All: edit.All,
				})
			}
		}
		changes = append(changes, change)
	}
	receipt, _ := writeReceipt(fieldsOf([]byte(result)), len(changes))
	for index, f := range receipt {
		if redactor.Text(f.Path) != changes[index].Path {
			return changes
		}
	}
	for index, f := range receipt {
		changes[index].Status = f.Status
	}
	return changes
}

type writeResult struct {
	Path   string
	Status engine.FileChangeStatus
	Error  string
}

// Only a complete applied prefix, one optional failure and a skipped suffix
// constitute an ordered receipt. A truncated result has no inferred counts.
func writeReceipt(fields jsonFields, count int) ([]writeResult, *engine.FileChangeReceipt) {
	var files []writeResult
	if count < 1 || count > 32 || json.Unmarshal(fields["files"], &files) != nil || len(files) != count {
		return nil, nil
	}
	var summary engine.FileChangeReceipt
	for _, f := range files {
		if f.Path == "" || (summary.FailedPath != "") != (f.Status == engine.ChangeSkipped) {
			return nil, nil
		}
		switch f.Status {
		case engine.ChangeApplied:
			summary.Applied++
		case engine.ChangeSkipped:
		case engine.ChangeFailed:
			summary.FailedPath, summary.Failure = f.Path, f.Error
		default:
			return nil, nil
		}
	}
	return files, &summary
}
