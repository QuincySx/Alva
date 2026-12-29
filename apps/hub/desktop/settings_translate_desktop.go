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
	"github.com/QuincySx/Alva/apps/hub/workbench"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/extension/translate"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/egoist/mygo/ui"
)

// ChannelAssistPolicy holds persistent independent opt-in switches for one
// Agent channel (e.g. gui:claude, acp:claude-acp, cli:claude). Both default OFF.
type ChannelAssistPolicy struct {
	Translate     bool `json:"translate,omitempty"`
	PromptEnhance bool `json:"prompt_enhance,omitempty"`
}

func (p ChannelAssistPolicy) Any() bool { return p.Translate || p.PromptEnhance }

type translateConfig struct {
	Mode            string `json:"mode"` // "connection" | "custom"
	ConnectionID    string `json:"connection_id,omitempty"`
	ModelID         string `json:"model_id,omitempty"`
	CustomEndpoint  string `json:"custom_endpoint,omitempty"`
	CustomModel     string `json:"custom_model,omitempty"`
	CustomProxyURL  string `json:"custom_proxy_url,omitempty"`
	Glossary        string `json:"glossary,omitempty"`
	ContextMaxTurns int    `json:"context_max_turns,omitempty"` // -1=off, 0=default(2), 2, 4
	ContextMaxChars int    `json:"context_max_chars,omitempty"` // 0=default(1200), 600, 1200, 2400
	// EnabledAgents is retained for backward-compatible reads; new writes persist Channels.
	EnabledAgents map[string]bool                `json:"enabled_agents,omitempty"`
	Channels      map[string]ChannelAssistPolicy `json:"channels,omitempty"`
}

func (c translateConfig) contextBudget() translate.ContextBudget {
	return (translate.ContextBudget{
		MaxTurns: c.ContextMaxTurns,
		MaxChars: c.ContextMaxChars,
	}).Normalized()
}

