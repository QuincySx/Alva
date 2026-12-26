package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	strictjson "github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// CompanionManageTool exposes approval-gated Bot/group/experience management to
// the Default Main Bot (or any authorized non-group Lead) so users can create
// role Bots, spin up project groups, and capture experience drafts in chat.
type CompanionManageTool struct {
	Service    *HubService
	ProductID  string
	NativeID   string
	Guard      *security.Guard
	routesOnce sync.Once
	routes     []hub.Target
}

func (t *CompanionManageTool) configuredTargets() []hub.Target {
	t.routesOnce.Do(func() {
		if t.Service != nil {
			t.routes = t.Service.AvailableTargets()
		}
	})
	return t.routes
}

func (*CompanionManageTool) Name() string { return "hub_companion" }
func (*CompanionManageTool) Description() string {
	return "List or manage persistent role Bots (companions), project groups, shared non-sensitive specs, and Bot personal experience drafts. Mutations (create_companion, create_group, add_experience) require explicit user approval; add_experience always saves as draft for human confirmation."
}
func (*CompanionManageTool) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"enum":["list_companions","list_groups","list_shared_specs","create_companion","create_group","add_experience"]},"name":{"type":"string","maxLength":120},"role":{"type":"string","maxLength":4096},"target_index":{"type":"integer","minimum":0,"maximum":16387},"workspace":{"type":"string","maxLength":4096},"member_ids":{"type":"array","maxItems":16,"items":{"type":"string","maxLength":128}},"shared_spec_ids":{"type":"array","maxItems":16,"items":{"type":"string","maxLength":128}},"companion_id":{"type":"string","maxLength":128},"kind":{"enum":["experience","summary"]},"title":{"type":"string","maxLength":256},"content":{"type":"string","maxLength":8192},"group_allowed":{"type":"boolean"}},"required":["action"],"additionalProperties":false}`)
}

func companionManageReadOnly(call wire.ToolCall) bool {
	var args struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return false
	}
	return args.Action == "list_companions" || args.Action == "list_groups" || args.Action == "list_shared_specs"
}

func (t *CompanionManageTool) DescribeEffect(call wire.ToolCall) abi.Effect {
	if companionManageReadOnly(call) {
		return abi.Effect{Kind: abi.EffectRead, Description: "Read companion roster, project groups, or shared specs"}
	}
	var args companionManageArgs
	_ = json.Unmarshal(call.Arguments, &args)
	desc := "Modify persistent Bots, groups, or experience drafts"
	switch args.Action {
	case "create_companion":
		desc = fmt.Sprintf("创建伙伴「%s」", strings.TrimSpace(args.Name))
	case "create_group":
		desc = fmt.Sprintf("创建项目群「%s」（%d 名成员）", strings.TrimSpace(args.Name), len(args.MemberIDs))
	case "add_experience":
		desc = fmt.Sprintf("记录「%s」草稿经验：%s", strings.TrimSpace(args.CompanionID), strings.TrimSpace(args.Title))
	}
	return abi.Effect{Kind: abi.EffectUnknown, Description: desc}
}

func (*CompanionManageTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ConcurrentSafe: false, ExecutionMode: abi.Coordinator}
}
func (*CompanionManageTool) IsReadOnly(call wire.ToolCall) bool { return companionManageReadOnly(call) }

type companionManageArgs struct {
	Action        string   `json:"action"`
	Name          string   `json:"name"`
	Role          string   `json:"role"`
	TargetIndex   int      `json:"target_index"`
	Workspace     string   `json:"workspace"`
	MemberIDs     []string `json:"member_ids"`
	SharedSpecIDs []string `json:"shared_spec_ids"`
	CompanionID   string   `json:"companion_id"`
	Kind          string   `json:"kind"`
	Title         string   `json:"title"`
	Content       string   `json:"content"`
	GroupAllowed  bool     `json:"group_allowed"`
}

func (t *CompanionManageTool) Execute(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	if t == nil || t.Service == nil || t.Service.Companions == nil || t.Guard == nil ||
		e.SessionID != t.NativeID || t.NativeID == "" || t.ProductID == "" ||
		call.Name != t.Name() || e.ActualTool != t || call.ID == "" || e.CallID != call.ID {
		return wire.ToolResult{}, errors.New("companion tool execution binding denied")
	}
	detail, err := t.Service.Store.Detail(ctx, t.ProductID)
	if err != nil {
		return wire.ToolResult{}, err
	}
	owned := false
	for _, b := range detail.Branches {
		owned = owned || b.NativeSessionID == t.NativeID
	}
	if !owned {
		return wire.ToolResult{}, errors.New("native session is not this product's claimed branch")
	}
	if len(call.Arguments) > 24<<10 {
		return wire.ToolResult{}, errors.New("companion arguments exceed 24 KiB")
	}
	var args companionManageArgs
	if err = strictjson.ValidateObject(call.Arguments, &args); err != nil {
		return wire.ToolResult{}, err
	}
	if err = json.Unmarshal(call.Arguments, &args); err != nil {
		return wire.ToolResult{}, err
	}
	if err = t.Guard.Authorize(ctx, e, call, t.DescribeEffect(call)); err != nil {
		return wire.ToolResult{}, err
	}

	owner := hub.LocalCompanionOwner
	var payload any
	switch args.Action {
	case "list_companions":
		list, err := t.Service.Companions.List(ctx, owner)
		if err != nil {
			return wire.ToolResult{}, err
		}
		type item struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Role     string `json:"role,omitempty"`
			EngineID string `json:"engine_id,omitempty"`
			ModelID  string `json:"model_id,omitempty"`
			Enabled  bool   `json:"enabled"`
		}
		out := make([]item, 0, len(list))
		for _, p := range list {
			out = append(out, item{ID: p.ID, Name: p.Name, Role: shortText(p.Role, 160), EngineID: p.Target.EngineID, ModelID: p.Target.ModelID, Enabled: p.Enabled})
		}
		payload = map[string]any{"companions": out}

	case "list_groups":
		groups, err := t.Service.Companions.Groups(ctx, owner)
		if err != nil {
			return wire.ToolResult{}, err
		}
		payload = map[string]any{"groups": groups}

	case "list_shared_specs":
		specs, err := t.Service.ListCompanionExperience(ctx, owner, hub.CompanionScopeShared, "", false)
		if err != nil {
			return wire.ToolResult{}, err
		}
		payload = map[string]any{"shared_specs": specs}

	case "create_companion":
		if strings.TrimSpace(args.Name) == "" {
			return wire.ToolResult{}, errors.New("name required")
		}
		targets := t.configuredTargets()
		target := t.Service.DefaultTarget
		if args.TargetIndex >= 0 && args.TargetIndex < len(targets) {
			target = targets[args.TargetIndex]
		}
		saved, err := t.Service.Companions.Save(ctx, hub.CompanionProfile{
			OwnerID:          owner,
			Name:             strings.TrimSpace(args.Name),
			Role:             strings.TrimSpace(args.Role),
			Target:           target,
			Workspace:        strings.TrimSpace(args.Workspace),
			Enabled:          true,
			PermissionPolicy: hub.PermissionAsk,
		}, 0)
		if err != nil {
			return wire.ToolResult{}, err
		}
		payload = saved

	case "create_group":
		if strings.TrimSpace(args.Name) == "" {
			return wire.ToolResult{}, errors.New("name required")
		}
		saved, err := t.Service.Companions.SaveGroup(ctx, hub.CompanionGroup{
			OwnerID:    owner,
			Name:       strings.TrimSpace(args.Name),
			Members:    args.MemberIDs,
			Workspace:  strings.TrimSpace(args.Workspace),
			ReplyMode:  "mentions",
			ReplyLimit: 3,
			Enabled:    true,
		}, 0)
		if err != nil {
			return wire.ToolResult{}, err
		}
		for _, specID := range args.SharedSpecIDs {
			if specID != "" {
				_ = t.Service.SetGroupSharedSpecLinked(ctx, owner, saved.ID, specID, true)
			}
		}
		payload = saved

	case "add_experience":
		kind := hub.CompanionExperienceKind(args.Kind)
		if kind == "" {
			kind = hub.CompanionKindExperience
		}
		saved, err := t.Service.SaveCompanionExperience(ctx, hub.CompanionExperienceItem{
			OwnerID:      owner,
			Scope:        hub.CompanionScopePersonal,
			CompanionID:  strings.TrimSpace(args.CompanionID),
			Kind:         kind,
			Status:       hub.CompanionExpDraft,
			GroupAllowed: args.GroupAllowed,
			Title:        strings.TrimSpace(args.Title),
			Content:      strings.TrimSpace(args.Content),
		})
		if err != nil {
			return wire.ToolResult{}, err
		}
		payload = saved

	default:
		return wire.ToolResult{}, errors.New("unknown hub_companion action")
	}

	b, err := json.Marshal(payload)
	if err != nil {
		return wire.ToolResult{}, err
	}
	return wire.ToolResult{CallID: call.ID, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(b)}}}, nil
}

type CompanionManagePlugin struct{ Tool *CompanionManageTool }

func (CompanionManagePlugin) Name() string { return "hub-companion" }
func (p CompanionManagePlugin) Register(_ context.Context, r *core.Registrar) error {
	if p.Tool == nil {
		return errors.New("bound product companion tool required")
	}
	if err := r.Tool(p.Tool); err != nil {
		return err
	}
	return r.SystemPrompt("hub_companion lists and manages persistent role Bots (companions), project groups, non-sensitive shared specs, and Bot personal experience drafts. Mutations require user approval; add_experience always creates a draft that the user must confirm before it enters future prompts. Never store signing certificates, private keys, or secrets in experiences or shared specs.")
}
