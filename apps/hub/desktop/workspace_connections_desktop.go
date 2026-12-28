//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/modelmenu"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type connectionHeaderDraft struct{ name, value string }

type modelConnectionsPane struct {
	entries                []hub.ModelConnection
	selected, mode, source string
	sourceQueries          [2]string
	sourceKind             int
	localSelected          bool // Explicit local source choice; the empty API list also shows local management.
	draft                  hub.ConnectionUpdate
	// autoCatalog is the catalog URL the form filled in itself (preset or
	// derived from the endpoint). While the draft still holds it, editing the
	// endpoint re-derives it; a value the user typed is never replaced.
	autoCatalog                     string
	headers                         []connectionHeaderDraft
	modelID, modelName              string
	details, advanced, deleteReview bool
	deleteID                        string
	deleteRevision                  uint64
	draftMissing                    bool
	draftStale                      bool
	creationRequest                 string
	creationAttempt                 *hub.ConnectionUpdate
	revealAPIKey                    bool
	loading, saving, readFailed     bool
	readConflict                    bool
	problem                         string
	focus                           ui.Handle
	catalogState, testState         string
	catalogProblem, testProblem     string
	catalogQuery                    string
	catalogGroup                    string
	catalogAction                   string
	catalogModels                   []hub.ConnectionModel
	catalogPage                     int
	requestID                       uint64
	requestCancel                   context.CancelFunc
	requestBusy                     bool
	// contextWindows holds each draft model's typed context-window text (M4).
	contextWindows map[string]*string
	// Ordered key-list editor (workspace_connections_keys_desktop.go).
	keyRows   []connectionKeyRow
	keySaved  int
	keyRowsID string
	keyFocus  ui.Handle
	// testResult is this form's latest catalog test (kept even when every key failed).
	testResult hub.ConnectionTest
	testHas    bool
	// Manager model list view state.
	modelFilter, modelQuery, modelGroup string
	accessOpen                          bool
	// local is the detected-local-CLI block (workspace_local_engines_desktop.go).
	local localEnginesPane
	// defaultModel is the 默认模型 selector (workspace_default_model_desktop.go).
	defaultModel workspaceDefaultModelState
	// modelDialog is the 42/43 model dialog (workspace_connections_model_dialog_desktop.go).
	modelDialog connectionModelDialog
	// OpenRouter provider routing drafts (synced into draft.ProviderOptions).
	orOpen           bool
	orZDR            bool
	orAllowFallbacks bool
	orSort           string
	orOrder          string
	orOnly           string
	orIgnore         string
	// Inline probe state for the selected saved connection in Manager.
	managerProbeID    string
	managerProbeBusy  bool
	managerProbeError string
}

func (p *NativePage) openConnections() {
	p.setPane("connections")
	p.workspaceReturn.firstConnection = false
	if p.connections.mode == "" {
		p.reloadConnections()
	}
	p.detectLocalEngines(false)
}

func (p *NativePage) openFirstConnection() {
	p.openConnections()
	if p.connections.mode == "" {
		p.startConnectionCreate()
		p.workspaceReturn.firstConnection = true
	}
}

func (p *NativePage) observeConnections() {
	if p.api().Connections() == nil {
		return
	}
	v := &p.connections
	if !v.loading && !v.saving {
		v.entries = p.api().Connections().Snapshot()
		if v.deleteReview {
			reviewed := false
			for _, entry := range v.entries {
				reviewed = reviewed || entry.ID == v.deleteID && entry.Revision == v.deleteRevision
			}
			if !reviewed {
				v.deleteReview = false
				v.problem = "连接已更改或删除，请重新审阅后再删除。"
			}
		}
		found := false
		for _, entry := range v.entries {
			found = found || entry.ID == v.selected
		}
		if !found {
			if len(v.entries) == 0 {
				v.selectConnection("")
			} else {
				v.selectConnection(v.entries[0].ID)
			}
		}
	}
	p.targets = p.api().AvailableTargets()
}

func (p *NativePage) reloadConnections() {
	v := &p.connections
	if p.api().Connections() == nil || v.loading || v.saving {
		return
	}
	v.loading = true
	go func() {
		entries, err := p.api().Connections().Read(p.ctx)
		p.dispatch(func() {
			v.loading = false
			if err != nil {
				v.readFailed = true
				return
			}
			p.acceptPresentationConnections(entries)
			v.entries, v.readFailed, v.readConflict, v.problem = entries, false, false, ""
			if v.mode == "form" && v.draft.ID != "" {
				v.draftMissing = true
				for _, entry := range entries {
					if entry.ID == v.draft.ID {
						p.editConnection(entry)
						break
					}
				}
				if v.draftMissing {
					p.resetConnectionProbe()
					v.problem = "此连接已被删除。"
				}
			}
			p.observeConnections()
			p.refreshPresentation()
		})
	}()
}

func (p *NativePage) selectedConnection() (hub.ModelConnection, bool) {
	for _, entry := range p.connections.entries {
		if entry.ID == p.connections.selected {
			return entry, true
		}
	}
	return hub.ModelConnection{}, false
}

func (p *NativePage) editingConnection() (hub.ModelConnection, bool) {
	for _, entry := range p.connections.entries {
		if entry.ID == p.connections.draft.ID {
			return entry, true
		}
	}
	return hub.ModelConnection{}, false
}

// connectionPreset is one "API 服务" source: an official endpoint that needs
// the vendor's API key. Custom and Local sources may legitimately run without
// authentication, so only presets present the key as required.
type connectionPreset struct {
	source, name, protocol, endpoint, catalog, keyHint string
	optionalKey                                        bool
}

var connectionPresets = []connectionPreset{
	{source: "OpenRouter", name: "OpenRouter", protocol: "openai_chat", endpoint: "https://openrouter.ai/api/v1", catalog: "https://openrouter.ai/api/v1/models", keyHint: "可在 openrouter.ai/keys 创建 API Key。"},
	{source: "Vercel", name: "Vercel AI Gateway", protocol: "openai_chat", endpoint: "https://ai-gateway.vercel.sh/v1", catalog: "https://ai-gateway.vercel.sh/v1/models", keyHint: "可在 vercel.com/get/token-pass 或 Vercel AI Gateway 创建 API Key。"},
	{source: "OpenCodeGo", name: "OpenCode Go", protocol: "openai_chat", endpoint: "https://opencode.ai/inference/go/openai/v1", catalog: "https://opencode.ai/inference/go/v1/models", keyHint: "可在 opencode.ai Console 获取 OpenCode Go API Key。"},
	{source: "OpenAI", name: "OpenAI", protocol: "openai_responses", endpoint: "https://api.openai.com/v1/responses", catalog: "https://api.openai.com/v1/models", keyHint: "可在 platform.openai.com 创建 API Key。"},
	{source: "Anthropic", name: "Anthropic", protocol: "anthropic", endpoint: "https://api.anthropic.com/v1/messages", catalog: "https://api.anthropic.com/v1/models", keyHint: "可在 console.anthropic.com 创建 API Key。"},
	{source: "Gemini", name: "Google Gemini", protocol: "gemini", endpoint: "https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent", catalog: "https://generativelanguage.googleapis.com/v1beta/models", keyHint: "可在 aistudio.google.com 创建 API Key。"},
	{source: "DeepSeek", name: "DeepSeek", protocol: "openai_chat", endpoint: "https://api.deepseek.com/v1/chat/completions", catalog: "https://api.deepseek.com/v1/models", keyHint: "可在 platform.deepseek.com 创建 API Key。"},
	{source: "Ollama", name: "Ollama", protocol: "openai_chat", endpoint: "http://127.0.0.1:11434/v1/chat/completions", catalog: "http://127.0.0.1:11434/v1/models", optionalKey: true},
	{source: "LMStudio", name: "LM Studio", protocol: "openai_chat", endpoint: "http://127.0.0.1:1234/v1/chat/completions", catalog: "http://127.0.0.1:1234/v1/models", optionalKey: true},
}

