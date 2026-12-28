package product

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
)

// Measure the fourth member's group input only. Keep the SQLite reads in the
// measurement, but exclude setup, publication, role prompts and model calls.
type botContextCase struct {
	name      string
	oldRounds int
	replySize int
}

var botContextCases = []botContextCase{
	{"short", 0, 256},
	{"history", 7, 4 << 10},
	{"oversize", 7, 28 << 10},
	{"labeled", 7, 4 << 10},
}

var botContextModes = []struct {
	name string
	mode hub.CompanionContextMode
}{
	{"history", hub.CompanionContextHistory},
	{"relay", hub.CompanionContextRelay},
	{"board", hub.CompanionContextBoard},
	{"independent", hub.CompanionContextIndependent},
	{"critic", hub.CompanionContextCritic},
	{"lead", hub.CompanionContextLead},
}

const botContextRequest = "核对候选版本 v8 的变更、测试和复核结果，列出未解决的风险。"

func botContextReply(version, step, size int) string {
	head := fmt.Sprintf("证据 EVIDENCE-v%d-%d，详见报告 %d/%d。\n", version, step, version, step)
	middle := fmt.Sprintf("\n阻塞项 BLOCK-v%d-%d\n", version, step)
	tail := fmt.Sprintf("\n待核实 RISK-v%d-%d", version, step)
	pad := func(n int) string {
		const line = "检查记录：读取配置，比较预期值与实际值，保留原始日志。\n"
		return strings.Repeat(line, n/len(line)) + strings.Repeat(" ", n%len(line))
	}
	n := size - len(head) - len(middle) - len(tail)
	return head + pad(n/2) + middle + pad(n-n/2) + tail
}

