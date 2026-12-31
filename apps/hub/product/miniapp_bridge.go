package product

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
)

const (
	// MiniappScheme is the custom URL scheme served to L2 managed main-stage miniapps.
	MiniappScheme = "alva-app"

	// MiniappBridgeTokenHeader carries the per-session random bridge token for /_alva/* RPC calls.
	MiniappBridgeTokenHeader = "X-Alva-Bridge-Token"

	// MiniappCSP is the strict L2 Content-Security-Policy applied to managed miniapp documents and assets.
	MiniappCSP = "default-src 'self' alva-app:; " +
		"img-src 'self' alva-app: data: blob:; " +
		"media-src 'self' alva-app: blob:; " +
		"style-src 'self' 'unsafe-inline' alva-app:; " +
		"script-src 'self' 'unsafe-inline' alva-app:; " +
		"connect-src 'self' alva-app:; " +
		"object-src 'none'; " +
		"frame-ancestors 'none'"

	// MiniappMediaCSP is the scriptless Content-Security-Policy applied to /media/* responses
	// so untrusted workspace media (including SVGs or extensionless files) can never execute
	// script inside the privileged alva-app://<plugin-id> origin.
	MiniappMediaCSP = "default-src 'none'; img-src 'self' data:; media-src 'self' blob:; style-src 'unsafe-inline'; script-src 'none'; object-src 'none'"

	MiniappMaxStateWriteBytes        int64 = 4 << 20   // 4 MiB
	MiniappMaxStateReadBytes         int64 = 4 << 20   // 4 MiB
	MiniappMaxRPCBodyBytes           int64 = 256 << 10 // 256 KiB
	MiniappMaxToolOutputBytes        int64 = 512 << 10 // 512 KiB
	MiniappMaxDraftTextBytes               = 32 << 10  // 32 KiB
	MiniappMaxContextRefBytes              = 4 << 10   // 4 KiB
	MiniappMaxToastBytes                   = 512
	MiniappMaxLivePillLabelRunes           = 80
	MiniappMaxStateListEntries             = 2000
	MiniappDefaultMaxToolConcurrency       = 4
)

var (
	errMiniappSymlink   = errors.New("symlink forbidden")
	errMiniappNotReg    = errors.New("regular file required")
	errMiniappNotDir    = errors.New("directory required")
	errMiniappOutOfScope = errors.New("path outside declared scope")
)

var allowedMiniappCatalogKinds = map[string]bool{
	"models":     true,
	"agents":     true,
	"workspaces": true,
	"connectors": true,
	"plugins":    true,
	"machines":   true,
}

var allowedMiniappLivePillTones = map[string]bool{
	"":        true,
	"neutral": true,
	"accent":  true,
	"success": true,
	"warning": true,
	"danger":  true,
}