func connectionEndpointPlaceholder(protocol string) string {
	switch protocol {
	case "openai_responses":
		return "https://api.openai.com/v1 或 …/v1/responses"
	case "anthropic":
		return "https://api.anthropic.com/v1 或 …/v1/messages"
	case "gemini":
		return "https://generativelanguage.googleapis.com/v1beta"
	default:
		return "https://api.example.com/v1 或 …/v1/chat/completions"
	}
}

func isOpenRouterEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "openrouter.ai" || strings.HasSuffix(host, ".openrouter.ai")
}

// isMultiVendorEndpoint identifies aggregate gateways whose catalogs mix models
// from multiple upstream vendors (OpenRouter, Vercel AI Gateway, OpenCode Go).
func isMultiVendorEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "openrouter.ai" || strings.HasSuffix(host, ".openrouter.ai") ||
		host == "ai-gateway.vercel.sh" || strings.HasSuffix(host, ".vercel.sh") ||
		host == "opencode.ai" || strings.HasSuffix(host, ".opencode.ai")
}

func (v *modelConnectionsPane) seedProviderOptions(opts hub.ProviderOptions) {
	v.orZDR = false
	v.orAllowFallbacks = true
	v.orSort = ""
	v.orOrder = ""
	v.orOnly = ""
	v.orIgnore = ""
	if opts.OpenRouter == nil {
		return
	}
	or := opts.OpenRouter
	v.orZDR = or.ZeroDataRetention
	if or.AllowFallbacks != nil {
		v.orAllowFallbacks = *or.AllowFallbacks
	}
	v.orSort = or.Sort
	v.orOrder = strings.Join(or.Order, ", ")
	v.orOnly = strings.Join(or.Only, ", ")
	v.orIgnore = strings.Join(or.Ignore, ", ")
}

func (v *modelConnectionsPane) buildProviderOptions() hub.ProviderOptions {
	order := splitProviderSlugList(v.orOrder)
	only := splitProviderSlugList(v.orOnly)
	ignore := splitProviderSlugList(v.orIgnore)
	var allowFallbacks *bool
	if !v.orAllowFallbacks {
		f := false
		allowFallbacks = &f
	}
	or := &hub.OpenRouterOptions{
		ZeroDataRetention: v.orZDR,
		AllowFallbacks:    allowFallbacks,
		Sort:              strings.TrimSpace(v.orSort),
		Order:             order,
		Only:              only,
		Ignore:            ignore,
	}
	return (hub.ProviderOptions{OpenRouter: or}).Normalized()
}

func splitProviderSlugList(raw string) []string {
	raw = strings.ReplaceAll(raw, "，", ",")
	parts := strings.Split(raw, ",")
	var out []string
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (v *modelConnectionsPane) showOpenRouterOptions() bool {
	return v.source == "OpenRouter" || isOpenRouterEndpoint(v.draft.Endpoint) || v.draft.ProviderOptions.OpenRouter != nil ||
		v.orZDR || !v.orAllowFallbacks || v.orSort != "" || v.orOrder != "" || v.orOnly != "" || v.orIgnore != ""
}

func connectionPresetFor(source string) (connectionPreset, bool) {
	for _, preset := range connectionPresets {
		if preset.source == source {
			return preset, true
		}
	}
	return connectionPreset{}, false
}

// connectionPresetForEndpoint finds the preset whose official host serves
// endpoint, so a saved connection is recognised after its form is gone.
func connectionPresetForEndpoint(endpoint string) (connectionPreset, bool) {
	for _, preset := range connectionPresets {
		if connectionSameOrigin(preset.endpoint, endpoint) {
			return preset, true
		}
	}
	return connectionPreset{}, false
}

func (p *NativePage) chooseConnectionSource(source string) {
	v := &p.connections
	if v.saving || v.loading {
		return
	}
	v.revealAPIKey = false
	// Returning through the source chooser keeps the same source's draft.
	if v.source != source {
		p.resetConnectionProbe()
		// A new connection starts enabled: saving it is what makes its enabled
		// models selectable. Editing copies the saved flag instead.
		v.draft = hub.ConnectionUpdate{Auth: "api_key", Enabled: true}
		v.seedProviderOptions(hub.ProviderOptions{})
		v.headers, v.modelID, v.modelName = nil, "", ""
		v.details, v.advanced, v.orOpen = false, false, false
		v.contextWindows = nil
		v.resetKeyRows()
		v.draftMissing = false
		v.draftStale, v.creationRequest, v.creationAttempt = false, "", nil
		if preset, ok := connectionPresetFor(source); ok {
			v.draft.Name, v.draft.Protocol, v.draft.Endpoint, v.draft.CatalogURL = preset.name, preset.protocol, preset.endpoint, preset.catalog
			if preset.optionalKey {
				v.draft.Auth = "none"
			}
		} else if source == "Local" {
			v.draft.Name, v.draft.Protocol, v.draft.Auth = "本地模型服务", "openai_chat", "none"
		} else {
			v.draft.Protocol = "openai_chat"
		}
		v.autoCatalog = v.draft.CatalogURL
	}
	v.source, v.mode, v.problem = source, "form", ""
	v.focus.Focus()
}

func (p *NativePage) editConnection(entry hub.ModelConnection) {
	v := &p.connections
	v.revealAPIKey = false
	p.resetConnectionProbe()
	v.selectConnection(entry.ID)
	v.source, v.mode = "Custom", "form"
	v.draft = hub.ConnectionUpdate{ID: entry.ID, ExpectedRevision: entry.Revision, Name: entry.Name,
		Protocol: entry.Protocol, Endpoint: entry.Endpoint, CatalogURL: entry.CatalogURL, Auth: entry.Auth, Enabled: entry.Enabled,
		Models: append([]hub.ConnectionModel(nil), entry.Models...), ProviderOptions: entry.ProviderOptions.Clone()}
	v.seedProviderOptions(entry.ProviderOptions)
	v.autoCatalog = ""
	if entry.CatalogURL == "" || entry.CatalogURL == hub.DefaultCatalogURL(entry.Endpoint) {
		v.autoCatalog = entry.CatalogURL
	}
	v.headers, v.modelID, v.modelName = nil, "", ""
	v.details, v.advanced, v.orOpen, v.deleteReview, v.problem = true, false, entry.ProviderOptions.OpenRouter != nil, false, ""
	v.contextWindows = nil
	p.seedKeyRows(entry)
	v.draftMissing = false
	v.draftStale, v.creationRequest, v.creationAttempt = false, "", nil
	v.focus.Focus()
}

func (p *NativePage) cancelConnectionDraft() {
	v := &p.connections
	if v.saving {
		return
	}
	p.workspaceReturn.firstConnection = false
	p.resetConnectionProbe()
	v.mode, v.source, v.problem = "", "", ""
	v.deleteReview = false
	v.draftMissing = false
	v.draftStale, v.creationRequest, v.creationAttempt = false, "", nil
	v.revealAPIKey = false
	v.draft, v.headers = hub.ConnectionUpdate{}, nil
	v.seedProviderOptions(hub.ProviderOptions{})
	v.modelID, v.modelName = "", ""
	v.contextWindows = nil
	v.resetKeyRows()
}

func (p *NativePage) addConnectionModel() {
	v := &p.connections
	id := strings.TrimSpace(v.modelID)
	name := strings.TrimSpace(v.modelName)
	if id == "" || v.saving {
		return
	}
	for _, model := range v.draft.Models {
		if model.ID == id {
			return
		}
	}
	v.draft.Models = append(v.draft.Models, hub.ConnectionModel{ID: id, Name: name, Enabled: true})
	v.modelID, v.modelName = "", ""
}

func (p *NativePage) saveConnectionDraft() {
	v := &p.connections
	if p.api().Connections() == nil || v.connectionWriteBlocked() || v.requestBusy || v.draftMissing || v.draftStale {
		return
	}
	v.revealAPIKey = false
	update, valid := p.connectionDraftSnapshot()
	if !valid {
		return
	}
	requestID := ""
	if update.ID == "" {
		if v.creationRequest == "" {
			id, err := hub.NewID("connection-request-")
			if err != nil {
				v.problem = "无法生成连接创建请求身份，请重试。"
				return
			}
			v.creationRequest = id
		}
		requestID = v.creationRequest
		if err := (hub.ConnectionCreate{RequestID: requestID, Update: update}).Validate(); err != nil {
			v.problem = connectionOperationError(err)
			return
		}
		if v.creationAttempt == nil {
			captured := update
			v.creationAttempt = &captured
		}
	}
	v.saving, v.problem = true, ""
	go func() {
		var entry hub.ModelConnection
		var err error
		if requestID != "" {
			entry, err = p.api().Connections().Create(p.ctx, hub.ConnectionCreate{RequestID: requestID, Update: update})
		} else {
			entry, err = p.api().Connections().Save(p.ctx, update)
		}
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				v.problem = connectionOperationError(err)
				if requestID == "" {
					v.draftStale = errors.Is(err, hub.ErrConnectionConflict)
					v.draftMissing = errors.Is(err, hub.ErrNotFound)
				}
				if requestID != "" && !errors.Is(err, hub.ErrConnectionCreationConflict) {
					v.problem = "创建结果尚未确认：" + err.Error()
				}
				return
			}
			p.finishConnectionDraft(entry.ID, requestID != "")
		})
	}()
}

