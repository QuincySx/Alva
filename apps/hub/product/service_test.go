package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/harness"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/engine/alva"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type foreignWaitingEngine struct{ engine.Runtime }

func (foreignWaitingEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Resume: true, DurableWaits: true}
}
func TestForeignWaitingCapabilityCannotOpenAlvaJournal(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	if err := s.Runtime.Register("foreign-waiting", foreignWaitingEngine{}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Create(t.Context(), "foreign wait owner", "")
	if err != nil {
		t.Fatal(err)
	}
	target := s.DefaultTarget
	target.EngineID = "foreign-waiting"
	b, err := s.Store.Switch(t.Context(), p.ID, target, "explicit different engine")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.BindNative(t.Context(), p.ID, b.ID, "only-known-to-the-foreign-engine"); err != nil {
		t.Fatal(err)
	}
	v, err := s.Waits(t.Context(), p.ID)
	if err != nil || v.Supported || v.CanResume {
		t.Fatal("foreign capability borrowed the Alva journal", v, err)
	}
	if err = s.EnableDurableWaits(t.Context(), p.ID, true); err != engine.ErrUnsupported {
		t.Fatal("foreign waits accepted an Alva journal controller", err)
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("cold capability inspection executed an Agent")
	}
}

func fixture(t *testing.T) (*HubService, chan engine.Request) {
	t.Helper()
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(ctx, filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(ctx, filepath.Join(directory, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runtime := hub.New(store)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = runtime.Close(ctx)
	})
	requests := make(chan engine.Request, 8)
	adapter := alva.New(func(ctx context.Context, id string, request engine.Request, resume bool) (harness.Runner, error) {
		requests <- request
		var log storage.Session
		var err error
		if resume {
			log, err = repo.OpenSession(ctx, request.OwnerID, id)
		} else {
			log, err = repo.Create(ctx, request.OwnerID, id, "")
		}
		if err != nil {
			return nil, err
		}
		plugins, err := harness.SessionPlugins(ctx, repo, request.OwnerID, id)
		if err != nil {
			return nil, err
		}
		builder := harness.NewDemoBuilder(log).Workspace(request.Workspace)
		for _, plugin := range plugins {
			builder.Plugin(plugin)
		}
		return builder.Build(ctx)
	})
	inspector, err := alva.NewRepositoryInspector(repo)
	if err != nil {
		t.Fatal(err)
	}
	descriptor := engine.DescribeRuntime(adapter)
	descriptor.Inspector = inspector
	if err = runtime.RegisterDescriptor("alva", descriptor); err != nil {
		t.Fatal(err)
	}
	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	service, err := NewHubService(store, runtime, repo, target, directory, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if service.Teams != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = service.Teams.Close(ctx)
		}
	})
	return service, requests
}
func waitIdle(t *testing.T, s *HubService, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		detail, err := s.Store.Detail(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Session.Status != hub.Running && !s.Runtime.HasActive() {
			if detail.Session.Status != engine.Succeeded {
				t.Fatalf("unexpected terminal: %s", detail.Session.Status)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("run did not terminate")
}

func TestSubmitConsumesOnlyTheObserversCapturedReferences(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	p, err := s.Create(t.Context(), "two observers", "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.UploadReader(t.Context(), p.ID, "first.txt", strings.NewReader("first original"))
	if err != nil {
		t.Fatal(err)
	}
	// The first observer captures its draft here. Another observer publishes a
	// reference before that captured send reaches product admission.
	second, err := s.UploadReader(t.Context(), p.ID, "second.txt", strings.NewReader("second original"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(t.Context(), p.ID, "first observer sends", []DraftReferenceSelection{first.DraftSelection()}); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	waitIdle(t, s, p.ID)
	if !strings.Contains(request.Prompt, first.Reference.URI) || strings.Contains(request.Prompt, second.Reference.URI) {
		t.Fatal("a captured send included another observer's later reference", request.Prompt)
	}
	remaining := s.DraftAttachments(p.ID)
	if len(remaining) != 1 || remaining[0] != second {
		t.Fatal("a captured send consumed another observer's draft", remaining)
	}
}

func TestSubmitEmptyReferenceSelectionDoesNotReadOrConsumeSharedDrafts(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	p, err := s.Create(t.Context(), "text-only observer", "")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := s.UploadReader(t.Context(), p.ID, "other-observer.txt", strings.NewReader("retained original"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(t.Context(), p.ID, "text only", nil); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	waitIdle(t, s, p.ID)
	if request.Prompt != "text only" || len(s.DraftAttachments(p.ID)) != 1 || s.DraftAttachments(p.ID)[0] != attachment {
		t.Fatal("empty selection borrowed or consumed shared attachments", request.Prompt)
	}
}

func TestSubmitRejectsInvalidReferenceSetsAndPreservesRetryableDrafts(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	p, err := s.Create(t.Context(), "invalid selections", "")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := s.UploadReader(t.Context(), p.ID, "input.txt", strings.NewReader("original"))
	if err != nil {
		t.Fatal(err)
	}
	selected := attachment.DraftSelection()
	changed := selected
	changed.SHA256 = strings.Repeat("0", 64)
	unknown := selected
	unknown.ID = "draft-unknown"
	for _, selection := range [][]DraftReferenceSelection{{selected, selected}, {changed}, {unknown}} {
		if _, err = s.Submit(t.Context(), p.ID, "must not execute", selection); err == nil {
			t.Fatal("invalid references admitted", selection)
		}
	}
	foreign, err := s.Create(t.Context(), "other session", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(t.Context(), foreign.ID, "must not borrow", []DraftReferenceSelection{selected}); err == nil {
		t.Fatal("cross-session reference admitted")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.Submit(canceled, p.ID, "canceled capture", []DraftReferenceSelection{selected}); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled capture admitted", err)
	}
	if len(requests) != 0 || s.Runtime.HasActive() || len(s.DraftAttachments(p.ID)) != 1 {
		t.Fatal("rejected send executed or consumed its retryable draft")
	}
	if _, err = s.Submit(t.Context(), p.ID, "explicit retry", []DraftReferenceSelection{selected}); err != nil {
		t.Fatal(err)
	}
	<-requests
	waitIdle(t, s, p.ID)
	if len(s.DraftAttachments(p.ID)) != 0 {
		t.Fatal("successful retry did not consume its exact selection")
	}
}

type publishReferenceDuringAdmission struct {
	ServiceStore
	publish func()
}

func (s publishReferenceDuringAdmission) BeginTurnOnBranch(ctx context.Context, id, branch, prompt string) (hub.Claim, error) {
	s.publish()
	return s.ServiceStore.BeginTurnOnBranch(ctx, id, branch, prompt)
}

func TestSubmitPreservesReferencesPublishedDuringAdmissionAndIndependentDuplicateOriginals(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	p, err := s.Create(t.Context(), "publication fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.UploadReader(t.Context(), p.ID, "same.txt", strings.NewReader("same original"))
	if err != nil {
		t.Fatal(err)
	}
	later, err := s.UploadReader(t.Context(), p.ID, "same.txt", strings.NewReader("same original"))
	if err != nil || first.Info != later.Info || first.DraftID == later.DraftID {
		t.Fatal("artifact reuse lost independent draft ownership", first, later, err)
	}
	s.RemoveDraftAttachment(p.ID, later.DraftID)
	descriptor, _ := s.Runtime.Descriptor("alva")
	wrapped := publishReferenceDuringAdmission{ServiceStore: s.Store, publish: func() {
		// Deterministically publish an already-saved second observer's reference
		// between prompt validation and the admission receipt.
		s.draftMu.Lock()
		s.attachments[p.ID] = append(s.attachments[p.ID], later)
		s.draftMu.Unlock()
	}}
	s.Store = wrapped
	s.Runtime = hub.New(wrapped)
	t.Cleanup(func() { _ = s.Runtime.Close(context.Background()) })
	if err = s.Runtime.RegisterDescriptor("alva", descriptor); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(t.Context(), p.ID, "consume only captured reference", []DraftReferenceSelection{first.DraftSelection()}); err != nil {
		t.Fatal(err)
	}
	remaining := s.DraftAttachments(p.ID)
	if len(remaining) != 1 || remaining[0] != later {
		t.Fatal("admission erased a later published reference", remaining)
	}
	waitIdle(t, s, p.ID)
	_, data, err := s.Repository.ReadArtifactFull(t.Context(), p.ID, first.Info.SessionID, first.Reference.URI, 1024)
	if err != nil || string(data) != "same original" {
		t.Fatal("consuming a reference changed its retained original", err)
	}
}

func TestUploadStoresOriginalWithoutStartingAndSubmitsOnlyReference(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := context.Background()
	product, err := s.Create(ctx, "files", "")
	if err != nil {
		t.Fatal(err)
	}
	secret := "RAW-LOG-BODY-MUST-NOT-ENTER-THE-PROMPT"
	path := filepath.Join(t.TempDir(), "service.log")
	if err = os.WriteFile(path, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	upload, err := s.Upload(ctx, product.ID, path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("upload started an engine")
	}
	if upload.Info.Bytes != int64(len(secret)) || upload.Reference.URI == "" || !strings.Contains(upload.Info.Processing, "No compression") {
		t.Fatal("missing truthful original manifest")
	}
	page, err := s.Repository.ReadArtifact(ctx, product.ID, upload.Info.SessionID, upload.Reference.URI, 0, 4096)
	if err != nil || string(page.Data) != secret {
		t.Fatal("original not durably retained", err)
	}
	other, err := s.Create(ctx, "other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Repository.ReadArtifact(ctx, other.ID, upload.Info.SessionID, upload.Reference.URI, 0, 4096); err == nil {
		t.Fatal("foreign product read another native artifact")
	}
	if _, err = s.Submit(ctx, product.ID, "Find the relevant errors in the selected file", []DraftReferenceSelection{upload.DraftSelection()}); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if strings.Contains(request.Prompt, secret) || !strings.Contains(request.Prompt, upload.Reference.URI) || !strings.Contains(request.Prompt, "Original bytes were saved; not delivered") {
		t.Fatal("file bytes leaked or reference/processing manifest missing")
	}
	if request.OwnerID != product.ID || request.ResumeSession != upload.Info.SessionID {
		t.Fatal("actual product/native binding lost")
	}
	waitIdle(t, s, product.ID)
	if len(s.DraftAttachments(product.ID)) != 0 {
		t.Fatal("admitted draft not consumed")
	}
	history, err := s.Store.History(ctx, product.ID, 0, 128)
	if err != nil || len(history) < 4 {
		t.Fatal("complete local harness did not persist timeline", err)
	}
}
func TestUploadBudgetAndParkedBranchKeepDraft(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	ctx := context.Background()
	product, err := s.Create(ctx, "files", "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "large.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(20<<20 + 1); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, err = s.Upload(ctx, product.ID, path); err == nil {
		t.Fatal("overlarge upload accepted")
	}
	if err = os.WriteFile(path, []byte("small"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Upload(ctx, product.ID, path); err != nil {
		t.Fatal(err)
	}
	target := s.DefaultTarget
	target.ModelID = "other-model"
	if _, err = s.Store.Switch(ctx, product.ID, target, "test explicit route"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, product.ID, "look", []DraftReferenceSelection{s.DraftAttachments(product.ID)[0].DraftSelection()}); err == nil {
		t.Fatal("parked branch references submitted elsewhere")
	}
	if len(s.DraftAttachments(product.ID)) != 1 || s.Runtime.HasActive() {
		t.Fatal("failed admission consumed draft or executed")
	}
}

type switchBeforeAdmission struct {
	ServiceStore
	target hub.Target
}

func (s switchBeforeAdmission) BeginTurnOnBranch(ctx context.Context, id, branch, prompt string) (hub.Claim, error) {
	if _, err := s.ServiceStore.Switch(ctx, id, s.target, "concurrent explicit route change"); err != nil {
		return hub.Claim{}, err
	}
	return s.ServiceStore.BeginTurnOnBranch(ctx, id, branch, prompt)
}
func TestSelectedFileManifestCannotRaceIntoAnotherBranch(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := context.Background()
	p, err := s.Create(ctx, "route race", "")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := s.UploadReader(ctx, p.ID, "log.txt", strings.NewReader("private original"))
	if err != nil {
		t.Fatal(err)
	}
	target := s.DefaultTarget
	target.EngineID = "different-route-engine"
	wrapped := switchBeforeAdmission{ServiceStore: s.Store, target: target}
	s.Store = wrapped
	s.Runtime = hub.New(wrapped)
	t.Cleanup(func() { _ = s.Runtime.Close(ctx) })
	if _, err = s.Submit(ctx, p.ID, "inspect selected reference", []DraftReferenceSelection{attachment.DraftSelection()}); err == nil {
		t.Fatal("stale branch file manifest admitted")
	}
	if len(s.DraftAttachments(p.ID)) != 1 || s.DraftAttachments(p.ID)[0].BranchID != attachment.BranchID || len(requests) != 0 {
		t.Fatal("route race consumed or sent saved draft")
	}
	entries, err := s.Store.History(ctx, p.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Input != "" {
			t.Fatal("stale manifest reached a committed model Turn")
		}
	}
}

func TestHistoryToolBoundNativeOwnershipAndExplicitRanges(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := context.Background()
	product, err := s.Create(ctx, "history", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, product.ID, "a relevant marker", nil); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	waitIdle(t, s, product.ID)
	detail, err := s.Store.Detail(ctx, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	if request.OwnerID != product.ID {
		t.Fatal("wrong fixture owner")
	}
	tool := &HistoryTool{Store: s.Store, ProductID: product.ID, NativeID: branch.NativeSessionID}
	execution := abi.ToolExecutionContext{SessionID: branch.NativeSessionID, CallID: "history", ActualTool: tool}
	call := wire.ToolCall{ID: "history", Name: "hub_history", Arguments: []byte(`{"action":"search","query":"relevant marker"}`)}
	for _, kind := range []string{"missing actual tool", "missing call ID", "duplicate action", "case alias"} {
		bad, input := execution, call
		switch kind {
		case "missing actual tool":
			bad.ActualTool = nil
		case "missing call ID":
			bad.CallID, input.ID = "", ""
		case "duplicate action":
			input.Arguments = []byte(`{"action":"list","action":"list"}`)
		case "case alias":
			input.Arguments = []byte(`{"Action":"list"}`)
		}
		if _, err := tool.Execute(ctx, bad, input); err == nil {
			t.Errorf("%s admitted", kind)
		}
	}
	for _, args := range []string{`{"action":"list","limit":50}`, `{"action":"search","limit":50,"query":"test"}`, `{"action":"read","limit":2049,"sequence":1}`, `{"action":"read","sequence":999999}`} {
		bad := call
		bad.Arguments = []byte(args)
		var problem *abi.ToolFailedError
		if out, err := tool.Execute(ctx, execution, bad); !errors.As(err, &problem) || len(out.Content) > 0 {
			t.Errorf("model cannot correct an invalid history page %q: %v", args, err)
		}
	}
	for _, want := range []string{"1..10", "1..2048"} {
		if !strings.Contains(string(tool.ParametersSchema()), want) {
			t.Errorf("missing action-specific history page size %s", want)
		}
	}
	result, err := tool.Execute(ctx, execution, call)
	if err != nil || !strings.Contains(result.Content[0].Text, "scanned_through") {
		t.Fatal("bounded literal history search failed", err)
	}
	call.Arguments = []byte(`{"action":"read","sequence":1,"offset":0,"limit":20}`)
	result, err = tool.Execute(ctx, execution, call)
	if err != nil || !strings.Contains(result.Content[0].Text, "next_offset") {
		t.Fatal("explicit range read failed", err)
	}
	execution.SessionID = "foreign"
	var failure *abi.ToolFailedError
	if _, err = tool.Execute(ctx, execution, call); err == nil || errors.As(err, &failure) {
		t.Fatal("foreign native history access accepted or softened")
	}
}
func TestInspectorReadsOnlyCommittedBoundBranchWithoutStarting(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := context.Background()
	product, err := s.Create(ctx, "inspect", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, product.ID, "small input", nil); err != nil {
		t.Fatal(err)
	}
	<-requests
	waitIdle(t, s, product.ID)
	detail, err := s.Store.Detail(ctx, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Inspector(ctx, product.ID, branch.ID, "", 0, 0)
	if err != nil || len(page.Entries) == 0 || len(page.Entries) > 10 {
		t.Fatal("bounded metadata unavailable", err)
	}
	body, err := s.InspectorRead(ctx, product.ID, branch.ID, page.Entries[0].Value.URI, 0)
	if err != nil || len(body.Text) > 2048 {
		t.Fatal("bounded body read failed", err)
	}
	if _, err = s.Inspector(ctx, product.ID, "foreign-branch", "", 0, 0); err == nil {
		t.Fatal("unknown branch authorized")
	}
	other, err := s.Create(ctx, "other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.InspectorRead(ctx, other.ID, branch.ID, page.Entries[0].Value.URI, 0); err == nil {
		t.Fatal("foreign native reference was read")
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("Inspector resumed or started execution")
	}
}
