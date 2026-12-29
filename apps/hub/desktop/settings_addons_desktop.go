//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type addonBinaryProbe struct {
	probed    bool
	probing   bool
	installed bool
	path      string
	version   string
	hasMise   bool
	hasBrew   bool
	hasCurl   bool
}

type addonPrefs struct {
	RTKAlvaEnabled bool   `json:"rtk_alva_enabled"`
	CuaMode        string `json:"cua_mode,omitempty"` // "bounded" | "standard"
}

type workspaceAddonsState struct {
	prefsLoaded bool
	prefs       addonPrefs
	rtk         addonBinaryProbe
	cua         addonBinaryProbe
	installing  string // "rtk:mise" | "rtk:brew" | "cua:direct"
	savingMCP   bool
	notice      string
	problem     string
	copiedCmd   string
}

func addonsPrefsPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "desktop-core", "addons.json")
}

func loadAddonPrefs(dataDir string) addonPrefs {
	prefs := addonPrefs{CuaMode: "bounded"}
	path := addonsPrefsPath(dataDir)
	if path == "" {
		return prefs
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return prefs
	}
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return addonPrefs{CuaMode: "bounded"}
	}
	if prefs.CuaMode != "standard" {
		prefs.CuaMode = "bounded"
	}
	return prefs
}

func saveAddonPrefs(dataDir string, prefs addonPrefs) error {
	path := addonsPrefsPath(dataDir)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if prefs.CuaMode != "standard" {
		prefs.CuaMode = "bounded"
	}
	raw, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (p *NativePage) addonsDataDir() string {
	return p.remoteDataDir()
}

func (p *NativePage) ensureAddonPrefs() {
	a := &p.addons
	if a.prefsLoaded {
		return
	}
	a.prefsLoaded = true
	a.prefs = loadAddonPrefs(p.addonsDataDir())
}

// lookupBinaryInLoginPath locates a local CLI binary without reading any
// external CLI configs, sessions, or credentials.
func lookupBinaryInLoginPath(ctx context.Context, name string) string {
	if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
		return path
	}
	env := localcli.CurrentEnvironment()
	if env.Shell != "" && env.Home != "" {
		if pathEnv, err := localcli.LoginShellPath(ctx, env.Shell, env.Home); err == nil {
			for _, dir := range filepath.SplitList(pathEnv) {
				if dir == "" {
					continue
				}
				candidate := filepath.Join(dir, name)
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
					return candidate
				}
			}
		}
	}
	if env.Home != "" {
		for _, candidate := range []string{
			filepath.Join(env.Home, ".local", "bin", name),
			filepath.Join(env.Home, ".local", "share", "mise", "shims", name),
			filepath.Join("/opt/homebrew/bin", name),
			filepath.Join("/usr/local/bin", name),
		} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return candidate
			}
		}
	}
	return ""
}

func probeLocalBinaryVersion(ctx context.Context, name string) addonBinaryProbe {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out := addonBinaryProbe{
		probed:  true,
		hasMise: lookupBinaryInLoginPath(probeCtx, "mise") != "",
		hasBrew: lookupBinaryInLoginPath(probeCtx, "brew") != "",
		hasCurl: lookupBinaryInLoginPath(probeCtx, "curl") != "",
	}
	bin := lookupBinaryInLoginPath(probeCtx, name)
	if bin == "" {
		return out
	}
	out.installed = true
	out.path = bin
	cmd := exec.CommandContext(probeCtx, bin, "--version")
	if raw, err := cmd.CombinedOutput(); err == nil {
		line := strings.TrimSpace(string(raw))
		if first, _, ok := strings.Cut(line, "\n"); ok {
			line = strings.TrimSpace(first)
		}
		if len(line) > 80 {
			line = line[:80]
		}
		out.version = line
	}
	return out
}

func (p *NativePage) probeAddonBinary(kind string, force bool) {
	a := &p.addons
	slot := &a.rtk
	binName := "rtk"
	if kind == "cua" {
		slot = &a.cua
		binName = "cua-driver"
	}
	if slot.probing || (slot.probed && !force) {
		return
	}
	slot.probing = true
	go func() {
		result := probeLocalBinaryVersion(p.ctx, binName)
		p.dispatch(func() {
			*slot = result
		})
	}()
}

