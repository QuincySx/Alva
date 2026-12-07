//go:build desktop

package hubdesktop

import "github.com/egoist/mygo"

func (p *NativePage) chooseWorkspace() {
	if p.selected != "" || p.busy || p.window == nil || p.workspaces.scope.RepositoryID != "" {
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
			if len(paths) > 0 && p.selected == "" {
				p.workspace = paths[0]
				p.problem = ""
			}
		})
	}()
}