type workspaceTranslateState struct {
	loaded       bool
	cfg          translateConfig
	hasCustomKey bool
	keyDraft     string
	clearKey     bool
	testing           bool
	testResult        string
	problem           string
	notice            string
	promptFixing      bool
	promptFixEpoch    uint64
	promptUndoSession string
	promptUndoBefore  string
	promptUndoAfter   string

	// Per-terminal-tab CLI assist draft & busy state (ephemeral UI input only).
	cliDrafts  map[string]string
	cliBusy    map[string]bool
	cliProblem map[string]string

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
	if len(cfg.EnabledAgents) > 0 {
		if cfg.Channels == nil {
			cfg.Channels = map[string]ChannelAssistPolicy{}
		}
		for k, on := range cfg.EnabledAgents {
			if on {
				pol := cfg.Channels[k]
				pol.Translate = true
				cfg.Channels[k] = pol
			}
		}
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

func isACPEngineID(engineID string) bool {
	if engineID == "" || engineID == "alva" {
		return false
	}
	for _, spec := range hub.BuiltinEngineSpecs() {
		if spec.ID == engineID {
			return len(spec.Transports) == 1 && spec.Transports[0] == "acp"
		}
	}
	return strings.HasSuffix(engineID, "-acp")
}

// translateChannelKeyForTarget returns the persistent per-Agent-channel key for
// a GUI or ACP conversation target (strictly separated from CLI/TUI channels).
func translateChannelKeyForTarget(target hub.Target) string {
	id := strings.TrimSpace(target.EngineID)
	if id == "" {
		id = "alva"
	}
	if isACPEngineID(id) {
		return "acp:" + id
	}
	return "gui:" + id
}

// translateChannelKeyForCLI returns the persistent per-Agent-channel key for an
// interactive Agent CLI (PTY TUI) tab.
func translateChannelKeyForCLI(vendor string) string {
	v := strings.TrimSpace(vendor)
	if v == "" {
		return ""
	}
	return "cli:" + v
}

func translateChannelLabel(channelKey string) string {
	kind, id, ok := strings.Cut(channelKey, ":")
	if !ok || id == "" {
		return channelKey
	}
	name := hub.LocalEngineShortName(id)
	if id == "alva" {
		name = "Alva 原生"
	}
	switch kind {
	case "gui":
		return name + " (GUI)"
	case "acp":
		if strings.Contains(strings.ToUpper(name), "ACP") {
			return name
		}
		return name + " (ACP)"
	case "cli":
		return strings.TrimSuffix(name, " CLI") + " (CLI 终端)"
	default:
		return channelKey
	}
}

func (p *NativePage) translateChannelPolicy(channelKey string) ChannelAssistPolicy {
	if channelKey == "" {
		return ChannelAssistPolicy{}
	}
	p.ensureTranslateState()
	return p.translate.cfg.Channels[channelKey]
}

func (p *NativePage) setTranslateChannelPolicy(channelKey string, pol ChannelAssistPolicy) {
	if channelKey == "" {
		return
	}
	p.ensureTranslateState()
	if p.translate.cfg.Channels == nil {
		p.translate.cfg.Channels = map[string]ChannelAssistPolicy{}
	}
	if p.translate.cfg.EnabledAgents == nil {
		p.translate.cfg.EnabledAgents = map[string]bool{}
	}
	if pol.Any() {
		p.translate.cfg.Channels[channelKey] = pol
	} else {
		delete(p.translate.cfg.Channels, channelKey)
	}
	if pol.Translate {
		p.translate.cfg.EnabledAgents[channelKey] = true
	} else {
		delete(p.translate.cfg.EnabledAgents, channelKey)
	}
	_, _ = saveTranslateConfig(p.remoteDataDir(), p.translate.cfg, "", false)
}

func (p *NativePage) translateEnabledForKey(channelKey string) bool {
	return p.translateChannelPolicy(channelKey).Translate
}

func (p *NativePage) translateEnabledForTarget(target hub.Target) bool {
	return p.translateEnabledForKey(translateChannelKeyForTarget(target))
}

func (p *NativePage) setTranslateEnabledForKey(channelKey string, on bool) {
	pol := p.translateChannelPolicy(channelKey)
	pol.Translate = on
	p.setTranslateChannelPolicy(channelKey, pol)
}

func (p *NativePage) setPromptEnhanceEnabledForKey(channelKey string, on bool) {
	pol := p.translateChannelPolicy(channelKey)
	pol.PromptEnhance = on
	p.setTranslateChannelPolicy(channelKey, pol)
}

func (p *NativePage) toggleTranslateForKey(channelKey string) {
	p.setTranslateEnabledForKey(channelKey, !p.translateEnabledForKey(channelKey))
}

func (p *NativePage) toggleTranslateForTarget(target hub.Target) {
	p.toggleTranslateForKey(translateChannelKeyForTarget(target))
}

type translateChannelEntry struct {
	Key   string
	Group string // "Agent GUI" | "Agent ACP" | "Agent CLI（终端）"
	Label string
}

func (p *NativePage) knownTranslateChannels() []translateChannelEntry {
	var out []translateChannelEntry
	seen := map[string]bool{}
	add := func(group, key string) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, translateChannelEntry{Key: key, Group: group, Label: translateChannelLabel(key)})
	}
	add("Agent GUI", "gui:alva")
	for _, spec := range hub.BuiltinEngineSpecs() {
		if isACPEngineID(spec.ID) {
			add("Agent ACP", "acp:"+spec.ID)
		} else {
			if len(spec.Transports) > 0 {
				add("Agent GUI", "gui:"+spec.ID)
			}
			if spec.Interactive {
				add("Agent CLI（终端）", "cli:"+spec.ID)
			}
		}
	}
	// Include any extra persisted keys so nothing configured is ever hidden.
	for k := range p.translate.cfg.Channels {
		group := "Agent GUI"
		if strings.HasPrefix(k, "acp:") {
			group = "Agent ACP"
		} else if strings.HasPrefix(k, "cli:") {
			group = "Agent CLI（终端）"
		}
		add(group, k)
	}
	return out
}