// installAddon executes an explicit, user-triggered installation command for
// RTK (mise or Homebrew) or Cua Driver (official GitHub release installer).
func (p *NativePage) installAddon(kind, method string) {
	a := &p.addons
	if a.installing != "" {
		return
	}
	var bin string
	var args []string
	switch kind + ":" + method {
	case "rtk:mise":
		bin = lookupBinaryInLoginPath(p.ctx, "mise")
		if bin == "" {
			a.problem = "未检测到 mise，请先安装 mise 或改用直接安装。"
			return
		}
		args = []string{"use", "-g", "rtk"}
	case "rtk:brew":
		bin = lookupBinaryInLoginPath(p.ctx, "brew")
		if bin == "" {
			a.problem = "未检测到 Homebrew，请改用 mise 安装。"
			return
		}
		args = []string{"install", "rtk"}
	case "cua:direct":
		if runtime.GOOS == "windows" {
			a.problem = "Windows 请在 PowerShell 中运行官方安装命令。"
			return
		}
		curlBin := lookupBinaryInLoginPath(p.ctx, "curl")
		if curlBin == "" {
			a.problem = "未检测到 curl，无法下载 Cua Driver 官方发行包。"
			return
		}
		bin = "/bin/bash"
		args = []string{"-c", `set -euo pipefail; script="$(curl -fsSL https://cua.ai/driver/install.sh)"; /bin/bash -s -- --no-modify-path --no-permissions <<<"$script"`}
	default:
		return
	}

	a.installing = kind + ":" + method
	a.problem, a.notice = "", ""
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		output, err := cmd.CombinedOutput()
		p.dispatch(func() {
			a.installing = ""
			if err != nil {
				msg := strings.TrimSpace(string(output))
				if len(msg) > 220 {
					msg = msg[len(msg)-220:]
				}
				if msg == "" {
					msg = err.Error()
				}
				a.problem = "安装失败：" + msg
				return
			}
			a.notice = "安装完成，正在刷新检测…"
			p.probeAddonBinary(kind, true)
		})
	}()
}

func (p *NativePage) cuaDriverMCPConfigured() (hub.MCPServer, bool) {
	for _, srv := range p.settingsForm.view.Capabilities.MCP {
		if srv.ID == "cua-driver" {
			return srv, true
		}
	}
	return hub.MCPServer{}, false
}

func (p *NativePage) toggleCuaDriverMCP(enable bool) {
	a := &p.addons
	f := &p.settingsForm
	if a.savingMCP || f.saving || !f.loaded || p.api().Settings() == nil {
		return
	}
	if enable && !a.cua.installed {
		a.problem = "请先安装 cua-driver，再将其接入为受管 MCP。"
		return
	}
	desired := f.view.Capabilities.Clone()
	found := false
	for i := range desired.MCP {
		if desired.MCP[i].ID == "cua-driver" {
			found = true
			desired.MCP[i].Enabled = enable
			if enable {
				desired.MCP[i].Command = a.cua.path
				desired.MCP[i].Args = []string{"mcp"}
				desired.MCP[i].Transport = hub.MCPTransportStdio
				desired.MCP[i].HostAccessApproved = true
			}
		}
	}
	if !found && enable {
		desired.MCP = append(desired.MCP, hub.MCPServer{
			ID:                 "cua-driver",
			Name:               "Cua Driver (桌面操控)",
			Transport:          hub.MCPTransportStdio,
			Command:            a.cua.path,
			Args:               []string{"mcp"},
			Enabled:            true,
			HostAccessApproved: true,
		})
	}
	a.problem, a.notice = "", ""
	notice := "已停用 Cua Driver MCP。"
	if enable {
		notice = "已将 Cua Driver 接入为受管 MCP（cua-driver mcp），下一轮生效。"
	}
	expected := f.view.Fingerprints[product.SectionMCP]
	p.runSettings(notice, false, func(ctx context.Context, scope product.SettingsScope) (product.SettingsView, error) {
		return p.api().Settings().Save(ctx, scope, product.SectionMCP, expected, desired)
	})
}

