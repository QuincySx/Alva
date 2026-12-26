// Package hubadapter adapts *product.HubService to the narrow
// guishare.ShareableWorkspace port so neither guishare nor product depends on
// the other.
package hubadapter

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
)

type workspaceAdapter struct {
	service *product.HubService
}

// Wrap returns a guishare.ShareableWorkspace backed by service, or nil when
// service is nil.
func Wrap(service *product.HubService) guishare.ShareableWorkspace {
	if service == nil {
		return nil
	}
	return workspaceAdapter{service: service}
}

func (a workspaceAdapter) SessionClient() guishare.SessionClient {
	return clientAdapter{client: a.service.Workspace()}
}

func (a workspaceAdapter) RemoteCommands() hub.RemoteCommandStore {
	return a.service.RemoteCommands()
}

func (a workspaceAdapter) MayHavePendingInteractions(id string) bool {
	return a.service.MayHavePendingInteractions(id)
}

func (a workspaceAdapter) DataDirectory() string {
	return a.service.DataDirectory
}

type clientAdapter struct {
	client product.WorkspaceClient
}

func (c clientAdapter) Detail(ctx context.Context, id string) (hub.Detail, error) {
	return c.client.Detail(ctx, id)
}

func (c clientAdapter) History(ctx context.Context, id string, after uint64, limit int) ([]hub.HistoryEntry, error) {
	return c.client.History(ctx, id, after, limit)
}

func (c clientAdapter) HistoryBefore(ctx context.Context, id string, before uint64, limit int) ([]hub.HistoryEntry, error) {
	return c.client.HistoryBefore(ctx, id, before, limit)
}

func (c clientAdapter) Active(id string) (string, bool) {
	return c.client.Active(id)
}

func (c clientAdapter) Send(ctx context.Context, id, text string) error {
	_, err := c.client.Send(ctx, id, text, nil)
	return err
}

func (c clientAdapter) SendOnBranchLine(ctx context.Context, id, branchID, lineID, text string) error {
	if sender, ok := c.client.(interface {
		SendOnBranchLine(context.Context, string, string, string, string) (product.TurnStart, error)
	}); ok {
		_, err := sender.SendOnBranchLine(ctx, id, branchID, lineID, text)
		return err
	}
	_, err := c.client.Send(ctx, id, text, nil)
	return err
}

func (c clientAdapter) Stop(ctx context.Context, id, executionID string) error {
	return c.client.Stop(ctx, id, executionID)
}

func (c clientAdapter) PendingInteractions(ctx context.Context, id string) ([]guishare.Interaction, error) {
	items, err := c.client.PendingInteractions(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]guishare.Interaction, 0, len(items))
	for _, item := range items {
		questions := make([]guishare.InteractionQuestion, 0, len(item.View.Questions))
		for _, q := range item.View.Questions {
			questions = append(questions, guishare.InteractionQuestion{
				ID:       q.ID,
				Text:     q.Text,
				Options:  append([]string(nil), q.Options...),
				Multiple: q.Multiple,
				Other:    q.Other,
				Secret:   q.Secret,
			})
		}
		out = append(out, guishare.Interaction{
			Kind:           guishare.InteractionKind(item.View.Kind),
			Name:           item.View.Name,
			Detail:         item.View.Detail,
			RawInputDetail: item.View.RawInputDetail,
			Truncated:      item.View.Truncated,
			Questions:      questions,
			Token:          item,
		})
	}
	return out, nil
}

func (c clientAdapter) SameInteraction(a, b guishare.Interaction) bool {
	pa, okA := a.Token.(product.Interaction)
	pb, okB := b.Token.(product.Interaction)
	if !okA || !okB {
		return false
	}
	return pa.Same(pb)
}

func (c clientAdapter) RespondInteraction(ctx context.Context, id string, item guishare.Interaction, response guishare.InteractionResponse) error {
	pi, ok := item.Token.(product.Interaction)
	if !ok {
		return errors.New("interaction handle is invalid")
	}
	pr := product.InteractionResponse{Allow: response.Allow}
	if len(response.Answers) > 0 {
		pr.Answers = make(map[string]product.InteractionAnswer, len(response.Answers))
		for k, v := range response.Answers {
			pr.Answers[k] = product.InteractionAnswer{
				QuestionID: v.QuestionID,
				Text:       v.Text,
				Options:    append([]int(nil), v.Options...),
			}
		}
	}
	return c.client.RespondInteraction(ctx, id, pi, pr)
}
