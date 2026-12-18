package product

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

// ErrLocalEngineRestart reports that the saved choice cannot replace an engine
// already registered in this process (the Hub runtime never swaps a registered
// engine while native bindings may exist); it applies on the next start.
var ErrLocalEngineRestart = errors.New("local engine change applies after restart")

// Local engine row states for the settings UI.
const (
	LocalEngineAvailable   = "available"   // detected and runnable, not enabled
	LocalEngineEnabled     = "enabled"     // enabled and registered in this process
	LocalEngineRestart     = "restart"     // saved; takes effect after restart
	LocalEngineFailed      = "failed"      // saved but could not be registered (Problem says why)
	LocalEngineStartup     = "startup"     // configured by explicit startup flags; read-only here
	LocalEngineUnavailable = "unavailable" // not found or `--version` failed
	LocalEngineSoon        = "soon"        // detected; enabling is not offered yet
)

// LocalEngineRow is one settings line: the detection, the saved choice and the
// effective state in this process.
type LocalEngineRow struct {
	Vendor    string
	Name      string
	Brand     string
	Candidate hub.LocalEngineCandidate
	Saved     *hub.LocalEngine
	State     string
	Problem   string
	// Supported reports whether this vendor may be enabled here at all.
	Supported       bool
	RequiresProfile bool
}

type LocalEnginesView struct {
	Revision  uint64
	Rows      []LocalEngineRow
	Detected  bool
	Detecting bool
}

type LocalEnginesOptions struct {
	// Detect locates installed CLIs; Probe checks one hand-chosen executable.
	Detect func(context.Context) []hub.LocalEngineCandidate
	Probe  func(context.Context, string, string) hub.LocalEngineCandidate
	// Register makes a saved engine selectable in this process and returns its
	// route. It may return ErrLocalEngineRestart.
	Register func(context.Context, hub.LocalEngine) (hub.Target, error)
	// Startup lists vendors configured by explicit startup flags; they win.
	Startup []string
	// Supported lists vendors that may be enabled here; others show "soon".
	Supported     []string
	Now           func() time.Time
	Specs         []hub.EngineSpec
	ValidateLocal func(hub.LocalEngine) error
}

type LocalEnginesService struct {
	store   hub.LocalEnginesStore
	options LocalEnginesOptions

	mu         sync.Mutex
	saved      hub.LocalEngines
	candidates map[string]hub.LocalEngineCandidate
	active     map[string]hub.Target
	pending    map[string]string // vendor -> state restart/failed
	problems   map[string]string
	detected   bool
	detecting  bool
	owner      serialOwner
}

// NewLocalEnginesService reads the saved set once and registers each enabled
// engine. A registration failure (for example an uninstalled CLI) is shown on
// its row and never blocks the application; a storage failure does.
func NewLocalEnginesService(ctx context.Context, store hub.LocalEnginesStore, options LocalEnginesOptions) (*LocalEnginesService, error) {
	if storage.Missing(store) {
		return nil, errors.New("application local engine storage required")
	}
	if options.Register == nil || options.Detect == nil || options.Probe == nil {
		return nil, errors.New("local engines require explicit detection and registration")
	}
	if options.Specs == nil {
		options.Specs = hub.BuiltinEngineSpecs()
	}
	options.Startup = slices.Clone(options.Startup)
	options.Supported = slices.Clone(options.Supported)
	options.Specs = slices.Clone(options.Specs)
	for i, spec := range options.Specs {
		options.Specs[i].Transports = slices.Clone(spec.Transports)
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	saved, err := store.LocalEngines(ctx)
	if err != nil {
		return nil, err
	}
	if err = saved.Validate(); err != nil {
		return nil, err
	}
	s := &LocalEnginesService{store: store, options: options, saved: saved.Clone(), candidates: map[string]hub.LocalEngineCandidate{},
		active: map[string]hub.Target{}, pending: map[string]string{}, problems: map[string]string{}, owner: newSerialOwner(storage.ErrClosed)}
	for _, engine := range saved.Engines {
		if s.startup(engine.Vendor) {
			continue
		}
		s.activate(ctx, engine)
	}
	return s, nil
}

func (s *LocalEnginesService) startup(vendor string) bool {
	for _, v := range s.options.Startup {
		if v == vendor {
			return true
		}
	}
	return false
}

func (s *LocalEnginesService) supported(vendor string) bool {
	for _, v := range s.options.Supported {
		if v == vendor {
			return true
		}
	}
	return false
}

// activate registers one saved engine; callers hold no lock (Register may block).
func (s *LocalEnginesService) activate(ctx context.Context, engine hub.LocalEngine) {
	target, err := s.options.Register(ctx, engine)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, engine.Vendor)
	delete(s.problems, engine.Vendor)
	switch {
	case err == nil:
		s.active[engine.Vendor] = target
	case errors.Is(err, ErrLocalEngineRestart):
		delete(s.active, engine.Vendor)
		s.pending[engine.Vendor] = LocalEngineRestart
	default:
		delete(s.active, engine.Vendor)
		s.pending[engine.Vendor] = LocalEngineFailed
		s.problems[engine.Vendor] = err.Error()
	}
}