func (p *NativePage) addonRTKSummary() string {
	p.ensureAddonPrefs()
	if p.addons.rtk.installed {
		if p.addons.prefs.RTKAlvaEnabled {
			return "已安装 · 已启用"
		}
		return "已安装"
	}
	if p.addons.rtk.probed {
		return "未安装"
	}
	return "可选"
}

func (p *NativePage) addonCuaSummary() string {
	if srv, ok := p.cuaDriverMCPConfigured(); ok && srv.Enabled {
		return "MCP 已启用"
	}
	if p.addons.cua.installed {
		return "已安装"
	}
	if p.addons.cua.probed {
		return "未安装"
	}
	return "可选"
}

func (p *NativePage) openRTKAddonSettings() {
	p.ensureAddonPrefs()
	p.addons.problem, p.addons.notice = "", ""
	p.openSettingsPane("addon-rtk")
	p.probeAddonBinary("rtk", false)
}

func (p *NativePage) openCuaAddonSettings() {
	p.ensureAddonPrefs()
	p.addons.problem, p.addons.notice = "", ""
	p.openSettingsPane("addon-cua")
	p.probeAddonBinary("cua", false)
}

func (p *NativePage) buildRTKAddonSettings(c *ui.Context) {
	p.ensureAddonPrefs()
	a := &p.addons
	t := c.Theme()

	settingsPageTitle(c, "RTK 输出压缩", "")
	settingsScroll(c, "addon-rtk-scroll", "RTK addon settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			// Status & installation card.
			settingsGroup(c, "addon-rtk-status", "安装状态", "", func() {
				ui.Column(c.Key("rtk-card")).FillWidth().Padding(14, 16).Radius(10).Background(workspacePalette(c).subtle).Gap(12).Children(func() {
					ui.Row(c.Key("rtk-head")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						if a.rtk.installed {
							kit.Badge(c, "已安装", kit.BadgeProps{Tone: kit.BadgeSuccess, Key: "rtk-badge"})
							ver := a.rtk.version
							if ver == "" {
								ver = a.rtk.path
							}
							kit.Text(c, ver, kit.TextProps{Role: kit.RoleMono, Strong: true, SingleLine: true}).Grow(1).MinWidth(0)
						} else if a.rtk.probing {
							kit.Badge(c, "检测中…", kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "rtk-badge"})
							ui.Spacer(c)
						} else {
							kit.Badge(c, "未安装", kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "rtk-badge"})
							kit.Text(c, "Apache-2.0 · Shell 命令输出压缩代理", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).Grow(1).MinWidth(0)
						}
						workspaceIconAction(c, "rtk-reprobe", "Re-detect RTK", "refresh-cw").
							Tooltip("重新检测").Disabled(a.rtk.probing || a.installing != "").
							OnClick(func() { p.probeAddonBinary("rtk", true) })
					})
					if a.rtk.installed && a.rtk.path != "" {
						kit.Text(c, a.rtk.path, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).Selectable()
					}
					if !a.rtk.installed {
						ui.Row(c.Key("rtk-install-actions")).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
							kit.Button(c, "mise 安装", kit.ButtonProps{
								Key:      "rtk-install-mise",
								Kind:     kit.Primary,
								Icon:     kiticon.Download,
								Busy:     a.installing == "rtk:mise",
								Disabled: a.installing != "" || !a.rtk.hasMise,
								Tooltip:  "mise use -g rtk",
								OnClick:  func() { p.installAddon("rtk", "mise") },
							}).Label("Install RTK with mise")
							kit.Button(c, "直接安装 (brew)", kit.ButtonProps{
								Key:      "rtk-install-brew",
								Kind:     kit.Secondary,
								Icon:     kiticon.Download,
								Busy:     a.installing == "rtk:brew",
								Disabled: a.installing != "" || !a.rtk.hasBrew,
								Tooltip:  "brew install rtk",
								OnClick:  func() { p.installAddon("rtk", "brew") },
							}).Label("Install RTK with Homebrew")
						})
					} else {
						ui.Row(c.Key("rtk-alva-enable")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
							ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
								kit.Text(c, "为 Alva 原生引擎启用 RTK 压缩", kit.TextProps{SingleLine: true})
								kit.Help(c, "RTK 策略", "遵循正确性优先于省 Token；审批仍展示真实命令，外部 CLI 配置不会被静默修改。")
							})
							on := a.prefs.RTKAlvaEnabled
							kit.Switch(c, &on, "Enable RTK for Alva native engine", kit.SwitchProps{Key: "rtk-alva-switch"}).OnChange(func() {
								a.prefs.RTKAlvaEnabled = on
								_ = saveAddonPrefs(p.addonsDataDir(), a.prefs)
							})
						})
					}
				})
			})

			// Engine compatibility matrix.
			settingsGroup(c, "addon-rtk-engines", "引擎支持情况", "", func() {
				type row struct {
					engine, support, cmd string
					tone                 kit.BadgeTone
				}
				rows := []row{
					{"Alva 原生引擎", "支持（可选开关）", "", kit.BadgeSuccess},
					{"Claude Code / ACP", "原生 Hook 支持", "rtk init -g", kit.BadgeSuccess},
					{"Codex / ACP", "原生 Hook 支持", "rtk init -g --codex", kit.BadgeSuccess},
					{"Pi", "支持", "rtk init --agent pi", kit.BadgeInfo},
					{"Antigravity CLI / ACP", "仅提示词引导", "rtk init --agent antigravity", kit.BadgeWarning},
					{"无 Shell 纯对话路由", "不适用", "", kit.BadgeNeutral},
				}
				ui.Column(c.Key("rtk-matrix")).FillWidth().Gap(6).Children(func() {
					for i, item := range rows {
						item := item
						ui.Row(c.Key(fmt.Sprintf("rtk-row-%d", i))).FillWidth().Padding(8, 12).Radius(8).
							Background(workspacePalette(c).subtle.Alpha(.65)).Gap(10).AlignItems(ui.Center).Children(func() {
							kit.Text(c, item.engine, kit.TextProps{Strong: true, SingleLine: true}).Grow(1).MinWidth(0)
							kit.Badge(c, item.support, kit.BadgeProps{Tone: item.tone})
							if item.cmd != "" {
								label := "复制配置命令"
								if a.copiedCmd == item.cmd {
									label = "已复制"
								}
								kit.Button(c, label, kit.ButtonProps{
									Key:     fmt.Sprintf("rtk-copy-%d", i),
									Kind:    kit.Ghost,
									Tooltip: item.cmd,
									OnClick: func() {
										c.WriteClipboard(item.cmd)
										a.copiedCmd = item.cmd
									},
								})
							}
						})
					}
				})
			})

			if a.problem != "" {
				ui.Text(c, a.problem).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
			} else if a.notice != "" {
				ui.Text(c, a.notice).FontSize(workspaceFontCaption).TextColor(theme.UI(theme.Of(c).Success)).Wrap()
			}
		})
	})
}

