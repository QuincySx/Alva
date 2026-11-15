// INPUT: SettingsService, hub AppSettingsStore (new-session tier, workspace approvals) and the application capability intent
// OUTPUT: SaveDefaultPermission (value CAS + explicit Full confirmation), WorkspaceApprovals (all workspaces, still-valid flag) and RevokeWorkspaceApproval
// POS: [L7 Hub product] Application-level permission page entries; never changes an existing session's tier or grants host access
package product

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

// ErrFullPermissionConfirmation refuses Full without the explicit scope
// confirmation the composer also requires.
var ErrFullPermissionConfirmation = errors.New("完全访问需要先确认允许的范围。")

// SaveDefaultPermission sets the tier new sessions start from. expected is the
// default the form loaded; a different saved value is a conflict and the
// draft is kept. Existing sessions keep their own saved tier.
func (s *SettingsService) SaveDefaultPermission(ctx context.Context, scope SettingsScope, expected, policy hub.PermissionPolicy, confirmed bool) (SettingsView, error) {
	if !scope.App {
		return SettingsView{}, errors.New("新任务的默认权限是应用设置。")
	}
	if err := policy.Validate(); err != nil {
		return SettingsView{}, err
	}
	if policy.Effective() == hub.PermissionFull && !confirmed {
		return SettingsView{}, ErrFullPermissionConfirmation
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	source, err := s.source(ctx, scope)
	if err != nil {
		return SettingsView{}, err
	}
	if source.app.DefaultPermission.Effective() != expected.Effective() {
		return SettingsView{}, ErrSettingsConflict
	}
	if _, err = s.store.SaveDefaultPermission(ctx, source.app.Revision, policy.Effective()); err != nil {
		if errors.Is(err, hub.ErrAppSettingsConflict) {
			return SettingsView{}, ErrSettingsConflict
		}
		return SettingsView{}, err
	}
	return s.reload(ctx, scope)
}

// WorkspaceApprovalView is one recorded workspace approval. Current is false
// when the item was removed or its configuration changed since approval; such
// an approval no longer lets anything run and the item must be approved again.
type WorkspaceApprovalView struct {
	hub.WorkspaceApproval
	Name    string `json:"name,omitempty"`
	Current bool   `json:"current"`
}

// WorkspaceApprovals lists what has been approved in every workspace.
func (s *SettingsService) WorkspaceApprovals(ctx context.Context) ([]WorkspaceApprovalView, error) {
	app, err := s.store.AppSettings(ctx)
	if err != nil {
		return nil, err
	}
	approvals, err := s.store.AllWorkspaceApprovals(ctx)
	if err != nil {
		return nil, err
	}
	current := make(map[string]string)
	for _, item := range app.Capabilities.Items() {
		if item.Host {
			current[item.Key()] = item.Fingerprint
		}
	}
	names := capabilityNames(app.Capabilities)
	result := make([]WorkspaceApprovalView, 0, len(approvals))
	for _, approval := range approvals {
		key := approval.Kind + "\x00" + approval.Item
		result = append(result, WorkspaceApprovalView{WorkspaceApproval: approval, Name: names[key], Current: current[key] != "" && current[key] == approval.Fingerprint})
	}
	return result, nil
}

// RevokeWorkspaceApproval withdraws one recorded approval; the item stops
// running in that workspace from the next Turn until approved again.
func (s *SettingsService) RevokeWorkspaceApproval(ctx context.Context, workspace, kind, item string) error {
	if workspace == "" || kind == "" {
		return errors.New("请选择要撤销的批准。")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.DeleteWorkspaceApproval(ctx, workspace, kind, item)
}

// capabilityNames maps host items to the display names saved with them.
func capabilityNames(c hub.Capabilities) map[string]string {
	names := make(map[string]string)
	for _, server := range c.MCP {
		names[hub.CapabilityMCP+"\x00"+server.ID] = server.Name
	}
	for _, entry := range c.AEP {
		names[hub.CapabilityAEP+"\x00"+entry.ID] = entry.Name
	}
	return names
}
