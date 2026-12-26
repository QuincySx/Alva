//go:build desktop

package hubdesktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestWorkspaceCompanionKnowledgeCRUDCitationsAndReadOnlyArchive(t *testing.T) {
	p, tester := companionPage(t)
	shotDir := os.Getenv("ALVA_COMPANION_SHOT_DIR")

	ws := t.TempDir()
	docPath := filepath.Join(ws, "architecture.md")
	if err := os.WriteFile(docPath, []byte("# Architecture\n\nAlpha protocol uses SQLite v13.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	profile, err := p.Service.SaveCompanionProfile(t.Context(), hub.CompanionProfile{
		OwnerID: hub.LocalCompanionOwner,
		Name:    "研究伙伴",
		Role:    "核对来源与架构结论。",
		Target:  p.Service.DefaultTarget,
		Enabled: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	group, err := p.Service.SaveCompanionGroup(t.Context(), hub.CompanionGroup{
		OwnerID:    hub.LocalCompanionOwner,
		Name:       "架构讨论组",
		Members:    []string{profile.ID},
		ReplyMode:  "all",
		ReplyLimit: 1,
		Workspace:  ws,
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	p.reloadWorkspaceCompanions()
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy && len(p.companions.groups) == 1 })
	companionClick(t, tester, "Open group 架构讨论组")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy })

	// 1. Open from saved-group settings (30) -> Manage group knowledge -> Back returns to settings.
	companionClick(t, tester, "Edit companion or group")
	tester.Frame()
	if !tester.HasText("管理知识库") {
		t.Fatalf("saved group settings missing 管理知识库; texts=%v", tester.Texts())
	}
	companionClick(t, tester, "Manage group knowledge")
	waitWorkspace(t, p, tester, func() bool { return p.companions.knowledge.open && p.companions.knowledge.loaded && !p.companions.knowledge.loading })
	companionClick(t, tester, "Back from group knowledge")
	tester.Frame()
	if p.companions.editor != "group" {
		t.Fatalf("expected back from knowledge to return to group settings, editor=%q", p.companions.editor)
	}
	companionClick(t, tester, "Cancel companion group")
	tester.Frame()

	// 2. Open from group chat header Book icon (29).
	companionClick(t, tester, "Open group knowledge")
	waitWorkspace(t, p, tester, func() bool { return p.companions.knowledge.open && p.companions.knowledge.loaded && !p.companions.knowledge.loading })

	// 3. Add a note.
	companionClick(t, tester, "New group knowledge note")
	companionType(t, tester, "Knowledge note title", "发布检查规范")
	companionType(t, tester, "Knowledge note content", "发布前必须执行竞态回归与架构边界检查。")
	companionClick(t, tester, "Save group knowledge note")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && !p.companions.knowledge.loading && tester.HasText("发布检查规范") })

	// 4. Pin a file: confirm button must be disabled before preview; works after preview.
	companionClick(t, tester, "Pin group knowledge file")
	companionType(t, tester, "Knowledge file path", "architecture.md")
	if err := tester.Click("Confirm pin group knowledge file"); err == nil && len(p.companions.knowledge.items) > 1 {
		t.Fatal("unpreviewed file pin should be disabled")
	}
	companionClick(t, tester, "Preview group knowledge file")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && p.companions.knowledge.filePreview != nil })
	companionReplace(t, tester, "Knowledge file title", "架构说明")
	companionClick(t, tester, "Confirm pin group knowledge file")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && !p.companions.knowledge.loading && tester.HasText("架构说明") })

	// Capture 31-group-knowledge screenshots in Light & Dark modes.
	saveCompanionShot(t, tester, shotDir, "31-group-knowledge")

	// 5. Return to group chat, run a round matching confirmed knowledge -> citation badge renders!
	companionClick(t, tester, "Back from group knowledge")
	tester.Frame()
	companionClick(t, tester, "Approve group accounts and billing routes")
	companionType(t, tester, "Companion group message", "核对 architecture SQLite 与 发布检查规范")
	companionClick(t, tester, "Send companion group round")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.running && !p.companions.busy && len(p.companions.rounds) == 1 })
	if len(p.companions.rounds[0].KnowledgeCitations) == 0 {
		t.Fatalf("expected group round to cite confirmed knowledge, round=%+v", p.companions.rounds[0])
	}
	if !tester.HasText("条群组知识") && !tester.HasText("已引用 1 条群组知识") && !tester.HasText("已引用 2 条群组知识") {
		t.Fatalf("expected citation receipt badge on group round; texts=%v", tester.Texts())
	}

	// 6. Propose candidate from group reply via ⋯ menu -> 保存为候选 -> confirm in knowledge view.
	var replyMsg hub.CompanionMessage
	for _, m := range p.companions.messages {
		if m.CompanionID != "" {
			replyMsg = m
			break
		}
	}
	if replyMsg.ID == "" {
		t.Fatalf("expected companion reply message, messages=%+v", p.companions.messages)
	}
	companionClick(t, tester, "Group message actions "+replyMsg.ID)
	if err := tester.ChooseMenuItem("保存为候选"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && tester.HasText("已保存为候选知识") })

	companionClick(t, tester, "Open group knowledge")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.loading && len(p.companions.knowledge.items) == 3 })
	companionClick(t, tester, "Filter knowledge 候选")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.loading && len(p.companions.knowledge.items) == 1 })
	candTitle := p.companions.knowledge.items[0].Title
	companionClick(t, tester, "Confirm knowledge "+candTitle)
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && !p.companions.knowledge.loading && len(p.companions.knowledge.items) == 0 })

	// 7. Edit, archive, and delete (inline confirm) — deleting knowledge entry must NEVER delete external file!
	companionClick(t, tester, "Filter knowledge 全部")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.loading && len(p.companions.knowledge.items) == 3 })

	companionClick(t, tester, "Edit knowledge 发布检查规范")
	companionReplace(t, tester, "Edit knowledge title", "发布检查规范 v2")
	companionClick(t, tester, "Save edited group knowledge")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && !p.companions.knowledge.loading && tester.HasText("发布检查规范 v2") })

	companionClick(t, tester, "Archive knowledge 发布检查规范 v2")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && !p.companions.knowledge.loading && tester.HasText("已归档") })

	companionClick(t, tester, "Delete knowledge 架构说明")
	tester.Frame()
	companionClick(t, tester, "Confirm delete knowledge 架构说明")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.busy && !p.companions.knowledge.loading && len(p.companions.knowledge.items) == 2 })

	// External source file must remain untouched on disk.
	if _, err := os.Stat(docPath); err != nil {
		t.Fatalf("deleting knowledge entry removed external source file: %v", err)
	}

	// 8. Deleted group retains read-only knowledge browsing with zero mutation controls.
	if err := p.Service.Companions.DeleteGroup(t.Context(), hub.LocalCompanionOwner, group.ID, group.Revision); err != nil {
		t.Fatal(err)
	}
	p.reloadWorkspaceCompanions()
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy && len(p.companions.archive.Groups) == 1 })
	companionClick(t, tester, "Open archived group 架构讨论组")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy })
	companionClick(t, tester, "Open group knowledge")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.knowledge.loading && len(p.companions.knowledge.items) == 2 })
	if !tester.HasText("只读") {
		t.Fatalf("expected 只读 badge for deleted group knowledge; texts=%v", tester.Texts())
	}
	for _, forbidden := range []string{"New group knowledge note", "Pin group knowledge file", "Edit knowledge 发布检查规范 v2", "Delete knowledge 发布检查规范 v2"} {
		if _, found := tester.Find(forbidden); found {
			t.Fatalf("deleted group knowledge exposed mutation control %q", forbidden)
		}
	}
}
