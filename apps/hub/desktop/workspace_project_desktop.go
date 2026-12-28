//go:build desktop

package hubdesktop

import "github.com/egoist/mygo"

func (p *NativePage) chooseWorkspace() {
	if p.selected != "" || p.workspaces.scope.RepositoryID != "" {
		return
	}
	p.pickWorkspaceFolder(func(path string) {
		if p.selected == "" && p.workspaces.scope.RepositoryID == "" {
			p.workspace = path
			p.problem = ""
		}
	})
}

// Wait for a confirmed folder before leaving the current conversation.
func (p *NativePage) pickWorkspaceFolder(choose func(string)) {
	if p.busy || p.window == nil || p.workspaces.loading {
		return
	}
	p.busy = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: p.window, Title: "选择项目文件夹", Directory: true})
		p.dispatch(func() {
			p.busy = false
			if err != nil {
				p.problem = err.Error()
				return
			}
			if len(paths) > 0 && paths[0] != "" {
				choose(paths[0])
			}
		})
	}()
}
