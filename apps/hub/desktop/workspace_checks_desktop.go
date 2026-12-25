//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

// The process pane only needs availability and diagnostic IDs. Command
// definitions, arguments and the host environment stay out of the draft.
type workspaceCheckOptions struct {
	observed                 time.Time
	branch                   string
	shell, plan, unavailable bool
	profiles                 []string
}

func availableWorkspaceChecks(branch string, settings hub.Settings, err error) workspaceCheckOptions {
	value := workspaceCheckOptions{branch: branch, observed: time.Now(), plan: settings.PlanMode, unavailable: err != nil}
	if value.unavailable || value.plan {
		return value
	}
	value.shell = settings.Tools.Shell.Enabled && settings.Tools.Shell.HostAccessApproved
	for _, profile := range settings.Commands.Diagnostics {
		if profile.Enabled && profile.HostAccessApproved {
			value.profiles = append(value.profiles, profile.ID)
		}
	}
	return value
}

func (p *NativePage) buildWorkspaceChecks(c *ui.Context, session string) {
	owner := p
	if p.dockParent != nil {
		owner = p.dockParent
	}
	a := &p.resources.activity
	tab := p.workspaceActiveResource()
	if session == "" || p.resources.popout != "" || tab == nil || tab.Kind != "processes" || a.checks.observed.IsZero() {
		return
	}
	epoch, generation, id, branch := p.resources.epoch, owner.generation, tab.ID, a.checks.branch
	current := func() bool {
		active := p.workspaceActiveResource()
		return p.selected == session && owner.selected == session && owner.detail.Session.ID == session &&
			owner.detail.Session.ActiveBranchID == branch && a.checks.branch == branch && p.resources.epoch == epoch &&
			owner.generation == generation && active != nil && active.ID == id && owner.workspaceComposerTarget().EngineID == "alva"
	}
	if !current() {
		return
	}
	blocked := func() bool {
		return a.checks.unavailable || a.checks.plan || owner.workspacePlanEnabled() || owner.workspaceComposerTransferBlocked()
	}
	// Explicit Send is still required. The normal next-turn settings and tool
	// approval owners decide whether the requested action can actually run.
	add := func(profile string) {
		if !current() || blocked() {
			return
		}
		var request string
		if profile == "" {
			if !a.checks.shell || strings.TrimSpace(a.command) == "" || strings.ContainsRune(a.command, 0) {
				return
			}
			request = "请用 execute_shell 在当前项目运行以下命令，报告退出码和首个失败位置。\n" + a.command
		} else {
			if !slices.Contains(a.checks.profiles, profile) {
				return
			}
			request = fmt.Sprintf("请用 project_diagnostics 运行项目检查 %q，报告结果和首个失败位置。", profile)
		}
		draft, ok := mergeWorkspaceDraftText(owner.model.Draft, request)
		if !ok {
			owner.problem = "草稿过长，未添加项目检查。"
			return
		}
		owner.model.Draft = draft
		owner.markWorkspaceDraftEdited()
		if profile == "" {
			a.command = ""
		}
	}
	ui.Row(c.Key("checks")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
		switch {
		case a.checks.unavailable:
			workspaceActivityStatus(c, "problem", "项目检查配置读取失败")
		case owner.workspacePlanEnabled() || a.checks.plan:
			kit.Icon(c, icon.Lock, kit.IconProps{Key: "plan", Tone: kit.ToneSecondary}).Tooltip("计划模式下不可运行项目检查")
		case a.checks.shell:
			submit := func() { add("") }
			kit.Input(c, &a.command, kit.InputProps{Key: "command", Label: "项目命令", Placeholder: "项目命令", Leading: icon.Terminal, Disabled: blocked()}).
				Grow(1).MinWidth(0).OnSubmit(submit)
			workspaceFileIconButton(c, icon.Chat, "将项目命令加入对话", kit.IconButtonProps{Key: "add", Disabled: blocked() || strings.TrimSpace(a.command) == "", OnClick: submit})
		case owner.api().Settings() != nil:
			workspaceFileIconButton(c, icon.Settings, "配置 Shell", kit.IconButtonProps{Key: "shell", OnClick: func() {
				if current() {
					owner.openTools()
				}
			}})
		}
		if len(a.checks.profiles) > 0 && !owner.workspacePlanEnabled() {
			workspaceFileIconButton(c, icon.More, "将项目检查加入对话", kit.IconButtonProps{Key: "profiles", Disabled: blocked()}).Menu(func(menu *ui.Menu) {
				for _, profile := range a.checks.profiles {
					if menu.Item(profile).ID("diagnostic-" + profile).Chosen() {
						add(profile)
					}
				}
			})
		}
		if owner.api().Settings() != nil {
			workspaceFileIconButton(c, icon.Sliders, "配置项目检查", kit.IconButtonProps{Key: "configure", OnClick: func() {
				if current() {
					owner.openCommands()
				}
			}})
		}
	})
}