// recentAssistContextTurns snapshots only the bounded tail of already-loaded
// transcript rows (zero full-session reads) for context-aware translation and
// prompt enhancement.
func (p *NativePage) recentAssistContextTurns() []translate.ContextTurn {
	if len(p.transcriptRows) == 0 {
		return nil
	}
	start := len(p.transcriptRows) - 8
	if start < 0 {
		start = 0
	}
	out := make([]translate.ContextTurn, 0, len(p.transcriptRows)-start)
	for _, row := range p.transcriptRows[start:] {
		if strings.TrimSpace(row.Text) == "" {
			continue
		}
		role := "user"
		if row.Role == "Alva" {
			role = "assistant"
		}
		out = append(out, translate.ContextTurn{Role: role, Text: row.Text})
	}
	return out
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

func (p *NativePage) optimizeComposerDraft() {
	p.ensureTranslateState()
	tr := &p.translate
	if tr.promptFixing || p.busy {
		return
	}
	draft := p.model.Draft
	if strings.TrimSpace(draft) == "" {
		return
	}
	sessionID := p.selected
	recent := p.recentAssistContextTurns()
	tr.promptFixing = true
	tr.promptFixEpoch++
	epoch := tr.promptFixEpoch
	p.problem = ""
	go func() {
		out, _, err := p.processChannelInput(p.ctx, ChannelAssistPolicy{PromptEnhance: true}, draft, recent)
		p.dispatch(func() {
			if tr.promptFixEpoch != epoch {
				return
			}
			tr.promptFixing = false
			if err != nil {
				p.problem = "提示词优化失败：" + err.Error()
				return
			}
			if p.selected != sessionID || p.model.Draft != draft {
				return
			}
			if strings.TrimSpace(out) == "" || out == draft {
				return
			}
			tr.promptUndoSession = sessionID
			tr.promptUndoBefore = draft
			tr.promptUndoAfter = out
			p.model.Draft = out
			p.markWorkspaceDraftEdited()
		})
	}()
}

func (p *NativePage) undoComposerPromptFix() {
	tr := &p.translate
	if tr.promptUndoBefore == "" || p.selected != tr.promptUndoSession || p.model.Draft != tr.promptUndoAfter {
		return
	}
	p.model.Draft = tr.promptUndoBefore
	tr.promptUndoBefore, tr.promptUndoAfter, tr.promptUndoSession = "", "", ""
	p.markWorkspaceDraftEdited()
}

func (p *NativePage) canUndoComposerPromptFix() bool {
	tr := &p.translate
	return tr.promptUndoBefore != "" && p.selected == tr.promptUndoSession && p.model.Draft == tr.promptUndoAfter
}

func (p *NativePage) processChannelInput(ctx context.Context, pol ChannelAssistPolicy, text string, recent []translate.ContextTurn) (string, bool, error) {
	if !pol.Any() {
		return text, false, nil
	}
	if !pol.PromptEnhance && !translate.NeedsTranslation(text, translate.DirZHToEN) {
		return text, false, nil
	}
	tr, err := p.resolveTranslator(ctx)
	if err != nil {
		return "", false, err
	}
	tctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return tr.ProcessInput(tctx, text, translate.AssistOptions{
		Translate:     pol.Translate,
		PromptEnhance: pol.PromptEnhance,
		Context:       recent,
		Budget:        p.translate.cfg.contextBudget(),
	})
}

func (p *NativePage) lookupUserEnglishTranslation(chineseText string) (string, bool) {
	p.ensureTranslateState()
	glossary := parseTranslateGlossary(p.translate.cfg.Glossary)
	if v, ok := p.translate.cache.Get(translate.CacheKey(translate.DirZHToEN, chineseText, glossary)); ok {
		return v, true
	}
	return p.translate.cache.Get(translate.CacheKey(translate.Direction(translate.ModePromptEnhance), chineseText, glossary))
}

// lookupOrRequestOutputTranslation returns the cached Chinese translation for
// an assistant reply or triggers a single deduplicated background EN->ZH job
// using the bounded context budget.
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
	recent := p.recentAssistContextTurns()
	budget := tr.cfg.contextBudget()
	go func() {
		tctx, cancel := context.WithTimeout(p.ctx, 35*time.Second)
		defer cancel()
		engine, err := p.resolveTranslator(tctx)
		var out string
		if err == nil {
			out, _, err = engine.TranslateOutputWithContext(tctx, text, recent, budget)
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

	settingsPageTitle(c, "通道辅助（翻译与提示词）", "")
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

			settingsGroup(c, "translate-context-budget", "上下文预算", "", func() {
				ui.Column(c.Key("translate-budget-col")).FillWidth().Gap(10).Children(func() {
					turnsLabel := "最近 2 轮（推荐）"
					switch tr.cfg.ContextMaxTurns {
					case -1:
						turnsLabel = "关闭（0 轮）"
					case 4:
						turnsLabel = "最近 4 轮"
					}
					ui.Row(c.Key("translate-budget-turns-row")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
						kit.Text(c, "上下文轮数上限", kit.TextProps{SingleLine: true}).Grow(1)
						workspaceControlSelect(c, "translate-budget-turns", &turnsLabel, []string{"关闭（0 轮）", "最近 2 轮（推荐）", "最近 4 轮"}).
							Label("Channel assist context turn limit").Width(180).OnChange(func() {
							switch turnsLabel {
							case "关闭（0 轮）":
								tr.cfg.ContextMaxTurns = -1
							case "最近 4 轮":
								tr.cfg.ContextMaxTurns = 4
							default:
								tr.cfg.ContextMaxTurns = 2
							}
						})
					})
					charsLabel := "1200 字符（推荐）"
					switch tr.cfg.ContextMaxChars {
					case 600:
						charsLabel = "600 字符"
					case 2400:
						charsLabel = "2400 字符"
					}
					ui.Row(c.Key("translate-budget-chars-row")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
						kit.Text(c, "上下文字符硬上限", kit.TextProps{SingleLine: true}).Grow(1)
						workspaceControlSelect(c, "translate-budget-chars", &charsLabel, []string{"600 字符", "1200 字符（推荐）", "2400 字符"}).
							Label("Channel assist context char cap").Width(180).OnChange(func() {
							switch charsLabel {
							case "600 字符":
								tr.cfg.ContextMaxChars = 600
							case "2400 字符":
								tr.cfg.ContextMaxChars = 2400
							default:
								tr.cfg.ContextMaxChars = 1200
							}
						})
					})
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

			// Per-Agent-channel persistent switches (Agent GUI / Agent ACP / Agent CLI strictly separated).
			channels := p.knownTranslateChannels()
			for _, grp := range []string{"Agent GUI", "Agent ACP", "Agent CLI（终端）"} {
				var items []translateChannelEntry
				for _, ch := range channels {
					if ch.Group == grp {
						items = append(items, ch)
					}
				}
				if len(items) == 0 {
					continue
				}
				settingsGroup(c, "translate-ch-"+grp, grp+" 独立开关", "", func() {
					ui.Column(c.Key("translate-ch-list-"+grp)).FillWidth().Gap(8).Children(func() {
						for _, item := range items {
							entry := item
							trOn := p.translateEnabledForKey(entry.Key)
							ui.Row(c.Key("tr-ch-"+entry.Key)).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
								kit.Text(c, entry.Label, kit.TextProps{SingleLine: true}).Grow(1)
								kit.Switch(c, &trOn, "Toggle translation for "+entry.Key, kit.SwitchProps{
									Key: "tr-sw-" + entry.Key,
								}).OnChange(func() {
									p.setTranslateEnabledForKey(entry.Key, trOn)
								})
							})
						}
					})
				})
			}
		})
	})
}

