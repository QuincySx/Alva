package harness

import (
	"context"
	"errors"
	securityplugin "github.com/QuincySx/Alva/extension/security"
	"os"
	"path/filepath"
	"reflect"

	"github.com/QuincySx/Alva/extension/telemetry"
	"github.com/QuincySx/Alva/extension/toolvalidation"
	"github.com/QuincySx/Alva/integration/llm/provider"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// Standard default plugin names recognized and replaced by name in Builder.
const (
	PluginMemory              = "memory"
	PluginSecurity            = "security"
	PluginSystemContext       = "system-context"
	PluginContextRetrieval    = "context-retrieval"
	PluginContextBudget       = "context-budget"
	PluginContextCompaction   = "context-compaction"
	PluginNativeContextSource = "native-context-source"
	PluginNativeSession       = "native-session"
	PluginPendingMessages     = "pending_messages"
	PluginToolValidation      = "tool-validation"
	PluginTelemetry           = "telemetry"
	PluginOutputLimitRecovery = "output-limit-recovery"
)

// StreamingResponses is for factories whose caller owns fallback and saves
// live deltas. It replaces the buffering recovery plugin by name. Installing
// no middleware here lets the first delta and the original failure reach the
// engine without a hidden continuation or a second round of key rotation.
type StreamingResponses struct{}

func (StreamingResponses) Name() string                                    { return PluginOutputLimitRecovery }
func (StreamingResponses) Register(context.Context, *core.Registrar) error { return nil }

type Runner interface {
	Run(context.Context, []wire.Message, func(abi.Event) error) error
}

type Builder struct {
	model                           abi.LanguageModel
	session                         abi.ConversationLog
	plugins                         []core.Plugin
	tools                           []abi.Tool
	workspace                       string
	middleware                      []middlewareContribution
	prompt                          string
	maxIterations, maxResponseBytes int
	contextSystem                   *abi.ContextSystem
	modelConfig                     wire.ModelConfig
}

func NewBuilder(model abi.LanguageModel, session abi.ConversationLog) *Builder {
	return &Builder{model: model, session: session}
}
func (b *Builder) Plugin(plugin core.Plugin) *Builder {
	b.plugins = append(b.plugins, plugin)
	return b
}
func (b *Builder) Tool(tool abi.Tool) *Builder { b.tools = append(b.tools, tool); return b }

// DeclaredTools returns actual explicitly added Tool instances, detached from
// the slice. Plugin contributions are observed after assembly, not synthesized
// here by name. Hosts can include these exact objects in security/rebind rules.
func (b *Builder) DeclaredTools() []abi.Tool           { return append([]abi.Tool(nil), b.tools...) }
func (b *Builder) Workspace(workspace string) *Builder { b.workspace = workspace; return b }

type middlewareContribution struct {
	middleware abi.Middleware
	order      []int
}

// Middleware delegates the optional assembly order to the SDK registration path.
func (b *Builder) Middleware(middleware abi.Middleware, order ...int) *Builder {
	b.middleware = append(b.middleware, middlewareContribution{middleware: middleware, order: append([]int(nil), order...)})
	return b
}
func (b *Builder) SystemPrompt(prompt string) *Builder { b.prompt = prompt; return b }

// ModelConfig forwards an explicit generic model request recipe to the SDK.
func (b *Builder) ModelConfig(config wire.ModelConfig) *Builder {
	b.modelConfig = wire.CloneModelConfig(config)
	return b
}
func (b *Builder) MaxIterations(limit int) *Builder    { b.maxIterations = limit; return b }
func (b *Builder) MaxResponseBytes(limit int) *Builder { b.maxResponseBytes = limit; return b }
func (b *Builder) ContextSystem(system *abi.ContextSystem) *Builder {
	if system == nil {
		b.contextSystem = nil
	} else {
		copy := *system
		b.contextSystem = &copy
	}
	return b
}
func (b *Builder) Build(ctx context.Context) (*core.Agent, error) {
	// Freeze the harness recipe before ID/Name or other user implementations
	// can mutate the original Builder. Such edits belong to the next Build.
	recipe := *b
	recipe.modelConfig = wire.CloneModelConfig(b.modelConfig)
	recipe.plugins = append([]core.Plugin(nil), b.plugins...)
	recipe.tools = append([]abi.Tool(nil), b.tools...)
	recipe.middleware = append([]middlewareContribution(nil), b.middleware...)
	for index := range recipe.middleware {
		recipe.middleware[index].order = append([]int(nil), recipe.middleware[index].order...)
	}
	if b.contextSystem != nil {
		system := *b.contextSystem
		recipe.contextSystem = &system
	}
	b = &recipe
	if nilImplementation(b.model) || nilImplementation(b.session) || b.session.ID() == "" {
		return nil, errors.New("harness model and identified session are required")
	}
	workspace := b.workspace
	if workspace == "" {
		var err error
		workspace, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}
	if !filepath.IsAbs(workspace) {
		return nil, errors.New("harness workspace must be absolute")
	}
	builder := core.NewBuilder(b.model, b.session).Workspace(workspace).ModelConfig(b.modelConfig)
	builder.Middleware(RecoveryEvidence(), -9000)
	if b.prompt != "" {
		builder.SystemPrompt(b.prompt)
	}
	if b.maxIterations != 0 {
		builder.MaxIterations(b.maxIterations)
	} else {
		builder.MaxIterations(64)
	}
	if b.maxResponseBytes != 0 {
		builder.MaxResponseBytes(b.maxResponseBytes)
	}
	if b.contextSystem != nil {
		builder.ContextSystem(b.contextSystem)
	}
	for _, contribution := range b.middleware {
		builder.Middleware(contribution.middleware, contribution.order...)
	}
	names := make(map[string]bool)
	knownTools := append([]abi.Tool(nil), b.tools...)
	for _, plugin := range b.plugins {
		if nilImplementation(plugin) {
			return nil, errors.New("nil harness plugin")
		}
		names[plugin.Name()] = true
		knownTools = append(knownTools, contributedTools(plugin)...)
		builder.Plugin(plugin)
	}
	var retrieval core.Plugin
	if !names[PluginContextRetrieval] {
		backend, err := agentcontext.NewMemoryReferences(b.session.ID(), referenceStoreLimit)
		if err != nil {
			return nil, err
		}
		cr := NewContextRetrievalPlugin(b.session.ID(), backend)
		knownTools = append(knownTools, cr.ownedTools()...)
		retrieval = cr
	}
	if !names[PluginMemory] {
		builder.Plugin(NewMemoryPlugin())
	}
	if !names[PluginSecurity] {
		guard, err := security.NewGuard(workspace, nil, nil, security.NewPermissionManager(security.Ask, nil))
		if err != nil {
			return nil, err
		}
		builder.Plugin(securityplugin.NewSecurityPlugin(guard, knownTools))
	}
	if !names[PluginSystemContext] {
		builder.Plugin(SystemContextPlugin{})
	}
	if retrieval != nil {
		builder.Plugin(retrieval)
	}
	if !names[PluginToolValidation] {
		builder.Plugin(toolvalidation.New())
	}
	if !names[PluginTelemetry] {
		builder.Plugin(telemetry.New(nil))
	}
	if !names[PluginOutputLimitRecovery] {
		builder.Plugin(&outputLimitRecovery{maxResponseBytes: b.maxResponseBytes})
	}
	if b.contextSystem != nil && !names[PluginContextBudget] {
		builder.Plugin(contextBudgetPlugin{system: b.contextSystem})
	}
	for _, tool := range b.tools {
		builder.Tool(tool)
	}
	return builder.Build(ctx)
}

func nilImplementation(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

type ownedToolContributor interface {
	ownedTools() []abi.Tool
}

func contributedTools(plugin core.Plugin) []abi.Tool {
	if nilImplementation(plugin) {
		return nil
	}
	if contributor, ok := plugin.(ownedToolContributor); ok {
		return contributor.ownedTools()
	}
	return nil
}

// NewSecurityPlugin is the product recipe over the extension security wrapper. Only
// explicitly supplied tools and this harness's concrete owned contributions are
// trusted; arbitrary Plugin metadata cannot self-authorize an implementation.
func NewSecurityPlugin(guard *security.Guard, tools []abi.Tool, plugins ...core.Plugin) core.Plugin {
	trusted := append([]abi.Tool(nil), tools...)
	for _, plugin := range plugins {
		trusted = append(trusted, contributedTools(plugin)...)
	}
	return securityplugin.NewSecurityPlugin(guard, trusted)
}

// NewDemo is an explicitly local fixture: the model deterministically calls a
// harmless echo tool, then reads its committed result. It is not a paid model.
func NewDemo(ctx context.Context) (Runner, error) {
	return NewDemoSession(ctx, core.NewMemorySession("demo-session"))
}

// NewDemoSession binds the supplied native authority; no hardcoded session ID or
// presentation transcript is substituted by the harness.
func NewDemoSession(ctx context.Context, session abi.ConversationLog, plugins ...core.Plugin) (Runner, error) {
	builder := NewDemoBuilder(session)
	for _, plugin := range plugins {
		builder.Plugin(plugin)
	}
	return builder.Build(ctx)
}
func NewDemoBuilder(session abi.ConversationLog) *Builder {
	return NewBuilder(demoModel{}, session).Tool(echoTool{})
}

func NewOpenAI(ctx context.Context, config provider.Config) (Runner, error) {
	return NewOpenAISession(ctx, config, core.NewMemorySession("live-session"))
}

func NewOpenAISession(ctx context.Context, config provider.Config, session abi.ConversationLog, plugins ...core.Plugin) (Runner, error) {
	builder, err := NewOpenAIBuilder(config, session)
	if err != nil {
		return nil, err
	}
	for _, plugin := range plugins {
		builder.Plugin(plugin)
	}
	return builder.Build(ctx)
}
func NewOpenAIBuilder(config provider.Config, session abi.ConversationLog) (*Builder, error) {
	model, err := provider.NewOpenAIChat(config)
	if err != nil {
		return nil, err
	}
	return NewBuilder(model, session), nil
}