// MiniappCatalogItem is a sanitized, secret-free summary returned by /_alva/host/catalog.
type MiniappCatalogItem struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Status       string   `json:"status,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// MiniappDraftRequest is passed to the host callback on /_alva/chat/stageDraft.
type MiniappDraftRequest struct {
	PluginID   string `json:"plugin_id"`
	Text       string `json:"text"`
	ContextRef string `json:"context_ref,omitempty"`
}

// MiniappLivePillSpec is passed to the host callback on /_alva/ui/setLivePill.
// Screen coordinates and arbitrary positioning are intentionally excluded.
type MiniappLivePillSpec struct {
	Active   bool   `json:"active"`
	Label    string `json:"label,omitempty"`
	Progress int    `json:"progress,omitempty"`
	Tone     string `json:"tone,omitempty"`
}

// MiniappHostCallbacks injects host-owned capabilities into a MiniappSession.
type MiniappHostCallbacks struct {
	Catalog     func(ctx context.Context, kind string) ([]MiniappCatalogItem, error)
	InvokeTool  func(ctx context.Context, name string, args json.RawMessage) (any, error)
	StageDraft  func(ctx context.Context, req MiniappDraftRequest) error
	ShowToast   func(ctx context.Context, message string) error
	SetLivePill func(ctx context.Context, spec MiniappLivePillSpec) error
}

// MiniappSessionConfig configures one mounted L2 MiniappSession.
type MiniappSessionConfig struct {
	Plugin             hub.InstalledPlugin
	WorkspaceDir       string
	Theme              string // "light" | "dark"
	Callbacks          MiniappHostCallbacks
	MaxToolConcurrency int
	OnClose            func()
}

// MiniappSession serves alva-app://<plugin-id>/... requests for one installed,
// enabled L2 managed main-stage miniapp.
type MiniappSession struct {
	plugin       hub.InstalledPlugin
	workspaceDir string
	bridgeToken  string
	stateDirs    []string
	mediaDirs    []string
	allowedTools map[string]bool
	allowedMCP   map[string]bool
	callbacks    MiniappHostCallbacks
	onClose      func()

	sessionCtx    context.Context
	sessionCancel context.CancelFunc
	toolSem       chan struct{}

	themeMu sync.RWMutex
	theme   string
	closed  atomic.Bool
}

// NewMiniappSession validates cfg and constructs a mounted L2 miniapp session.
func NewMiniappSession(cfg MiniappSessionConfig) (*MiniappSession, error) {
	if err := cfg.Plugin.Validate(); err != nil {
		return nil, err
	}
	if !cfg.Plugin.Enabled {
		return nil, hub.ErrPluginNotEnabled
	}
	if cfg.Plugin.Manifest.Miniapp == nil {
		return nil, fmt.Errorf("%w: plugin %q does not declare a miniapp", hub.ErrInvalidPluginManifest, cfg.Plugin.ID)
	}
	if strings.TrimSpace(cfg.WorkspaceDir) == "" {
		return nil, errors.New("miniapp workspace directory required")
	}
	absWS, err := filepath.Abs(cfg.WorkspaceDir)
	if err != nil {
		return nil, err
	}
	wsInfo, err := os.Stat(absWS)
	if err != nil {
		return nil, err
	}
	if !wsInfo.IsDir() {
		return nil, errors.New("miniapp workspace path must be a directory")
	}
	pkgInfo, err := os.Stat(cfg.Plugin.PackageDir)
	if err != nil {
		return nil, err
	}
	if !pkgInfo.IsDir() {
		return nil, errors.New("miniapp package_dir must be a directory")
	}

	token, err := randomHexToken(32)
	if err != nil {
		return nil, err
	}
	stateDirs := cfg.Plugin.Manifest.EffectiveMiniappStateDirs()
	if len(stateDirs) == 0 {
		return nil, fmt.Errorf("%w: miniapp has no valid state_dirs", hub.ErrInvalidPluginManifest)
	}
	mediaSeen := make(map[string]bool, len(stateDirs))
	mediaDirs := make([]string, 0, len(stateDirs)+len(cfg.Plugin.Manifest.EffectiveMiniappMediaDirs()))
	for _, d := range stateDirs {
		if !mediaSeen[d] {
			mediaSeen[d] = true
			mediaDirs = append(mediaDirs, d)
		}
	}
	for _, d := range cfg.Plugin.Manifest.EffectiveMiniappMediaDirs() {
		if !mediaSeen[d] {
			mediaSeen[d] = true
			mediaDirs = append(mediaDirs, d)
		}
	}

	allowedTools := make(map[string]bool)
	allowedMCP := make(map[string]bool)
	if cfg.Plugin.Manifest.Requires != nil {
		for _, t := range cfg.Plugin.Manifest.Requires.Tools {
			allowedTools[t] = true
		}
		for _, id := range cfg.Plugin.Manifest.Requires.MCP {
			if validMCPToolSegment(id) && !strings.EqualFold(id, "mcp") && !strings.Contains(id, "__") {
				allowedMCP[id] = true
			}
		}
	}

	maxConc := cfg.MaxToolConcurrency
	if maxConc <= 0 {
		maxConc = MiniappDefaultMaxToolConcurrency
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &MiniappSession{
		plugin:        cfg.Plugin,
		workspaceDir:  absWS,
		bridgeToken:   token,
		stateDirs:     stateDirs,
		mediaDirs:     mediaDirs,
		allowedTools:  allowedTools,
		allowedMCP:    allowedMCP,
		callbacks:     cfg.Callbacks,
		onClose:       cfg.OnClose,
		sessionCtx:    ctx,
		sessionCancel: cancel,
		toolSem:       make(chan struct{}, maxConc),
		theme:         normalizeMiniappTheme(cfg.Theme),
	}, nil
}

// PluginID returns the installed plugin identifier bound to this session.
func (s *MiniappSession) PluginID() string { return s.plugin.ID }

// BridgeToken returns the per-session random secret required in X-Alva-Bridge-Token.
func (s *MiniappSession) BridgeToken() string { return s.bridgeToken }

// EntryURL returns the alva-app:// entry URL for the miniapp's declared entry document.
func (s *MiniappSession) EntryURL() string {
	return MiniappScheme + "://" + s.plugin.ID + "/app/" + s.plugin.Manifest.Miniapp.Entry
}

// Theme returns the session's current light/dark theme name.
func (s *MiniappSession) Theme() string {
	s.themeMu.RLock()
	defer s.themeMu.RUnlock()
	return s.theme
}

// SetTheme updates the session's current light/dark theme name.
func (s *MiniappSession) SetTheme(theme string) {
	s.themeMu.Lock()
	s.theme = normalizeMiniappTheme(theme)
	s.themeMu.Unlock()
}

// PreloadScript returns the L2 preload script bound to this session's token, plugin ID, and theme.
func (s *MiniappSession) PreloadScript() string {
	return MiniappPreloadScript(s.bridgeToken, s.plugin.ID, s.Theme())
}

// Close closes the session, cancels any in-flight tool invocations, and runs OnClose.
func (s *MiniappSession) Close() {
	if s == nil {
		return
	}
	if s.closed.CompareAndSwap(false, true) {
		s.sessionCancel()
		if s.onClose != nil {
			s.onClose()
		}
	}
}

// MiniappHost manages mounted MiniappSessions so desktop protocol handlers
// (e.g. mygo.Protocol.HandleFunc("alva-app", ...)) can delegate directly after
// verifying the caller page.
type MiniappHost struct {
	mu       sync.RWMutex
	byPlugin map[string]*MiniappSession
	byCaller map[any]*MiniappSession
}

// NewMiniappHost constructs an empty MiniappHost registry.
func NewMiniappHost() *MiniappHost {
	return &MiniappHost{
		byPlugin: make(map[string]*MiniappSession),
		byCaller: make(map[any]*MiniappSession),
	}
}

// Mount creates and registers a MiniappSession for cfg.Plugin.ID, closing any
// prior session mounted under the same plugin ID.
func (h *MiniappHost) Mount(cfg MiniappSessionConfig) (*MiniappSession, error) {
	sess, err := NewMiniappSession(cfg)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	prev := h.byPlugin[sess.plugin.ID]
	h.byPlugin[sess.plugin.ID] = sess
	for caller, existing := range h.byCaller {
		if existing == prev {
			delete(h.byCaller, caller)
		}
	}
	h.mu.Unlock()
	if prev != nil {
		prev.Close()
	}
	return sess, nil
}

// Session returns the active session mounted for pluginID, if any.
func (h *MiniappHost) Session(pluginID string) (*MiniappSession, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	sess, ok := h.byPlugin[strings.ToLower(pluginID)]
	return sess, ok
}

// BindCaller binds an opaque WebView page handle (such as *mygo.Page) to session.
func (h *MiniappHost) BindCaller(caller any, session *MiniappSession) {
	if caller == nil || session == nil {
		return
	}
	h.mu.Lock()
	h.byCaller[caller] = session
	h.mu.Unlock()
}

// UnbindCaller removes any caller binding for caller.
func (h *MiniappHost) UnbindCaller(caller any) {
	if caller == nil {
		return
	}
	h.mu.Lock()
	delete(h.byCaller, caller)
	h.mu.Unlock()
}

// Unmount closes and removes the active session for pluginID.
func (h *MiniappHost) Unmount(pluginID string) {
	id := strings.ToLower(pluginID)
	h.mu.Lock()
	prev := h.byPlugin[id]
	delete(h.byPlugin, id)
	for caller, sess := range h.byCaller {
		if sess == prev {
			delete(h.byCaller, caller)
		}
	}
	h.mu.Unlock()
	if prev != nil {
		prev.Close()
	}
}

// Close unmounts and closes all active sessions.
func (h *MiniappHost) Close() {
	h.mu.Lock()
	sessions := make([]*MiniappSession, 0, len(h.byPlugin))
	for id, sess := range h.byPlugin {
		sessions = append(sessions, sess)
		delete(h.byPlugin, id)
	}
	clear(h.byCaller)
	h.mu.Unlock()
	for _, sess := range sessions {
		sess.Close()
	}
}

// ServeCallerHTTP serves a request on behalf of an explicit bound caller (e.g.
// mygo.CallerPage(r.Context())), refusing unbound callers or cross-plugin hosts.
func (h *MiniappHost) ServeCallerHTTP(caller any, w http.ResponseWriter, r *http.Request) {
	if caller == nil {
		writePlainError(w, http.StatusNotFound, "not found")
		return
	}
	h.mu.RLock()
	sess := h.byCaller[caller]
	h.mu.RUnlock()
	if sess == nil || !strings.EqualFold(r.URL.Host, sess.plugin.ID) {
		writePlainError(w, http.StatusNotFound, "not found")
		return
	}
	sess.ServeHTTP(w, r)
}

// ServeHTTP routes alva-app://<plugin-id>/... requests to the mounted session for r.URL.Host.
func (h *MiniappHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := strings.ToLower(r.URL.Host)
	if host == "" {
		writePlainError(w, http.StatusNotFound, "not found")
		return
	}
	h.mu.RLock()
	sess := h.byPlugin[host]
	h.mu.RUnlock()
	if sess == nil {
		writePlainError(w, http.StatusNotFound, "not found")
		return
	}
	sess.ServeHTTP(w, r)
}

// ServeHTTP handles one alva-app://<plugin-id>/... HTTP request for this session.
func (s *MiniappSession) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setCommonMiniappHeaders(w.Header())
	if s.closed.Load() {
		writePlainError(w, http.StatusServiceUnavailable, "miniapp session closed")
		return
	}
	if r.URL.Host != "" && !strings.EqualFold(r.URL.Host, s.plugin.ID) {
		writePlainError(w, http.StatusNotFound, "not found")
		return
	}
	if rawPathHasSmuggledSeparators(r.URL.RawPath) {
		writePlainError(w, http.StatusForbidden, "invalid path")
		return
	}

	reqPath := r.URL.Path
	switch {
	case reqPath == "/alva-tokens.css":
		s.serveTokensCSS(w, r)
	case strings.HasPrefix(reqPath, "/app/"):
		s.serveAppAsset(w, r, strings.TrimPrefix(reqPath, "/app/"))
	case strings.HasPrefix(reqPath, "/media/"):
		s.serveMedia(w, r, strings.TrimPrefix(reqPath, "/media/"))
	case strings.HasPrefix(reqPath, "/_alva/"):
		s.serveBridgeRPC(w, r, strings.TrimPrefix(reqPath, "/_alva/"))
	default:
		writePlainError(w, http.StatusNotFound, "not found")
	}
}

func (s *MiniappSession) serveAppAsset(w http.ResponseWriter, r *http.Request, rel string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writePlainError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !hub.ValidPluginRelPath(rel) {
		writePlainError(w, http.StatusForbidden, "invalid asset path")
		return
	}
	if _, declared := s.plugin.Manifest.Files[rel]; !declared {
		writePlainError(w, http.StatusNotFound, "asset not declared in manifest")
		return
	}

	pkgRoot, err := os.OpenRoot(s.plugin.PackageDir)
	if err != nil {
		writePlainError(w, http.StatusInternalServerError, "package unavailable")
		return
	}
	defer pkgRoot.Close()

	st, err := lstatRegularNoSymlink(pkgRoot, rel)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			writePlainError(w, http.StatusNotFound, "asset not found")
		case errors.Is(err, errMiniappSymlink), errors.Is(err, errMiniappNotReg):
			writePlainError(w, http.StatusForbidden, "forbidden asset")
		default:
			writePlainError(w, http.StatusForbidden, "forbidden asset")
		}
		return
	}

	f, err := pkgRoot.Open(rel)
	if err != nil {
		writePlainError(w, http.StatusNotFound, "asset not found")
		return
	}
	defer f.Close()

	h := w.Header()
	h.Set("Content-Security-Policy", MiniappCSP)
	h.Set("Content-Type", contentTypeForAsset(rel))
	http.ServeContent(w, r, path.Base(rel), st.ModTime(), f)
}

func (s *MiniappSession) serveTokensCSS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writePlainError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/css; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, miniappTokensCSS)
}

func (s *MiniappSession) serveMedia(w http.ResponseWriter, r *http.Request, rel string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writePlainError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	dir, subRel, err := matchAllowedFilePath(rel, s.mediaDirs)
	if err != nil {
		writePlainError(w, http.StatusForbidden, "media path outside declared scope")
		return
	}

	wsRoot, err := os.OpenRoot(s.workspaceDir)
	if err != nil {
		writePlainError(w, http.StatusInternalServerError, "workspace unavailable")
		return
	}
	defer wsRoot.Close()

	if _, err := lstatDirNoSymlink(wsRoot, dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writePlainError(w, http.StatusNotFound, "media not found")
			return
		}
		writePlainError(w, http.StatusForbidden, "media directory forbidden")
		return
	}
	dirRoot, err := wsRoot.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writePlainError(w, http.StatusNotFound, "media not found")
			return
		}
		writePlainError(w, http.StatusForbidden, "media directory forbidden")
		return
	}
	defer dirRoot.Close()

	st, err := lstatRegularNoSymlink(dirRoot, subRel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writePlainError(w, http.StatusNotFound, "media not found")
			return
		}
		writePlainError(w, http.StatusForbidden, "media path forbidden")
		return
	}

	f, err := dirRoot.Open(subRel)
	if err != nil {
		writePlainError(w, http.StatusNotFound, "media not found")
		return
	}
	defer f.Close()

	h := w.Header()
	h.Set("Content-Security-Policy", MiniappMediaCSP)
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Type", mediaContentType(subRel))
	http.ServeContent(w, r, path.Base(subRel), st.ModTime(), f)
}

func (s *MiniappSession) serveBridgeRPC(w http.ResponseWriter, r *http.Request, endpoint string) {
	if r.Method != http.MethodPost {
		writeBridgeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tok := r.Header.Get(MiniappBridgeTokenHeader)
	if len(tok) == 0 || subtle.ConstantTimeCompare([]byte(tok), []byte(s.bridgeToken)) != 1 {
		writeBridgeError(w, http.StatusForbidden, "invalid bridge token")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeBridgeError(w, http.StatusUnsupportedMediaType, "application/json content-type required")
		return
	}

	bodyLimit := MiniappMaxRPCBodyBytes
	if endpoint == "state/write" {
		bodyLimit = MiniappMaxStateWriteBytes
	}
	body, err := readBoundedBody(r.Body, bodyLimit)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			writeBridgeError(w, http.StatusRequestEntityTooLarge, "request body exceeds limit")
			return
		}
		writeBridgeError(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	switch endpoint {
	case "state/read":
		s.handleStateRead(w, body)
	case "state/write":
		s.handleStateWrite(w, body)
	case "state/list":
		s.handleStateList(w, body)
	case "host/catalog":
		s.handleHostCatalog(w, r, body)
	case "tool/invoke":
		s.handleToolInvoke(w, r, body)
	case "chat/stageDraft":
		s.handleChatStageDraft(w, r, body)
	case "ui/toast":
		s.handleUIToast(w, r, body)
	case "ui/setLivePill":
		s.handleUISetLivePill(w, r, body)
	default:
		writeBridgeError(w, http.StatusNotFound, "unknown bridge endpoint")
	}
}

func (s *MiniappSession) handleStateRead(w http.ResponseWriter, body []byte) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	dir, subRel, err := matchAllowedFilePath(req.Path, s.stateDirs)
	if err != nil {
		writeBridgeError(w, http.StatusForbidden, "state path outside declared state_dirs")
		return
	}

	wsRoot, err := os.OpenRoot(s.workspaceDir)
	if err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "workspace unavailable")
		return
	}
	defer wsRoot.Close()

	if _, err := lstatDirNoSymlink(wsRoot, dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeBridgeError(w, http.StatusNotFound, "state file not found")
			return
		}
		writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
		return
	}
	dirRoot, err := wsRoot.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeBridgeError(w, http.StatusNotFound, "state file not found")
			return
		}
		writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
		return
	}
	defer dirRoot.Close()

	st, err := lstatRegularNoSymlink(dirRoot, subRel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeBridgeError(w, http.StatusNotFound, "state file not found")
			return
		}
		writeBridgeError(w, http.StatusForbidden, "state path forbidden")
		return
	}
	if st.Size() > MiniappMaxStateReadBytes {
		writeBridgeError(w, http.StatusRequestEntityTooLarge, "state file exceeds 4 MiB read limit")
		return
	}
	f, err := dirRoot.Open(subRel)
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, "state file not found")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MiniappMaxStateReadBytes+1))
	if err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "failed to read state file")
		return
	}
	if int64(len(data)) > MiniappMaxStateReadBytes {
		writeBridgeError(w, http.StatusRequestEntityTooLarge, "state file exceeds 4 MiB read limit")
		return
	}

	writeBridgeJSON(w, http.StatusOK, map[string]any{
		"path":     req.Path,
		"content":  string(data),
		"size":     len(data),
		"mod_time": st.ModTime().UTC().Format(time.RFC3339Nano),
	})
}

func (s *MiniappSession) handleStateWrite(w http.ResponseWriter, body []byte) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if int64(len(req.Content)) > MiniappMaxStateWriteBytes {
		writeBridgeError(w, http.StatusRequestEntityTooLarge, "state content exceeds 4 MiB limit")
		return
	}
	dir, subRel, err := matchAllowedFilePath(req.Path, s.stateDirs)
	if err != nil {
		writeBridgeError(w, http.StatusForbidden, "state path outside declared state_dirs")
		return
	}

	wsRoot, err := os.OpenRoot(s.workspaceDir)
	if err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "workspace unavailable")
		return
	}
	defer wsRoot.Close()

	if err := ensureDirNoSymlinkInRoot(wsRoot, dir); err != nil {
		writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
		return
	}
	dirRoot, err := wsRoot.OpenRoot(dir)
	if err != nil {
		writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
		return
	}
	defer dirRoot.Close()

	parentRel := path.Dir(subRel)
	if parentRel != "." && parentRel != "" {
		if err := ensureDirNoSymlinkInRoot(dirRoot, parentRel); err != nil {
			writeBridgeError(w, http.StatusForbidden, "state parent directory forbidden")
			return
		}
	}
	if st, err := dirRoot.Lstat(subRel); err == nil {
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			writeBridgeError(w, http.StatusForbidden, "target state path is not a regular file")
			return
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		writeBridgeError(w, http.StatusForbidden, "state path forbidden")
		return
	}

	tmpSuffix, err := randomHexToken(8)
	if err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "failed to allocate temp name")
		return
	}
	tmpName := ".alva-tmp-" + tmpSuffix
	tmpRel := tmpName
	if parentRel != "." && parentRel != "" {
		tmpRel = parentRel + "/" + tmpName
	}

	tmpFile, err := dirRoot.OpenFile(tmpRel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "failed to create temp state file")
		return
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = dirRoot.Remove(tmpRel)
		}
	}()
	if _, err := io.WriteString(tmpFile, req.Content); err != nil {
		_ = tmpFile.Close()
		writeBridgeError(w, http.StatusInternalServerError, "failed to write state file")
		return
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		writeBridgeError(w, http.StatusInternalServerError, "failed to sync state file")
		return
	}
	if err := tmpFile.Close(); err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "failed to close state file")
		return
	}
	if err := dirRoot.Rename(tmpRel, subRel); err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "failed to commit state file")
		return
	}
	cleanupTmp = false

	writeBridgeJSON(w, http.StatusOK, map[string]any{
		"path": req.Path,
		"size": len(req.Content),
	})
}

func (s *MiniappSession) handleStateList(w http.ResponseWriter, body []byte) {
	var req struct {
		Path string `json:"path,omitempty"`
	}
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target := req.Path
	if target == "" {
		target = s.stateDirs[0]
	}
	dir, subRel, err := matchAllowedDirOrSubpath(target, s.stateDirs)
	if err != nil {
		writeBridgeError(w, http.StatusForbidden, "state path outside declared state_dirs")
		return
	}

	type listEntry struct {
		Name    string `json:"name"`
		Path    string `json:"path"`
		IsDir   bool   `json:"is_dir"`
		Size    int64  `json:"size"`
		ModTime string `json:"mod_time,omitempty"`
	}
	emptyResp := func() {
		writeBridgeJSON(w, http.StatusOK, map[string]any{
			"path":      target,
			"entries":   []listEntry{},
			"truncated": false,
		})
	}

	wsRoot, err := os.OpenRoot(s.workspaceDir)
	if err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "workspace unavailable")
		return
	}
	defer wsRoot.Close()

	if _, err := lstatDirNoSymlink(wsRoot, dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			emptyResp()
			return
		}
		writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
		return
	}
	dirRoot, err := wsRoot.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			emptyResp()
			return
		}
		writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
		return
	}
	defer dirRoot.Close()

	openTarget := "."
	if subRel != "" {
		if _, err := lstatDirNoSymlink(dirRoot, subRel); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				emptyResp()
				return
			}
			writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
			return
		}
		openTarget = subRel
	}

	dirFile, err := dirRoot.Open(openTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			emptyResp()
			return
		}
		writeBridgeError(w, http.StatusForbidden, "state directory forbidden")
		return
	}
	defer dirFile.Close()

	rawEntries, err := dirFile.ReadDir(MiniappMaxStateListEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		writeBridgeError(w, http.StatusInternalServerError, "failed to list state directory")
		return
	}
	truncated := len(rawEntries) > MiniappMaxStateListEntries
	if truncated {
		rawEntries = rawEntries[:MiniappMaxStateListEntries]
	}

	entries := make([]listEntry, 0, len(rawEntries))
	for _, entry := range rawEntries {
		name := entry.Name()
		if strings.HasPrefix(name, ".alva-tmp-") || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		entryRel := name
		if subRel != "" {
			entryRel = subRel + "/" + name
		}
		st, err := dirRoot.Lstat(entryRel)
		if err != nil || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			continue
		}
		entries = append(entries, listEntry{
			Name:    name,
			Path:    target + "/" + name,
			IsDir:   st.IsDir(),
			Size:    st.Size(),
			ModTime: st.ModTime().UTC().Format(time.RFC3339Nano),
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	writeBridgeJSON(w, http.StatusOK, map[string]any{
		"path":      target,
		"entries":   entries,
		"truncated": truncated,
	})
}

func (s *MiniappSession) handleHostCatalog(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Kind string `json:"kind"`
	}
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !allowedMiniappCatalogKinds[req.Kind] {
		writeBridgeError(w, http.StatusBadRequest, "unsupported catalog kind")
		return
	}
	if s.callbacks.Catalog == nil {
		writeBridgeJSON(w, http.StatusOK, map[string]any{
			"kind":  req.Kind,
			"items": []MiniappCatalogItem{},
		})
		return
	}

	callCtx, cancel := s.bindCallContext(r.Context())
	defer cancel()

	rawItems, err := s.callbacks.Catalog(callCtx, req.Kind)
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, truncateError(err))
		return
	}
	sanitized := make([]MiniappCatalogItem, 0, len(rawItems))
	for _, item := range rawItems {
		kind := strings.TrimSpace(item.Kind)
		if kind == "" {
			kind = req.Kind
		}
		caps := make([]string, 0, len(item.Capabilities))
		for _, c := range item.Capabilities {
			c = strings.TrimSpace(c)
			if c != "" {
				caps = append(caps, c)
			}
		}
		sanitized = append(sanitized, MiniappCatalogItem{
			ID:           strings.TrimSpace(item.ID),
			Name:         strings.TrimSpace(item.Name),
			Kind:         kind,
			Status:       strings.TrimSpace(item.Status),
			Capabilities: caps,
		})
	}
	writeBridgeJSON(w, http.StatusOK, map[string]any{
		"kind":  req.Kind,
		"items": sanitized,
	})
}

func (s *MiniappSession) handleToolInvoke(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args,omitempty"`
	}
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 128 || hasMiniappControlChars(name) {
		writeBridgeError(w, http.StatusBadRequest, "invalid tool name")
		return
	}
	if !s.isToolAllowed(name) {
		writeBridgeError(w, http.StatusForbidden, "tool not declared in manifest.requires")
		return
	}
	if s.callbacks.InvokeTool == nil {
		writeBridgeError(w, http.StatusNotImplemented, "tool invoker not configured")
		return
	}

	callCtx, cancel := s.bindCallContext(r.Context())
	defer cancel()

	select {
	case s.toolSem <- struct{}{}:
		defer func() { <-s.toolSem }()
	case <-callCtx.Done():
		writeBridgeError(w, http.StatusServiceUnavailable, "miniapp session closed or request canceled")
		return
	default:
		writeBridgeError(w, http.StatusTooManyRequests, "tool invocation concurrency limit exceeded")
		return
	}

	args := req.Args
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}

	res, err := s.callbacks.InvokeTool(callCtx, name, args)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeBridgeError(w, http.StatusGatewayTimeout, "tool invocation timed out")
			return
		}
		if errors.Is(err, context.Canceled) {
			writeBridgeError(w, http.StatusServiceUnavailable, "tool invocation canceled")
			return
		}
		writeBridgeError(w, http.StatusBadGateway, truncateError(err))
		return
	}

	encoded, err := json.Marshal(map[string]any{
		"name":   name,
		"result": res,
	})
	if err != nil {
		writeBridgeError(w, http.StatusInternalServerError, "failed to encode tool result")
		return
	}
	if int64(len(encoded)) > MiniappMaxToolOutputBytes {
		writeBridgeError(w, http.StatusBadGateway, "tool output exceeds 512 KiB limit")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encoded)
}

