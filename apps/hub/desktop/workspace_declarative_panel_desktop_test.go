//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels/declarative"
)

func TestDeclarativePanelRenderAllBlocksDirtyMergeAndHTMLToggle(t *testing.T) {
	p, _ := artideckPageFixture(t)
	fakeHTML := &fakeHTMLPreviews{height: 300}

	var (
		mu         sync.Mutex
		curView    hub.DeclarativePanelView
		curHTML    string
		actionLogs []declarative.ActionEvent
	)

	makeViewV1 := func() hub.DeclarativePanelView {
		return hub.DeclarativePanelView{
			Schema:     hub.DeclarativePanelSchemaVersion,
			PluginID:   "ext-demo",
			Title:      "声明式插件",
			Subtitle:   "v1.0.0 视图",
			Revision:   "rev-1",
			SelectedID: "item-1",
			Items: []hub.DeclarativePanelItem{
				{ID: "item-1", Title: "方案对比", Badge: "画板", Status: "pending"},
				{ID: "item-2", Title: "架构审查", Badge: "报告", Status: "delivered"},
			},
			Sections: []hub.DeclarativePanelBlock{
				{
					ID:    "intro",
					Kind:  "markdown",
					Title: "核心背景",
					Body:  "采用纯 MyGo 声明式渲染",
					Bullets: []string{
						"保留用户草稿",
					},
				},
				{
					ID:     "palette",
					Kind:   "option_group",
					Title:  "配色选择",
					Prompt: "选择一个默认方案",
					Options: []hub.DeclarativePanelOption{
						{ID: "calm", Label: "冷静中性灰", Accent: "#4D5CCE", Recommended: true, Tags: []string{"默认"}},
						{ID: "warm", Label: "暖白纸感", Accent: "#B26B2C"},
					},
				},
				{
					ID:        "q1",
					Kind:      "question",
					Prompt:    "是否开启隔离 HTML 预览",
					AllowText: true,
					Options: []hub.DeclarativePanelOption{
						{ID: "yes", Label: "开启", Recommended: true},
						{ID: "no", Label: "仅原生"},
					},
				},
				{
					ID:    "metrics",
					Kind:  "metric_grid",
					Title: "关键指标",
					Metrics: []hub.DeclarativePanelMetric{
						{Label: "耗时", Value: "12ms", Tone: "success"},
						{Label: "警告", Value: "1", Tone: "warning"},
					},
				},
				{
					ID:    "checks",
					Kind:  "check_list",
					Title: "检查清单",
					Checks: []hub.DeclarativePanelCheck{
						{ID: "chk-csp", Name: "CSP 断网校验", Status: "pass", Detail: "禁止外链请求"},
					},
				},
				{
					ID:   "board",
					Kind: "node_board",
					Nodes: []hub.DeclarativePanelNode{
						{ID: "n-plugin", Label: "插件进程", Group: "运行层", Tone: "accent", Note: "受租约保护"},
						{ID: "n-host", Label: "Alva 宿主", Group: "展示层", Tone: "success"},
					},
					Edges: []hub.DeclarativePanelEdge{
						{From: "n-plugin", To: "n-host", Label: "alva.panel.v1"},
					},
				},
			},
			Actions: []hub.DeclarativePanelAction{
				{ID: "stage_draft", Kind: "stage_draft", Label: "伪造草稿按钮"},
				{ID: "submit_feedback", Kind: "submit_feedback", Label: "伪造提交按钮"},
				{ID: "submit_and_send", Kind: "submit_and_send", Label: "查看详情"},
				{ID: "evil", Kind: "evil_exec", Label: "恶意操作"},
			},
			HTML: `<!doctype html><html><body><div>Isolated HTML Preview</div></body></html>`,
		}
	}

	curView = makeViewV1()
	curHTML = ""

	panel := p.bindWorkspaceDeclarativePanel(declarative.Config{
		PanelID:  "right.ext-demo",
		ViewKind: "plugin:ext-demo",
		Title:    "声明式插件",
		Preview:  panelPreview(newPluginHTMLPreview(p, fakeHTML.open)),
		Load: func(_ context.Context, _, selectedID string) (hub.DeclarativePanelView, string, error) {
			mu.Lock()
			defer mu.Unlock()
			v := curView
			if selectedID != "" {
				v.SelectedID = selectedID
			}
			return v, curHTML, nil
		},
		OnAction: func(_ context.Context, _ string, ev declarative.ActionEvent) (string, error) {
			mu.Lock()
			actionLogs = append(actionLogs, ev)
			mu.Unlock()
			switch ev.ActionKind {
			case "stage_draft":
				return "已写入草稿", nil
			case "submit_and_send":
				return "已送达", nil
			default:
				return "已提交", nil
			}
		},
	})
	if err := p.RegisterRightPanelPlugin(panel.asRightPanelPlugin("right.ext-demo", "声明式插件")); err != nil {
		t.Fatalf("RegisterRightPanelPlugin: %v", err)
	}

	view := resourceTester(p, 1100, 1400)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	s := p.workspaceResourceSession()
	s.view.Width = 444
	widthBefore := s.view.Width

	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "声明式插件")
	settleResource(t, p, view, func() bool {
		return view.HasText("核心背景") &&
			view.HasText("冷静中性灰") &&
			view.HasText("12ms") &&
			view.HasText("CSP 断网校验") &&
			view.HasText("插件进程 → Alva 宿主") &&
			view.HasText("HTML")
	})

	// Make unsaved user selections + free-text reply + node note + summary note.
	connectionClick(t, view, "暖白纸感")
	connectionClick(t, view, "开启")
	connectionType(t, view, "是否开启隔离 HTML 预览补充回复", "需要离线安全预览")
	connectionClick(t, view, "插件进程")
	connectionType(t, view, "插件进程批注", "保留租约清理")
	connectionType(t, view, "补充说明", "整体通过")
	view.Frame()

	// Upgrade view in place (v1.0.0 -> v1.1.0 adding a new option & subtitle) and refresh.
	mu.Lock()
	v2 := makeViewV1()
	v2.Subtitle = "v1.1.0 升级视图"
	v2.Revision = "rev-2"
	v2.Sections[1].Options = append(v2.Sections[1].Options, hub.DeclarativePanelOption{
		ID:    "slate",
		Label: "夜色石板",
	})
	curView = v2
	mu.Unlock()

	connectionClick(t, view, "刷新声明式插件")
	settleResource(t, p, view, func() bool {
		return view.HasText("v1.1.0 升级视图") && view.HasText("夜色石板") && view.HasText("已同步新版本")
	})

	// Switch to isolated HTML preview mode; host footer stays outside WebView and split width stays unchanged.
	connectionClick(t, view, "HTML")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if _, ok := view.Find("Plugin HTML live 声明式插件"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := view.Find("Plugin HTML live 声明式插件"); !ok {
		t.Fatalf("HTML preview did not become live; texts=%v", view.Texts())
	}
	if s.view.Width != widthBefore {
		t.Fatalf("HTML preview toggle resized right panel from %v to %v", widthBefore, s.view.Width)
	}

	// Click host-owned 提交并发送 button while HTML preview is active -> must preserve all dirty edits from before refresh!
	connectionClick(t, view, "提交并发送")
	settleResource(t, p, view, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(actionLogs) == 1 && view.HasText("已送达")
	})

	mu.Lock()
	ev := actionLogs[0]
	mu.Unlock()
	if view.HasText("查看详情") || view.HasText("恶意操作") || view.HasText("伪造草稿按钮") {
		t.Fatalf("untrusted plugin action labels must be ignored; texts=%v", view.Texts())
	}
	if ev.SessionID != p.selected || ev.Workspace == "" {
		t.Fatalf("OnAction must receive UI-thread-captured session & workspace: %+v", ev)
	}
	if ev.ActionKind != "submit_and_send" || ev.Choices["palette"] != "warm" || ev.Choices["q1"] != "yes" ||
		ev.TextAnswers["q1"] != "需要离线安全预览" || ev.Notes["n-plugin"] != "保留租约清理" || ev.SummaryNote != "整体通过" {
		t.Fatalf("dirty edits lost across refresh/HTML toggle: %+v", ev)
	}

	// Switch back to 原生 -> restores native declarative blocks without changing width.
	connectionClick(t, view, "原生")
	settleResource(t, p, view, func() bool { return view.HasText("夜色石板") })
	if s.view.Width != widthBefore {
		t.Fatalf("returning to native mode resized right panel from %v to %v", widthBefore, s.view.Width)
	}

	// Verify formatDeclarativeDraftSummary helper covers choices/text/notes/summary cleanly.
	summary := ev.DraftSummary
	for _, want := range []string{"插件反馈（方案对比）", "palette → warm", "q1：需要离线安全预览", "n-plugin：保留租约清理", "批注：整体通过"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary %q missing %q", summary, want)
		}
	}

	// Verify stage_draft returns early with error (without calling OnAction) when workspacePluginStageDraft fails.
	p.busy = true
	connectionClick(t, view, "写入草稿")
	view.Frame()
	p.busy = false
	if !view.HasText("无法写入输入框草稿") {
		t.Fatalf("expected stage_draft failure notice when busy, texts=%v", view.Texts())
	}
	mu.Lock()
	afterCount := len(actionLogs)
	mu.Unlock()
	if afterCount != 1 {
		t.Fatalf("OnAction must not be called when workspacePluginStageDraft returns false; got %d calls", afterCount)
	}
}
