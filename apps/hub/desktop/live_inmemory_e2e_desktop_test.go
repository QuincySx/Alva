//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func copyDirForLiveE2E(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		// Skip lockfiles and WAL/SHM transient files so SQLite opens cleanly.
		base := filepath.Base(path)
		if strings.HasSuffix(base, ".lock") || strings.HasSuffix(base, "-wal") || strings.HasSuffix(base, "-shm") {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(out, in)
		closeErr := out.Close()
		if cpErr != nil {
			return cpErr
		}
		return closeErr
	})
	if err != nil {
		t.Fatalf("copy preview data dir: %v", err)
	}
}

func saveLiveE2EShot(t *testing.T, tester *ui.Tester, dir, name string) {
	t.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
	t.Logf("[SHOT] %s", filepath.Join(dir, name))
}

func waitLiveCondition(t *testing.T, p *NativePage, tester *ui.Tester, timeout time.Duration, desc string, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	lastPoll := time.Time{}
	for time.Now().Before(deadline) {
		p.drainUpdates()
		if time.Since(lastPoll) >= 350*time.Millisecond {
			p.poll()
			p.tickWorkspacePanels()
			p.pollWorkspaceCompanions()
			lastPoll = time.Now()
		}
		tester.Frame()
		if cond() {
			return true
		}
		time.Sleep(60 * time.Millisecond)
	}
	p.drainUpdates()
	tester.Frame()
	t.Logf("[TIMEOUT] waiting for %s (pane=%q selected=%q status=%q problem=%q botProblem=%q splitProblem=%q)",
		desc, p.pane, p.selected, p.detail.Session.Status, p.problem, p.companions.problem, p.splitChat.problem)
	return false
}

