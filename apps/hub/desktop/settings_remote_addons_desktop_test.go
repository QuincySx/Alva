//go:build desktop

package hubdesktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestQRCodeEncodeValidMatrixAndRender(t *testing.T) {
	for _, payload := range []string{
		"http://127.0.0.1:49152/#pair-token-demo",
		"https://relay.example.com/#sess=abc123&key=0123456789abcdef0123456789abcdef0123456789abcdef",
	} {
		mat, err := encodeQRCode(payload)
		if err != nil {
			t.Fatalf("encodeQRCode(%q): %v", payload, err)
		}
		if mat.size < 21 || (mat.size-17)%4 != 0 {
			t.Fatalf("invalid QR size %d", mat.size)
		}
		// Check top-left, top-right, bottom-left 7x7 finder corners are dark.
		for _, pt := range [][2]int{{0, 0}, {6, 0}, {0, 6}, {3, 3}, {mat.size - 1, 0}, {0, mat.size - 1}} {
			if !mat.at(pt[0], pt[1]) {
				t.Fatalf("finder corner (%d,%d) should be dark for size %d", pt[0], pt[1], mat.size)
			}
		}
	}
	if _, err := encodeQRCode(""); err == nil {
		t.Fatal("empty payload should fail")
	}
}

func TestRemoteSettingsPersistenceAndValidation(t *testing.T) {
	dir := t.TempDir()
	def := loadRemoteRelayConfig(dir)
	if def.Mode != "local" {
		t.Fatalf("expected default local mode, got %q", def.Mode)
	}
	want := remoteRelayConfig{
		Mode:             "relay",
		Server:           "https://relay.alva.example",
		RegistrationFile: "/tmp/reg.token",
		Listen:           "192.168.1.10:8443",
		ExtraListens:     "100.64.0.5:8443",
		CertFile:         "/tmp/cert.pem",
		KeyFile:          "/tmp/key.pem",
	}
	if err := saveRemoteRelayConfig(dir, want); err != nil {
		t.Fatal(err)
	}
	got := loadRemoteRelayConfig(dir)
	if got != want {
		t.Fatalf("loaded %+v, want %+v", got, want)
	}
	rc := got.toRelayConfig()
	if !rc.AutoRoute || rc.Listen != "192.168.1.10:8443" || len(rc.ExtraDirectListens) != 1 || rc.ExtraDirectListens[0] != "100.64.0.5:8443" {
		t.Fatalf("toRelayConfig = %+v", rc)
	}
	if got.routeLadderSummary() != "局域网直连 → 私网直连 → 公网中继" {
		t.Fatalf("unexpected ladder summary %q", got.routeLadderSummary())
	}

	app := openDemoApp(t)
	p := NewNativePage(app.Service)
	p.setPane("remote")
	tester := ui.NewTester(p.Build, 1280, 820)
	tester.SetDark(true)
	tester.Frame()
	if !tester.HasText("远程与手机访问") || !tester.HasText("手机扫码与会话分享") {
		t.Fatalf("remote settings missing expected headings: %v", tester.Texts())
	}
	saveSessionScreenshot(t, tester, "settings-remote.png")

	// Reject invalid HTTP relay origin cleanly.
	p.remoteSettings.cfg.Mode = "relay"
	p.remoteSettings.cfg.Server = "http://insecure.example"
	p.remoteSettings.cfg.RegistrationFile = "/tmp/reg"
	p.saveRemoteSettings()
	if p.remoteSettings.problem == "" {
		t.Fatal("expected validation error for non-HTTPS relay origin")
	}
}

func TestRemoteSettingsActiveEmbeddedShareRendersQRAndRevokes(t *testing.T) {
	app := openDemoApp(t)
	p := NewNativePage(app.Service)
	p.resourceWindows = &nativeWindows{}
	defer p.resourceWindows.share.close()

	// Seed a real session in the demo service so remote share has a valid target.
	sess, err := app.Service.Create(t.Context(), "远程扫码测试会话", t.TempDir())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	p.sessions = append(p.sessions, sess)
	p.selected = sess.ID
	p.remoteSettings.sessionID = sess.ID
	p.remoteSettings.allowWrite = true
	p.setPane("remote")

	tester := ui.NewTester(p.Build, 1280, 820)
	tester.SetDark(true)
	tester.Frame()

	p.startRemoteShare()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		inv, _, failed := p.remoteCurrentInvitation()
		if failed {
			t.Fatal("embedded remote share failed unexpectedly")
		}
		if inv.Link != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	inv, _, _ := p.remoteCurrentInvitation()
	if inv.Link == "" {
		t.Fatal("timed out waiting for embedded remote share link")
	}
	tester.Frame()
	for _, want := range []string{"已开启 · 可审批与回复", "停止分享", "复制配对链接", "Remote pairing QR code"} {
		if !tester.HasText(want) {
			t.Fatalf("active remote share view missing %q; texts=%v", want, tester.Texts())
		}
	}
	saveSessionScreenshot(t, tester, "settings-remote-active-qr.png")

	p.stopRemoteShare()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		cur, _, _ := p.remoteCurrentInvitation()
		if cur.ID == "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if cur, _, _ := p.remoteCurrentInvitation(); cur.ID != "" {
		t.Fatalf("expected invitation to be revoked, still have %+v", cur)
	}
}

func TestAddonSettingsPagesRenderRTKAndCuaDriver(t *testing.T) {
	app := openDemoApp(t)
	p := NewNativePage(app.Service)
	// Open RTK addon page before creating tester so sidebar exit transition doesn't overlap frame 1.
	p.addons.rtk = addonBinaryProbe{probed: true, installed: true, path: "/opt/homebrew/bin/rtk", version: "rtk 1.4.0", hasMise: true, hasBrew: true}
	p.setPane("addon-rtk")
	tester := ui.NewTester(p.Build, 1280, 820)
	tester.SetDark(true)
	tester.Frame()
	for _, want := range []string{"RTK 输出压缩", "rtk 1.4.0", "Alva 原生引擎", "Claude Code / ACP", "Codex / ACP"} {
		if !tester.HasText(want) {
			t.Fatalf("RTK settings missing %q; texts=%v", want, tester.Texts())
		}
	}
	saveSessionScreenshot(t, tester, "settings-addon-rtk.png")

	// Open Cua Driver addon page.
	p.addons.cua = addonBinaryProbe{probed: true, installed: false, hasCurl: true}
	p.setPane("addon-cua")
	tester.Frame()
	for _, want := range []string{"桌面操控（Cua Driver）", "直接安装官方发行版", "安全边界"} {
		if !tester.HasText(want) {
			t.Fatalf("Cua Driver settings missing %q; texts=%v", want, tester.Texts())
		}
	}
	saveSessionScreenshot(t, tester, "settings-addon-cua.png")
}