// buildTerminalCLITranslateBar renders an independent, persistent ZH->EN input
// bar at the bottom of an Agent CLI (PTY TUI) tab when its cli:<vendor> channel
// is explicitly enabled. Plain shell tabs (Vendor == "") never show it.
func (p *NativePage) buildTerminalCLITranslateBar(c *ui.Context, r *terminalWorkspace) {
	if r == nil || r.launchConfig.Vendor == "" || r.view == nil || r.view.ctx.Err() != nil {
		return
	}
	cliKey := translateChannelKeyForCLI(r.launchConfig.Vendor)
	pol := p.translateChannelPolicy(cliKey)
	if !pol.Any() {
		return
	}
	tr := &p.translate
	if tr.cliDrafts == nil {
		tr.cliDrafts = map[string]string{}
	}
	draft := tr.cliDrafts[r.tabKey]
	busy := tr.cliBusy[r.tabKey]
	errText := tr.cliProblem[r.tabKey]
	badge := "中→En"
	placeholder := "输入中文，自动译为英文并发送到终端…"
	if pol.Translate && pol.PromptEnhance {
		badge = "中→En+润色"
		placeholder = "输入中文，自动润色并译为英文发送到终端…"
	} else if pol.PromptEnhance {
		badge = "提示词增强"
		placeholder = "输入草稿，自动增强提示词并发送到终端…"
	}

	ui.Column(c.Key("cli-translate-"+r.tabKey)).Label("CLI translation bar "+r.tabKey).FillWidth().Gap(4).Padding(6, 0, 8, 0).Children(func() {
		ui.Row(c.Key("cli-tr-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			kit.Badge(c, badge+" · "+translateChannelLabel(cliKey), kit.BadgeProps{Tone: kit.BadgeInfo, Key: "cli-tr-badge"})
			workspaceControlInput(c, "cli-tr-input-"+r.tabKey, &draft).
				Label("CLI translation input "+r.tabKey).
				Placeholder(placeholder).
				Disabled(busy).Grow(1).MinWidth(0).OnChange(func() {
				tr.cliDrafts[r.tabKey] = draft
			})
			workspaceIconAction(c, "cli-tr-fix-"+r.tabKey, "Fix CLI prompt "+r.tabKey, "sparkles").
				Tooltip("修复语音输入错别字并优化提示词").
				Disabled(busy || strings.TrimSpace(draft) == "").
				OnClick(func() { p.optimizeCLITranslateDraft(r) })
			kit.Button(c, "译并发出", kit.ButtonProps{
				Key:      "cli-tr-send-" + r.tabKey,
				Kind:     kit.Primary,
				Busy:     busy,
				Disabled: busy || strings.TrimSpace(draft) == "",
				OnClick:  func() { p.sendTranslatedCLIInput(r) },
			}).Label("Translate and send to CLI " + r.tabKey)
			workspaceIconAction(c, "cli-tr-close-"+r.tabKey, "Close CLI translation bar "+r.tabKey, "x").
				Tooltip("关闭该 CLI 通道的持久翻译开关").OnClick(func() {
				p.setTranslateChannelPolicy(cliKey, ChannelAssistPolicy{})
			})
		})
		if errText != "" {
			kit.Text(c, errText, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "cli-tr-err-" + r.tabKey}).Wrap()
		}
	})
}

