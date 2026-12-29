//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

// remoteRelayConfig persists optional desktop-local relay/direct settings so
// users can configure mobile/remote sharing from Settings without CLI flags.
type remoteRelayConfig struct {
	Mode             string `json:"mode"` // "local" | "relay"
	Server           string `json:"server,omitempty"`
	RegistrationFile string `json:"registration_file,omitempty"`
	Listen           string `json:"listen,omitempty"`
	ExtraListens     string `json:"extra_listens,omitempty"` // optional comma-separated secondary tiers (e.g. Tailscale CGNAT)
	CertFile         string `json:"cert_file,omitempty"`
	KeyFile          string `json:"key_file,omitempty"`
	CAFile           string `json:"ca_file,omitempty"`
}

type workspaceRemoteState struct {
	loaded            bool
	sessionID         string
	allowWrite        bool
	cfg               remoteRelayConfig
	detectedEndpoints []relay.RankedEndpoint
	problem           string
	notice            string
	copiedLink        string
}

func remoteConfigPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "desktop-core", "remote.json")
}

func loadRemoteRelayConfig(dataDir string) remoteRelayConfig {
	cfg := remoteRelayConfig{Mode: "local"}
	path := remoteConfigPath(dataDir)
	if path == "" {
		return cfg
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return remoteRelayConfig{Mode: "local"}
	}
	if cfg.Mode != "relay" {
		cfg.Mode = "local"
	}
	return cfg
}