func (p *NativePage) recoverConnectionCreation() {
	v := &p.connections
	if p.api().Connections() == nil || v.creationRequest == "" || v.saving || v.loading || v.requestBusy {
		return
	}
	v.loading, v.revealAPIKey = true, false
	requestID := v.creationRequest
	go func() {
		receipt, err := p.api().Connections().ResolveCreation(p.ctx, requestID)
		p.dispatch(func() {
			v.loading = false
			if v.creationRequest != requestID {
				return
			}
			if err != nil {
				if errors.Is(err, hub.ErrNotFound) {
					v.creationAttempt = nil
					v.problem = "本次创建尚未保存。"
				} else {
					v.problem = "无法恢复保存结果。"
				}
				return
			}
			update, valid := p.connectionDraftSnapshot()
			unchanged := valid && v.creationAttempt != nil && reflect.DeepEqual(update, *v.creationAttempt)
			p.resetConnectionProbe()
			v.draft.ID, v.draft.ExpectedRevision = receipt.Created.ID, receipt.Created.Revision
			if receipt.Current == nil {
				v.draftMissing = true
				v.problem = "此连接已被删除。"
				return
			}
			if receipt.Current.Revision != receipt.Created.Revision {
				v.draftStale = true
				v.problem = "连接已在其他窗口更改。"
				return
			}
			if unchanged {
				p.finishConnectionDraft(receipt.Created.ID, true)
				return
			}
			v.creationRequest, v.creationAttempt = "", nil
			v.problem = ""
		})
	}()
}

func (p *NativePage) finishConnectionDraft(id string, created bool) {
	origin := p.workspaceReturn
	returnToComposer := created && origin.firstConnection && p.pane == "connections" &&
		origin.generation == p.generation && origin.selected == p.selected
	p.cancelConnectionDraft()
	if p.connections.selected == "" {
		p.connections.selectConnection(id)
	}
	p.observeConnections()
	p.refreshPresentation()
	if !returnToComposer || product.ValidateConfiguredTarget(p.workspaceComposerTarget(), p.targets) != nil {
		return
	}
	if slices.ContainsFunc(p.targets, func(target hub.Target) bool {
		account, ok := hub.ConnectionAccount(target)
		return ok && account == id
	}) {
		p.setPane("")
	}
}

// connectionNoAuth reports the explicit 无需认证 choice. Only forms that show
// the 认证方式 field (custom, local and edited connections) can make it;
// official presets always keep API Key.
func (v *modelConnectionsPane) connectionNoAuth() bool {
	if v.draft.Auth != "none" {
		return false
	}
	if v.source == "Custom" || v.source == "Local" {
		return true
	}
	if preset, ok := connectionPresetFor(v.source); ok && preset.optionalKey {
		return true
	}
	return false
}

func (p *NativePage) connectionDraftSnapshot() (hub.ConnectionUpdate, bool) {
	v := &p.connections
	update := v.draft
	update.Endpoint = strings.TrimRight(strings.TrimSpace(update.Endpoint), "/")
	update.CatalogURL = strings.TrimSpace(update.CatalogURL)
	update.Models = append([]hub.ConnectionModel(nil), update.Models...)
	update.ProviderOptions = v.buildProviderOptions()
	// With API Key chosen the key stays optional, as before: a key entered or
	// kept means api_key, an empty one saves without authentication.
	update.Auth = "none"
	if v.connectionNoAuth() {
		// 无需认证 sends and keeps no key: on an edited connection the
		// service's Auth=none rule removes its saved keys on save.
		update.APIKey, update.ClearAPIKey, update.ReplaceKeys, update.Keys = "", false, false, nil
	} else if !update.ClearAPIKey {
		if entry, ok := p.editingConnection(); update.APIKey != "" || ok && update.ID != "" && entry.HasAPIKey {
			update.Auth = "api_key"
		}
		// A key list that differs from the saved one is sent whole; an
		// untouched list sends nothing and leaves the saved keys alone.
		p.ensureKeyRows()
		if edits, changed := v.connectionKeyEdits(); changed {
			if update.ID == "" && len(edits) == 1 {
				update.APIKey = edits[0].Value
			} else {
				update.APIKey, update.ReplaceKeys, update.Keys = "", true, edits
				update.Auth = "none"
				if len(edits) > 0 {
					update.Auth = "api_key"
				}
			}
		}
	}
	if update.ReplaceHeaders {
		update.Headers = make(map[string]string, len(v.headers))
		for _, header := range v.headers {
			if header.name == "" {
				v.problem = "请填写请求头名称，或移除空行。"
				return hub.ConnectionUpdate{}, false
			}
			if _, duplicate := update.Headers[header.name]; duplicate {
				v.problem = "请求头名称重复，请保留一行。"
				return hub.ConnectionUpdate{}, false
			}
			update.Headers[header.name] = header.value
		}
	}
	return update, true
}

func connectionOperationError(err error) string {
	if errors.Is(err, hub.ErrConnectionCreationConflict) {
		return "连接的创建结果有冲突。"
	}
	if errors.Is(err, hub.ErrConnectionConflict) {
		return "连接已在其他窗口更改。"
	}
	if errors.Is(err, hub.ErrNotFound) {
		return "连接已被删除。"
	}
	return "保存失败：" + err.Error()
}

func (v *modelConnectionsPane) connectionWriteBlocked() bool {
	return v.saving || v.loading || v.readFailed || v.readConflict
}

func (v *modelConnectionsPane) connectionWriteError(action string, err error) {
	if errors.Is(err, hub.ErrConnectionConflict) || errors.Is(err, hub.ErrNotFound) {
		v.deleteReview = false
		if v.mode == "form" {
			v.problem = connectionOperationError(err)
		} else {
			v.readConflict = true
		}
		return
	}
	v.problem = action + "失败。" + err.Error()
}

func (p *NativePage) changeConnectionEnabled(entry hub.ModelConnection) {
	v := &p.connections
	if v.connectionWriteBlocked() {
		return
	}
	v.saving, v.problem = true, ""
	go func() {
		_, err := p.api().Connections().SetEnabled(p.ctx, entry.ID, entry.Revision, !entry.Enabled)
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				v.connectionWriteError("切换连接状态", err)
				return
			}
			p.observeConnections()
			p.refreshPresentation()
		})
	}()
}