func (s *MiniappSession) handleChatStageDraft(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Text       string `json:"text"`
		ContextRef string `json:"contextRef,omitempty"`
	}
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeBridgeError(w, http.StatusBadRequest, "draft text required")
		return
	}
	if len(req.Text) > MiniappMaxDraftTextBytes {
		writeBridgeError(w, http.StatusRequestEntityTooLarge, "draft text exceeds 32 KiB limit")
		return
	}
	if strings.ContainsRune(req.Text, 0) {
		writeBridgeError(w, http.StatusBadRequest, "draft text contains NUL byte")
		return
	}
	if len(req.ContextRef) > MiniappMaxContextRefBytes || hasMiniappControlChars(req.ContextRef) {
		writeBridgeError(w, http.StatusBadRequest, "invalid contextRef")
		return
	}
	if s.callbacks.StageDraft == nil {
		writeBridgeError(w, http.StatusNotImplemented, "chat draft callback not configured")
		return
	}

	callCtx, cancel := s.bindCallContext(r.Context())
	defer cancel()

	if err := s.callbacks.StageDraft(callCtx, MiniappDraftRequest{
		PluginID:   s.plugin.ID,
		Text:       req.Text,
		ContextRef: req.ContextRef,
	}); err != nil {
		writeBridgeError(w, http.StatusBadGateway, truncateError(err))
		return
	}
	writeBridgeJSON(w, http.StatusOK, map[string]any{"staged": true})
}