func saveRemoteRelayConfig(dataDir string, cfg remoteRelayConfig) error {
	path := remoteConfigPath(dataDir)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if cfg.Mode != "relay" {
		cfg.Mode = "local"
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (c remoteRelayConfig) toRelayConfig() relay.Config {
	if c.Mode != "relay" {
		return relay.Config{}
	}
	var extras []string
	for _, part := range strings.Split(c.ExtraListens, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			extras = append(extras, trimmed)
		}
	}
	out := relay.Config{
		Server:             strings.TrimSpace(c.Server),
		RegistrationFile:   strings.TrimSpace(c.RegistrationFile),
		Listen:             strings.TrimSpace(c.Listen),
		ExtraDirectListens: extras,
		CertFile:           strings.TrimSpace(c.CertFile),
		KeyFile:            strings.TrimSpace(c.KeyFile),
		CAFile:             strings.TrimSpace(c.CAFile),
	}
	out.AutoRoute = out.Listen != "" && out.CertFile != "" && out.KeyFile != ""
	return out
}

func (c remoteRelayConfig) routeLadderSummary() string {
	if c.Mode != "relay" {
		return "本机回环 (127.0.0.1)"
	}
	rc := c.toRelayConfig()
	if !rc.AutoRoute {
		return "公网中继"
	}
	if len(rc.ExtraDirectListens) > 0 {
		return "局域网直连 → 私网直连 → 公网中继"
	}
	return "局域网直连 → 公网中继"
}

func (p *NativePage) remoteDataDir() string {
	if p.notchHUD != nil && p.notchHUD.dataDir != "" {
		return p.notchHUD.dataDir
	}
	if p.Service != nil {
		return p.Service.DataDirectory
	}
	return ""
}

func (p *NativePage) ensureRemoteState() {
	r := &p.remoteSettings
	if r.loaded {
		return
	}
	r.loaded = true
	r.cfg = loadRemoteRelayConfig(p.remoteDataDir())
	r.detectedEndpoints = relay.DiscoverPrivateEndpoints(8443)
	if p.resourceWindows != nil && p.resourceWindows.share.config.Server != "" && r.cfg.Server == "" {
		c := p.resourceWindows.share.config
		r.cfg = remoteRelayConfig{
			Mode:             "relay",
			Server:           c.Server,
			RegistrationFile: c.RegistrationFile,
			Listen:           c.Listen,
			ExtraListens:     strings.Join(c.ExtraDirectListens, ", "),
			CertFile:         c.CertFile,
			KeyFile:          c.KeyFile,
			CAFile:           c.CAFile,
		}
	}
	if r.sessionID == "" {
		r.sessionID = p.selected
		if r.sessionID == "" && len(p.sessions) > 0 {
			r.sessionID = p.sessions[0].ID
		}
	}
}

func (p *NativePage) remoteShareHandle() *workspaceShare {
	if p.resourceWindows == nil {
		return nil
	}
	return &p.resourceWindows.share
}

func (p *NativePage) remoteCurrentInvitation() (guishare.Invitation, bool, bool) {
	s := p.remoteShareHandle()
	if s == nil {
		return guishare.Invitation{}, false, false
	}
	if p.client != nil && p.client.Invitations != nil {
		s.refreshHost(p)
		s.mu.Lock()
		inv, busy, failed := s.hostCurrent, s.busy, s.failed || s.hostErr
		s.mu.Unlock()
		return inv, busy, failed
	}
	s.mu.Lock()
	failed := s.failed
	s.mu.Unlock()
	return s.slot.Current(), false, failed
}

func (p *NativePage) saveRemoteSettings() {
	r := &p.remoteSettings
	r.problem, r.notice = "", ""
	if r.cfg.Mode == "relay" {
		server := strings.TrimSpace(r.cfg.Server)
		reg := strings.TrimSpace(r.cfg.RegistrationFile)
		if server == "" || reg == "" {
			r.problem = "自定义中继需要同时填写 HTTPS 中继地址和注册凭证路径。"
			return
		}
		if _, err := relay.PublicAuthority(server); err != nil {
			r.problem = "中继地址无效（需为根 HTTPS Origin）：" + err.Error()
			return
		}
		if (r.cfg.Listen != "" || r.cfg.CertFile != "" || r.cfg.KeyFile != "") &&
			(strings.TrimSpace(r.cfg.Listen) == "" || strings.TrimSpace(r.cfg.CertFile) == "" || strings.TrimSpace(r.cfg.KeyFile) == "") {
			r.problem = "启用局域网/私网直连切换需要同时填写监听地址、TLS 证书和私钥路径。"
			return
		}
	}
	if err := saveRemoteRelayConfig(p.remoteDataDir(), r.cfg); err != nil {
		r.problem = "保存失败：" + err.Error()
		return
	}
	if s := p.remoteShareHandle(); s != nil {
		s.mu.Lock()
		s.config = r.cfg.toRelayConfig()
		s.failed = false
		s.mu.Unlock()
	}
	r.notice = "已保存连接配置，下次开启分享时生效。"
}

func (p *NativePage) startRemoteShare() {
	r := &p.remoteSettings
	r.problem, r.notice = "", ""
	s := p.remoteShareHandle()
	if s == nil {
		r.problem = "当前无窗口宿主，无法开启远程分享。"
		return
	}
	targetID := strings.TrimSpace(r.sessionID)
	if targetID == "" {
		targetID = p.selected
	}
	if targetID == "" {
		r.problem = "请先选择一个要分享的会话。"
		return
	}
	s.startSession(p, targetID, r.allowWrite)
}

func (p *NativePage) stopRemoteShare() {
	r := &p.remoteSettings
	r.problem, r.notice, r.copiedLink = "", "", ""
	s := p.remoteShareHandle()
	if s == nil {
		return
	}
	s.revokeActive(p)
}

func (p *NativePage) remoteSessionTitle(id string) string {
	if id == "" {
		return "未选择会话"
	}
	if p.selected == id && p.detail.Session.ID == id {
		return splitChatSessionTitle(p.detail.Session)
	}
	for _, s := range p.sessions {
		if s.ID == id {
			return splitChatSessionTitle(s)
		}
	}
	return id
}

func (p *NativePage) buildRemoteSettings(c *ui.Context) {
	p.ensureRemoteState()
	r := &p.remoteSettings
	t := c.Theme()
	inv, busy, failed := p.remoteCurrentInvitation()
	active := inv.ID != ""

	settingsPageTitle(c, "远程与手机访问", "")
	settingsScroll(c, "remote-settings-scroll", "Remote and mobile access settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			// Section 1: Active pairing & QR code.
			settingsGroup(c, "remote-share-card", "手机扫码与会话分享", "", func() {
				ui.Column(c.Key("remote-share-box")).FillWidth().Padding(14, 16).Radius(10).Background(workspacePalette(c).subtle).Gap(14).Children(func() {
					// Status header
					ui.Row(c.Key("remote-status-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						if active {
							badgeText := "已开启 · 只读"
							tone := kit.BadgeSuccess
							if inv.Write {
								badgeText = "已开启 · 可审批与回复"
								tone = kit.BadgeAccent
							}
							kit.Badge(c, badgeText, kit.BadgeProps{Tone: tone, Key: "remote-status"})
							kit.Text(c, p.remoteSessionTitle(inv.Session), kit.TextProps{Strong: true, SingleLine: true, Key: "remote-active-session"}).Grow(1).MinWidth(0)
							kit.Button(c, "停止分享", kit.ButtonProps{
								Key:      "remote-stop-share",
								Kind:     kit.Danger,
								Icon:     kiticon.Stop,
								Busy:     busy,
								Disabled: busy,
								OnClick:  p.stopRemoteShare,
							}).Label("Stop remote share")
						} else {
							kit.Badge(c, "未开启", kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "remote-status"})
							kit.Text(c, "单次会话邀请 · 30 分钟有效 · 撤销后本机任务继续运行", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).Grow(1).MinWidth(0)
						}
					})

					if active {
						ui.Row(c.Key("remote-qr-row")).FillWidth().Gap(16).AlignItems(ui.Center).Wrap().Children(func() {
							if inv.Link != "" {
								buildQRCodeWidget(c, "remote-qr", inv.Link, 152)
							}
							ui.Column(c.Key("remote-link-col")).Grow(1).MinWidth(220).Gap(10).Children(func() {
								loopback := strings.HasPrefix(inv.Link, "http://127.0.0.1:") || strings.HasPrefix(inv.Link, "https://127.0.0.1:")
								if loopback {
									kit.Text(c, "本机浏览器打开（手机扫码请先配置下方 HTTPS 中继）", kit.TextProps{Strong: true}).Wrap()
								} else {
									kit.Text(c, "手机扫码或在浏览器打开", kit.TextProps{Strong: true})
								}
								if inv.Link != "" {
									ui.Column(c.Key("remote-link-box")).FillWidth().Padding(8, 10).Radius(8).Background(t.Surface).Children(func() {
										kit.Text(c, inv.Link, kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, Key: "remote-link"}).Wrap().Selectable()
									})
									ui.Row(c.Key("remote-link-actions")).Gap(8).AlignItems(ui.Center).Children(func() {
										copyLabel := "复制配对链接"
										if r.copiedLink == inv.Link {
											copyLabel = "已复制"
										}
										kit.Button(c, copyLabel, kit.ButtonProps{
											Key:  "remote-copy-link",
											Kind: kit.Primary,
											Icon: kiticon.Copy,
											OnClick: func() {
												c.WriteClipboard(inv.Link)
												r.copiedLink = inv.Link
											},
										}).Label("Copy remote pairing link")
									})
								} else {
									kit.Text(c, "正在生成配对链接…", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
								}
							})
						})
					} else {
						// Session selector + permission mode + start button.
						ui.Row(c.Key("remote-picker-row")).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
							var ids, labels []string
							seen := map[string]bool{}
							addOption := func(id, title string) {
								if id == "" || seen[id] {
									return
								}
								seen[id] = true
								ids = append(ids, id)
								labels = append(labels, title)
							}
							if p.selected != "" {
								addOption(p.selected, p.remoteSessionTitle(p.selected))
							}
							for _, s := range p.sessions {
								addOption(s.ID, splitChatSessionTitle(s))
							}
							if len(ids) == 0 {
								kit.Text(c, "暂无可分享的会话，请先发起一个任务。", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Grow(1)
							} else {
								if r.sessionID == "" || !seen[r.sessionID] {
									r.sessionID = ids[0]
								}
								selectedLabel := labels[0]
								for i, id := range ids {
									if id == r.sessionID {
										selectedLabel = labels[i]
										break
									}
								}
								workspaceControlSelect(c, "remote-session-select", &selectedLabel, labels).
									Label("Remote share target session").Grow(1).MinWidth(180).Disabled(busy).OnChange(func() {
									for i, lbl := range labels {
										if lbl == selectedLabel {
											r.sessionID = ids[i]
											break
										}
									}
								})
							}
							modeLabel := "只读查看"
							if r.allowWrite {
								modeLabel = "可审批与回复"
							}
							workspaceControlSelect(c, "remote-mode-select", &modeLabel, []string{"只读查看", "可审批与回复"}).
								Label("Remote share permission mode").Width(144).Disabled(busy).OnChange(func() {
								r.allowWrite = modeLabel == "可审批与回复"
							})
							kit.Button(c, "开启分享", kit.ButtonProps{
								Key:      "remote-start-share",
								Kind:     kit.Primary,
								Icon:     kiticon.Link,
								Busy:     busy,
								Disabled: busy || len(ids) == 0 || p.remoteShareHandle() == nil,
								OnClick:  p.startRemoteShare,
							}).Label("Start remote share")
						})
					}
					if failed {
						kit.Text(c, "分享启动失败，请检查下方中继地址与凭证配置。", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger}).Wrap()
					}
				})
			})

			// Section 2: Relay / Direct configuration.
			settingsGroup(c, "remote-relay-config", "连接方式", "", func() {
				ui.Column(c.Key("remote-relay-box")).FillWidth().Gap(12).Children(func() {
					modeVal := "本机回环 (127.0.0.1)"
					if r.cfg.Mode == "relay" {
						modeVal = "HTTPS 中继（支持手机扫码）"
					}
					ui.Row(c.Key("remote-transport-row")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
						kit.Text(c, "传输模式", kit.TextProps{SingleLine: true}).Grow(1)
						workspaceControlSelect(c, "remote-transport-mode", &modeVal, []string{"本机回环 (127.0.0.1)", "HTTPS 中继（支持手机扫码）"}).
							Label("Remote transport mode").Width(228).OnChange(func() {
							if modeVal == "HTTPS 中继（支持手机扫码）" {
								r.cfg.Mode = "relay"
							} else {
								r.cfg.Mode = "local"
							}
							r.problem, r.notice = "", ""
						})
					})

					if r.cfg.Mode == "relay" {
						ui.Row(c.Key("remote-ladder-row")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
							kit.Text(c, "链路升级顺序", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
							kit.Badge(c, r.cfg.routeLadderSummary(), kit.BadgeProps{Tone: kit.BadgeInfo, Key: "remote-ladder-badge"})
						})
						field := func(key, label, placeholder string, val *string) {
							ui.Column(c.Key("rf-"+key)).FillWidth().Gap(4).Children(func() {
								kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
								workspaceControlInput(c, "remote-"+key, val).Label(label).Placeholder(placeholder).FillWidth()
							})
						}
						field("server", "中继地址（HTTPS Origin）", "https://relay.example.com", &r.cfg.Server)
						field("reg", "注册凭证文件", "/path/to/relay-registration.token", &r.cfg.RegistrationFile)
						field("listen", "可选：优先局域网直连监听（Tier 1）", "192.168.1.10:8443", &r.cfg.Listen)
						if len(r.detectedEndpoints) > 0 {
							ui.Row(c.Key("remote-detected-ifaces")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								kit.Text(c, "本机私网网卡", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
								for i, ep := range r.detectedEndpoints {
									if i >= 4 {
										break
									}
									endpoint := ep
									kit.Button(c, endpoint.Label+" "+endpoint.Addr, kit.ButtonProps{
										Key:  "remote-ep-" + endpoint.Addr,
										Kind: kit.Ghost,
										OnClick: func() {
											if strings.TrimSpace(r.cfg.Listen) == "" || endpoint.Tier == relay.TierLAN {
												r.cfg.Listen = endpoint.Addr
											} else if !strings.Contains(r.cfg.ExtraListens, endpoint.Addr) {
												if strings.TrimSpace(r.cfg.ExtraListens) == "" {
													r.cfg.ExtraListens = endpoint.Addr
												} else {
													r.cfg.ExtraListens = strings.TrimSpace(r.cfg.ExtraListens) + ", " + endpoint.Addr
												}
											}
											r.problem, r.notice = "", ""
										},
									}).Label("Use detected interface " + endpoint.Addr)
								}
								kit.Button(c, "", kit.ButtonProps{
									Key:  "remote-refresh-ifaces",
									Kind: kit.Ghost,
									Icon: kiticon.Refresh,
									OnClick: func() {
										r.detectedEndpoints = relay.DiscoverPrivateEndpoints(8443)
									},
								}).Label("Refresh local network interfaces").Tooltip("刷新本机私网网卡")
							})
						}
						if strings.TrimSpace(r.cfg.Listen) != "" {
							field("extra-listens", "可选：次级私网/Overlay 直连监听（Tier 2，逗号分隔）", "100.64.0.5:8443", &r.cfg.ExtraListens)
							field("cert", "直连 TLS 证书", "/path/to/cert.pem", &r.cfg.CertFile)
							field("key", "直连 TLS 私钥", "/path/to/key.pem", &r.cfg.KeyFile)
						}
					}

					if r.problem != "" {
						kit.Text(c, r.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "remote-problem"}).Wrap()
					} else if r.notice != "" {
						kit.Text(c, r.notice, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSuccess, Key: "remote-notice"}).Wrap()
					}

					ui.Row(c.Key("remote-save-row")).FillWidth().Justify(ui.End).Children(func() {
						kit.Button(c, "保存连接配置", kit.ButtonProps{
							Key:     "remote-save-config",
							Kind:    kit.Secondary,
							OnClick: p.saveRemoteSettings,
						}).Label("Save remote relay config")
					})
				})
			})
		})
	})
}

// Keep unused hub import satisfied if needed by future session helpers.
var _ hub.Session
