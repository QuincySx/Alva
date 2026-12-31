//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
)

// servicePorts keeps native views independent of the transport. Embedded
// hosts may bind optional services independently. Reading a file must not
// snapshot unrelated services (or race an unrelated service replacement).
type servicePorts struct {
	desktopapi.Operations
	local    *product.HubService
	client   *desktopapi.Client
	snapshot *presentationSnapshot
}

func portsFor(local *product.HubService, c *desktopapi.Client) servicePorts {
	if c != nil {
		return servicePorts{Operations: c.Operations, client: c}
	}
	if local == nil {
		return servicePorts{}
	}
	return servicePorts{Operations: local, local: local}
}
func hostedPorts(c *desktopapi.Client, snap *presentationSnapshot) servicePorts {
	var ops desktopapi.Operations
	if c.Operations != nil {
		ops = cachedOperations{Operations: c.Operations, snapshot: snap}
	}
	return servicePorts{Operations: ops, client: c, snapshot: snap}
}
func (p *NativePage) rawAPI() servicePorts { return portsFor(p.Service, p.client) }
func (p *NativePage) api() servicePorts {
	if p.isHosted() && p.client != nil {
		return hostedPorts(p.client, p.presentationSnapshot())
	}
	return portsFor(p.Service, p.client)
}
func (m *nativeWindows) api() servicePorts {
	if isRemoteClient(m.client) {
		snap := initialPresentationSnapshot(m.client)
		for p := range m.pages {
			if s := p.presentationSnapshot(); s != nil && s.loaded {
				// An idle page cannot override an active sibling.
				snap = s
				if s.anyActive {
					break
				}
			}
		}
		return hostedPorts(m.client, snap)
	}
	return portsFor(m.service, m.client)
}
func (a servicePorts) Attention() desktopapi.AttentionPort {
	if a.client != nil {
		return a.client.Attention
	}
	if a.local == nil || a.local.Attention == nil {
		return nil
	}
	return a.local.Attention
}
func (a servicePorts) PullRequests() desktopapi.PullRequestsPort {
	if a.client != nil {
		return a.client.PullRequests
	}
	if a.local == nil || a.local.PullRequests == nil {
		return nil
	}
	return a.local.PullRequests
}
func (a servicePorts) Automations() desktopapi.AutomationsPort {
	if a.client != nil {
		if a.client.Automations == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedAutomationsPort{AutomationsPort: a.client.Automations, snapshot: a.snapshot}
		}
		return a.client.Automations
	}
	if a.local.Automations == nil {
		return nil
	}
	return a.local.Automations
}
func (a servicePorts) Changes() desktopapi.ChangesPort {
	if a.client != nil {
		if a.client.Changes == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedChangesPort{ChangesPort: a.client.Changes, snapshot: a.snapshot}
		}
		return a.client.Changes
	}
	if a.local.Changes == nil {
		return nil
	}
	return a.local.Changes
}
func (a servicePorts) Companions() desktopapi.CompanionsPort {
	if a.client != nil {
		return a.client.Companions
	}
	if a.local.Companions == nil {
		return nil
	}
	return a.local.Companions
}
func (a servicePorts) ComposerDrafts() desktopapi.ComposerDraftsPort {
	if a.client != nil {
		return a.client.ComposerDrafts
	}
	if a.local.ComposerDrafts == nil {
		return nil
	}
	return a.local.ComposerDrafts
}
func (a servicePorts) Connections() desktopapi.ConnectionsPort {
	if a.client != nil {
		if a.client.Connections == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedConnectionsPort{ConnectionsPort: a.client.Connections, snapshot: a.snapshot}
		}
		return a.client.Connections
	}
	if a.local.Connections == nil {
		return nil
	}
	return a.local.Connections
}
func (a servicePorts) Connectors() desktopapi.ConnectorsPort {
	if a.client != nil {
		return a.client.Connectors
	}
	if a.local == nil || a.local.Connectors == nil {
		return nil
	}
	return a.local.Connectors
}
func (a servicePorts) ConversationTabs() desktopapi.ConversationTabsPort {
	if a.client != nil {
		return a.client.ConversationTabs
	}
	if a.local.ConversationTabs == nil {
		return nil
	}
	return a.local.ConversationTabs
}
func (a servicePorts) Conversations() desktopapi.ConversationsPort {
	if a.client != nil {
		return a.client.Conversations
	}
	if a.local.Conversations == nil {
		return nil
	}
	return a.local.Conversations
}
func (a servicePorts) Developer() desktopapi.DeveloperPort {
	if a.client != nil {
		return a.client.Developer
	}
	if a.local.Developer == nil {
		return nil
	}
	return a.local.Developer
}
func (a servicePorts) DeveloperWorkspaces() desktopapi.DeveloperWorkspacesPort {
	if a.client != nil {
		return a.client.DeveloperWorkspaces
	}
	if a.local.DeveloperWorkspaces == nil {
		return nil
	}
	return a.local.DeveloperWorkspaces
}
func (a servicePorts) Gateway() desktopapi.GatewayPort {
	if a.client != nil {
		if a.client.Gateway == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedGatewayPort{GatewayPort: a.client.Gateway, snapshot: a.snapshot}
		}
		return a.client.Gateway
	}
	if a.local.Gateway == nil {
		return nil
	}
	return a.local.Gateway
}
func (a servicePorts) GitReview() desktopapi.GitReviewPort {
	if a.client != nil {
		return a.client.GitReview
	}
	if a.local.GitReview == nil {
		return nil
	}
	return a.local.GitReview
}
func (a servicePorts) Goals() desktopapi.GoalsPort {
	if a.client != nil {
		return a.client.Goals
	}
	if a.local.Goals == nil {
		return nil
	}
	return a.local.Goals
}
func (a servicePorts) LocalEngines() desktopapi.LocalEnginesPort {
	if a.client != nil {
		if a.client.LocalEngines == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedLocalEnginesPort{LocalEnginesPort: a.client.LocalEngines, snapshot: a.snapshot}
		}
		return a.client.LocalEngines
	}
	if a.local.LocalEngines == nil {
		return nil
	}
	return a.local.LocalEngines
}
func (a servicePorts) Memory() desktopapi.MemoryPort {
	if a.client != nil {
		return a.client.Memory
	}
	if a.local.Memory == nil {
		return nil
	}
	return a.local.Memory
}
func (a servicePorts) Preferences() desktopapi.PreferencesPort {
	if a.client != nil {
		if a.client.Preferences == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedPreferencesPort{PreferencesPort: a.client.Preferences, snapshot: a.snapshot}
		}
		return a.client.Preferences
	}
	if a.local.Preferences == nil {
		return nil
	}
	return a.local.Preferences
}
func (a servicePorts) Search() desktopapi.SearchPort {
	if a.client != nil {
		return a.client.Search
	}
	if a.local.Search == nil {
		return nil
	}
	return a.local.Search
}
func (a servicePorts) Settings() desktopapi.SettingsPort {
	if a.client != nil {
		return a.client.Settings
	}
	if a.local.Settings == nil {
		return nil
	}
	return a.local.Settings
}
func (a servicePorts) SubagentTranscripts() desktopapi.SubagentTranscriptsPort {
	if a.client != nil {
		return a.client.SubagentTranscripts
	}
	if a.local.SubagentTranscripts == nil {
		return nil
	}
	return a.local.SubagentTranscripts
}
func (a servicePorts) Teams() desktopapi.TeamsPort {
	if a.client != nil {
		return a.client.Teams
	}
	if a.local.Teams == nil {
		return nil
	}
	return a.local.Teams
}
func (a servicePorts) Traces() desktopapi.TracesPort {
	if a.client != nil {
		return a.client.Traces
	}
	if a.local.Traces == nil {
		return nil
	}
	return a.local.Traces
}
func (a servicePorts) Transcripts() desktopapi.TranscriptsPort {
	if a.client != nil {
		return a.client.Transcripts
	}
	if a.local.Transcripts == nil {
		return nil
	}
	return a.local.Transcripts
}
func (a servicePorts) Turns() desktopapi.TurnsPort {
	if a.client != nil {
		if a.client.Turns == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedTurnsPort{TurnsPort: a.client.Turns, snapshot: a.snapshot, remote: isRemoteClient(a.client)}
		}
		return a.client.Turns
	}
	if a.local.Turns == nil {
		return nil
	}
	return a.local.Turns
}
func (a servicePorts) WorkspaceFeatures() desktopapi.WorkspaceFeaturesPort {
	if a.client != nil {
		if a.client.WorkspaceFeatures == nil {
			return nil
		}
		if a.snapshot != nil {
			return cachedWorkspaceFeaturesPort{WorkspaceFeaturesPort: a.client.WorkspaceFeatures, snapshot: a.snapshot}
		}
		return a.client.WorkspaceFeatures
	}
	if a.local.WorkspaceFeatures == nil {
		return nil
	}
	return a.local.WorkspaceFeatures
}
func (a servicePorts) WorkspaceViews() desktopapi.WorkspaceViewsPort {
	if a.client != nil {
		return a.client.WorkspaceViews
	}
	if a.local.WorkspaceViews == nil {
		return nil
	}
	return a.local.WorkspaceViews
}
func (a servicePorts) Workspace() desktopapi.WorkspacePort {
	if a.client != nil {
		return a.client.Workspace
	}
	return a.local.Workspace()
}
func (a servicePorts) DataDirectory() string {
	if a.client != nil {
		return a.client.CurrentDescription().DataDirectory
	}
	return a.local.DataDirectory
}
func (a servicePorts) Demo() bool {
	if a.client != nil {
		return a.client.CurrentDescription().Demo
	}
	return a.local.Demo
}
func (a servicePorts) LaunchEngine() string {
	if a.client != nil {
		return a.client.CurrentDescription().LaunchEngine
	}
	return a.local.LaunchEngine
}
func (a servicePorts) DefaultTarget() hub.Target {
	if a.client != nil {
		return a.client.CurrentDescription().DefaultTarget
	}
	return a.local.DefaultTarget
}
func (a servicePorts) Targets() []hub.Target {
	if a.client != nil {
		return a.client.CurrentDescription().Targets
	}
	return a.local.Targets
}