func (p *NativePage) deleteConnection(entry hub.ModelConnection) {
	v := &p.connections
	if !v.deleteReview || v.connectionWriteBlocked() {
		return
	}
	if entry.ID != v.deleteID || entry.Revision != v.deleteRevision {
		v.deleteReview = false
		v.problem = "连接已更改或删除，请重新审阅后再删除。"
		return
	}
	v.saving, v.problem = true, ""
	go func() {
		err := p.api().Connections().Delete(p.ctx, entry.ID, entry.Revision)
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				v.connectionWriteError("删除连接", err)
				return
			}
			v.selectConnection("")
			v.deleteReview = false
			if v.mode == "form" {
				p.cancelConnectionDraft()
			}
			p.observeConnections()
			p.refreshPresentation()
		})
	}()
}

func (p *NativePage) guardConnectionsClose(event *mygo.CloseEvent) bool {
	if p.connections.defaultModel.saving {
		event.PreventDefault()
		p.setPane("connections")
		p.connections.defaultModel.problem = "正在保存默认模型，请等待存储完成后关闭窗口。"
		return true
	}
	if p.connections.requestBusy && !p.connections.saving {
		event.PreventDefault()
		p.cancelConnectionProbe()
		p.setPane("connections")
		p.connections.problem = "正在取消连接请求…"
		return true
	}
	if !p.connections.saving {
		return false
	}
	event.PreventDefault()
	p.setPane("connections")
	p.connections.problem = "正在保存连接，请等待存储完成后关闭窗口。"
	return true
}

func connectionButton(c *ui.Context, key, text, icon string, disabled ...bool) ui.Element {
	return workspaceControlIconButton(c, key, text, icon, "ghost", disabled...)
}

func (p *NativePage) buildConnections(c *ui.Context) {
	v := &p.connections
	if p.api().Connections() == nil {
		ui.Text(c, "模型连接服务不可用").Role(ui.RoleStatus)
		return
	}
	p.buildConnectionManagerHeader(c)
	if v.mode == "" {
		p.buildConnectionStatus(c)
	}
	p.buildConnectionManager(c)
	switch {
	case v.mode == "form":
		p.buildConnectionForm(c)
	case v.mode == "sources" || v.local.confirm != "" && p.api().LocalEngines() != nil:
		p.buildConnectionSources(c)
	default:
		p.buildConnectionModelDialog(c)
	}
}

func (p *NativePage) buildConnectionStatus(c *ui.Context) {
	v := &p.connections
	if v.readFailed || v.readConflict {
		message := "连接已更改或删除。"
		if v.readFailed {
			message = "无法读取连接。"
		}
		formReload := v.mode == "form" && v.draft.ID != ""
		ui.Row(c.Key("connection-read-status")).Label("Connection read status").FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, message).Role(ui.RoleStatus).TextColor(c.Theme().Danger).Grow(1).MinWidth(0).Wrap()
			if !formReload {
				workspaceControlButton(c, "connections-retry-read", "重新读取", "secondary", v.loading || v.saving).OnClick(p.reloadConnections)
			}
		})
	}
	if v.problem != "" {
		message := ui.Text(c, v.problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger)
		if v.mode == "form" {
			message.MaxLines(2).Focusable()
			kit.Tooltip(c, message, v.problem)
		}
	}
	if v.loading || v.saving {
		status := "正在读取…"
		if v.saving {
			status = "正在保存…"
		}
		ui.Text(c, status).Role(ui.RoleStatus).TextColor(c.Theme().TextMuted)
	}
}

func (p *NativePage) buildConnectionSources(c *ui.Context) {
	v := &p.connections
	confirming := v.local.confirm != "" && p.api().LocalEngines() != nil
	title, label, closeLabel := "添加连接", "Connection source dialog", "Cancel connection sources"
	cancel, locked := p.cancelConnectionDraft, v.saving
	var localRow product.LocalEngineRow
	if confirming {
		localRow = p.localEngineConfirmationRow()
		title, label = localEngineConfirmationTitle(localRow.Name), "Local CLI confirmation"
		closeLabel = "Close local engine confirmation"
		cancel, locked = p.cancelLocalEngineConfirmation, v.local.busy
	}
	props := kit.DialogProps{Label: label, BodyLabel: "Connection sources viewport", BodyKey: "sources"}
	if confirming {
		props.BodyKey = "local-confirmation"
		props.Footer = func() { p.buildLocalEngineConfirmationActions(c, localRow) }
	}
	if !confirming && v.sourceKind == 1 {
		props.BodyKey = "cli-sources"
	}
	props.Header = func() {
		ui.Column(c.Key("source-header")).FillWidth().Shrink(0).Gap(theme.Space3).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				ui.Text(c, title).Role(ui.RoleHeading).Level(1).FontSize(workspaceFontHeading).FontWeight(theme.FontWeightStrong).
					LineHeight(theme.LineNormal).Grow(1).MinWidth(0).Wrap()
				kit.IconButton(c, icon.Close, closeLabel, kit.IconButtonProps{Key: "connection-sources-close", Tooltip: "关闭", Disabled: locked, OnClick: cancel}).Shrink(0).MarginEnd(-theme.Space2)
			})
			if !confirming {
				if p.api().LocalEngines() != nil {
					kit.Segmented(c, &v.sourceKind, []string{"模型 API", "本机 CLI"}, kit.SegmentedProps{Key: "source-kind", Label: "Connection type"})
				}
				key, hint := "connections-source-search", "搜索服务商或接口"
				if v.sourceKind == 1 {
					key, hint = "cli-source-search", "搜索本机工具"
				}
				kit.Input(c, &v.sourceQueries[v.sourceKind], kit.InputProps{Key: key, Label: "Search connection sources", Placeholder: hint, Leading: icon.Search})
			}
		})
	}
	buildConnectionWorkflowDialog(c, props, locked, cancel, func() {
		if confirming {
			p.buildLocalEngineConfirmationContent(c, localRow)
			return
		}
		p.buildConnectionStatus(c)
		p.buildConnectionSourceChoices(c)
	})
}

func buildConnectionWorkflowDialog(c *ui.Context, props kit.DialogProps, locked bool, cancel, content func()) {
	vw, vh := c.Size()
	w := min(620, max(520, vw-48))
	h := min(680, max(472, vh-48))
	props.Width, props.Height = w, h
	props.DismissLocked, props.OnDismiss = locked, cancel
	open := true
	kit.Dialog(c.Key("connection-workflow-modal"), &open, props, content)
}

func (p *NativePage) buildConnectionSourceChoices(c *ui.Context) {
	v := &p.connections
	type source struct{ id, name, glyph, description string }
	type sourceGroup struct {
		title   string
		sources []source
	}
	groups := []sourceGroup{
		{"云端模型服务", []source{
			{"OpenRouter", "OpenRouter", "globe", "多协议聚合 · 价格与 ZDR 路由"},
			{"Vercel", "Vercel AI Gateway", "globe", "Token Pass · 聚合多家模型"},
			{"OpenCodeGo", "OpenCode Go", "globe", "多协议推理 · OpenAI / Claude"},
			{"OpenAI", "OpenAI", workspaceBrandIconName("openai", "cpu"), "官方 Responses API"},
			{"Anthropic", "Anthropic", workspaceBrandIconName("claude", "cpu"), "Claude 官方 Messages API"},
			{"Gemini", "Google Gemini", workspaceBrandIconName("gemini", "sparkles"), "Google 官方 Gemini API"},
			{"DeepSeek", "DeepSeek", "cpu", "DeepSeek 官方 API"},
		}},
		{"本机模型服务", []source{
			{"Ollama", "Ollama（本机）", "plug", "127.0.0.1:11434 · 免 Key"},
			{"LMStudio", "LM Studio（本机）", "plug", "127.0.0.1:1234 · 免 Key"},
		}},
		{"自定义端点", []source{
			{"Custom", "自定义连接", "globe", "OpenAI / Anthropic / Gemini"},
			{"Local", "本地 HTTP 服务", "plug", "自托管兼容模型服务"},
		}},
	}
	query := strings.ToLower(strings.TrimSpace(v.sourceQueries[v.sourceKind]))
	if v.sourceKind == 1 && p.api().LocalEngines() != nil {
		if !p.buildLocalAccountSources(c, query) {
			ui.Text(c, "没有匹配的服务或智能体").Role(ui.RoleStatus).Padding(8).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
		}
		return
	}
	shown := false
	for _, group := range groups {
		matches := group.sources[:0]
		for _, option := range group.sources {
			if strings.Contains(strings.ToLower(option.name+" "+option.id+" "+option.description+" "+group.title), query) {
				matches = append(matches, option)
			}
		}
		if len(matches) == 0 {
			continue
		}
		shown = true
		ui.Column(c.Key(group.title)).FillWidth().Gap(6).Children(func() {
			ui.Text(c, group.title).Role(ui.RoleHeading).Level(2).Padding(0, 4).FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.5).TextColor(c.Theme().TextMuted)
			for i := 0; i < len(matches); i += 2 {
				ui.Row(c.Key(i)).FillWidth().Gap(8).AlignItems(ui.Stretch).Children(func() {
					for j := i; j < i+2; j++ {
						if j < len(matches) {
							option := matches[j]
							ui.Column(c.Key(option.id)).Basis(0).Grow(1).MinWidth(0).Children(func() {
								connectionSourceRow(c, option.id, option.name, option.description, option.glyph, "chevron-right").
									Label("Add " + option.id + " connection").Disabled(v.loading || v.saving).OnClick(func() { p.chooseConnectionSource(option.id) })
							})
						} else {
							ui.Box(c.Key("spacer")).Basis(0).Grow(1).MinWidth(0)
						}
					}
				})
			}
		})
	}
	if !shown {
		ui.Text(c, "没有匹配的服务或智能体").Role(ui.RoleStatus).Padding(8).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(c.Theme().TextMuted)
	}
}