func (p *NativePage) buildCuaDriverAddonSettings(c *ui.Context) {
	p.ensureAddonPrefs()
	p.ensureSettingsForm(nil)
	a := &p.addons
	t := c.Theme()
	srv, mcpExists := p.cuaDriverMCPConfigured()
	mcpEnabled := mcpExists && srv.Enabled

	settingsPageTitle(c, "桌面操控（Cua Driver）", "")
	settingsScroll(c, "addon-cua-scroll", "Cua Driver addon settings").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			settingsGroup(c, "addon-cua-status", "安装与接入", "", func() {
				ui.Column(c.Key("cua-card")).FillWidth().Padding(14, 16).Radius(10).Background(workspacePalette(c).subtle).Gap(12).Children(func() {
					ui.Row(c.Key("cua-head")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						if a.cua.installed {
							kit.Badge(c, "已安装", kit.BadgeProps{Tone: kit.BadgeSuccess, Key: "cua-badge"})
							ver := a.cua.version
							if ver == "" {
								ver = a.cua.path
							}
							kit.Text(c, ver, kit.TextProps{Role: kit.RoleMono, Strong: true, SingleLine: true}).Grow(1).MinWidth(0)
						} else if a.cua.probing {
							kit.Badge(c, "检测中…", kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "cua-badge"})
							ui.Spacer(c)
						} else {
							kit.Badge(c, "未安装", kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "cua-badge"})
							kit.Text(c, "trycua/cua · MIT · 后台无障碍树 + MCP (cua-driver mcp)", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).Grow(1).MinWidth(0)
						}
						workspaceIconAction(c, "cua-reprobe", "Re-detect Cua Driver", "refresh-cw").
							Tooltip("重新检测").Disabled(a.cua.probing || a.installing != "").
							OnClick(func() { p.probeAddonBinary("cua", true) })
					})
					if a.cua.installed && a.cua.path != "" {
						kit.Text(c, a.cua.path, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).Selectable()
					}
					if !a.cua.installed {
						ui.Row(c.Key("cua-install-actions")).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
							kit.Button(c, "直接安装官方发行版", kit.ButtonProps{
								Key:      "cua-install-direct",
								Kind:     kit.Primary,
								Icon:     kiticon.Download,
								Busy:     a.installing == "cua:direct",
								Disabled: a.installing != "" || !a.cua.hasCurl,
								Tooltip:  "下载 trycua/cua 官方发行包并校验 SHA256SUMS，落盘至 ~/.local/bin/cua-driver",
								OnClick:  func() { p.installAddon("cua", "direct") },
							}).Label("Install Cua Driver directly")
							const installCmd = `/bin/bash -c "$(curl -fsSL https://cua.ai/driver/install.sh)"`
							copyLbl := "复制安装命令"
							if a.copiedCmd == installCmd {
								copyLbl = "已复制"
							}
							kit.Button(c, copyLbl, kit.ButtonProps{
								Key:     "cua-copy-cmd",
								Kind:    kit.Secondary,
								Icon:    kiticon.Copy,
								Tooltip: installCmd,
								OnClick: func() {
									c.WriteClipboard(installCmd)
									a.copiedCmd = installCmd
								},
							}).Label("Copy Cua Driver install command")
						})
					} else {
						ui.Row(c.Key("cua-mcp-row")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
							ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
								kit.Text(c, "接入为受管 MCP（cua-driver mcp）", kit.TextProps{SingleLine: true})
								kit.Help(c, "桌面操控权限", "提供 apps / computer / browser 三个工具；macOS 需授予辅助功能与屏幕录制权限，所有操作受 Alva 审批策略约束。")
							})
							on := mcpEnabled
							kit.Switch(c, &on, "Enable Cua Driver MCP server", kit.SwitchProps{
								Key:      "cua-mcp-switch",
								Disabled: p.settingsForm.saving || !p.settingsForm.loaded || p.api().Settings() == nil,
							}).OnChange(func() {
								p.toggleCuaDriverMCP(on)
							})
						})
					}
				})
			})

			settingsGroup(c, "addon-cua-policy", "安全边界", "", func() {
				ui.Row(c.Key("cua-mode-row")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
						kit.Text(c, "推荐权限模式", kit.TextProps{SingleLine: true})
						kit.Help(c, "权限模式", "bounded 仅允许访问白名单应用；standard 按系统权限控制所有可见应用。")
					})
					modeVal := "bounded（受限白名单）"
					if a.prefs.CuaMode == "standard" {
						modeVal = "standard（标准）"
					}
					workspaceControlSelect(c, "cua-mode-select", &modeVal, []string{"bounded（受限白名单）", "standard（标准）"}).
						Label("Cua Driver permission mode").Width(200).OnChange(func() {
						if strings.HasPrefix(modeVal, "standard") {
							a.prefs.CuaMode = "standard"
						} else {
							a.prefs.CuaMode = "bounded"
						}
						_ = saveAddonPrefs(p.addonsDataDir(), a.prefs)
					})
				})
			})

			if a.problem != "" {
				ui.Text(c, a.problem).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
			} else if a.notice != "" {
				ui.Text(c, a.notice).FontSize(workspaceFontCaption).TextColor(theme.UI(theme.Of(c).Success)).Wrap()
			}
			p.buildSettingsStatus(c)
		})
	})
}