func botContextFixture(t testing.TB, mode hub.CompanionContextMode, c botContextCase) func() (string, error) {
	t.Helper()
	ctx := t.Context()
	store, err := productstore.Open(ctx, filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	companions, err := NewCompanionService(store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = companions.Close(context.Background()) })
	s := &HubService{Companions: companions}
	const owner = hub.LocalCompanionOwner
	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	var ids []string
	for _, name := range []string{"实现", "测试", "复核", "汇总"} {
		p, err := store.SaveCompanion(ctx, hub.CompanionProfile{
			OwnerID: owner, Name: name, Target: target, PermissionPolicy: hub.PermissionAsk, Enabled: true,
		}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	g, err := store.SaveCompanionGroup(ctx, hub.CompanionGroup{
		OwnerID: owner, Name: "发布核对", Members: ids, Workspace: t.TempDir(), Enabled: true,
		ReplyMode: "mentions", ReplyLimit: 4, ContextMode: mode,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var r hub.CompanionRound
	for version := 8 - c.oldRounds; version <= 8; version++ {
		members, replySize := ids, c.replySize
		if version < 8 {
			members, replySize = ids[:3], 4<<10
		}
		request := strings.Replace(botContextRequest, "v8", fmt.Sprintf("v%d", version), 1)
		r, err = store.BeginCompanionRound(ctx, owner, g.ID, g.Revision, request, members)
		if err != nil {
			t.Fatal(err)
		}
		for i, member := range r.Members[:3] {
			r.Stage = "publishing"
			r.ActiveTurnID = fmt.Sprintf("turn-%d-%d", version, i)
			r, err = store.SaveCompanionRoundProgress(ctx, owner, r, r.Revision)
			if err != nil {
				t.Fatal(err)
			}
			reply := botContextReply(version, i+1, replySize)
			if version == 8 && c.name == "labeled" {
				reply += fmt.Sprintf("\nHandoff: EVIDENCE-v8-%d BLOCK-v8-%d RISK-v8-%d", i+1, i+1, i+1)
			}
			r, err = store.PublishCompanionReply(ctx, owner, r.ID, r.Revision, hub.CompanionMessage{
				ID: r.ID + "-" + member.CompanionID, RoundID: r.ID, GroupID: g.ID, GroupRevision: g.ScopeRevision,
				CompanionID: member.CompanionID, Author: member.Profile.Name, SessionID: member.SessionID,
				TurnID: r.ActiveTurnID, Status: "completed", CreatedAt: r.CreatedAt, Text: reply,
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if version < 8 {
			if err := store.FinishCompanionRound(ctx, owner, r.ID, "completed", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	return func() (string, error) {
		return s.groupContext(ctx, g, r, r.Members[r.NextMember], "")
	}
}

func TestBotContextInputs(t *testing.T) {
	for _, c := range botContextCases {
		for _, m := range botContextModes {
			t.Run(c.name+"/"+m.name, func(t *testing.T) {
				prompt, err := botContextFixture(t, m.mode, c)()
				if err != nil {
					t.Fatal(err)
				}
				delivered := func(kind string) int {
					n := 0
					for i := 1; i <= 3; i++ {
						if strings.Contains(prompt, fmt.Sprintf("%s-v8-%d", kind, i)) {
							n++
						}
					}
					return n
				}
				heads, middle, tails := delivered("EVIDENCE"), delivered("BLOCK"), delivered("RISK")
				requests := strings.Count(prompt, botContextRequest)
				t.Logf("bytes=%d evidence=%d/3 blockers=%d/3 risks=%d/3 requests=%d", len(prompt), heads, middle, tails, requests)
				if requests == 0 || (m.mode != hub.CompanionContextHistory && requests != 1) {
					t.Fatalf("unexpected request count %d", requests)
				}
				if m.mode != hub.CompanionContextHistory && strings.Count(prompt, "EVIDENCE-v") != heads {
					t.Fatal("stale or repeated evidence")
				}
				switch m.mode {
				case hub.CompanionContextHistory:
					if c.replySize <= 4<<10 && heads+middle+tails != 9 {
						t.Fatal("the current replies fit in the history window")
					}
				case hub.CompanionContextBoard:
					if heads != 3 || tails != 3 || (c.replySize <= 4<<10 && middle != 3) {
						t.Fatal("missing member excerpt")
					}
				case hub.CompanionContextRelay:
					if heads != 1 || tails != 1 || !strings.Contains(prompt, "EVIDENCE-v8-3") || !strings.Contains(prompt, "RISK-v8-3") {
						t.Fatal("expected only the previous member's excerpt")
					}
					if c.name == "labeled" && !strings.Contains(prompt, "BLOCK-v8-3") {
						t.Fatal("previous member's explicit handoff lost its blocker")
					}
				case hub.CompanionContextIndependent:
					if heads+middle+tails != 0 {
						t.Fatal("peer messages leaked into independent input")
					}
				case hub.CompanionContextCritic:
					if heads != 1 || tails != 1 || !strings.Contains(prompt, "EVIDENCE-v8-1") || strings.Contains(prompt, "EVIDENCE-v8-2") || strings.Contains(prompt, "EVIDENCE-v8-3") {
						t.Fatalf("critic must see ONLY author candidate (slot 0), got heads=%d tails=%d", heads, tails)
					}
					if !strings.Contains(prompt, "Verdict: PASS or Verdict: BLOCK") {
						t.Fatal("critic prompt missing explicit PASS/BLOCK review directive")
					}
				case hub.CompanionContextLead:
					// At slot 3 (final synthesizer of 4 members), Lead receives all 3 digests.
					if heads != 3 || tails != 3 {
						t.Fatalf("lead synthesizer expected all 3 digests, got heads=%d tails=%d", heads, tails)
					}
				}
				if os.Getenv("ALVA_BOT_CONTEXT_DUMP") == "1" {
					encoded, err := json.Marshal(prompt)
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("BOT_CONTEXT %s %s %s", c.name, m.name, encoded)
				}
			})
		}
	}
}

func BenchmarkBotContext(b *testing.B) {
	for _, c := range botContextCases {
		for _, m := range botContextModes {
			b.Run(c.name+"/"+m.name, func(b *testing.B) {
				input := botContextFixture(b, m.mode, c)
				b.ReportAllocs()
				var prompt string
				var err error
				for b.Loop() {
					prompt, err = input()
					if err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(len(prompt)), "prompt-B/op")
			})
		}
	}
}