func connectionSourceRow(c *ui.Context, key, title, description, icon, trailing string) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key("connection-source-"+key)).FillWidth().MinWidth(0).MinHeight(46).Padding(6, 10).Gap(10).
		AlignItems(ui.Center).Justify(ui.Start).Radius(10).TextColor(t.Text).FocusRing(false)
	borderColor := t.Border.Alpha(.55)
	if b.Pressed() {
		b.Background(t.SurfacePressed)
		borderColor = t.Border
	} else if b.Hovered() || b.FocusVisible() {
		b.Background(workspacePalette(c).subtle)
		borderColor = t.Border
	}
	b.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		if b.FocusVisible() {
			paintWorkspaceInputStroke(painter, bounds, 10, t, t.Border, true, false)
			return
		}
		painter.Stroke(bounds, borderColor, 10, 1)
	})
	b.Children(func() {
		ui.Box(c).Size(32, 32).Shrink(0).Radius(8).Background(workspacePalette(c).subtle).AlignItems(ui.Center).Justify(ui.Center).
			DrawOver(func(painter *ui.Painter, r ui.Rect) { painter.Stroke(r, t.Border.Alpha(.75), 8, 1) }).Children(func() {
			ui.Icon(c, workspaceIcon(icon)).Size(workspaceIconSize, workspaceIconSize).Shrink(0).TextColor(t.TextMuted)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.4).SingleLine().MinWidth(0)
			if description != "" {
				ui.Text(c, description).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(t.TextMuted).SingleLine().TruncateMiddle().MinWidth(0)
			}
		})
		ui.Icon(c, workspaceIcon(trailing)).Size(workspaceIconSmall, workspaceIconSmall).Shrink(0).TextColor(t.TextMuted)
	})
	return b
}

func connectionTextField(c *ui.Context, key, title string, value *string, disabled bool) ui.Element {
	var input ui.Element
	ui.Column(c.Key(key + "-field")).FillWidth().Gap(8).Children(func() {
		ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5)
		input = workspaceControlInput(c, key, value).Label("Edit " + title).FillWidth().Disabled(disabled)
	})
	return input
}

var connectionProtocols = []struct{ id, label string }{
	{"openai_responses", "OpenAI Responses"}, {"openai_chat", "OpenAI Chat Completions"},
	{"anthropic", "Anthropic Messages"}, {"gemini", "Gemini"},
}

func connectionProtocolLabel(id string) string {
	for _, protocol := range connectionProtocols {
		if protocol.id == id {
			return protocol.label
		}
	}
	return id
}

func connectionProtocolShortLabel(id string) string {
	switch id {
	case "openai_responses":
		return "Responses"
	case "openai_chat":
		return "Chat"
	case "anthropic":
		return "Anthropic"
	case "gemini":
		return "Gemini"
	default:
		return id
	}
}

func (p *NativePage) backConnectionForm() {
	v := &p.connections
	if v.saving || v.loading {
		return
	}
	v.revealAPIKey = false
	if v.draft.ID != "" {
		p.cancelConnectionDraft()
	} else {
		p.resetConnectionProbe()
		v.mode = "sources"
	}
}

func (p *NativePage) buildConnectionForm(c *ui.Context) {
	v := &p.connections
	busy := v.saving || v.loading
	custom := v.source == "Custom" || v.source == "Local"
	title, subtitle, back := "添加连接", v.source, "返回选择来源"
	help := ""
	switch v.source {
	case "Custom":
		subtitle = "自定义连接"
	case "Local":
		subtitle = "本地 HTTP 服务"
	default:
		if endpoint, err := url.Parse(v.draft.Endpoint); err == nil && endpoint.Host != "" {
			subtitle += " · " + endpoint.Host
		}
	}
	if v.draft.ID != "" {
		title, back = "编辑连接", "返回模型与连接"
		subtitle = v.connectionDisplayName(v.draft.ID, v.draft.Name) + " · " + connectionProtocolLabel(v.draft.Protocol)
	}
	props := kit.DialogProps{Label: "Connection form dialog", BodyLabel: "Connection form details", BodyKey: "form-" + v.source}
	props.Header = func() {
		ui.Row(c.Key("connection-form-header")).Label("Connection form header").MarginX(-theme.Space2).Shrink(0).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			kit.IconButton(c, icon.ChevronLeft, "Back from connection form", kit.IconButtonProps{Key: "connection-form-back", Tooltip: back, Disabled: busy, OnClick: p.backConnectionForm}).Shrink(0)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
				ui.Row(c.Key("title")).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
					ui.Text(c, title).Role(ui.RoleHeading).Level(1).FontSize(workspaceFontHeading).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal).SingleLine().MinWidth(0)
					kit.Help(c, title, help)
				})
				byline := ui.Text(c, subtitle).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(c.Theme().TextMuted).SingleLine()
				kit.Tooltip(c, byline, subtitle)
			})
			if v.creationRequest != "" && v.creationAttempt != nil {
				connectionButton(c, "connection-form-recover", "恢复保存结果", "refresh-cw", busy || v.requestBusy).AlignSelf(ui.Center).Label("Recover connection creation").OnClick(p.recoverConnectionCreation)
			}
			if v.draft.ID != "" {
				connectionButton(c, "connection-form-reload", "重新载入", "refresh-cw", busy).AlignSelf(ui.Center).Label("Reload connection draft").OnClick(p.reloadConnections)
			}
			kit.IconButton(c, icon.Close, "Close connection draft", kit.IconButtonProps{Key: "connection-form-close", Tooltip: "关闭", Disabled: busy, OnClick: p.cancelConnectionDraft}).Shrink(0)
		})
	}
	props.Footer = func() { p.buildConnectionFormActions(c, busy) }
	buildConnectionWorkflowDialog(c, props, busy, p.cancelConnectionDraft, func() { p.buildConnectionFormFields(c, busy, custom) })
}

