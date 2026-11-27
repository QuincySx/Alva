// INPUT: Native save dialog, optional completed T06 audit evidence and the embedded workbench.
// OUTPUT: One-click opening of the bundled workbench and explicit export of a current audit.
// POS: [L7 Hub UI] Bridges the developer page to offline inspection without starting a run or hosting a page.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/developer/workbench"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type developerWorkbenchPane struct {
	busy   bool
	status string
	failed bool
	choose func(mygo.SaveDialogOptions) (string, error)
	open   func(string) error
}

func (p *NativePage) buildDeveloperWorkbenchButton(c *ui.Context, report *developer.Report) {
	w := &p.developer.workbench
	if report == nil {
		kit.IconButton(c, icon.External, "打开评测工作台", kit.IconButtonProps{Key: "developer-workbench", Busy: w.busy, Disabled: p.window == nil && w.open == nil, OnClick: p.openDeveloperWorkbench})
		return
	}
	kit.Button(c, "导出本轮审计到 HTML 工作台…", kit.ButtonProps{Key: "developer-workbench-report", Busy: w.busy, Disabled: p.window == nil && w.choose == nil,
		Tooltip: "导出文件包含本轮的补充消息和交付物。", OnClick: func() {
			p.exportDeveloperWorkbench(report)
		}})
}

func (p *NativePage) buildDeveloperWorkbenchStatus(c *ui.Context) {
	w := &p.developer.workbench
	if w.status == "" {
		return
	}
	tone := kit.ToneSuccess
	if w.failed {
		tone = kit.ToneDanger
	}
	kit.Text(c, w.status, kit.TextProps{Role: kit.RoleCaption, Tone: tone}).Role(ui.RoleStatus).Selectable().FillWidth().Wrap()
}

func (p *NativePage) exportDeveloperWorkbench(report *developer.Report) {
	w := &p.developer.workbench
	if w.busy || p.window == nil && w.choose == nil {
		return
	}
	choose := w.choose
	if choose == nil {
		choose = mygo.Dialog.Save
	}
	options := mygo.SaveDialogOptions{
		Parent: p.window, Title: "导出 HTML 工作台", ButtonLabel: "保存并打开",
		DefaultPath: "alva-eval-workbench-" + time.Now().Format("20060102-150405") + ".html",
		Filters:     []mygo.FileFilter{{Name: "HTML 工作台", Extensions: []string{"html"}}},
	}
	p.launchDeveloperWorkbench("无法保存 HTML 工作台", true, func() (string, error) {
		path, err := choose(options)
		if err != nil || path == "" || p.ctx.Err() != nil {
			return "", err
		}
		return path, workbench.Save(path, report)
	})
}

func (p *NativePage) openDeveloperWorkbench() {
	w := &p.developer.workbench
	if w.busy || p.window == nil && w.open == nil {
		return
	}
	directory := p.Service.DataDirectory
	p.launchDeveloperWorkbench("无法准备 HTML 工作台", false, func() (string, error) {
		return workbench.Bundled(directory)
	})
}

func (p *NativePage) launchDeveloperWorkbench(problem string, exported bool, prepare func() (string, error)) {
	w := &p.developer.workbench
	open := w.open
	if open == nil {
		open = mygo.Shell.OpenPath
	}
	w.busy, w.status, w.failed = true, "", false
	go func() {
		path, err := prepare()
		status, failed := "", false
		switch {
		case err != nil:
			status, failed = problem+" · "+err.Error(), true
		case path != "" && p.ctx.Err() == nil:
			if err := open(path); err != nil {
				status, failed = fmt.Sprintf("系统未能打开 HTML 工作台 · %s", path), true
			} else if exported {
				status = "已保存 HTML 工作台 · " + path
			}
		}
		p.dispatch(func() {
			w.busy, w.status, w.failed = false, status, failed
		})
	}()
}