// Targets are the live routes of enabled local engines, appended to
// AvailableTargets so the model picker and Send validation see them.
// Each active vendor always exposes its engine-default route, followed by any
// explicit concrete models saved for that vendor.
func (s *LocalEnginesService) Targets() []hub.Target {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []hub.Target
	for _, spec := range s.options.Specs {
		vendor := spec.ID
		target, ok := s.active[vendor]
		if !ok {
			continue
		}
		out = append(out, target)
		if saved, exists := s.saved.Find(vendor); exists {
			for _, modelID := range saved.Models {
				concrete := target
				concrete.ModelID = modelID
				out = append(out, concrete)
			}
		}
	}
	return out
}

func (s *LocalEnginesService) EngineName(id string) string {
	for _, spec := range s.options.Specs {
		if spec.ID == id {
			return spec.Name
		}
	}
	return hub.LocalEngineName(id)
}

// Snapshot is a cold read for the UI; it never detects or executes anything.
func (s *LocalEnginesService) Snapshot() LocalEnginesView {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := LocalEnginesView{Revision: s.saved.Revision, Detected: s.detected, Detecting: s.detecting}
	for _, spec := range s.options.Specs {
		vendor := spec.ID
		row := LocalEngineRow{Vendor: vendor, Name: spec.Name, Brand: spec.Brand, RequiresProfile: spec.ProfileDirectory != "", Candidate: s.candidates[vendor], Supported: s.supported(vendor)}
		if saved, ok := s.saved.Find(vendor); ok {
			entry := saved
			row.Saved = &entry
		}
		switch {
		case s.startup(vendor):
			row.State = LocalEngineStartup
		case row.Saved != nil && s.active[vendor].EngineID != "":
			row.State = LocalEngineEnabled
		case row.Saved != nil && s.pending[vendor] != "":
			row.State, row.Problem = s.pending[vendor], s.problems[vendor]
		case row.Candidate.Usable() && !s.supported(vendor):
			row.State = LocalEngineSoon
		case row.Candidate.Usable():
			row.State = LocalEngineAvailable
		default:
			row.State, row.Problem = LocalEngineUnavailable, row.Candidate.Problem
		}
		if row.Candidate.Vendor == "" && row.State == LocalEngineUnavailable {
			row.Problem = ""
		}
		view.Rows = append(view.Rows, row)
	}
	return view
}

// Detect locates installed CLIs. Only executable paths and `--version` are
// consulted; no CLI configuration, login or session is read.
func (s *LocalEnginesService) Detect(ctx context.Context) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	s.detecting = true
	s.mu.Unlock()
	found := s.options.Detect(owned)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detecting = false
	if owned.Err() != nil {
		return owned.Err()
	}
	for _, candidate := range found {
		s.candidates[candidate.Vendor] = candidate
	}
	s.detected = true
	return nil
}

// ProbeExecutable checks a hand-chosen executable and, when runnable, keeps it
// as that vendor's candidate so Enable can use it.
func (s *LocalEnginesService) ProbeExecutable(ctx context.Context, vendor, command string) (hub.LocalEngineCandidate, error) {
	owned, err := s.acquire(ctx)
	if err != nil {
		return hub.LocalEngineCandidate{}, err
	}
	defer s.release()
	candidate := s.options.Probe(owned, vendor, command)
	if owned.Err() != nil {
		return hub.LocalEngineCandidate{}, owned.Err()
	}
	if candidate.Usable() {
		s.mu.Lock()
		s.candidates[vendor] = candidate
		s.mu.Unlock()
	}
	return candidate, nil
}