func (p *NativePage) buildConnectionFormFields(c *ui.Context, busy, custom bool) {
	v := &p.connections
	if !custom {
		glyph := "chevron-right"
		if v.details {
			glyph = "chevron-down"
		}
		connectionButton(c, "connection-details", "连接设置", glyph, busy).Label("Connection details").Expanded(v.details).OnClick(func() { v.details = !v.details })
	}
	if custom || v.details {
		if custom {
			p.buildConnectionIdentity(c, busy)
		} else {
			connectionTextField(c, "connection-name", "连接名称", &v.draft.Name, busy).Ref(&v.focus).OnChange(p.resetConnectionProbe)
		}
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "默认 API 协议").FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).
				Tooltip("此连接下模型的默认接口协议；可在单个模型的设置中按需覆盖。")
			label := connectionProtocolLabel(v.draft.Protocol)
			labels := make([]string, len(connectionProtocols))
			for i, protocol := range connectionProtocols {
				labels[i] = protocol.label
			}
			workspaceControlSelect(c, "connection-protocol", &label, labels).Label("Connection protocol").FillWidth().Disabled(busy).OnChange(func() {
				for _, protocol := range connectionProtocols {
					if protocol.label == label {
						v.draft.Protocol = protocol.id
						p.resetConnectionProbe()
					}
				}
			})
		})
		ui.Column(c.Key("connection-endpoint-field")).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "服务地址（Base URL 或完整请求地址）").FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).
				Tooltip("填 Base URL（如 https://openrouter.ai/api/v1）时按模型协议自动派生端点；也兼容直接填写完整请求地址。")
			workspaceControlInput(c, "connection-endpoint", &v.draft.Endpoint).Label("Edit 完整请求地址").FillWidth().Disabled(busy).
				Placeholder(connectionEndpointPlaceholder(v.draft.Protocol)).OnChange(func() {
				p.followConnectionCatalog()
				p.resetConnectionProbe()
			})
		})
	}
	if v.connectionNoAuth() {
		p.buildConnectionNoAuth(c)
	} else {
		p.buildConnectionKeys(c, busy, custom)
	}
	if v.showOpenRouterOptions() {
		p.buildOpenRouterOptions(c, busy)
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		glyph := "chevron-right"
		if v.advanced {
			glyph = "chevron-down"
		}
		connectionButton(c, "connection-advanced", "高级设置", glyph, busy).Label("Advanced connection headers").Expanded(v.advanced).OnClick(func() { v.advanced = !v.advanced })
	})
	if v.advanced {
		connectionTextField(c, "connection-catalog-url", "模型目录地址（可选，同源）", &v.draft.CatalogURL, busy).OnChange(func() {
			v.autoCatalog = "" // Typed by the user: never re-derived unless cleared.
			p.resetConnectionProbe()
		})
		if !v.showOpenRouterOptions() && (v.draft.Protocol == "openai_chat" || v.draft.Protocol == "openai_responses") {
			p.buildOpenRouterOptions(c, busy)
		}
		p.buildConnectionHeaders(c, busy)
	}
	p.buildConnectionTestBlock(c, busy)
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "模型（可选）").FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5)
			if len(v.draft.Models) > 0 {
				ui.Text(c, fmt.Sprintf("已选 %d", len(v.draft.Models))).TextColor(c.Theme().TextMuted).FontSize(workspaceFontCaption).LineHeight(1.5)
			}
			ui.Box(c).Grow(1)
			if !(v.catalogState == "idle" && !v.testHas) {
				fetchBusy := v.requestBusy && v.catalogState == "loading"
				p.workspaceControlAction(c, "connection-catalog-fetch", v.catalogActionLabel(), "refresh-cw", "secondary", fetchBusy, func() { p.runConnectionProbe(false) }, busy || v.requestBusy && !fetchBusy).
					Label("Fetch connection models")
			}
		})
		p.buildConnectionCatalog(c, busy)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			workspaceControlInput(c, "connection-model-id", &v.modelID).Label("Edit 模型 ID").Placeholder("输入模型 ID").Grow(1).MinWidth(0).Disabled(busy).OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 || k.Key != ui.KeyEnter {
					return false
				}
				v.modelID = k.Text()
				p.addConnectionModel()
				k.SetText(v.modelID)
				return true
			})
			workspaceControlInput(c, "connection-model-name", &v.modelName).Label("Edit 显示名称").Placeholder("显示名称（可选）").Grow(1).MinWidth(0).Disabled(busy).OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 || k.Key != ui.KeyEnter {
					return false
				}
				v.modelName = k.Text()
				p.addConnectionModel()
				k.SetText(v.modelName)
				return true
			})
			trimmedID := strings.TrimSpace(v.modelID)
			canAdd := trimmedID != ""
			for _, model := range v.draft.Models {
				if model.ID == trimmedID {
					canAdd = false
				}
			}
			workspaceControlButton(c, "connection-model-add", "添加", "secondary", busy || !canAdd).Label("Add model to connection draft").OnClick(p.addConnectionModel)
		})
		for i := range v.draft.Models {
			model := &v.draft.Models[i]
			ui.Row(c.Key(model.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				workspaceControlCheckbox(c, "enabled", &model.Enabled, model.ID).Label("Enable model " + model.ID).Disabled(busy).Grow(1).MinWidth(0)
				workspaceControlCheckbox(c, "images", &model.ImageCapable, "声明图像输入").Label("Image input declaration " + model.ID).Disabled(busy)
				p.buildConnectionContextWindow(c, model, busy)
				workspaceIconAction(c, "remove-model", "Remove model "+model.ID, "trash-2").Disabled(busy).OnClick(func() { v.draft.Models = append(v.draft.Models[:i], v.draft.Models[i+1:]...) })
			})
		}
	})
}

func (p *NativePage) buildConnectionFormActions(c *ui.Context, busy bool) {
	v := &p.connections
	ui.Column(c.Key("connection-form-actions")).FillWidth().Shrink(0).Gap(theme.Space2).Children(func() {
		p.buildConnectionStatus(c)
		if entry, ok := p.editingConnection(); ok && v.draft.ID != "" && v.deleteReview {
			ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "删除连接将移除其模型和凭据，之后无法再选择；现有会话记录保留。").TextColor(c.Theme().Danger).Grow(1).MinWidth(0).Wrap()
				workspaceControlButton(c, "connection-delete-cancel", "取消删除", "secondary", busy).Label("Cancel delete connection").OnClick(func() { v.deleteReview = false })
				workspaceControlButton(c, "connection-delete-confirm", "确认删除", "danger", busy).Label("Confirm delete connection").OnClick(func() { p.deleteConnection(entry) })
			})
		}
		kit.Divider(c, false)
		ui.Row(c.Key("action-row")).Label("Connection form footer").FillWidth().Height(theme.ControlHeight).Shrink(0).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			if entry, ok := p.editingConnection(); ok && v.draft.ID != "" {
				workspaceControlIconButton(c, "connection-form-delete", "删除连接", "trash-2", "danger", v.connectionWriteBlocked()).Label("Delete connection").
					OnClick(func() { v.deleteReview, v.deleteID, v.deleteRevision = true, entry.ID, entry.Revision })
			}
			workspaceControlCheckbox(c, "connection-enabled", &v.draft.Enabled, "启用此连接").Label("Enable connection draft").Disabled(busy)
			ui.Box(c).Grow(1)
			workspaceControlButton(c, "connection-cancel", "取消", "secondary", busy).Label("Cancel connection draft").OnClick(p.cancelConnectionDraft)
			saveLabel := "保存连接"
			if v.draft.ID != "" {
				saveLabel = "保存修改"
			}
			p.workspaceControlAction(c, "connection-save", saveLabel, "", "primary", v.saving, p.saveConnectionDraft, v.loading || v.readFailed || v.requestBusy || v.draftMissing || v.draftStale).
				Label("Save connection")
		})
	})
}

var connectionAuthChoices = []struct{ id, label string }{{"api_key", "API Key"}, {"none", "无需认证"}}

