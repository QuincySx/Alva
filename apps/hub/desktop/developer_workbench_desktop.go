//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/developer/workbench"
	"github.com/QuincySx/Alva/apps/hub/devtools"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type developerWorkbenchPane struct {
	busy           bool
	status         string
	failed         bool
	choose         func(mygo.SaveDialogOptions) (string, error)
	open           func(string) error
	statCheckedDir string
	statReport     *devtools.SuiteStatReport
	statLoadErr    string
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
	p.ensureStatEvalReportLoaded()
	if w.statReport != nil || w.statLoadErr != "" {
		p.buildDeveloperStatEvalSummary(c)
	}
	if w.status == "" {
		return
	}
	tone := kit.ToneSuccess
	if w.failed {
		tone = kit.ToneDanger
	}
	kit.Text(c, w.status, kit.TextProps{Role: kit.RoleCaption, Tone: tone}).Role(ui.RoleStatus).Selectable().FillWidth().Wrap()
}

func (p *NativePage) ensureStatEvalReportLoaded() {
	w := &p.developer.workbench
	dir := p.api().DataDirectory()
	if dir == "" || w.statCheckedDir == dir {
		return
	}
	p.refreshStatEvalReport()
}

func (p *NativePage) refreshStatEvalReport() {
	w := &p.developer.workbench
	dir := p.api().DataDirectory()
	w.statCheckedDir = dir
	path := devtools.LatestStatEvalReportPath(dir)
	if path == "" {
		w.statReport, w.statLoadErr = nil, ""
		return
	}
	report, err := devtools.LoadStatEvalReport(path)
	if err != nil {
		w.statReport = nil
		if errors.Is(err, os.ErrNotExist) {
			w.statLoadErr = ""
		} else {
			w.statLoadErr = "统计评测报告读取失败 · " + err.Error()
		}
		return
	}
	w.statReport, w.statLoadErr = report, ""
}

func (p *NativePage) buildDeveloperStatEvalSummary(c *ui.Context) {
	w := &p.developer.workbench
	ui.Row(c.Key("developer-stat-eval")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Justify(ui.SpaceBetween).Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Wrap().Children(func() {
		ui.Row(c).Gap(theme.Space2).AlignItems(ui.Center).Wrap().Children(func() {
			if w.statLoadErr != "" {
				kit.Text(c, w.statLoadErr, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger}).Role(ui.RoleStatus).Wrap()
				return
			}
			r := w.statReport
			gateLabel, gateTone := "通过", kit.ToneSuccess
			if !r.ReleaseGatePassed {
				gateLabel, gateTone = "未通过", kit.ToneDanger
			}
			kit.Text(c, "统计评测 · "+gateLabel, kit.TextProps{Role: kit.RoleCaption, Tone: gateTone}).Role(ui.RoleStatus)
			metrics := fmt.Sprintf("%d/%d (%.1f%%) · 95%% CI [%.1f%%, %.1f%%] · 稳定 %d/%d · 缓存 %.1f%%",
				r.PassedTrials, r.TotalTrials, r.PassRate*100,
				r.CI95Low*100, r.CI95High*100,
				r.ConsistentTasks, r.TotalTasks,
				r.CacheHitPct)
			if r.ModelID != "" {
				metrics = r.ModelID + " · " + metrics
			}
			kit.Text(c, metrics, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Selectable().Wrap()
			if r.PolicyLeaks > 0 {
				kit.Text(c, fmt.Sprintf("策略泄漏 %d", r.PolicyLeaks), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger})
			}
		})
		ui.Row(c).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			kit.IconButton(c, icon.Refresh, "刷新统计评测", kit.IconButtonProps{
				Key:     "developer-stat-eval-refresh",
				Busy:    w.busy,
				OnClick: p.refreshStatEvalReport,
			})
			if w.statReport != nil {
				reportCopy := *w.statReport
				kit.IconButton(c, icon.Download, "导出统计评测 HTML", kit.IconButtonProps{
					Key:      "developer-stat-eval-export",
					Busy:     w.busy,
					Disabled: p.window == nil && w.choose == nil,
					OnClick: func() {
						p.exportStatEvalHTML(reportCopy)
					},
				})
			}
		})
	})
}

func (p *NativePage) exportStatEvalHTML(report devtools.SuiteStatReport) {
	w := &p.developer.workbench
	if w.busy || p.window == nil && w.choose == nil {
		return
	}
	choose := w.choose
	if choose == nil {
		choose = mygo.Dialog.Save
	}
	options := mygo.SaveDialogOptions{
		Parent:      p.window,
		Title:       "导出统计评测报告",
		ButtonLabel: "保存并打开",
		DefaultPath: "alva-stat-eval-" + time.Now().Format("20060102-150405") + ".html",
		Filters:     []mygo.FileFilter{{Name: "HTML 统计评测报告", Extensions: []string{"html"}}},
	}
	p.launchDeveloperWorkbench("无法保存统计评测报告", true, func() (string, error) {
		path, err := choose(options)
		if err != nil || path == "" || p.ctx.Err() != nil {
			return "", err
		}
		return path, devtools.SaveStatEvalHTML(path, report)
	})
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
	directory := p.api().DataDirectory()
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
