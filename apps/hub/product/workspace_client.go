package product

import (
	"context"

	"github.com/QuincySx/Alva/apps/hub"
)

// WorkspaceClient is the common host-side session port. A share binds one
// session before projecting display facts. Store, credentials, engine routes
// and management operations are deliberately outside this interface.
type WorkspaceClient interface {
	TranscriptStore
	Detail(context.Context, string) (hub.Detail, error)
	Active(string) (string, bool)
	Send(context.Context, string, string, []DraftReferenceSelection) (TurnStart, error)
	Stop(context.Context, string, string) error
	interactionClient
}

type interactionClient interface {
	PendingInteractions(context.Context, string) ([]Interaction, error)
	RespondInteraction(context.Context, string, Interaction, InteractionResponse) error
}

type localWorkspaceClient struct {
	*ConversationService
	*TurnService
	interactionClient
}

func (s *HubService) Workspace() WorkspaceClient {
	return localWorkspaceClient{s.Conversations, s.Turns, s}
}