// buildConnectionIdentity is the 连接名称 | 认证方式 row of the custom, local
// and edit forms (designs 26/45). 无需认证 maps to Auth "none"; API Key keeps
// the existing rule that an empty key still saves without authentication.
func (p *NativePage) buildConnectionIdentity(c *ui.Context, busy bool) {
	v := &p.connections
	ui.Row(c.Key("connection-identity")).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("name")).Basis(0).Grow(1).MinWidth(0).Children(func() {
			connectionTextField(c, "connection-name", "连接名称", &v.draft.Name, busy).Ref(&v.focus).OnChange(p.resetConnectionProbe)
		})
		ui.Column(c.Key("auth")).Basis(0).Grow(1).MinWidth(0).Gap(8).Children(func() {
			ui.Text(c, "认证方式").FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5)
			label, labels := connectionAuthChoices[0].label, make([]string, len(connectionAuthChoices))
			for i, choice := range connectionAuthChoices {
				labels[i] = choice.label
				if v.connectionNoAuth() == (choice.id == "none") {
					label = choice.label
				}
			}
			selector := workspaceControlSelect(c, "connection-auth", &label, labels).Label("Connection auth").FillWidth().Disabled(busy).OnChange(func() {
				for _, choice := range connectionAuthChoices {
					if choice.label == label && v.draft.Auth != choice.id {
						v.draft.Auth, v.revealAPIKey = choice.id, false
						p.resetConnectionProbe()
					}
				}
			})
			kit.Tooltip(c, selector, "选择无需认证时，请求不会附带 API Key。")
		})
	})
}

// buildConnectionNoAuth replaces the key block under 无需认证 and says what
// saving does to the keys an edited connection already has.
func (p *NativePage) buildConnectionNoAuth(c *ui.Context) {
	if entry, ok := p.editingConnection(); ok && p.connections.draft.ID != "" && entry.HasAPIKey {
		ui.Text(c, fmt.Sprintf("保存后会移除此连接已保存的 %d 个密钥。", max(len(entry.KeyHints), 1))).Role(ui.RoleStatus).
			FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().Warning).Wrap()
	}
}

func (p *NativePage) buildConnectionHeaders(c *ui.Context, busy bool) {
	v := &p.connections
	if entry, ok := p.editingConnection(); ok && len(entry.HeaderNames) > 0 {
		ui.Text(c, "已保存："+strings.Join(entry.HeaderNames, ", ")).TextColor(c.Theme().TextMuted).FontSize(workspaceFontCaption)
	}
	workspaceControlCheckbox(c, "connection-replace-headers", &v.draft.ReplaceHeaders, "替换请求头").Label("Replace saved headers").Disabled(busy).OnChange(p.resetConnectionProbe)
	if !v.draft.ReplaceHeaders {
		return
	}
	for i := range v.headers {
		header := &v.headers[i]
		ui.Row(c.Key(i)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			workspaceControlInput(c, "name", &header.name).Label(fmt.Sprintf("Header name %d", i+1)).Placeholder("名称").Grow(1).MinWidth(0).Disabled(busy).OnChange(p.resetConnectionProbe)
			workspaceControlInput(c, "value", &header.value).Label(fmt.Sprintf("Header value %d", i+1)).Placeholder("值").Password().Grow(1).MinWidth(0).Disabled(busy).OnChange(p.resetConnectionProbe)
			workspaceIconAction(c, "remove", fmt.Sprintf("Remove header %d", i+1), "trash-2").Disabled(busy).OnClick(func() { v.headers = append(v.headers[:i], v.headers[i+1:]...); p.resetConnectionProbe() })
		})
	}
	connectionButton(c, "connection-header-add", "添加请求头", "plus", busy).Label("Add header").OnClick(func() { v.headers = append(v.headers, connectionHeaderDraft{}); p.resetConnectionProbe() })
}

// resetConnectionProbe invalidates evidence as soon as a source or credential draft changes.
// An old operation retains ownership until its actual service call has returned.
// followConnectionCatalog keeps a form-filled catalog URL on the endpoint's
// origin. The field sits under 高级设置, so a preset's catalog that silently
// stayed on another host after the endpoint changed could not be found.
func (p *NativePage) followConnectionCatalog() {
	v := &p.connections
	if v.draft.CatalogURL != "" && v.draft.CatalogURL != v.autoCatalog {
		return
	}
	next := hub.DefaultCatalogURL(v.draft.Endpoint)
	if next == "" && connectionSameOrigin(v.draft.CatalogURL, v.draft.Endpoint) {
		return // An unrecognised path on the same origin keeps a still-valid catalog.
	}
	v.draft.CatalogURL, v.autoCatalog = next, next
}

// connectionSameOrigin mirrors the scheme/host rule ModelConnection.Validate applies.
func connectionSameOrigin(a, b string) bool {
	x, errX := url.Parse(a)
	y, errY := url.Parse(b)
	return errX == nil && errY == nil && x.Host != "" && x.Scheme == y.Scheme && strings.EqualFold(x.Host, y.Host)
}

