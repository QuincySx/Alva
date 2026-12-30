package desktopapi

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/sqlite"
)

func TestSplitChatRoleAndWorkerThreadRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	target := hub.Target{EngineID: "alva", ModelID: "m", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	lead, err := store.CreateSession(ctx, "lead", t.TempDir(), target)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	team := detail.Team.ID
	worker, err := store.AddWorker(ctx, lead.ID, team, "结算", target)
	if err != nil {
		t.Fatal(err)
	}
	bots, err := product.NewCompanionService(store)
	if err != nil {
		t.Fatal(err)
	}
	defer bots.Close(context.Background())
	service := &product.HubService{Store: store, Teams: product.NewTeamCoordinator(store, nil), Companions: bots}
	path, ln := listenRPCTestSocket(t)
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{Client: &Client{Operations: service}, Compatible: func([]byte) bool { return true }, Close: func(context.Context) error { return nil }}, nil
		})
	}()
	defer func() { cancel(); <-done }()
	lease, err := Connect(ctx, path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close(context.Background())
	remote := lease.Client.Operations
	// A changed profile must remain a typed conflict after crossing the
	// native window boundary, so both composers revoke the same approval.
	bot, err := store.SaveCompanion(ctx, hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Name: "私聊复核", Target: target, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	edited := bot
	edited.Role = "changed"
	if _, err = store.SaveCompanion(ctx, edited, bot.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = remote.OpenCompanion(ctx, bot.OwnerID, bot.ID, true, bot); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Errorf("stale open did not return a conflict: %v", err)
	}
	if _, err = remote.SubmitCompanion(ctx, bot.OwnerID, bot.ID, "draft", true, bot); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Errorf("stale submission did not return a conflict: %v", err)
	}
	if _, err = store.CompanionConversation(ctx, bot.OwnerID, bot.ID, "", 0); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("stale RPC opened a private chat", err)
	}
	role, err := remote.SplitChatTarget(ctx, lead.ID, worker.SessionID)
	if err != nil || role.WorkerID != worker.ID || role.TeamID != team {
		t.Fatal(role, err)
	}
	sent, err := remote.PostWorkerNote(ctx, lead.ID, team, worker.ID, "请核对 307")
	if err != nil || sent.Sequence == 0 || sent.ToWorkerID != worker.ID {
		t.Fatal(sent, err)
	}
	reply, err := store.PostTeamMessage(ctx, lead.ID, team, worker.ID, hub.TeamLead, "", "已确认 307")
	if err != nil {
		t.Fatal(err)
	}
	newer, err := remote.WorkerThread(ctx, lead.ID, team, worker.ID, sent.Sequence, 0)
	if err != nil || newer.Page.Names[worker.ID] != worker.Name || len(newer.Page.Messages) != 1 || newer.Page.Messages[0] != reply {
		t.Fatal(newer, err)
	}
	older, err := remote.WorkerThread(ctx, lead.ID, team, worker.ID, 0, reply.Sequence)
	if err != nil || len(older.Page.Messages) != 1 || older.Page.Messages[0] != sent {
		t.Fatal(older, err)
	}
}