func (s *MiniappSession) handleUIToast(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Message string `json:"message"`
	}
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	msg := strings.TrimSpace(req.Message)
	if msg == "" || len(msg) > MiniappMaxToastBytes || hasMiniappControlChars(msg) {
		writeBridgeError(w, http.StatusBadRequest, "toast message must be 1..512 plain-text bytes")
		return
	}
	if s.callbacks.ShowToast == nil {
		writeBridgeError(w, http.StatusNotImplemented, "toast callback not configured")
		return
	}

	callCtx, cancel := s.bindCallContext(r.Context())
	defer cancel()

	if err := s.callbacks.ShowToast(callCtx, msg); err != nil {
		writeBridgeError(w, http.StatusBadGateway, truncateError(err))
		return
	}
	writeBridgeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *MiniappSession) handleUISetLivePill(w http.ResponseWriter, r *http.Request, body []byte) {
	var req MiniappLivePillSpec
	if err := decodeStrictJSON(body, &req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Progress < 0 || req.Progress > 100 {
		writeBridgeError(w, http.StatusBadRequest, "progress must be between 0 and 100")
		return
	}
	req.Label = strings.TrimSpace(req.Label)
	if utf8.RuneCountInString(req.Label) > MiniappMaxLivePillLabelRunes || hasMiniappControlChars(req.Label) {
		writeBridgeError(w, http.StatusBadRequest, "label must be <= 80 plain-text characters")
		return
	}
	if req.Active && req.Label == "" {
		writeBridgeError(w, http.StatusBadRequest, "active live pill requires non-empty label")
		return
	}
	if !allowedMiniappLivePillTones[req.Tone] {
		writeBridgeError(w, http.StatusBadRequest, "unsupported live pill tone")
		return
	}
	if s.callbacks.SetLivePill == nil {
		writeBridgeError(w, http.StatusNotImplemented, "live pill callback not configured")
		return
	}

	callCtx, cancel := s.bindCallContext(r.Context())
	defer cancel()

	if err := s.callbacks.SetLivePill(callCtx, req); err != nil {
		writeBridgeError(w, http.StatusBadGateway, truncateError(err))
		return
	}
	writeBridgeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *MiniappSession) isToolAllowed(name string) bool {
	if s.allowedTools[name] {
		return true
	}
	if len(s.allowedMCP) == 0 {
		return false
	}
	// Parse "mcp:"-prefixed names exclusively as 3 non-empty delimiter-free
	// segments "mcp:<server>:<tool>" and never fall through to 2-segment matching.
	if strings.HasPrefix(name, "mcp:") {
		rest := strings.TrimPrefix(name, "mcp:")
		server, tool, ok := strings.Cut(rest, ":")
		if !ok || !validMCPToolSegment(server) || !validMCPToolSegment(tool) {
			return false
		}
		return s.allowedMCP[server]
	}
	// Parse "mcp__<server>__<tool>" unambiguously: allowed server IDs forbid "__",
	// and we reject "___" boundary ambiguity or delimiter-bearing tool segments.
	if strings.HasPrefix(name, "mcp__") {
		rest := strings.TrimPrefix(name, "mcp__")
		if strings.Contains(rest, "___") {
			return false
		}
		server, tool, ok := strings.Cut(rest, "__")
		if !ok || !validMCPToolSegment(server) || !validMCPToolSegment(tool) || strings.Contains(tool, "__") {
			return false
		}
		return s.allowedMCP[server]
	}
	if server, tool, ok := strings.Cut(name, ":"); ok {
		if !validMCPToolSegment(server) || !validMCPToolSegment(tool) {
			return false
		}
		return s.allowedMCP[server]
	}
	if server, tool, ok := strings.Cut(name, "."); ok {
		if !validMCPToolSegment(server) || !validMCPToolSegment(tool) {
			return false
		}
		return s.allowedMCP[server]
	}
	return false
}

func validMCPToolSegment(seg string) bool {
	if len(seg) == 0 || len(seg) > 128 {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (s *MiniappSession) bindCallContext(reqCtx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(reqCtx)
	stop := context.AfterFunc(s.sessionCtx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// MiniappPreloadScript builds the L2 WebView preload script that sets the host
// theme attribute, strips WebRTC and file-picker escape hatches (matching L1),
// and installs an immutable, frozen window.alva bridge backed by authenticated
// fetch("alva-app://<pluginID>/_alva/...") calls.
func MiniappPreloadScript(bridgeToken, pluginID, theme string) string {
	tokenJS, _ := json.Marshal(bridgeToken)
	pluginJS, _ := json.Marshal(pluginID)
	themeJS, _ := json.Marshal(normalizeMiniappTheme(theme))

	return `(() => {
  const lock = (o, k, v) => { try { Object.defineProperty(o, k, { value: v, writable: false, configurable: false }); } catch (_) {} };
  for (const k of ["RTCPeerConnection", "webkitRTCPeerConnection", "RTCDataChannel", "RTCRtpSender", "RTCRtpReceiver", "RTCIceCandidate", "RTCSessionDescription"]) lock(window, k, undefined);
  if (window.HTMLInputElement) lock(HTMLInputElement.prototype, "showPicker", function () { throw new DOMException("File pickers are disabled in miniapps", "NotAllowedError"); });
  addEventListener("click", (e) => { const t = e.target; if (t && t.tagName === "INPUT" && String(t.type).toLowerCase() === "file") e.preventDefault(); }, true);

  const theme = ` + string(themeJS) + `;
  const applyTheme = () => { if (document.documentElement) document.documentElement.dataset.theme = theme; };
  applyTheme();
  addEventListener("DOMContentLoaded", applyTheme, { once: true });

  const pluginId = ` + string(pluginJS) + `;
  const token = ` + string(tokenJS) + `;
  const base = "alva-app://" + pluginId + "/_alva/";

  async function rpc(endpoint, payload) {
    const res = await fetch(base + endpoint, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "` + MiniappBridgeTokenHeader + `": token
      },
      body: JSON.stringify(payload || {})
    });
    const text = await res.text();
    let data = null;
    if (text) {
      try { data = JSON.parse(text); } catch (_) { data = { error: text }; }
    }
    if (!res.ok) {
      const msg = (data && data.error) ? String(data.error) : ("Alva bridge error " + res.status);
      const err = new Error(msg);
      err.status = res.status;
      throw err;
    }
    return data;
  }

  const alva = Object.freeze({
    pluginId,
    state: Object.freeze({
      read: (path) => rpc("state/read", { path }),
      write: (path, content) => rpc("state/write", { path, content }),
      list: (path) => rpc("state/list", path ? { path } : {})
    }),
    host: Object.freeze({
      catalog: (kind) => rpc("host/catalog", { kind })
    }),
    tool: Object.freeze({
      invoke: (name, args) => rpc("tool/invoke", args === undefined ? { name } : { name, args })
    }),
    chat: Object.freeze({
      stageDraft: (text, contextRef) => rpc("chat/stageDraft", contextRef ? { text, contextRef } : { text })
    }),
    ui: Object.freeze({
      toast: (message) => rpc("ui/toast", { message }),
      setLivePill: (spec) => rpc("ui/setLivePill", spec || {})
    })
  });

  lock(window, "alva", alva);
})();`
}

// MiniappContentRules returns WebKit content-blocker rules for one L2 managed
// miniapp: every external load is blocked except data:, blob:, about:, and
// same-plugin alva-app://<pluginID>/ requests.
func MiniappContentRules(pluginID string) (string, error) {
	if !hub.ValidPluginID(pluginID) {
		return "", fmt.Errorf("%w: invalid plugin id %q", hub.ErrInvalidPluginManifest, pluginID)
	}
	return `[` +
		`{"trigger":{"url-filter":".*"},"action":{"type":"block"}},` +
		`{"trigger":{"url-filter":"^data:"},"action":{"type":"ignore-previous-rules"}},` +
		`{"trigger":{"url-filter":"^blob:"},"action":{"type":"ignore-previous-rules"}},` +
		`{"trigger":{"url-filter":"^about:"},"action":{"type":"ignore-previous-rules"}},` +
		`{"trigger":{"url-filter":"^` + MiniappScheme + `://` + pluginID + `/"},"action":{"type":"ignore-previous-rules"}}` +
		`]`, nil
}

const miniappTokensCSS = `/* Alva Design Tokens for L2 Managed Miniapps */
:root,
:root[data-theme="light"] {
  color-scheme: light;
  --alva-bg: #F0F2F4;
  --alva-surface: #FFFFFF;
  --alva-surface-subtle: #EFF1F4;
  --alva-hover: #E6E9EE;
  --alva-sidebar: #F6F7F9;
  --alva-text: #14161A;
  --alva-text-muted: #606774;
  --alva-border: #E5E8EE;
  --alva-control-border: #8E95A4;
  --alva-accent: #006CE0;
  --alva-on-accent: #FFFFFF;
  --alva-accent-soft: #E8F1FF;
  --alva-success: #15803D;
  --alva-success-bg: #EAFBF0;
  --alva-warning: #B45309;
  --alva-warning-bg: #FFF7E6;
  --alva-danger: #DC2626;
  --alva-danger-bg: #FEEFEF;
  --alva-font-sans: "Alva UI Sans SC", -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  --alva-font-mono: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace;
  --alva-radius-sm: 4px;
  --alva-radius-md: 8px;
  --alva-radius-lg: 14px;
  --alva-radius-pill: 99px;
  --alva-space-1: 4px;
  --alva-space-2: 8px;
  --alva-space-3: 12px;
  --alva-space-4: 16px;
  --alva-space-6: 24px;
}

@media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"]) {
    color-scheme: dark;
    --alva-bg: #121212;
    --alva-surface: #1A1A1A;
    --alva-surface-subtle: #232325;
    --alva-hover: #2C2C2E;
    --alva-sidebar: #151515;
    --alva-text: #ECECEE;
    --alva-text-muted: #8E8E93;
    --alva-border: #262629;
    --alva-control-border: #6E6E73;
    --alva-accent: #4DA3FF;
    --alva-on-accent: #09182D;
    --alva-accent-soft: #25272C;
    --alva-success: #4ADE80;
    --alva-success-bg: #16281F;
    --alva-warning: #FBBF24;
    --alva-warning-bg: #2C2314;
    --alva-danger: #F87171;
    --alva-danger-bg: #301A1D;
  }
}

:root[data-theme="dark"] {
  color-scheme: dark;
  --alva-bg: #121212;
  --alva-surface: #1A1A1A;
  --alva-surface-subtle: #232325;
  --alva-hover: #2C2C2E;
  --alva-sidebar: #151515;
  --alva-text: #ECECEE;
  --alva-text-muted: #8E8E93;
  --alva-border: #262629;
  --alva-control-border: #6E6E73;
  --alva-accent: #4DA3FF;
  --alva-on-accent: #09182D;
  --alva-accent-soft: #25272C;
  --alva-success: #4ADE80;
  --alva-success-bg: #16281F;
  --alva-warning: #FBBF24;
  --alva-warning-bg: #2C2314;
  --alva-danger: #F87171;
  --alva-danger-bg: #301A1D;
}
`

func normalizeMiniappTheme(theme string) string {
	if strings.EqualFold(strings.TrimSpace(theme), "dark") {
		return "dark"
	}
	return "light"
}

func setCommonMiniappHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
}

func rawPathHasSmuggledSeparators(rawPath string) bool {
	if rawPath == "" {
		return false
	}
	lower := strings.ToLower(rawPath)
	return strings.Contains(lower, "%2f") ||
		strings.Contains(lower, "%5c") ||
		strings.Contains(lower, "%00") ||
		strings.Contains(lower, "%2e%2e")
}

func matchAllowedFilePath(rel string, allowedDirs []string) (string, string, error) {
	if !hub.ValidMiniappWorkspaceDir(rel) {
		return "", "", errMiniappOutOfScope
	}
	for _, dir := range allowedDirs {
		prefix := dir + "/"
		if strings.HasPrefix(rel, prefix) {
			sub := strings.TrimPrefix(rel, prefix)
			if hub.ValidPluginRelPath(sub) {
				return dir, sub, nil
			}
		}
	}
	return "", "", errMiniappOutOfScope
}

func matchAllowedDirOrSubpath(rel string, allowedDirs []string) (string, string, error) {
	if !hub.ValidMiniappWorkspaceDir(rel) {
		return "", "", errMiniappOutOfScope
	}
	for _, dir := range allowedDirs {
		if rel == dir {
			return dir, "", nil
		}
		prefix := dir + "/"
		if strings.HasPrefix(rel, prefix) {
			sub := strings.TrimPrefix(rel, prefix)
			if hub.ValidPluginRelPath(sub) {
				return dir, sub, nil
			}
		}
	}
	return "", "", errMiniappOutOfScope
}

func lstatPathNoSymlink(root *os.Root, rel string) (fs.FileInfo, error) {
	parts := strings.Split(rel, "/")
	cur := ""
	var last fs.FileInfo
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		st, err := root.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, errMiniappSymlink
		}
		last = st
	}
	return last, nil
}

func lstatRegularNoSymlink(root *os.Root, rel string) (fs.FileInfo, error) {
	st, err := lstatPathNoSymlink(root, rel)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errMiniappNotReg
	}
	return st, nil
}

func lstatDirNoSymlink(root *os.Root, rel string) (fs.FileInfo, error) {
	st, err := lstatPathNoSymlink(root, rel)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, errMiniappNotDir
	}
	return st, nil
}