// Enable is the user's explicit "使用本机账号" choice after confirmation. It
// saves the detected executable/PATH/configuration directory at the expected
// revision, then registers the engine in this process.
func (s *LocalEnginesService) Enable(ctx context.Context, expected uint64, vendor string) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	candidate := s.candidates[vendor]
	saved := s.saved.Clone()
	startup := s.startup(vendor)
	supported := s.supported(vendor)
	s.mu.Unlock()
	if startup {
		return errors.New("this CLI is configured by startup options")
	}
	if !supported {
		return errors.New("this CLI cannot be enabled yet")
	}
	if saved.Revision != expected {
		return hub.ErrLocalEnginesConflict
	}
	// "使用本机账号" means the CLI's own configuration directory; without it
	// the CLI would run unauthenticated in a private profile.
	var spec hub.EngineSpec
	for _, p := range s.options.Specs {
		if p.ID == vendor {
			spec = p
			break
		}
	}
	if spec.ProfileDirectory != "" && candidate.ConfigDirectory == "" {
		return errors.New(hub.LocalEngineName(vendor) + " 的本机登录目录不存在：请先在终端登录")
	}
	engine, err := spec.DefaultLocalEngine(candidate, s.options.Now().UnixMilli())
	if err != nil {
		return err
	}
	if s.options.ValidateLocal != nil {
		if err := s.options.ValidateLocal(engine); err != nil {
			return err
		}
	}
	var next []hub.LocalEngine
	for _, existing := range saved.Engines {
		if existing.Vendor != vendor {
			next = append(next, existing)
		}
	}
	next = append(next, engine)
	committed, err := s.store.SaveLocalEngines(owned, expected, next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.saved = committed.Clone()
	s.mu.Unlock()
	s.activate(owned, engine)
	return nil
}

// Disable removes the choice; the route disappears from model selection now.
// A registered adapter stays owned by the application until it closes.
func (s *LocalEnginesService) Disable(ctx context.Context, expected uint64, vendor string) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	saved := s.saved.Clone()
	s.mu.Unlock()
	if saved.Revision != expected {
		return hub.ErrLocalEnginesConflict
	}
	var next []hub.LocalEngine
	for _, existing := range saved.Engines {
		if existing.Vendor != vendor {
			next = append(next, existing)
		}
	}
	committed, err := s.store.SaveLocalEngines(owned, expected, next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved = committed.Clone()
	delete(s.active, vendor)
	delete(s.pending, vendor)
	delete(s.problems, vendor)
	return nil
}

// SaveModels updates the optional explicit concrete model IDs for an already
// enabled local engine. Changes take effect immediately without restarting the
// engine adapter because the registered executable, transport and profile stay
// unchanged.
func (s *LocalEnginesService) SaveModels(ctx context.Context, expected uint64, vendor string, models []string) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	normalized, err := hub.NormalizeLocalModels(models)
	if err != nil {
		return err
	}
	s.mu.Lock()
	saved := s.saved.Clone()
	s.mu.Unlock()
	if saved.Revision != expected {
		return hub.ErrLocalEnginesConflict
	}
	found := false
	for i := range saved.Engines {
		if saved.Engines[i].Vendor == vendor {
			saved.Engines[i].Models = normalized
			found = true
			break
		}
	}
	if !found {
		return hub.ErrNotFound
	}
	committed, err := s.store.SaveLocalEngines(owned, expected, saved.Engines)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.saved = committed.Clone()
	s.mu.Unlock()
	return nil
}

func (s *LocalEnginesService) acquire(ctx context.Context) (context.Context, error) {
	return s.owner.acquire(ctx)
}

func (s *LocalEnginesService) release() { s.owner.release() }

// Close stops admission, cancels the in-flight detection or save and waits for
// it; a deadline leaves the operation owned for a later Close retry.
func (s *LocalEnginesService) Close(ctx context.Context) error { return s.owner.close(ctx) }

