package bootstrap

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestBotCheckpointStopsUnreviewedWriteBeforeApproval(t *testing.T) {
	ctx := t.Context()
	var requests, workerCalls, leadCalls atomic.Int32
	ids := regexp.MustCompile(`check-[a-f0-9]{32}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages json.RawMessage `json:"messages"`
		}
		if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); e != nil {
			t.Error(e)
			return
		}
		text := string(req.Messages)
		tool := func(name, args string) {
			reply := httptest.NewRecorder()
			waitReply(reply, name, args, "")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Replace(reply.Body.String(), "wait-call", fmt.Sprintf("gate-%d", requests.Add(1)), 1)))
		}
		if strings.Contains(text, "[Split Chat:") {
			n := leadCalls.Add(1)
			found := ids.FindAllString(text, -1)
			if len(found) == 0 || strings.Contains(text, "first.txt") || strings.Contains(text, "K1360") {
				t.Error("missing check or full worker data")
				waitReply(w, "", "", "error")
				return
			}
			answer := "resubmit"
			if n == 2 {
				if !strings.Contains(text, "CORRECTED-7") {
					t.Error("new sample missing")
				}
				answer = "proceed"
			} else if n > 2 {
				t.Error("unexpected third request")
				waitReply(w, "", "", "stop")
				return
			}
			tool("hub_team", fmt.Sprintf(`{"action":"guide","check_id":"%s","decision":"%s","body":"use 7"}`, found[len(found)-1], answer))
			return
		}
		switch workerCalls.Add(1) {
		case 1:
			if !strings.Contains(text, "FIRST-SAMPLE") {
				t.Error("assignment missing review")
			}
			tool("write", `{"files":[{"path":"first.txt","content":"bad"}]}`)
		case 2:
			if !strings.Contains(text, "Not executed.") {
				t.Error("worker did not receive a skipped result")
			}
			tool("hub_team", `{"action":"check_in","body":"K1360 SAMPLE-2"}`)
		case 3:
			if !strings.Contains(text, "Brief not sent.") {
				t.Error("invalid sample not rejected")
			}
			tool("hub_team", `{"action":"check_in","body":"SAMPLE-2"}`)
		case 4:
			if !strings.Contains(text, "resubmit") {
				t.Error("missing request for another sample")
			}
			tool("hub_team", `{"action":"check_in","body":"CORRECTED-7"}`)
		case 5:
			if !strings.Contains(text, "proceed") {
				t.Error("missing confirmation")
			}
			tool("write", `{"files":[{"path":"final.txt","content":"approved 7"}]}`)
		case 6:
			waitReply(w, "", "", "saved")
		default:
			t.Error("unexpected worker call")
			waitReply(w, "", "", "stop")
		}
	}))
	t.Cleanup(server.Close)
	s, p, lead, team, w := botReviewFixture(t, server.URL, true, 2)
	if err := s.SetPermissionPolicy(ctx, w.SessionID, hub.PermissionAsk, false); err != nil {
		t.Fatal(err)
	}
	job, err := s.EnqueueWorkerAssignment(ctx, lead, team, w.ID, hub.WorkerAssignment{Scope: "write final.txt", Checkpoint: "FIRST-SAMPLE", BriefPattern: "SAMPLE-[0-9]|CORRECTED-[0-9]"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead, team, w.ID); err != nil {
		t.Fatal(err)
	}
	approvals, writes := 0, 0
	deadline := time.Now().Add(12 * time.Second)
	for s.Teams.Status(w.ID).Active || s.Runtime.SessionActive(lead) {
		if time.Now().After(deadline) {
			t.Fatal("checkpoint did not settle")
		}
		for _, id := range []string{w.SessionID, lead} {
			pp, err := s.PendingApprovals(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range pp {
				switch a.ToolName {
				case "hub_team":
					approvals++
				case "write":
					if approvals != 4 || len(a.Effect.Resources) != 1 || filepath.Base(a.Effect.Resources[0].Resource) != "final.txt" {
						t.Fatalf("asked to execute an unreviewed action approvals=%d resources=%v", approvals, a.Effect.Resources)
					}
					writes++
				default:
					t.Fatal(a.ToolName)
				}
				if e := s.RespondApproval(ctx, id, a.ID, true); e != nil {
					t.Fatal(e)
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, e := os.Lstat(filepath.Join(p.Workspace, "first.txt")); !os.IsNotExist(e) {
		t.Fatal("stale write took place", e)
	}
	content, e := os.ReadFile(filepath.Join(p.Workspace, "final.txt"))
	if e != nil || string(content) != "approved 7" || writes != 1 || approvals != 4 || workerCalls.Load() != 6 || leadCalls.Load() != 2 {
		t.Fatalf("writes=%d approvals=%d worker=%d lead=%d data=%q err=%v", writes, approvals, workerCalls.Load(), leadCalls.Load(), content, e)
	}
	page, err := s.Teams.WorkerTasks(ctx, lead, team, w.ID, 0, 2)
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != job.ID || page.Tasks[0].Status != engine.Succeeded {
		t.Fatal(page, err)
	}
}