func ensureDirNoSymlinkInRoot(root *os.Root, rel string) error {
	parts := strings.Split(rel, "/")
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		st, err := root.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			if mkErr := root.Mkdir(cur, 0o755); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
				return mkErr
			}
			st, err = root.Lstat(cur)
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return errMiniappSymlink
		}
		if !st.IsDir() {
			return errMiniappNotDir
		}
	}
	return nil
}

var errBodyTooLarge = errors.New("request body too large")

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	if r == nil {
		return nil, errors.New("empty request body")
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errBodyTooLarge
	}
	return data, nil
}

func decodeStrictJSON(data []byte, dst any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty JSON payload")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON: %v", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("trailing content after JSON payload")
	}
	return nil
}

func writePlainError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg)
}

func writeBridgeError(w http.ResponseWriter, status int, msg string) {
	writeBridgeJSON(w, status, map[string]string{"error": msg})
}

func writeBridgeJSON(w http.ResponseWriter, status int, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		writePlainError(w, http.StatusInternalServerError, "encoding error")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func hasMiniappControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func truncateError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 1024 {
		return msg[:1024]
	}
	return msg
}

func contentTypeForAsset(rel string) string {
	switch strings.ToLower(path.Ext(rel)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".wasm":
		return "application/wasm"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	}
	if ct := mime.TypeByExtension(path.Ext(rel)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func mediaContentType(rel string) string {
	switch strings.ToLower(path.Ext(rel)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".avif":
		return "image/avif"
	case ".svg":
		return "image/svg+xml"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".srt", ".txt":
		return "text/plain; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	default:
		// Explicit safe fallback: never return "" (which triggers http.DetectContentType
		// HTML sniffing) and never serve .html/.htm/.js as active content under /media/*.
		return "application/octet-stream"
	}
}
