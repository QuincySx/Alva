// INPUT: The selected task, namespace-bound product memory actions and the desktop control kit.
// OUTPUT: Project memory browsing, revision-safe text editing and explicit forget confirmation.
// POS: [L7 Hub UI] Observes saved project memories and submits explicit user actions.
//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/agent/memory"
	"github.com/egoist/mygo/ui"
)

type workspaceMemoryPane struct {
	session          string
	generation       uint64
	files            []memory.File
	current          memory.File
	after, next      string
	text, savedText  string
	problem          string
	loading, confirm bool
}

func (p *NativePage) openProjectMemory() {
	p.setPane("memory-settings")
	p.projectMemory = &workspaceMemoryPane{session: p.selected, generation: p.generation}
	p.loadProjectMemories("")
}

func (p *NativePage) runProjectMemory(action func(context.Context, *product.WorkspaceMemoryService, string) (func(*workspaceMemoryPane), error)) {
	state, session, generation := p.projectMemory, p.selected, p.generation
	service := p.Service.Memory
	if state == nil || state.loading || session == "" || service == nil || state.session != session || state.generation != generation {
		return
	}
	state.loading, state.problem = true, ""
	go func() {
		update, err := action(p.ctx, service, session)
		p.dispatch(func() {
			if p.projectMemory != state || p.pane != "memory-settings" || p.selected != session || p.generation != generation {
				return
			}
			state.loading = false
			if errors.Is(err, storage.ErrMemoryChanged) {
				state.problem = "这条记忆已有更新。重新打开后再编辑。"
			} else if err != nil {
				state.problem = err.Error()
			} else {
				update(state)
			}
		})
	}()
}

func (p *NativePage) loadProjectMemories(after string) {
	p.runProjectMemory(func(ctx context.Context, service *product.WorkspaceMemoryService, session string) (func(*workspaceMemoryPane), error) {
		files, next, err := service.Page(ctx, session, after)
		return func(state *workspaceMemoryPane) {
			*state = workspaceMemoryPane{session: state.session, generation: state.generation, files: files, after: after, next: next}
		}, err
	})
}

func (p *NativePage) readProjectMemory(path string) {
	p.runProjectMemory(func(ctx context.Context, service *product.WorkspaceMemoryService, session string) (func(*workspaceMemoryPane), error) {
		file, text, err := service.Read(ctx, session, path)
		return func(state *workspaceMemoryPane) {
			state.current, state.text, state.savedText, state.confirm = file, text, text, false
		}, err
	})
}

func (p *NativePage) saveProjectMemory(file memory.File, text string) {
	p.runProjectMemory(func(ctx context.Context, service *product.WorkspaceMemoryService, session string) (func(*workspaceMemoryPane), error) {
		if err := service.Save(ctx, session, file, text); err != nil {
			return nil, err
		}
		return func(state *workspaceMemoryPane) {
			state.current = memory.File{}
			p.readProjectMemory(file.Path)
		}, nil
	})
}

func (p *NativePage) forgetProjectMemory(file memory.File, after string) {
	p.runProjectMemory(func(ctx context.Context, service *product.WorkspaceMemoryService, session string) (func(*workspaceMemoryPane), error) {
		if err := service.Forget(ctx, session, file); err != nil {
			return nil, err
		}
		return func(state *workspaceMemoryPane) {
			state.current, state.confirm = memory.File{}, false
			p.loadProjectMemories(after)
		}, nil
	})
}

func (p *NativePage) buildProjectMemory(c *ui.Context) {
	settingsPageTitle(c, "项目记忆", "")
	workspaceControlAction(c, "memory-back", "返回插件与工具", "chevron-left", "secondary", false, p.openSettings)
	state := p.projectMemory
	if p.selected == "" || state == nil || state.session != p.selected || state.generation != p.generation {
		ui.Text(c, "打开一个任务后可查看它的项目记忆。").TextColor(c.Theme().TextMuted)
		return
	}
	if state.problem != "" {
		ui.Text(c, state.problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger)
	}
	ui.Scroll(c).FillWidth().Grow(1).MinHeight(0).Gap(12).Children(func() {
		if state.current.Path != "" {
			p.buildProjectMemoryEntry(c, state)
			return
		}
		workspaceControlAction(c, "memory-refresh", "刷新", "refresh-cw", "secondary", state.loading, func() { p.loadProjectMemories("") })
		if len(state.files) == 0 && !state.loading && state.problem == "" {
			ui.Text(c, "这个工作区还没有保存的记忆。").TextColor(c.Theme().TextMuted)
		}
		for _, file := range state.files {
			workspaceControlAction(c, "memory-entry-"+file.Path, p.projectMemoryLabel(file), "file-text", "secondary", state.loading, func() { p.readProjectMemory(file.Path) }).
				FillWidth().Label("Open memory " + file.Path)
		}
		if state.next != "" {
			workspaceControlAction(c, "memory-next", "下一页", "chevron-right", "secondary", state.loading, func() { p.loadProjectMemories(state.next) })
		}
	})
}

func (p *NativePage) projectMemoryLabel(file memory.File) string {
	if filepath.IsAbs(file.Path) && p.detail.Session.Workspace != "" {
		if relative, err := filepath.Rel(p.detail.Session.Workspace, file.Path); err == nil && filepath.IsLocal(relative) {
			return relative
		}
	}
	return file.Path
}

func (p *NativePage) buildProjectMemoryEntry(c *ui.Context, state *workspaceMemoryPane) {
	file := state.current
	workspaceControlAction(c, "memory-list", "返回记忆列表", "chevron-left", "secondary", state.loading, func() {
		state.current, state.problem, state.confirm = memory.File{}, "", false
	})
	ui.Text(c, p.projectMemoryLabel(file)).FontWeight(600)
	fileBacked := filepath.IsAbs(file.Path) || file.Source == "workspace"
	if fileBacked {
		ui.Text(c, "来源：工作区文件").TextColor(c.Theme().TextMuted)
		ui.Text(c, state.savedText).Selectable()
	} else {
		ui.Text(c, "来源为已保存的项目记忆 · "+file.Source).TextColor(c.Theme().TextMuted)
		workspaceControlTextArea(c, "memory-text", &state.text).Label("Memory text").FillWidth().Lines(4, 14).Disabled(state.loading || state.confirm)
		workspaceControlAction(c, "memory-save", "保存修改", "check", "primary", state.loading,
			func() { p.saveProjectMemory(file, state.text) },
			state.confirm || state.text == state.savedText || strings.TrimSpace(state.text) == "" || len(state.text) > 64<<10).Label("Save memory")
	}
	if state.confirm {
		message := "删除这条已保存的记忆？"
		if fileBacked {
			message = "从项目记忆索引移除这一条。工作区文件会保留。"
		}
		ui.Text(c, message).Role(ui.RoleStatus)
		workspaceControlAction(c, "memory-delete-confirm", "确认删除", "trash-2", "danger", state.loading, func() { p.forgetProjectMemory(file, state.after) }).Label("Confirm memory deletion")
		workspaceControlAction(c, "memory-delete-cancel", "取消", "x", "secondary", state.loading, func() { state.confirm = false })
		return
	}
	workspaceControlAction(c, "memory-delete", "删除记忆", "trash-2", "secondary", state.loading, func() { state.confirm = true }).Label("Delete memory")
}