func (p *NativePage) optimizeCLITranslateDraft(r *terminalWorkspace) {
	if r == nil {
		return
	}
	tr := &p.translate
	text := strings.TrimSpace(tr.cliDrafts[r.tabKey])
	if text == "" || tr.cliBusy[r.tabKey] {
		return
	}
	if tr.cliBusy == nil {
		tr.cliBusy = map[string]bool{}
	}
	if tr.cliProblem == nil {
		tr.cliProblem = map[string]string{}
	}
	tr.cliBusy[r.tabKey] = true
	delete(tr.cliProblem, r.tabKey)
	tabKey := r.tabKey
	go func() {
		out, _, err := p.processChannelInput(p.ctx, ChannelAssistPolicy{PromptEnhance: true}, text, nil)
		p.dispatch(func() {
			delete(tr.cliBusy, tabKey)
			if err != nil {
				tr.cliProblem[tabKey] = "优化失败：" + err.Error()
				return
			}
			if strings.TrimSpace(out) != "" {
				tr.cliDrafts[tabKey] = out
			}
		})
	}()
}

func (p *NativePage) sendTranslatedCLIInput(r *terminalWorkspace) {
	if r == nil || r.view == nil {
		return
	}
	tr := &p.translate
	text := strings.TrimSpace(tr.cliDrafts[r.tabKey])
	if text == "" || tr.cliBusy[r.tabKey] {
		return
	}
	if tr.cliBusy == nil {
		tr.cliBusy = map[string]bool{}
	}
	if tr.cliProblem == nil {
		tr.cliProblem = map[string]string{}
	}
	tr.cliBusy[r.tabKey] = true
	delete(tr.cliProblem, r.tabKey)
	tabKey := r.tabKey
	pol := p.translateChannelPolicy(translateChannelKeyForCLI(r.launchConfig.Vendor))
	go func() {
		en, _, err := p.processChannelInput(p.ctx, pol, text, nil)
		p.dispatch(func() {
			delete(tr.cliBusy, tabKey)
			if err != nil {
				tr.cliProblem[tabKey] = "翻译失败：" + err.Error()
				return
			}
			v := r.view
			if v == nil || v.ctx.Err() != nil {
				tr.cliProblem[tabKey] = "终端已关闭。"
				return
			}
			if v.input == nil {
				v.enableInput(p)
			}
			if v.input == nil {
				tr.cliProblem[tabKey] = "无法获取终端写入权限。"
				return
			}
			bracketed := v.screen != nil && v.screen.BracketedPaste
			payload, pasteErr := workbench.Paste(en, bracketed)
			if pasteErr != nil {
				tr.cliProblem[tabKey] = pasteErr.Error()
				return
			}
			payload = append(payload, '\r')
			if writeErr := v.input.Write(payload); writeErr != nil {
				v.release()
				tr.cliProblem[tabKey] = writeErr.Error()
				return
			}
			tr.cliDrafts[tabKey] = ""
			delete(tr.cliProblem, tabKey)
		})
	}()
}

// Keep unused view import satisfied if only used by sibling transcript helpers.
var _ view.Message
