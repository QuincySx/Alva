//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/extension/translate"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/egoist/mygo/ui"
)

type translateConfig struct {
	Mode           string `json:"mode"` // "connection" | "custom"
	ConnectionID   string `json:"connection_id,omitempty"`
	ModelID        string `json:"model_id,omitempty"`
	CustomEndpoint string `json:"custom_endpoint,omitempty"`
	CustomModel    string `json:"custom_model,omitempty"`
	CustomProxyURL string `json:"custom_proxy_url,omitempty"`
	Glossary       string `json:"glossary,omitempty"`
}

type workspaceTranslateState struct {
	loaded       bool
	cfg          translateConfig
	hasCustomKey bool
	keyDraft     string
	clearKey     bool
	testing      bool
	testResult   string
	problem      string
	notice       string

	// Manual per-session toggle (default OFF; never auto-triggers unless toggled).
	sessionEnabled map[string]bool
	// Per-row original/translated toggle & async EN->ZH state.
	rowShowOriginal map[string]bool
	rowManualOn     map[string]bool
	rowTranslating  map[string]bool
	rowErrors       map[string]string
	cache           *translate.Cache
	// Test seam for deterministic headless tests.
	backendOverride translate.Backend
}

func translateConfigPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "desktop-core", "translate.json")
}

func translateKeyPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "desktop-core", "translate.key")
}

func translateCachePath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "desktop-core", "translate-cache.json")
}

func loadTranslateConfig(dataDir string) (translateConfig, bool) {
	cfg := translateConfig{Mode: "connection"}
	if path := translateConfigPath(dataDir); path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &cfg)
		}
	}
	if cfg.Mode != "custom" {
		cfg.Mode = "connection"
	}
	hasKey := false
	if kp := translateKeyPath(dataDir); kp != "" {
		if raw, err := os.ReadFile(kp); err == nil && strings.TrimSpace(string(raw)) != "" {
			hasKey = true
		}
	}
	return cfg, hasKey
}

func saveTranslateConfig(dataDir string, cfg translateConfig, newKey string, clearKey bool) (bool, error) {
	if cfg.Mode != "custom" {
		cfg.Mode = "connection"
	}
	path := translateConfigPath(dataDir)
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return false, err
		}
		raw, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return false, err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return false, err
		}
		if err := os.Rename(tmp, path); err != nil {
			return false, err
		}
	}
	kp := translateKeyPath(dataDir)
	if kp != "" {
		if clearKey {
			_ = os.Remove(kp)
		} else if trimmed := strings.TrimSpace(newKey); trimmed != "" {
			if err := os.MkdirAll(filepath.Dir(kp), 0o700); err != nil {
				return false, err
			}
			tmp := kp + ".tmp"
			if err := os.WriteFile(tmp, []byte(trimmed), 0o600); err != nil {
				return false, err
			}
			if err := os.Rename(tmp, kp); err != nil {
				return false, err
			}
		}
		raw, err := os.ReadFile(kp)
		return err == nil && strings.TrimSpace(string(raw)) != "", nil
	}
	return strings.TrimSpace(newKey) != "" && !clearKey, nil
}

