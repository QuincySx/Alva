// INPUT: Shared bootstrap (idle, and with the local streaming fixture that delegates to two real Alva children), a real application-owned background shell job, the headless native window and explicit test consent
// OUTPUT: 运行状态 indicator count/selection, open/back, the six sections and their empty states, the 58b confirmation (cancel stops nothing, 停止任务 joins the owner), per-child and shell stops without confirmation, 打开 landing on the sub-agent view and env-gated light/dark screenshots
// POS: [L7 Hub UI test] Proves the view only observes and that each stop ends exactly its own work and is shown only after the owner's cleanup
//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/shell"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
)

func openRuntimeApp(t *testing.T, config bootstrap.Config) *bootstrap.Application {
	t.Helper()
	config.OpenStores = bootstrap.LocalStores
	config.DataDirectory = filepath.Join(t.TempDir(), "private")
	app, err := bootstrap.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := app.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return app
}

// startRuntimeShellJob leaves one real background job with the application
// shell owner on the session's Alva branch, as a successful Turn does.
func startRuntimeShellJob(t *testing.T, s *product.HubService, created hub.Session) string {
	t.Helper()
	ctx := context.Background()
	log, err := s.Repository.Create(ctx, created.ID, "runtime-ui-shell", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.BindNative(ctx, created.ID, created.ActiveBranchID, log.ID()); err != nil {
		t.Fatal(err)
	}
	files, err := workspacefs.OpenWorkspace(created.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = files.Close() })
	guard, err := security.NewGuard(created.Workspace, nil, files, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(context.Context, security.ApprovalRequest) (security.ApprovalDecision, error) {
		return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	locks, err := core.NewToolLockRegistry(16)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := s.Shells.Bind(ctx, shell.Config{Repository: s.Repository, Owner: created.ID, SessionID: log.ID(), Cwd: created.Workspace, Executable: "/bin/sh", ApprovedHostAccess: true, Guard: guard, Locks: locks, Report: func(context.Context, shell.Activity) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	state, err := abi.NewAgentState(shellControlModel{}, log, lease.Tools())
	if err != nil {
		t.Fatal(err)
	}
	run := abi.RuntimeContext{State: state, Workspace: created.Workspace, RunID: "runtime-ui-run"}
	if err = lease.OnRunStart(ctx, run); err != nil {
		t.Fatal(err)
	}
	for _, tool := range lease.Tools() {
		if tool.Name() == "execute_shell" {
			if _, err = tool.Execute(ctx, abi.ToolExecutionContext{ActualTool: tool, Session: log, SessionID: log.ID(), Workspace: created.Workspace, RunID: run.RunID, CallID: "runtime-ui-call"},
				wire.ToolCall{ID: "runtime-ui-call", Name: tool.Name(), Arguments: json.RawMessage(`{"command":"cat","run_in_background":true,"timeout_ms":60000}`)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = lease.OnRunEnd(ctx, run, nil); err != nil {
		t.Fatal(err)
	}
	if err = lease.Close(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.ShellJobs(ctx, created.ID)
	if err != nil || len(jobs) != 1 {
		t.Fatal("background job missing", jobs, err)
	}
	return jobs[0].Job.Status.Task.ID
}

func runtimeSnapshotReady(p *NativePage, ready func(product.RuntimeSnapshot) bool) bool {
	v := &p.runtimeStatus
	if v.loading || len(v.stopping) != 0 {
		return false
	}
	if !v.loaded || !ready(v.snapshot) {
		p.refreshRuntimeStatus()
		return false
	}
	return true
}

func clickRuntime(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	tester.Frame()
	if err := tester.Click(label); err != nil {
		t.Fatal(label, err, tester.Texts())
	}
	tester.Frame()
}

func TestRuntimeStatusIdleShowsEveryEmptyStateAndReturns(t *testing.T) {
	app := openRuntimeApp(t, bootstrap.Config{LocalEngines: true, WorkspaceFeatures: true})
	p := NewNativePage(app.Service)
	p.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	waitWorkspace(t, p, tester, func() bool { return !p.runtimeStatus.counting })
	// Idle: only the activity icon, named without a number.
	if _, ok := tester.Find("运行状态"); !ok || p.runtimeStatus.count != 0 {
		t.Fatal("idle indicator", p.runtimeStatus.count, tester.Texts())
	}
	clickRuntime(t, tester, "运行状态")
	if p.pane != runtimeStatusPane {
		t.Fatal("indicator did not open the view", p.pane)
	}
	waitWorkspace(t, p, tester, func() bool { return p.runtimeStatus.loaded && !p.runtimeStatus.loading })
	tester.Frame()
	for _, text := range []string{"运行状态", "现在没有正在运行的任务或后台命令。", "正在运行的任务", "没有正在运行的任务", "智能体", "没有正在运行的智能体",
		"后台命令", "没有后台命令", "引擎与外部进程", "还没有启用本机引擎。", "MCP 服务", "还没有配置 MCP 服务。", "后台作业", "消息索引", "改动保存点", "连接测试与模型目录", "返回工作台"} {
		if !tester.HasText(text) {
			t.Fatal("idle view is missing", text, tester.Texts())
		}
	}
	// Nothing to stop and no restart anywhere; deferred areas are not shown.
	for _, text := range tester.Texts() {
		if strings.HasPrefix(text, "Stop runtime") || strings.Contains(text, "重启") || strings.Contains(text, "Gateway") || strings.Contains(text, "群聊") && text != "伙伴与群聊" {
			t.Fatal("idle view offers", text)
		}
	}
	if _, ok := tester.Find("Open resource workspace"); ok {
		t.Fatal("the view keeps the resource pane toggle")
	}
	saveChatScreenshot(t, tester, "58c-idle-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "58c-idle-dark.png")
	tester.SetDark(false)
	tester.Frame()
	clickRuntime(t, tester, "返回工作台")
	if p.pane != "" || !tester.HasText("今天，想完成什么？") {
		t.Fatal("返回工作台 did not restore the workspace", p.pane)
	}
	if app.Runtime.HasActive() {
		t.Fatal("viewing started execution")
	}
}

func TestRuntimeStatusShowsAndStopsRunningWork(t *testing.T) {
	held := make(chan struct{}, 1)
	upstream := subagentUpstream(t, held)
	app := openRuntimeApp(t, bootstrap.Config{LocalEngines: true, WorkspaceFeatures: true, ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "fixture"}})
	ctx := t.Context()
	s, err := app.Service.Create(ctx, "实现登录表单", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Service.EnableDurableWaits(ctx, s.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = app.Store.SetSubagentsEnabled(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	idle, err := app.Service.Create(ctx, "整理桌面工作台", "")
	if err != nil {
		t.Fatal(err)
	}
	job := startRuntimeShellJob(t, app.Service, idle)
	p := NewNativePage(app.Service)
	p.ctx = ctx
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	if _, err = app.Service.Submit(ctx, s.ID, "请并行调查失败测试并补充文档", nil); err != nil {
		t.Fatal(err)
	}
	approved := 0
	for deadline := time.Now().Add(10 * time.Second); approved < 2 && time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		pending, err := app.Service.PendingApprovals(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range pending {
			if request.ToolName == "agent" {
				if err = app.Service.RespondApproval(ctx, s.ID, request.ID, true); err != nil {
					t.Fatal(err)
				}
				approved++
			}
		}
	}
	select {
	case <-held:
	case <-time.After(10 * time.Second):
		t.Fatal("child A never started")
	}
	// One running Turn plus one running background command; sub-agents are not counted.
	waitWorkspace(t, p, tester, func() bool { return p.runtimeStatus.count == 2 })
	clickRuntime(t, tester, "运行状态：2 项运行中")
	const taskA, taskB = "CHILD-A 调查失败的测试", "CHILD-B 补充说明文档"
	waitWorkspace(t, p, tester, func() bool {
		return runtimeSnapshotReady(p, func(s product.RuntimeSnapshot) bool {
			if len(s.Turns) != 1 || len(s.Subagents) != 2 || len(s.ShellJobs) != 1 {
				return false
			}
			for _, child := range s.Subagents {
				if child.Row.Task == "CHILD-B 补充说明文档" && child.Row.State == product.SubagentWaiting {
					return true
				}
			}
			return false
		})
	})
	tester.Frame()
	for _, text := range []string{"1 个任务和 1 条后台命令正在运行。", "实现登录表单", taskA, taskB, "等待批准", "工作中",
		"来自「实现登录表单」", "后台命令 " + job, "运行中", "1 条运行中", "来自「整理桌面工作台」"} {
		if !tester.HasText(text) {
			t.Fatal("running view is missing", text, tester.Texts())
		}
	}
	requireSettingsHelp(t, tester, "智能体的说明", "子智能体随所属任务运行；停止其中一个不会停止任务。")
	for _, label := range []string{"运行状态：2 项运行中", "Stop runtime turn 实现登录表单", "Open runtime turn 实现登录表单", "Stop runtime sub-agent " + taskA, "Open runtime sub-agent " + taskB,
		"Stop runtime shell job " + job, "View runtime shell job output " + job} {
		if _, ok := tester.Find(label); !ok {
			t.Fatal("running view lacks", label)
		}
	}
	saveChatScreenshot(t, tester, "58-running-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "58-running-dark.png")
	tester.SetDark(false)
	tester.Frame()

	// 停止 on a task asks first; 取消 stops nothing.
	clickRuntime(t, tester, "Stop runtime turn 实现登录表单")
	if !p.runtimeStatus.confirm {
		t.Fatal("task stop did not ask for confirmation")
	}
	for _, text := range []string{"停止「实现登录表单」？", "会结束这个任务，以及2 个子智能体和本轮启动的 MCP 服务。", "Alva 会等进程退出、清理完成后再显示「已停止」。", "无法撤销；已生成的内容会保留，可在会话里点「继续」。", "停止任务", "取消"} {
		if !tester.HasText(text) {
			t.Fatal("confirmation is missing", text, tester.Texts())
		}
	}
	saveChatScreenshot(t, tester, "58b-confirm-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "58b-confirm-dark.png")
	tester.SetDark(false)
	tester.Frame()
	clickRuntime(t, tester, "取消")
	if p.runtimeStatus.confirm {
		t.Fatal("取消 left the dialog open")
	}
	if _, active := app.Service.Turns.Active(s.ID); !active {
		t.Fatal("取消 stopped the task")
	}

	// A sub-agent stops without confirmation; its parent keeps running.
	clickRuntime(t, tester, "Stop runtime sub-agent "+taskA)
	if p.runtimeStatus.confirm {
		t.Fatal("sub-agent stop asked for confirmation")
	}
	waitWorkspace(t, p, tester, func() bool {
		return runtimeSnapshotReady(p, func(s product.RuntimeSnapshot) bool { return len(s.Subagents) == 1 && s.Subagents[0].Row.Task == taskB })
	})
	live, err := app.Service.Turns.Subagents(ctx, s.ID)
	if err != nil || len(live.Runs) != 2 {
		t.Fatal("children", live.Runs, err)
	}
	for _, run := range live.Runs {
		if want := engine.ChildRunning; strings.HasPrefix(run.Task, "CHILD-A") && run.State != engine.ChildCancelled || !strings.HasPrefix(run.Task, "CHILD-A") && run.State != want {
			t.Fatal("child stop reached the wrong child", live.Runs)
		}
	}
	if _, active := app.Service.Turns.Active(s.ID); !active {
		t.Fatal("stopping a child stopped its parent")
	}

	// The background command stops through its owner and is reaped first.
	clickRuntime(t, tester, "Stop runtime shell job "+job)
	waitWorkspace(t, p, tester, func() bool {
		return runtimeSnapshotReady(p, func(s product.RuntimeSnapshot) bool { return len(s.ShellJobs) == 1 && !s.ShellJobs[0].Running })
	})
	if !app.Service.Shells.CleanupComplete() || !tester.HasText("已停止") || !tester.HasText("0 条运行中") {
		t.Fatal("stopped job not shown after its cleanup", tester.Texts())
	}
	if _, ok := tester.Find("Stop runtime shell job " + job); ok {
		t.Fatal("an exited job still offers 停止")
	}
	waitWorkspace(t, p, tester, func() bool { return p.runtimeStatus.count == 1 })

	// 打开 on a sub-agent lands on its view in the conversation.
	clickRuntime(t, tester, "Open runtime sub-agent "+taskB)
	waitWorkspace(t, p, tester, func() bool {
		return p.selected == s.ID && p.pane == "" && p.subagentViewing() && p.subagents.row.Task == taskB
	})
	if p.runtimeStatus.reveal.session != "" {
		t.Fatal("reveal kept after landing")
	}

	// Back on the view, 停止任务 joins the owner before the row disappears.
	clickRuntime(t, tester, "运行状态：1 项运行中")
	waitWorkspace(t, p, tester, func() bool {
		return runtimeSnapshotReady(p, func(s product.RuntimeSnapshot) bool { return len(s.Turns) == 1 })
	})
	clickRuntime(t, tester, "Stop runtime turn 实现登录表单")
	clickRuntime(t, tester, "停止任务")
	if p.runtimeStatus.confirm {
		t.Fatal("停止任务 left the dialog open")
	}
	waitWorkspace(t, p, tester, func() bool {
		return runtimeSnapshotReady(p, func(s product.RuntimeSnapshot) bool { return len(s.Turns) == 0 && len(s.Subagents) == 0 }) && p.runtimeStatus.count == 0
	})
	if _, active := app.Service.Turns.Active(s.ID); active {
		t.Fatal("the row left before the owner exited")
	}
	if detail, err := app.Store.Detail(ctx, s.ID); err != nil || detail.Session.Status != engine.Cancelled {
		t.Fatal("task not stopped", detail.Session.Status, err)
	}
	tester.Frame()
	if !tester.HasText("没有正在运行的任务") || !tester.HasText("现在没有正在运行的任务或后台命令。") {
		t.Fatal("empty states after stop", tester.Texts())
	}
	if _, ok := tester.Find("运行状态"); !ok {
		t.Fatal("idle indicator not restored")
	}
	clickRuntime(t, tester, "返回工作台")
	if p.pane != "" {
		t.Fatal("返回工作台", p.pane)
	}
}
