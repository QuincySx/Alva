// INPUT: Session activity snapshots, a held product Detail read, and MyGo Tester.
// OUTPUT: Owner-group and partial-state rendering plus session and tab observation isolation.
// POS: [L7 Hub UI tests] Exercises the resource sidebar without native windows.
//go:build desktop

package hubdesktop

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/shell"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceActivityRendersKnownOwnersAndUnknownCoverage(t *testing.T) {
	s, _ := fixture(t)
	p := NewNativePage(s)
	snapshot := product.SessionActivity{
		Root: &product.SessionActivityRoot{Title: "会话标题", ExecutionID: "root", NativeSessionID: "parent", EngineID: "codex", TurnSequence: 5},
		Agents: []product.Subagent{
			{Key: "older", Task: "早一轮的线程", State: product.SubagentRunning, TurnSequence: 2, EngineID: "codex", BranchID: "branch",
				ChildSessionID: "first-child", ParentNativeID: "parent"},
			{Key: "unknown", Task: "未上报的线程"},
			{Key: "waiting", Task: "已挂起的线程", State: product.SubagentWaiting},
			{Key: "completed", Task: "已结束的线程", State: product.SubagentCompleted, TurnSequence: 1, EngineID: "codex", BranchID: "branch",
				ChildSessionID: "second-child", ParentNativeID: "first-child"},
		},
		Processes: []product.SessionProcess{
			{ChildSessionID: "first-child", NativeSessionID: "first-child", ChildTask: "同名任务", ShellJob: workspaceTestShellJob("first", agentabi.TaskRunning, false)},
			{ChildSessionID: "first-child", NativeSessionID: "first-child", ChildTask: "同名任务", ShellJob: workspaceTestShellJob("exited", agentabi.TaskSucceeded, true)},
			{ChildSessionID: "second-child", NativeSessionID: "second-child", ChildTask: "同名任务", ShellJob: workspaceTestShellJob("second", agentabi.TaskFailed, false)},
			{NativeSessionID: "parent", ShellJob: workspaceTestShellJob("root", agentabi.TaskRunning, false)},
		},
	}
	agents := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { p.buildWorkspaceResourceAgents(c, snapshot) })
	}, 420, 550)
	for _, label := range []string{"本会话", "会话标题", "运行中 · 第 5 轮 · Codex", "1 个子 Agent 正在运行", "早一轮的线程",
		"工作中 · 第 2 轮 · Codex", "未上报的线程", "状态未提供", "等待处理", "已完成 · 第 1 轮 · Codex",
		"部分后台 Agent 状态未提供。"} {
		if !agents.HasText(label) {
			t.Fatal("missing Agent resource detail", label, agents.Texts())
		}
	}
	if agents.HasText("2 个子 Agent 正在运行") || agents.HasText("待处理请求 0 项") {
		t.Fatal("unreported state or root execution counted as an active child", agents.Texts())
	}
	connectionClick(t, agents, "已结束的线程")
	if !agents.HasText("上级 Agent：早一轮的线程") || agents.HasText("上级 Agent：会话标题") {
		t.Fatal("nested Agent did not identify the parent thread", agents.Texts())
	}
	processes := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { p.buildWorkspaceResourceProcesses(c, snapshot) })
	}, 420, 550)
	root, rootOK := processes.Find("后台进程 root")
	first, firstOK := processes.Find("后台进程 first")
	exited, exitedOK := processes.Find("后台进程 exited")
	second, secondOK := processes.Find("后台进程 second")
	if !rootOK || !firstOK || !exitedOK || !secondOK || root.Y >= first.Y || first.Y >= exited.Y || exited.Y >= second.Y {
		t.Fatal("processes did not follow their owners' groups", processes.Texts())
	}
	for _, label := range []string{"本会话", "同名任务 · first-child", "同名任务 · second-child", "2 项运行中", "已退出", "清理未完成", "部分后台进程状态未提供。"} {
		if !processes.HasText(label) {
			t.Fatal("missing process resource detail", label, processes.Texts())
		}
	}
	connectionClick(t, processes, "后台进程 second")
	if !processes.HasText("已记录 0 帧输出") {
		t.Fatal("process expansion lost its actual output count", processes.Texts())
	}
}

func workspaceTestShellJob(id string, state agentabi.TaskStatus, reaped bool) product.ShellJob {
	return product.ShellJob{BranchID: "branch", Job: shell.JobStatus{Background: true, Status: shell.Status{
		Task: agentabi.Task{ID: id, Status: state}, Reaped: reaped,
	}}}
}

type heldWorkspaceActivityRead struct {
	product.ServiceStore
	session                   string
	entered, canceled, resume chan struct{}
	used                      atomic.Bool
}

func (s *heldWorkspaceActivityRead) Detail(ctx context.Context, session string) (hub.Detail, error) {
	if session != s.session || s.used.Swap(true) {
		return s.ServiceStore.Detail(ctx, session)
	}
	detail, err := s.ServiceStore.Detail(ctx, session)
	close(s.entered)
	<-ctx.Done()
	close(s.canceled)
	<-s.resume
	return detail, err
}

func TestWorkspaceActivityReadCannotReplaceReopenedSessionTab(t *testing.T) {
	p, original := resourcePageFixture(t)
	other, err := p.Service.Create(t.Context(), "另一个会话", "")
	if err != nil {
		t.Fatal(err)
	}
	tester := resourceTester(p, 1000, 650)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	held := &heldWorkspaceActivityRead{
		ServiceStore: p.Service.Store, session: original.ID, entered: make(chan struct{}),
		canceled: make(chan struct{}), resume: make(chan struct{}),
	}
	defer func() {
		select {
		case <-held.resume:
		default:
			close(held.resume)
		}
	}()
	p.Service.Store = held
	p.resources.sessions[other.ID] = &workspaceResourceSession{view: hub.WorkspaceView{SessionID: other.ID, Collapsed: true}, loaded: true}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "agents", Title: "后台 Agent", BranchID: original.ActiveBranchID})
	select {
	case <-held.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("old activity read did not start")
	}
	tab := p.workspaceActiveResource().ID
	p.selected = other.ID
	p.selectWorkspaceResources(other.ID)
	select {
	case <-held.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("switching sessions did not cancel the old activity read")
	}
	p.selected = original.ID
	p.selectWorkspaceResources(original.ID)
	settleResource(t, p, tester, func() bool {
		return !p.workspaceResourceSession().saving && p.workspaceActiveResource().ID == tab &&
			p.resources.activity.snapshot.SessionID == original.ID
	})
	newRead := p.resources.activity.readAt
	close(held.resume)
	select {
	case apply := <-p.updates:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("late activity read did not return")
	}
	if p.resources.activity.readAt != newRead || p.resources.activity.problem != "" {
		t.Fatal("the previous observation changed the reopened tab", p.resources.activity)
	}
}