func readTranslateCustomKey(dataDir string) string {
	kp := translateKeyPath(dataDir)
	if kp == "" {
		return ""
	}
	raw, err := os.ReadFile(kp)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func parseTranslateGlossary(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == '\n' || r == ';' || r == '；'
	}) {
		t := strings.TrimSpace(part)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func (p *NativePage) ensureTranslateState() {
	tr := &p.translate
	if !tr.loaded {
		tr.loaded = true
		tr.cfg, tr.hasCustomKey = loadTranslateConfig(p.remoteDataDir())
	}
	if tr.cache == nil {
		tr.cache = translate.NewCache(translateCachePath(p.remoteDataDir()), 512)
	}
}

func (p *NativePage) translateEnabledForSession(sessionID string) bool {
	if p.translate.sessionEnabled == nil {
		return false
	}
	return p.translate.sessionEnabled[sessionID]
}

func (p *NativePage) toggleTranslateForSession(sessionID string) {
	p.ensureTranslateState()
	if p.translate.sessionEnabled == nil {
		p.translate.sessionEnabled = map[string]bool{}
	}
	p.translate.sessionEnabled[sessionID] = !p.translate.sessionEnabled[sessionID]
}

type translateRouteChoice struct {
	ConnectionID string
	ModelID      string
	ProviderID   string
	Endpoint     string
	Label        string
}

func (p *NativePage) translateConnectionChoices() []translateRouteChoice {
	if p.api().Connections() == nil {
		return nil
	}
	var out []translateRouteChoice
	for _, conn := range p.api().Connections().Snapshot() {
		if !conn.Enabled {
			continue
		}
		for _, m := range conn.Models {
			if !m.Enabled {
				continue
			}
			proto, ep := conn.ResolveModelEndpoint(m)
			name := m.Name
			if name == "" {
				name = m.ID
			}
			out = append(out, translateRouteChoice{
				ConnectionID: conn.ID,
				ModelID:      m.ID,
				ProviderID:   proto,
				Endpoint:     ep,
				Label:        fmt.Sprintf("%s · %s", name, conn.Name),
			})
		}
	}
	return out
}

func (p *NativePage) translateBackendConfigured() bool {
	p.ensureTranslateState()
	if p.translate.backendOverride != nil {
		return true
	}
	if p.translate.cfg.Mode == "custom" {
		return strings.TrimSpace(p.translate.cfg.CustomEndpoint) != "" && strings.TrimSpace(p.translate.cfg.CustomModel) != ""
	}
	return len(p.translateConnectionChoices()) > 0
}

func (p *NativePage) resolveTranslator(ctx context.Context) (*translate.Translator, error) {
	p.ensureTranslateState()
	tr := &p.translate
	glossary := parseTranslateGlossary(tr.cfg.Glossary)
	if tr.backendOverride != nil {
		return &translate.Translator{
			Backend:  tr.backendOverride,
			Cache:    tr.cache,
			Glossary: glossary,
		}, nil
	}
	if tr.cfg.Mode == "custom" {
		endpoint := strings.TrimSpace(tr.cfg.CustomEndpoint)
		modelID := strings.TrimSpace(tr.cfg.CustomModel)
		if endpoint == "" || modelID == "" {
			return nil, errors.New("请先在「设置 → 插件与工具 → 自动翻译」配置独立端点与模型 ID")
		}
		apiKey := readTranslateCustomKey(p.remoteDataDir())
		if tr.keyDraft != "" && !tr.clearKey {
			apiKey = strings.TrimSpace(tr.keyDraft)
		}
		model, err := provider.Build(provider.OpenAIChatKind, provider.Config{
			Endpoint: endpoint,
			Model:    modelID,
			APIKey:   apiKey,
			ProxyURL: strings.TrimSpace(tr.cfg.CustomProxyURL),
		})
		if err != nil {
			return nil, fmt.Errorf("独立翻译端点配置无效：%w", err)
		}
		return &translate.Translator{
			Backend:  translate.ModelBackend{Model: model},
			Cache:    tr.cache,
			Glossary: glossary,
		}, nil
	}

	// Default mode: reuse an already-configured ModelConnection.
	choices := p.translateConnectionChoices()
	if len(choices) == 0 {
		return nil, errors.New("暂无可用模型连接；请先在「设置 → 模型与连接」添加连接，或在「自动翻译」里配置独立端点")
	}
	chosen := choices[0]
	for _, ch := range choices {
		if ch.ConnectionID == tr.cfg.ConnectionID && (tr.cfg.ModelID == "" || ch.ModelID == tr.cfg.ModelID) {
			chosen = ch
			break
		}
	}
	if p.Service == nil || p.Service.Connections == nil {
		return nil, errors.New("远程客户端模式无法直接读取本机连接密钥，请切换为「独立 OpenAI 兼容端点」")
	}
	resolved, err := p.Service.Connections.ResolveTargetKeys(ctx, hub.Target{
		EngineID:      "alva",
		ProviderID:    chosen.ProviderID,
		ModelID:       chosen.ModelID,
		AccountSource: "connection:" + chosen.ConnectionID,
		BillingRoute:  chosen.Endpoint,
	})
	if err != nil {
		return nil, fmt.Errorf("解析翻译模型连接失败：%w", err)
	}
	model, err := provider.Build(resolved.Kind, resolved.Config)
	if err != nil {
		return nil, fmt.Errorf("初始化翻译模型失败：%w", err)
	}
	return &translate.Translator{
		Backend:  translate.ModelBackend{Model: model},
		Cache:    tr.cache,
		Glossary: glossary,
	}, nil
}

func (p *NativePage) translateInputZHToEN(ctx context.Context, text string) (string, bool, error) {
	if !translate.NeedsTranslation(text, translate.DirZHToEN) {
		return text, false, nil
	}
	tr, err := p.resolveTranslator(ctx)
	if err != nil {
		return "", false, err
	}
	tctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return tr.Translate(tctx, translate.DirZHToEN, text)
}

func (p *NativePage) lookupUserEnglishTranslation(chineseText string) (string, bool) {
	p.ensureTranslateState()
	key := translate.CacheKey(translate.DirZHToEN, chineseText, parseTranslateGlossary(p.translate.cfg.Glossary))
	return p.translate.cache.Get(key)
}

// lookupOrRequestOutputTranslation returns the cached Chinese translation for
// an assistant reply or triggers a single deduplicated background EN->ZH job.
func (p *NativePage) lookupOrRequestOutputTranslation(rowKey, text string, trigger bool) (translated string, translating bool, errText string) {
	p.ensureTranslateState()
	tr := &p.translate
	glossary := parseTranslateGlossary(tr.cfg.Glossary)
	cacheKey := translate.CacheKey(translate.DirENToZH, text, glossary)
	if cached, ok := tr.cache.Get(cacheKey); ok {
		return cached, false, ""
	}
	if tr.rowTranslating[rowKey] {
		return "", true, ""
	}
	if prevErr := tr.rowErrors[rowKey]; prevErr != "" && !trigger {
		return "", false, prevErr
	}
	if !trigger {
		return "", false, ""
	}
	if tr.rowTranslating == nil {
		tr.rowTranslating = map[string]bool{}
	}
	if tr.rowErrors == nil {
		tr.rowErrors = map[string]string{}
	}
	tr.rowTranslating[rowKey] = true
	delete(tr.rowErrors, rowKey)
	go func() {
		tctx, cancel := context.WithTimeout(p.ctx, 35*time.Second)
		defer cancel()
		engine, err := p.resolveTranslator(tctx)
		var out string
		if err == nil {
			out, _, err = engine.Translate(tctx, translate.DirENToZH, text)
		}
		p.dispatch(func() {
			delete(tr.rowTranslating, rowKey)
			if err != nil {
				tr.rowErrors[rowKey] = err.Error()
				return
			}
			if out != "" {
				tr.cache.Put(cacheKey, out)
			}
			delete(tr.rowErrors, rowKey)
		})
	}()
	return "", true, ""
}

func (p *NativePage) addonTranslateSummary() string {
	p.ensureTranslateState()
	if p.translate.cfg.Mode == "custom" {
		if strings.TrimSpace(p.translate.cfg.CustomModel) != "" {
			return "独立端点 · " + strings.TrimSpace(p.translate.cfg.CustomModel)
		}
		return "独立端点（待配置）"
	}
	choices := p.translateConnectionChoices()
	if len(choices) == 0 {
		return "未配置连接"
	}
	for _, ch := range choices {
		if ch.ConnectionID == p.translate.cfg.ConnectionID && (p.translate.cfg.ModelID == "" || ch.ModelID == p.translate.cfg.ModelID) {
			return ch.Label
		}
	}
	return choices[0].Label
}

func (p *NativePage) openTranslateAddonSettings() {
	p.ensureTranslateState()
	p.translate.problem, p.translate.notice, p.translate.testResult = "", "", ""
	p.openSettingsPane("addon-translate")
}

func (p *NativePage) saveTranslateSettings() {
	p.ensureTranslateState()
	tr := &p.translate
	tr.problem, tr.notice = "", ""
	cfg := tr.cfg
	cfg.CustomEndpoint = strings.TrimSpace(cfg.CustomEndpoint)
	cfg.CustomModel = strings.TrimSpace(cfg.CustomModel)
	cfg.CustomProxyURL = strings.TrimSpace(cfg.CustomProxyURL)
	cfg.Glossary = strings.TrimSpace(cfg.Glossary)
	if cfg.Mode == "custom" {
		u, err := url.Parse(cfg.CustomEndpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			tr.problem = "请输入有效的 HTTP(S) 兼容端点地址（例如 https://api.example.com/v1/chat/completions）。"
			return
		}
		if cfg.CustomModel == "" {
			tr.problem = "请填写翻译模型 ID。"
			return
		}
		if _, err := hub.ValidateConnectionProxyURL(cfg.CustomProxyURL); err != nil {
			tr.problem = "代理地址无效：" + err.Error()
			return
		}
	}
	hasKey, err := saveTranslateConfig(p.remoteDataDir(), cfg, tr.keyDraft, tr.clearKey)
	if err != nil {
		tr.problem = "保存失败：" + err.Error()
		return
	}
	tr.cfg = cfg
	tr.hasCustomKey = hasKey
	tr.keyDraft = ""
	tr.clearKey = false
	tr.notice = "翻译配置已保存。"
}

func (p *NativePage) runTranslateSelfTest() {
	p.ensureTranslateState()
	tr := &p.translate
	if tr.testing {
		return
	}
	tr.testing = true
	tr.problem, tr.notice, tr.testResult = "", "", ""
	go func() {
		started := time.Now()
		ctx, cancel := context.WithTimeout(p.ctx, 25*time.Second)
		defer cancel()
		engine, err := p.resolveTranslator(ctx)
		var enOut, zhOut string
		if err == nil {
			enOut, _, err = engine.Translate(ctx, translate.DirZHToEN, "请修复 `app_desktop.go` 的代理超时")
		}
		if err == nil {
			zhOut, _, err = engine.Translate(ctx, translate.DirENToZH, enOut)
		}
		elapsed := time.Since(started).Milliseconds()
		p.dispatch(func() {
			tr.testing = false
			if err != nil {
				tr.problem = "翻译测试失败：" + err.Error()
				return
			}
			tr.testResult = fmt.Sprintf("中→英：%s\n英→中：%s（耗时 %d ms）", enOut, zhOut, elapsed)
		})
	}()
}

func (p *NativePage) buildTranslateAddonSettings(c *ui.Context) {
	p.ensureTranslateState()
	tr := &p.translate
	t := c.Theme()

	settingsPageTitle(c, "自动翻译（中⇄英）", "")
	settingsScroll(c, "addon-translate-scroll", "Auto translation settings").Children(func() {
		ui.Column(c.Key("addon-translate-body")).FillWidth().Gap(20).Children(func() {
			settingsGroup(c, "translate-backend", "翻译引擎", "", func() {
				ui.Column(c.Key("translate-backend-card")).FillWidth().Gap(12).Children(func() {
					modeLabel := "复用已配置模型连接"
					if tr.cfg.Mode == "custom" {
						modeLabel = "独立 OpenAI 兼容端点"
					}
					ui.Row(c.Key("translate-mode-row")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
						kit.Text(c, "驱动方式", kit.TextProps{SingleLine: true}).Grow(1)
						workspaceControlSelect(c, "translate-mode-select", &modeLabel, []string{"复用已配置模型连接", "独立 OpenAI 兼容端点"}).
							Label("Translation backend mode").Width(220).OnChange(func() {
							if modeLabel == "独立 OpenAI 兼容端点" {
								tr.cfg.Mode = "custom"
							} else {
								tr.cfg.Mode = "connection"
							}
							tr.problem, tr.notice = "", ""
						})
					})

					if tr.cfg.Mode == "connection" {
						choices := p.translateConnectionChoices()
						if len(choices) == 0 {
							ui.Row(c.Key("translate-no-conn")).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
								kit.Text(c, "尚未配置可用模型连接。", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Grow(1)
								kit.Button(c, "前往模型与连接", kit.ButtonProps{
									Key:     "translate-goto-connections",
									Kind:    kit.Secondary,
									OnClick: func() { p.openWorkspaceSettingsCategory("models") },
								}).Label("Open model connections")
							})
						} else {
							labels := make([]string, len(choices))
							selectedLabel := choices[0].Label
							for i, ch := range choices {
								labels[i] = ch.Label
								if ch.ConnectionID == tr.cfg.ConnectionID && (tr.cfg.ModelID == "" || ch.ModelID == tr.cfg.ModelID) {
									selectedLabel = ch.Label
								}
							}
							ui.Row(c.Key("translate-route-row")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
								kit.Text(c, "翻译模型", kit.TextProps{SingleLine: true}).Grow(1)
								workspaceControlSelect(c, "translate-route-select", &selectedLabel, labels).
									Label("Translation model route").Width(280).OnChange(func() {
									for _, ch := range choices {
										if ch.Label == selectedLabel {
											tr.cfg.ConnectionID = ch.ConnectionID
											tr.cfg.ModelID = ch.ModelID
											break
										}
									}
									tr.problem, tr.notice = "", ""
								})
							})
						}
					} else {
						field := func(key, label, placeholder string, val *string) {
							ui.Column(c.Key("trf-"+key)).FillWidth().Gap(4).Children(func() {
								kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
								workspaceControlInput(c, "translate-"+key, val).Label(label).Placeholder(placeholder).FillWidth()
							})
						}
						field("endpoint", "Chat Completions 端点", "https://api.example.com/v1/chat/completions", &tr.cfg.CustomEndpoint)
						field("model", "模型 ID", "gpt-4o-mini / deepseek-v4.1-flash / qwen2.5", &tr.cfg.CustomModel)
						ui.Column(c.Key("trf-key")).FillWidth().Gap(4).Children(func() {
							keyLabel := "API Key（可选）"
							if tr.hasCustomKey && !tr.clearKey {
								keyLabel = "API Key（已保存，留空保持不变）"
							}
							kit.Text(c, keyLabel, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
							ui.Row(c.Key("trf-key-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
								workspaceControlInput(c, "translate-api-key", &tr.keyDraft).Password().Label("Translation endpoint API key").Placeholder("sk-...").Grow(1)
								if tr.hasCustomKey && !tr.clearKey {
									kit.Button(c, "清除密钥", kit.ButtonProps{
										Key:     "translate-clear-key",
										Kind:    kit.Ghost,
										OnClick: func() { tr.clearKey = true; tr.keyDraft = "" },
									}).Label("Clear saved translation API key")
								}
							})
						})
						field("proxy", "代理地址（可选）", "http://127.0.0.1:7890", &tr.cfg.CustomProxyURL)
					}
				})
			})

			settingsGroup(c, "translate-glossary-group", "保护术语", "", func() {
				ui.Column(c.Key("translate-glossary-col")).FillWidth().Gap(8).Children(func() {
					workspaceControlInput(c, "translate-glossary", &tr.cfg.Glossary).
						Label("Protected glossary terms").Placeholder("逗号分隔，例如 Alva, MyGo, Worktree").FillWidth()
					ui.Row(c.Key("translate-actions")).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						kit.Button(c, "测试中⇄英互译", kit.ButtonProps{
							Key:      "translate-test-btn",
							Kind:     kit.Secondary,
							Busy:     tr.testing,
							Disabled: tr.testing || !p.translateBackendConfigured(),
							OnClick:  p.runTranslateSelfTest,
						}).Label("Test bidirectional translation")
						ui.Box(c).Grow(1)
						kit.Button(c, "保存配置", kit.ButtonProps{
							Key:      "translate-save-btn",
							Kind:     kit.Primary,
							Disabled: tr.testing,
							OnClick:  p.saveTranslateSettings,
						}).Label("Save translation settings")
					})
					if tr.problem != "" {
						kit.Text(c, tr.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "translate-problem"}).Wrap()
					} else if tr.notice != "" {
						kit.Text(c, tr.notice, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSuccess, Key: "translate-notice"}).Wrap()
					}
					if tr.testResult != "" {
						ui.Column(c.Key("translate-test-box")).FillWidth().Padding(10, 12).Radius(8).Background(t.Surface).Children(func() {
							kit.Text(c, tr.testResult, kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, Key: "translate-test-result"}).Wrap().Selectable()
						})
					}
				})
			})
		})
	})
}

// Keep unused view import satisfied if only used by sibling transcript helpers.
var _ view.Message