func (p *NativePage) resetConnectionProbe() {
	v := &p.connections
	v.requestID++
	if v.requestCancel != nil {
		v.requestCancel()
	}
	v.catalogState, v.testState, v.catalogProblem, v.testProblem = "idle", "idle", "", ""
	v.testResult, v.testHas = hub.ConnectionTest{}, false
	v.catalogModels, v.catalogQuery, v.catalogPage = nil, "", 0
}
func (p *NativePage) cancelConnectionProbe() {
	if p.connections.requestCancel != nil {
		p.connections.requestCancel()
	}
}
func (p *NativePage) runConnectionProbe(test bool) {
	v := &p.connections
	if p.api().Connections() == nil || v.requestBusy || v.saving || v.loading {
		return
	}
	draft, valid := p.connectionDraftSnapshot()
	if !valid {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	v.requestID++
	id := v.requestID
	v.requestCancel, v.requestBusy = cancel, true
	if test {
		v.testState, v.testProblem = "loading", ""
		v.catalogAction = v.catalogActionLabel()
		v.catalogState, v.catalogProblem = "loading", ""
	} else {
		v.catalogAction = v.catalogActionLabel()
		v.catalogState, v.catalogProblem = "loading", ""
	}
	go func() {
		var result product.ConnectionCatalog
		var tested product.ConnectionTest
		var err error
		if test {
			tested, err = p.api().Connections().TestConnection(ctx, draft)
		} else {
			result, err = p.api().Connections().FetchModels(ctx, draft)
		}
		cancel()
		p.dispatch(func() {
			v.requestCancel, v.requestBusy = nil, false
			if v.problem == "正在取消连接请求…" {
				v.problem = ""
			}
			if id != v.requestID || v.mode != "form" {
				return
			}
			state, message := "ready", ""
			if err != nil {
				state, message = "error", connectionProbeError(err)
				if errors.Is(err, product.ErrConnectionCatalogUnavailable) {
					state = "unavailable"
				}
				if errors.Is(err, context.Canceled) {
					state, message = "idle", "请求已取消"
				}
			}
			if test {
				v.testState, v.testProblem = state, message
				// Per-key results are kept even when every key failed.
				v.testResult, v.testHas = tested, len(tested.Keys) > 0
				if err == nil {
					v.catalogModels, v.catalogPage, v.catalogGroup = tested.Catalog, 0, ""
					v.catalogState, v.catalogProblem = "ready", ""
					if len(tested.Catalog) == 0 {
						v.catalogState = "empty"
					}
				} else {
					v.catalogState, v.catalogProblem = state, message
				}
				return
			}
			v.catalogState, v.catalogProblem = state, message
			if err == nil {
				v.catalogModels, v.catalogPage, v.catalogGroup = result.Models, 0, ""
				if len(result.Models) == 0 {
					v.catalogState = "empty"
				}
			}
		})
	}()
}

func (v *modelConnectionsPane) catalogActionLabel() string {
	switch v.catalogState {
	case "loading":
		if v.catalogAction != "" {
			return v.catalogAction
		}
	case "empty":
		return "重新获取"
	case "error":
		return "重试"
	}
	return "获取模型列表"
}
func connectionProbeError(err error) string {
	switch {
	case errors.Is(err, product.ErrConnectionCatalogUnavailable):
		return "此服务未提供可读取的模型列表。"
	case errors.Is(err, context.DeadlineExceeded):
		return "请求超时。"
	case errors.Is(err, hub.ErrConnectionConflict):
		return "连接版本已更改。"
	default:
		return err.Error()
	}
}
func (p *NativePage) buildConnectionProbe(c *ui.Context, busy bool) {
	v := &p.connections
	testing := v.requestBusy && v.testState == "loading"
	label := "检查模型列表"
	if p.connectionHasTestRecord() {
		label = "重新检查"
	}
	p.workspaceControlAction(c, "connection-test", label, "", "secondary", testing, func() { p.runConnectionProbe(true) }, busy || v.requestBusy && !testing).Label("Check connection model list").
		Tooltip("向服务商请求模型列表。配置了多个密钥时逐个检查。")
	if v.requestBusy {
		workspaceControlButton(c, "connection-request-cancel", "取消请求", "ghost").Label("Cancel connection request").OnClick(p.cancelConnectionProbe)
	}
}

func (p *NativePage) buildConnectionCatalog(c *ui.Context, busy bool) {
	v := &p.connections
	switch v.catalogState {
	case "loading":
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, workspaceIcon("loader-circle")).Size(16, 16).TextColor(c.Theme().TextMuted)
			ui.Text(c, "正在获取模型列表…").Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
		})
	case "empty":
		ui.Text(c, "服务商返回了空的模型列表").Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
	case "unavailable":
		ui.Text(c, v.catalogProblem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
	case "error":
		kit.Text(c, "未能获取模型列表："+v.catalogProblem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "catalog-error"}).Role(ui.RoleStatus)
	case "ready":
		workspaceControlInput(c, "connection-catalog-search", &v.catalogQuery).Label("Search fetched models").Placeholder("搜索模型…").FillWidth().OnChange(func() { v.catalogPage = 0 })
		catalogInputs := make([]modelmenu.Input, 0, len(v.catalogModels))
		for _, model := range v.catalogModels {
			catalogInputs = append(catalogInputs, modelmenu.Input{ID: model.ID, Name: model.Name})
		}
		catalogGroups := modelmenu.Classify(catalogInputs, isMultiVendorEndpoint(v.draft.Endpoint))
		if v.catalogGroup != "" && catalogGroups.Active() {
			found := false
			for _, b := range catalogGroups.Buckets {
				if b.Label == v.catalogGroup {
					found = true
					break
				}
			}
			if !found {
				v.catalogGroup = ""
			}
		} else if !catalogGroups.Active() {
			v.catalogGroup = ""
		}
		buildModelGroupFilterBar(c, "catalog-group-filter", "Catalog model group", v.catalogGroup, catalogGroups, func(next string) {
			v.catalogGroup = next
			v.catalogPage = 0
		})
		matches := make([]hub.ConnectionModel, 0, len(v.catalogModels))
		for _, model := range v.catalogModels {
			if v.catalogGroup != "" && catalogGroups.Active() && catalogGroups.LabelFor(model.ID, model.Name) != v.catalogGroup {
				continue
			}
			if strings.Contains(strings.ToLower(model.ID+" "+model.Name), strings.ToLower(v.catalogQuery)) {
				matches = append(matches, model)
			}
		}
		pages := max(1, (len(matches)+7)/8)
		v.catalogPage = min(v.catalogPage, pages-1)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("目录 %d 个 · 筛选 %d 个 · 已加入 %d 个", len(v.catalogModels), len(matches), len(v.draft.Models))).Grow(1).FontSize(workspaceFontCaption)
			workspaceControlButton(c, "connection-catalog-previous", "上一页", "ghost", v.catalogPage == 0).Label("Previous model catalog page").OnClick(func() { v.catalogPage-- })
			ui.Text(c, fmt.Sprintf("%d / %d", v.catalogPage+1, pages)).FontSize(workspaceFontCaption)
			workspaceControlButton(c, "connection-catalog-next", "下一页", "ghost", v.catalogPage+1 >= pages).Label("Next model catalog page").OnClick(func() { v.catalogPage++ })
		})
		for _, model := range matches[v.catalogPage*8 : min(len(matches), (v.catalogPage+1)*8)] {
			included := false
			for _, selected := range v.draft.Models {
				included = included || selected.ID == model.ID
			}
			t := c.Theme()
			row := ui.Row(c.Key("candidate-"+model.ID)).FillWidth().Padding(6, 8).Gap(8).Radius(8).AlignItems(ui.Center)
			if row.Hovered() {
				row.Background(workspacePalette(c).subtle)
			}
			row.Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					display := model.ID
					if model.Name != "" {
						display = model.Name
					}
					ui.Text(c, display).FontSize(workspaceFontBody).FontWeight(500).LineHeight(1.4).SingleLine().TruncateMiddle().MinWidth(0)
					var meta []string
					if model.Name != "" && model.Name != model.ID {
						meta = append(meta, model.ID)
					}
					if model.CatalogContextWindow > 0 {
						meta = append(meta, formatTokens(uint64(model.CatalogContextWindow)))
					}
					if model.ImageCapable {
						meta = append(meta, "视觉")
					}
					if price := formatModelPriceCompact(model.PromptPricePer1M, model.CompletionPricePer1M); price != "" {
						meta = append(meta, price)
					}
					if len(meta) > 0 {
						ui.Text(c, strings.Join(meta, " · ")).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(t.TextMuted).SingleLine().TruncateMiddle().MinWidth(0)
					}
				})
				label := "加入"
				if included {
					label = "已加入"
				}
				workspaceControlButton(c, "add", label, "secondary", busy || included || len(v.draft.Models) >= 128).Label("Add catalog model " + model.ID).OnClick(func() {
					// Fetching never selects or enables a candidate. Explicitly adding
					// one starts it enabled, like a new connection (G1-03); models
					// already in the draft, saved or manual, keep their values.
					for _, selected := range v.draft.Models {
						if selected.ID == model.ID {
							return
						}
					}
					model.Enabled = true
					v.draft.Models = append(v.draft.Models, model)
				})
			})
		}
		if len(matches) == 0 {
			ui.Text(c, "没有匹配的目录模型").TextColor(c.Theme().TextMuted)
		}
	default:
		if v.catalogProblem != "" {
			ui.Text(c, v.catalogProblem).Role(ui.RoleStatus)
		}
	}
}

// buildConnectionContextWindow shows a catalog-stated window, which takes
// precedence, or a small input for the operator's own declaration. Empty
// means undeclared; invalid text is kept and rejected by validation on save.
func (p *NativePage) buildConnectionContextWindow(c *ui.Context, model *hub.ConnectionModel, busy bool) {
	if model.CatalogContextWindow > 0 {
		ui.Text(c, "上下文 "+formatTokens(uint64(model.CatalogContextWindow))+" · 目录").FontSize(workspaceFontCaption).LineHeight(1.5).
			TextColor(c.Theme().TextMuted).SingleLine().Shrink(0).Tooltip("模型目录明确声明的上下文窗口（优先于手填）。")
		return
	}
	v := &p.connections
	if v.contextWindows == nil {
		v.contextWindows = map[string]*string{}
	}
	value, typed := v.contextWindows[model.ID]
	if !typed {
		text := ""
		if model.ContextWindow != 0 {
			text = strconv.Itoa(model.ContextWindow)
		}
		value = &text
		v.contextWindows[model.ID] = value
	}
	id := model.ID
	workspaceControlInput(c, "context-window", value).Label("Context window tokens " + id).Placeholder("上下文窗口").Width(112).Shrink(0).Disabled(busy).
		Tooltip("模型的上下文窗口（tokens），留空表示未声明。用于上下文用量表和压缩预算。").OnChange(func() {
		for i := range v.draft.Models {
			if v.draft.Models[i].ID == id {
				v.draft.Models[i].ContextWindow = parseContextWindow(*value)
			}
		}
	})
}

// parseContextWindow maps typed text to a declaration: empty is undeclared,
// a positive integer is taken as is, anything else is -1 so saving fails
// with the validation message instead of silently dropping the entry.
func parseContextWindow(text string) int {
	text = strings.TrimSpace(strings.ReplaceAll(text, ",", ""))
	if text == "" {
		return 0
	}
	value, err := strconv.Atoi(text)
	if err != nil || value <= 0 {
		return -1
	}
	return value
}
