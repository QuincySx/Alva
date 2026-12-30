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
	return "List or manage persistent role Bots (companions), project groups, shared non-sensitive specs, and Bot personal experience drafts. For existing team worker IDs use hub_team digest. list_companions returns profile IDs, names and routes without role instructions. create_group saves a group without starting a round. Mutations follow the session approval policy. add_experience saves a draft for human confirmation."
}
func (*CompanionManageTool) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"enum":["list_companions","list_groups","list_shared_specs","create_companion","create_group","add_experience"]},"name":{"type":"string","maxLength":120},"role":{"type":"string","maxLength":4096},"target_index":{"type":"integer","minimum":0,"maximum":16387},"workspace":{"type":"string","maxLength":4096},"member_ids":{"type":"array","description":"For create_group, provide existing Bot IDs in speaking order.","minItems":1,"maxItems":16,"items":{"type":"string","maxLength":128}},"context_mode":{"type":"string","enum":["auto","history","relay","board","independent","critic","refine","lead","triage","vote","handoff","blackboard"],"description":"create_group only. Default auto chooses a mode each round. history shares bounded group history, relay sends the previous reply, board shares summaries, independent omits peer replies, critic does one-pass double-blind review, refine loops double-blind review and author revision on BLOCK, lead briefs parallel specialists and synthesizes, triage routes to selected specialists or skips, vote runs blind parallel candidates then judges, handoff transfers control dynamically via ALVA_HANDOFF, blackboard shares structured Facts/Decisions/Blockers/Artifacts."},"shared_spec_ids":{"type":"array","maxItems":16,"items":{"type":"string","maxLength":128}},"companion_id":{"type":"string","maxLength":128},"kind":{"enum":["experience","summary"]},"title":{"type":"string","maxLength":256},"content":{"type":"string","maxLength":8192},"group_allowed":{"type":"boolean"}},"required":["action"],"additionalProperties":false}`)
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
		if _, label, err := args.groupContextMode(); err == nil && label != "" {
			desc += " · " + label
		}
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
	Action        string          `json:"action"`
	Name          string          `json:"name"`
	Role          string          `json:"role"`
	TargetIndex   int             `json:"target_index"`
	Workspace     string          `json:"workspace"`
	MemberIDs     []string        `json:"member_ids"`
	ContextMode   json.RawMessage `json:"context_mode"`
	SharedSpecIDs []string        `json:"shared_spec_ids"`
	CompanionID   string          `json:"companion_id"`
	Kind          string          `json:"kind"`
	Title         string          `json:"title"`
	Content       string          `json:"content"`
	GroupAllowed  bool            `json:"group_allowed"`
}

// Only omission on create_group defaults to auto. Empty and null are invalid
// even though existing groups store history as the zero value.
func (a companionManageArgs) groupContextMode() (hub.CompanionContextMode, string, error) {
	if a.Action != "create_group" {
		if a.ContextMode != nil {
			return "", "", errors.New("context_mode is only valid for create_group")
		}
		return "", "", nil
	}
	var mode hub.CompanionContextMode
	if a.ContextMode == nil {
		mode = hub.CompanionContextAuto
	} else if err := json.Unmarshal(a.ContextMode, &mode); err != nil {
		return "", "", err
	}
	switch mode {
	case hub.CompanionContextAuto:
		return mode, "AI 自动", nil
	case "history":
		return hub.CompanionContextHistory, "群聊", nil
	case hub.CompanionContextRelay:
		return mode, "单步接力", nil
	case hub.CompanionContextBoard:
		return mode, "共享摘要", nil
	case hub.CompanionContextIndependent:
		return mode, "分别作答", nil
	case hub.CompanionContextCritic:
		return mode, "双盲评审", nil
	case hub.CompanionContextRefine:
		return mode, "评审闭环", nil
	case hub.CompanionContextLead:
		return mode, "主控汇总", nil
	case hub.CompanionContextTriage:
		return mode, "条件分诊", nil
	case hub.CompanionContextVote:
		return mode, "并行裁决", nil
	case hub.CompanionContextHandoff:
		return mode, "动态交棒", nil
	case hub.CompanionContextBlackboard:
		return mode, "结构化黑板", nil
	default:
		return "", "", errors.New("context_mode must be auto, history, relay, board, independent, critic, refine, lead, triage, vote, handoff or blackboard")
	}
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
	mode, _, err := args.groupContextMode()
	if err != nil {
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
		// A roster lookup is not a request for other Bots' system
		// prompts. Expose only the identifiers and available routes.
		type item struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			EngineID string `json:"engine_id,omitempty"`
			ModelID  string `json:"model_id,omitempty"`
			Enabled  bool   `json:"enabled"`
		}
		out := make([]item, 0, len(list))
		for _, p := range list {
			out = append(out, item{ID: p.ID, Name: p.Name, EngineID: p.Target.EngineID, ModelID: p.Target.ModelID, Enabled: p.Enabled})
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
		group := hub.CompanionGroup{
			OwnerID:     owner,
			Name:        strings.TrimSpace(args.Name),
			Members:     args.MemberIDs,
			Workspace:   strings.TrimSpace(args.Workspace),
			ContextMode: mode,
			ReplyMode:   "mentions",
			ReplyLimit:  3,
			Enabled:     true,
		}
		if err := group.Validate(); err != nil {
			return wire.ToolResult{}, err
		}
		saved, err := t.Service.SaveCompanionGroup(ctx, group, 0)
		if err != nil {
			return wire.ToolResult{}, err
		}
		var linkErrors []string
		for _, specID := range args.SharedSpecIDs {
			specID = strings.TrimSpace(specID)
			if specID == "" {
				continue
			}
			if linkErr := t.Service.SetGroupSharedSpecLinked(ctx, owner, saved.ID, specID, true); linkErr != nil {
				linkErrors = append(linkErrors, fmt.Sprintf("%s: %v", specID, linkErr))
			}
		}
		if len(linkErrors) > 0 {
			payload = map[string]any{"group": saved, "shared_spec_errors": linkErrors}
		} else {
			payload = saved
		}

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
	return r.SystemPrompt("hub_companion lists and manages persistent role Bots (companions), project groups, non-sensitive shared specs, and Bot personal experience drafts. Mutations follow the session approval policy. add_experience always creates a draft that the user must confirm before it enters future prompts. Never store signing certificates, private keys, or secrets in experiences or shared specs.")
}