// LocalEngineDisclosure is the truthful part of the "使用本机账号" confirmation:
// which account the CLI uses and how its actions reach approval.
func LocalEngineDisclosure(candidate hub.LocalEngineCandidate) []string {
	name, directory := candidate.Name, candidate.ConfigDirectory
	if name == "" {
		name = hub.LocalEngineName(candidate.Vendor)
	}
	switch candidate.Vendor {
	case "codex-acp":
		return []string{
			"账号：通过官方 ACP 适配器运行本机 " + name + "，复用 Codex 登录与设置（" + directory + "）。该目录只由 " + name + " 自己读取，Alva 不读取、不保存其中的登录信息。",
			"审批：需要确认的工具与命令操作会经由 ACP 协议在 Alva 弹出一次性审批卡。",
		}
	case "claude":
		// Native HOME without CLAUDE_CONFIG_DIR; stream-json with
		// --permission-mode manual --permission-prompt-tool stdio --safe-mode.
		return []string{
			"账号：" + name + " 以你的用户目录运行，使用与终端里相同的登录和设置（含 " + directory + "），会话记录也由它保存在那里。这些只由 " + name + " 自己读写，Alva 不读取、不保存其中的登录信息。",
			"审批：你在 " + name + " 设置里的允许/拒绝规则先生效，其余需要确认的操作会在 Alva 弹出审批卡。",
			"以安全模式启动：不加载你的 CLAUDE.md、Skills、已安装的插件、hooks、MCP 服务器和自定义命令；组织管理的策略仍然生效。",
		}
	case "claude-acp":
		return []string{
			"账号：" + name + " 以你的用户目录运行官方 claude-agent-acp（双向 ACP 协议），使用与终端里相同的 Claude 登录和设置（含 " + directory + "），会话记录由它自己保存。Alva 不读取、不复制其中的登录信息。",
			"审批：需要确认的操作会经由 ACP 协议在 Alva 弹出审批卡。",
		}
	case "pi":
		// PI_CODING_AGENT_DIR with the private HOME and explicit PATH only; rpc
		// with the bundled approval extension and every other discovery off.
		return []string{
			"账号：使用本机 " + name + " 的登录与模型设置（" + directory + "）。该目录只由 " + name + " 自己读取，Alva 不读取、不保存其中的登录信息；终端里设置的 API Key 环境变量不会带入。",
			"审批：" + name + " 每次运行 bash、编辑或写文件都会在 Alva 弹出审批卡；读取和搜索直接执行。",
			"不加载 " + name + " 的扩展、MCP、Skills、提示模板和项目上下文文件。",
		}
	case "antigravity":
		// Native HOME with official `agy acp`, session-only useG1Credits=false
		// and telemetry disabled; env sanitizer strips conflicting Google/AGY overrides.
		return []string{
			"账号：" + name + " 以你的用户目录运行官方 agy acp（双向协议），使用与终端里相同的 Google 登录（含 " + directory + "），会话记录由它自己保存。Alva 不读取、不复制其中的登录信息。",
			"计费与数据：每次会话自动禁用付费 Google AI Credits（仅本次生效，不修改你的设置）并传参关闭遥测，交互数据使用仍遵循 Google Antigravity 条款与你的账号设置。",
			"审批与问答：需要确认的操作与提问都会在 Alva 弹出一次性审批或问答卡，不自动持久化永久授权。",
		}
	case "antigravity-cli":
		// Native HOME with official `agy --input-format stream-json --output-format stream-json --sandbox`.
		return []string{
			"账号：" + name + " 以你的用户目录运行官方 agy 无头命令行模式（stream-json + --sandbox），使用与终端里相同的 Google 登录（含 " + directory + "）。Alva 不读取、不复制其中的登录信息。",
			"计费与数据：每次会话自动禁用付费 Google AI Credits（仅本次生效，不修改你的设置），交互数据使用遵循 Google Antigravity 条款与你的账号设置。",
			"无审批/问答卡：单轮非交互执行，不会在 Alva 弹出审批或问答卡；需要确认的操作由 agy 按本机权限规则处理或直接拒绝（不开启自动放行）。",
		}
	}
	lines := []string{"账号：使用本机 " + name + " 的登录（" + directory + "）。该目录只由 " + name + " 自己读取，Alva 不读取、不保存其中的登录信息。"}
	if engine, err := hub.DefaultLocalEngine(candidate, 0); err == nil && engine.CodexSandbox == "workspaceWrite" && engine.CodexApprovalPolicy == "onRequest" {
		lines = append(lines, "默认策略：只有工作区可写、网络关闭；需要更多权限时 "+name+" 会先请你批准。")
	}
	return lines
}