// TestLiveInMemoryFullFeatureAudit runs a real-model MyGo in-memory UI walkthrough
// across Home, Session, Markdown/alva-ui, Inline Approval, Right-Pane Split Chat,
// Alva Bot (Primary + Collab Panel + Role Bot + Group Chat), Automations, and Settings.
//
// Only runs when ALVA_LIVE_E2E_DATA_DIR is explicitly set to an isolated data directory
// (copied into t.TempDir() so the source directory is never mutated).
func TestLiveInMemoryFullFeatureAudit(t *testing.T) {
	srcDir := strings.TrimSpace(os.Getenv("ALVA_LIVE_E2E_DATA_DIR"))
	if srcDir == "" {
		t.Skip("set ALVA_LIVE_E2E_DATA_DIR to run the live in-memory E2E audit")
	}
	shotDir := strings.TrimSpace(os.Getenv("ALVA_LIVE_E2E_SHOT_DIR"))
	workDir := filepath.Join(t.TempDir(), "data")
	copyDirForLiveE2E(t, srcDir, workDir)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	app, err := bootstrap.Open(ctx, bootstrap.Config{
		OpenStores:        bootstrap.LocalStores,
		OpenMemory:        bootstrap.LocalMemory,
		OpenBindings:      bootstrap.LocalBindings,
		DataDirectory:     workDir,
		LocalEngines:      true,
		WorkspaceFeatures: true,
	})
	if err != nil {
		t.Fatalf("bootstrap.Open failed: %v", err)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer shutdownCancel()
		_ = app.Close(shutdownCtx)
	}()

	p := NewNativePage(app.Service)
	tester := ui.NewTester(p.Build, 1440, 900)
	tester.SetDark(true)
	tester.Frame()

	// Wait for initial navigation & targets to load.
	waitLiveCondition(t, p, tester, 10*time.Second, "initial targets & navigation", func() bool {
		return len(p.api().AvailableTargets()) > 0 && !p.sessionLoading
	})
	targets := p.api().AvailableTargets()
	t.Logf("[AUDIT] Loaded %d available targets, %d recent sessions", len(targets), len(p.sessions))
	for i, tgt := range targets {
		t.Logf("  target[%d]: engine=%s model=%s provider=%s", i, tgt.EngineID, tgt.ModelID, tgt.ProviderID)
	}
	if len(targets) == 0 {
		t.Fatal("no available model targets in copied dev-preview data")
	}
	// Diagnostic probe on first saved connection (sanitized, never logs keys).
	if conns, err := app.Service.Connections.Read(ctx); err == nil {
		for _, c := range conns {
			t.Logf("[AUDIT CONN] name=%q protocol=%q endpoint=%q enabled=%v hasKey=%v models=%d",
				c.Name, c.Protocol, c.Endpoint, c.Enabled, c.HasAPIKey, len(c.Models))
			if len(c.Models) > 0 {
				res, probeErr := app.Service.Connections.TestConnection(ctx, hub.ConnectionUpdate{
					ID: c.ID, Name: c.Name, Protocol: c.Protocol, Endpoint: c.Endpoint, Auth: c.Auth,
					Enabled: c.Enabled, Models: []hub.ConnectionModel{c.Models[0]},
				})
				t.Logf("[AUDIT PROBE] conn=%q model=%q res=%+v err=%v", c.Name, c.Models[0].ID, res, probeErr)
			}
		}
	}

	// =========================================================================
	// SCENARIO 1: Home Welcome -> Live Session -> Markdown + Mermaid + alva-ui
	// =========================================================================
	p.startWorkspaceTask()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	saveLiveE2EShot(t, tester, shotDir, "01-home-welcome.png")

	richPrompt := strings.Join([]string{
		"请用中文简短回复（总计不超过15行），包含以下三部分：",
		"1. 两点项目检查要点；",
		"2. 一个只有3个节点的 mermaid 流程图代码块（```mermaid）；",
		"3. 在回复最末尾附带一个 alva-ui 代码块（```alva-ui），内容精确如下：",
		"v1|audit|自检结果",
		"fact|状态|正常",
		"choose|下一步|继续测试|查看日志",
		"ask|继续测试",
	}, "\n")
	p.model.Draft = richPrompt
	tester.Frame()
	p.sendWorkspaceDraft()

	if !waitLiveCondition(t, p, tester, 90*time.Second, "scenario 1 rich reply completion", func() bool {
		return p.selected != "" && p.detail.Session.ID == p.selected &&
			(p.detail.Session.Status == engine.Succeeded || p.detail.Session.Status == engine.Failed || p.detail.Session.Status == engine.Waiting) &&
			len(p.transcriptRows) > 0 && !p.busy
	}) {
		t.Errorf("Scenario 1 did not finish in time: status=%q problem=%q", p.detail.Session.Status, p.problem)
	}
	leftSessionID := p.selected
	t.Logf("[SCENARIO 1] session=%s status=%s rows=%d problem=%q", leftSessionID, p.detail.Session.Status, len(p.transcriptRows), p.problem)
	for _, r := range p.transcriptRows {
		if r.Role == "Alva" {
			t.Logf("[SCENARIO 1 REPLY] %s", r.Text)
		}
	}
	saveLiveE2EShot(t, tester, shotDir, "02-session-rich-reply.png")

	// Test raw markdown toggle on the latest Alva reply.
	var replyRowID string
	for i := len(p.transcriptRows) - 1; i >= 0; i-- {
		if p.transcriptRows[i].Role == "Alva" {
			replyRowID = p.transcriptRows[i].ID
			break
		}
	}
	if replyRowID != "" {
		if err := tester.Click("Toggle raw markdown " + replyRowID); err != nil {
			t.Errorf("[SCENARIO 1] click Toggle raw markdown failed: %v", err)
		} else {
			saveLiveE2EShot(t, tester, shotDir, "03-session-raw-markdown.png")
			_ = tester.Click("Toggle raw markdown " + replyRowID)
		}
	}

	// =========================================================================
	// SCENARIO 2: Approval Flow (Switch policy while active / inline approval)
	// =========================================================================
	tmpProj := t.TempDir()
	p.startWorkspaceTaskInProject(tmpProj)
	tester.Frame()
	p.model.Draft = "请在当前工作目录执行 shell 命令 `echo alva-live-ok` 并告诉我输出。不要做其他操作。"
	tester.Frame()
	p.sendWorkspaceDraft()

	// Wait for either Waiting/pending approval or Succeeded.
	waitLiveCondition(t, p, tester, 60*time.Second, "scenario 2 approval or completion", func() bool {
		return p.selected != "" && p.detail.Session.ID == p.selected &&
			(len(p.approvals) > 0 || p.detail.Session.Status == engine.Waiting || p.detail.Session.Status == engine.Succeeded || p.detail.Session.Status == engine.Failed)
	})
	t.Logf("[SCENARIO 2] session=%s status=%s pendingApprovals=%d pendingQuestions=%d waitCanResume=%v",
		p.selected, p.detail.Session.Status, len(p.approvals), len(p.questions), p.wait.View.CanResume)
	saveLiveE2EShot(t, tester, shotDir, "04-approval-or-shell.png")

	if len(p.approvals) > 0 {
		// Approve once inline!
		if err := tester.Click("Approve once"); err != nil {
			t.Logf("[SCENARIO 2] Approve once button label check: %v", err)
			// Try responding directly if label differs
			for _, label := range []string{"允许一次", "Approve once"} {
				if e := tester.Click(label); e == nil {
					break
				}
			}
		}
		waitLiveCondition(t, p, tester, 60*time.Second, "scenario 2 after approval", func() bool {
			return p.detail.Session.Status == engine.Succeeded || p.detail.Session.Status == engine.Failed
		})
		saveLiveE2EShot(t, tester, shotDir, "05-after-inline-approval.png")
	} else if p.detail.Session.Status == engine.Waiting {
		// Test inline durable wait approval!
		if err := tester.Click("Approve and continue"); err != nil {
			t.Logf("[SCENARIO 2] inline wait click note: %v", err)
		}
		waitLiveCondition(t, p, tester, 60*time.Second, "scenario 2 after wait continue", func() bool {
			return p.detail.Session.Status == engine.Succeeded || p.detail.Session.Status == engine.Failed
		})
		saveLiveE2EShot(t, tester, shotDir, "05-after-inline-approval.png")
	}

	// =========================================================================
	// SCENARIO 3: Right-Pane Split Chat (Existing Session + Brand-New Live Chat)
	// =========================================================================
	p.selectSession(leftSessionID)
	waitLiveCondition(t, p, tester, 10*time.Second, "return to left session", func() bool {
		s := p.workspaceResourceSession()
		return p.selected == leftSessionID && p.detail.Session.ID == leftSessionID && s != nil && s.loaded
	})

	// Open an existing saved session in Split Chat (pick any session != leftSessionID).
	var otherSession hub.Session
	for _, s := range p.sessions {
		if s.ID != leftSessionID {
			otherSession = s
			break
		}
	}
	if otherSession.ID != "" {
		p.openSessionInSplitChat(otherSession)
		waitLiveCondition(t, p, tester, 15*time.Second, "split chat existing session load", func() bool {
			return p.splitChat.sessionID == otherSession.ID && p.splitChat.detailLoaded && !p.splitChat.loading
		})
		saveLiveE2EShot(t, tester, shotDir, "06-split-chat-existing.png")
	}

	// Now create a brand-new live Split Chat session right inside the right pane!
	p.selectSplitChatSession(p.workspaceActiveResource(), "", "")
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	p.splitChat.prompt = "请只用一句话回答：Go 语言的 goroutine 和 OS 线程最核心的区别是什么？"
	tester.Frame()
	if err := tester.Click("Send split chat"); err != nil {
		t.Errorf("[SCENARIO 3] click Send split chat failed: %v", err)
	} else {
		waitLiveCondition(t, p, tester, 60*time.Second, "split chat live reply", func() bool {
			return p.splitChat.sessionID != "" && p.splitChat.detailLoaded &&
				(p.splitChat.detail.Session.Status == engine.Succeeded || p.splitChat.detail.Session.Status == engine.Failed) &&
				len(p.splitChat.blocks) >= 2
		})
		t.Logf("[SCENARIO 3] splitChat session=%s status=%s blocks=%d leftSelected=%s",
			p.splitChat.sessionID, p.splitChat.detail.Session.Status, len(p.splitChat.blocks), p.selected)
		if p.selected != leftSessionID {
			t.Errorf("[SCENARIO 3] left session drifted from %s to %s", leftSessionID, p.selected)
		}
		saveLiveE2EShot(t, tester, shotDir, "07-split-chat-live-reply.png")
	}

	// =========================================================================
	// SCENARIO 4: Alva Bot (Primary Bot + Collab Panel + Role Bot + Group Chat)
	// =========================================================================
	p.openWorkspaceBotUnified()
	waitLiveCondition(t, p, tester, 15*time.Second, "Alva Bot roster & primary bot load", func() bool {
		return p.companions.loaded && !p.companions.busy
	})
	t.Logf("[SCENARIO 4] Alva Bot pane=%q kind=%q profiles=%d groups=%d rightVisible=%v",
		p.pane, p.companions.kind, len(p.companions.profiles), len(p.companions.groups), p.workspaceResourcesVisible())
	if p.workspaceResourcesVisible() {
		t.Errorf("[SCENARIO 4] BUG: right resource pane leaked into Alva Bot!")
	}
	// Verify Alva Bot auto-opens Primary Bot directly even when a conversation was selected.
	if primary, ok := primaryCoordinatorCompanion(p.companions.profiles); ok {
		if p.companions.kind != "profile" || p.companions.profile.ID != primary.ID {
			t.Errorf("[SCENARIO 4] expected Alva Bot to auto-open Primary Bot %q, got kind=%q profile=%q",
				primary.Name, p.companions.kind, p.companions.profile.Name)
		}
	}
	saveLiveE2EShot(t, tester, shotDir, "08-bot-primary.png")

	// If a primary Bot exists, open it, toggle right collab panel, and send a live message!
	if primary, ok := primaryCoordinatorCompanion(p.companions.profiles); ok {
		p.selectWorkspaceCompanion(primary)
		waitLiveCondition(t, p, tester, 15*time.Second, "select primary Bot private session", func() bool {
			return p.companions.kind == "profile" && p.companions.profile.ID == primary.ID && !p.companions.busy
		})
		p.companions.privatePanel.open = true
		p.loadWorkspacePrivatePanel()
		waitLiveCondition(t, p, tester, 10*time.Second, "bot private right panel load", func() bool {
			return !p.companions.privatePanel.loading
		})
		saveLiveE2EShot(t, tester, shotDir, "09-bot-primary-with-collab-panel.png")

		// Send a real concise prompt to Primary Bot.
		p.companions.prompt = "请用一句话确认你作为主 Bot 已在线，无需派生任何 Worker。"
		p.companions.approved = true
		tester.Frame()
		p.sendWorkspaceCompanion()
		waitLiveCondition(t, p, tester, 75*time.Second, "primary Bot live reply", func() bool {
			return !p.companions.busy && !p.companions.running &&
				p.selected == p.companions.conversation.SessionID &&
				(p.detail.Session.Status == engine.Succeeded || p.detail.Session.Status == engine.Failed)
		})
		t.Logf("[SCENARIO 4] primary bot reply status=%s problem=%q rows=%d",
			p.detail.Session.Status, p.companions.problem, len(p.transcriptRows))
		saveLiveE2EShot(t, tester, shotDir, "10-bot-primary-live-reply.png")
	} else {
		t.Log("[SCENARIO 4] No primary bot yet; capturing setup screen")
	}

	// Create a new Role Bot ("代码审查") and a Group Chat with Primary + Reviewer!
	p.newWorkspaceCompanion()
	tester.Frame()
	p.companions.profile.Name = "审查助手"
	p.companions.profile.Role = "专注代码审查，回答简洁扼要。"
	p.companions.profile.Target = targets[0]
	p.companions.profile.Enabled = true
	p.saveWorkspaceCompanion()
	waitLiveCondition(t, p, tester, 15*time.Second, "save new role bot", func() bool {
		return !p.companions.busy && len(p.companions.profiles) >= 2
	})
	t.Logf("[SCENARIO 4] after creating role bot: profiles=%d problem=%q", len(p.companions.profiles), p.companions.problem)

	// Create a Group Chat with first two active companions.
	var memberIDs []string
	for _, prof := range p.companions.profiles {
		if !prof.Deleted && prof.Enabled {
			memberIDs = append(memberIDs, prof.ID)
			if len(memberIDs) == 2 {
				break
			}
		}
	}
	if len(memberIDs) >= 2 {
		p.newWorkspaceCompanionGroup()
		tester.Frame()
		p.companions.groupDraft.Name = "E2E 联调群"
		p.companions.groupDraft.Members = memberIDs
		p.saveWorkspaceCompanionGroup()
		waitLiveCondition(t, p, tester, 15*time.Second, "save new group chat", func() bool {
			return !p.companions.busy && len(p.companions.groups) > 0 && p.companions.kind == "group"
		})
		t.Logf("[SCENARIO 4] group created id=%s members=%d problem=%q",
			p.companions.group.ID, len(p.companions.group.Members), p.companions.problem)
		// Verify prompt did NOT leak from previous Bot into the new group chat.
		if p.companions.prompt != "" {
			t.Errorf("[SCENARIO 4] BUG: prompt leaked into new group chat: %q", p.companions.prompt)
		}
		// Open group right panel (待办 / GitHub / 成员) and send one live group message!
		p.companions.panel.open = true
		p.companions.panel.tab = "todos"
		tester.Frame()
		saveLiveE2EShot(t, tester, shotDir, "11-group-chat-panel.png")

		p.companions.prompt = "请仅用一句话确认收到群聊消息。"
		p.companions.approved = true
		p.companions.mentions = map[string]bool{memberIDs[0]: true}
		tester.Frame()
		p.runWorkspaceCompanionGroup()
		waitLiveCondition(t, p, tester, 75*time.Second, "group chat live round", func() bool {
			return !p.companions.busy && len(p.companions.rounds) > 0 && !p.workspaceCompanionGroupRunning()
		})
		t.Logf("[SCENARIO 4] group rounds=%d problem=%q", len(p.companions.rounds), p.companions.problem)
		saveLiveE2EShot(t, tester, shotDir, "12-group-chat-live-round.png")
	}

	// =========================================================================
	// SCENARIO 5: Automations & Settings Pages Walk
	// =========================================================================
	p.openWorkspaceAutomations()
	waitLiveCondition(t, p, tester, 10*time.Second, "automations index load", func() bool {
		return !p.workspaceAutomationIndex.loading
	})
	saveLiveE2EShot(t, tester, shotDir, "13-automations.png")

	for _, item := range []struct {
		pane string
		shot string
		open func()
		wait func() bool
	}{
		{"preferences", "14-settings-general.png", p.openPreferences, func() bool { return !p.preferences.loading }},
		{"connections", "15-settings-models.png", p.openConnections, func() bool { return !p.connections.loading }},
		{"security", "16-settings-security.png", func() { p.setPane("settings-security") }, func() bool { return true }},
		{"settings-plugins", "17-settings-plugins.png", p.openSettings, func() bool { return p.settingsForm.loaded }},
		{"ui-plugins", "18-settings-ui-plugins.png", func() { p.setPane("ui-plugins") }, func() bool { return true }},
		{"gateway", "19-settings-gateway.png", func() { p.setPane("gateway") }, func() bool { return true }},
		{"developer", "20-settings-developer.png", func() { p.setPane("developer") }, func() bool { return true }},
	} {
		item.open()
		waitLiveCondition(t, p, tester, 10*time.Second, fmt.Sprintf("settings pane %s", item.pane), item.wait)
		saveLiveE2EShot(t, tester, shotDir, item.shot)
	}
}
