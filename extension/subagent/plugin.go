// INPUT: context/JSON/errors/reflect/sync/time, agent/abi/core/context/scope/security, kernel/abi and llm/wire.
// OUTPUT: Config/Plugin/New/Tool, stable catalog context, scope lifecycle (resetting the live child list per run) and retryable Close/CleanupComplete.
// POS: [L4 extension] Optional recursive agent Tool Plugin binds actual runtime state without inheriting root tools or logs.
package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"time"

	"github.com/QuincySx/Alva/platform/storage"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/context/scope"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type Config struct {
	SessionID                                               string
	Factory                                                 ChildFactory
	Guard                                                   *security.Guard
	References                                              agentcontext.ReferenceBackend
	Timeout                                                 time.Duration
	MaxIterations, MaxDepth, MaxChildren, MaxParallelModels int
	Scope                                                   *scope.SpawnScope
	Budget                                                  *Budget
	Templates                                               TemplateRegistry
	Models                                                  ModelResolver
	Communications                                          *agentabi.CommunicationRegistry
}
type Plugin struct {
	mu       sync.Mutex
	config   Config
	tool     *agentTool
	scope    *scope.SpawnScope
	budget   *Budget
	state    *abi.AgentState
	runID    string
	ending   bool
	active   int
	idle     chan struct{}
	life     context.Context
	cancel   context.CancelFunc
	children map[*childOwner]struct{}
	// live holds the bound run's direct children for Children/StopChild.
	live   []*liveChild
	closed bool
}

func New(config Config) (*Plugin, error) {
	if config.SessionID == "" || storage.Missing(config.Factory) || config.Guard == nil || storage.Missing(config.References) || config.Timeout <= 0 || config.Timeout > 30*time.Minute || config.MaxIterations < 1 || config.MaxIterations > 256 || config.MaxDepth < 0 || config.MaxDepth > 8 {
		return nil, errors.New("explicit subagent session/factory/security/reference capabilities and finite limits required")
	}
	if config.Models != nil && storage.Missing(config.Models) || config.Templates != nil && storage.Missing(config.Templates) {
		return nil, errors.New("typed-nil optional subagent capability")
	}
	if config.MaxChildren == 0 {
		config.MaxChildren = 32
	}
	if config.MaxParallelModels == 0 {
		config.MaxParallelModels = 4
	}
	if _, err := NewBudget(config.MaxChildren, config.MaxParallelModels); err != nil {
		return nil, err
	}
	if config.Scope != nil && (config.Scope.SessionID() != config.SessionID || config.Budget == nil) {
		return nil, errors.New("recursive plugin requires actual child scope/session and shared budget")
	}
	p := &Plugin{config: config}
	p.tool = &agentTool{plugin: p}
	return p, nil
}
func (*Plugin) Name() string     { return "subagent" }
func (p *Plugin) Tool() abi.Tool { return p.tool }
func (p *Plugin) Register(_ context.Context, r *core.Registrar) error {
	if err := r.Tool(p.tool); err != nil {
		return err
	}
	if err := r.Middleware(p); err != nil {
		return err
	}
	return r.SystemPrompt("The agent tool explicitly delegates one task to an independent native child session. Tools are a strict subset of the actual direct parent's granted catalog; empty means no host tools. Each child has its own history/references/MCP journal and cannot read parent/ancestor/sibling logs. Child output arrives as a selected-output reference owned by this parent session, not full child history. Recursion, model streams and wall-clock budgets are finite; no background daemon, automatic replay, provider credential discovery or automatic Hub Worker creation is implied.")
}
func (p *Plugin) OnRunStart(ctx context.Context, runtime abi.RuntimeContext) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if runtime.State == nil || runtime.State.Session().ID() != p.config.SessionID || runtime.RunID == "" {
		return errors.New("subagent actual session/run mismatch")
	}
	// Capture actual parent instances before binding this run.
	tools := runtime.State.Tools().Snapshot().Tools
	if catalog, ok := p.config.Factory.(GrantCatalog); ok {
		var supported []abi.Tool
		for _, tool := range tools {
			for _, allowed := range catalog.GrantableTools() {
				if sameActualTool(tool, allowed) {
					supported = append(supported, tool)
					break
				}
			}
		}
		tools = supported
	}
	active := p.config.Scope
	if active == nil {
		var err error
		active, err = scope.NewRoot(runtime.State.Model(), tools, scope.Config{SessionID: p.config.SessionID, Timeout: p.config.Timeout, MaxIterations: p.config.MaxIterations, MaxDepth: p.config.MaxDepth})
		if err != nil {
			return err
		}
	}
	if active.Snapshot().Completed {
		return errors.New("completed child scope cannot run again")
	}
	budget := p.config.Budget
	if budget == nil {
		var err error
		budget, err = NewBudget(p.config.MaxChildren, p.config.MaxParallelModels)
		if err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.ending || p.active != 0 || len(p.children) > 0 {
		return errors.New("subagent owner is closed or still owns unfinished child cleanup")
	}
	if p.runID != "" {
		return errors.New("subagent Plugin already active")
	}
	p.scope = active
	p.budget = budget
	p.state = runtime.State
	p.runID = runtime.RunID
	p.live = nil
	p.ending = false
	p.life, p.cancel = context.WithCancel(ctx)
	return nil
}

func (p *Plugin) beginCall(ctx context.Context, execution abi.ToolExecutionContext) (context.Context, *scope.SpawnScope, *abi.AgentState, *Budget, string, func(), error) {
	p.mu.Lock()
	if p.closed || p.ending || p.scope == nil || p.state == nil || p.runID == "" || p.runID != execution.RunID || p.state.Session().ID() != p.config.SessionID {
		p.mu.Unlock()
		return nil, nil, nil, nil, "", nil, errors.New("subagent Plugin is not bound to this active parent run")
	}
	active, state, budget, runID, life := p.scope, p.state, p.budget, p.runID, p.life
	if p.active == 0 {
		p.idle = make(chan struct{})
	}
	p.active++
	p.mu.Unlock()
	opCtx, cancel := context.WithCancel(ctx)
	var stopLife func() bool
	if life != nil {
		stopLife = context.AfterFunc(life, cancel)
		if life.Err() != nil {
			cancel()
		}
	}
	var once sync.Once
	finish := func() {
		once.Do(func() {
			if stopLife != nil {
				stopLife()
			}
			cancel()
			p.mu.Lock()
			p.active--
			if p.active == 0 {
				close(p.idle)
			}
			p.mu.Unlock()
		})
	}
	if err := opCtx.Err(); err != nil {
		finish()
		return nil, nil, nil, nil, "", nil, err
	}
	return opCtx, active, state, budget, runID, finish, nil
}

func sameActualTool(left, right abi.Tool) bool {
	return left != nil && right != nil && reflect.TypeOf(left) == reflect.TypeOf(right) && reflect.ValueOf(left).Comparable() && reflect.ValueOf(right).Comparable() && left == right
}
func (p *Plugin) grantableNames(active *scope.SpawnScope, state *abi.AgentState) []string {
	if active == nil {
		return nil
	}
	names := active.ParentToolNames()
	catalog, restricted := p.config.Factory.(GrantCatalog)
	if !restricted {
		return names
	}
	if state == nil {
		return nil
	}
	allowed := catalog.GrantableTools()
	var result []string
	for _, name := range names {
		actual, exists := state.Tools().Get(name)
		if !exists {
			continue
		}
		for _, tool := range allowed {
			if sameActualTool(actual, tool) {
				result = append(result, name)
				break
			}
		}
	}
	return result
}

// Advertise the current host restriction in this request's context, rather
// than changing the schema of an already registered executable instance.
func (p *Plugin) BeforeModel(_ context.Context, runtime abi.RuntimeContext, request *abi.ModelRequest) error {
	if _, restricted := p.config.Factory.(GrantCatalog); !restricted {
		return nil
	}
	p.mu.Lock()
	active, state, runID := p.scope, p.state, p.runID
	p.mu.Unlock()
	if state == nil || runtime.State != state || runtime.RunID != runID {
		return errors.New("subagent catalog is not bound to this active run")
	}
	names := p.grantableNames(active, state)
	if names == nil {
		names = []string{}
	}
	data, err := json.Marshal(names)
	if err != nil {
		return err
	}
	if len(data) > 32<<10 {
		return errors.New("subagent delegation catalog exceeds 32 KiB")
	}
	message := wire.TextMessage(wire.RoleSystem, "The agent tool may delegate only these current direct-parent host tool names: "+string(data)+". An empty array grants no host tools. This context describes availability, not permission to execute effects.")
	// Preserve the configured stable system prefix and conversation tail. A
	// system contribution must not displace the latest user/tool message.
	prefix := 0
	for prefix < len(request.Messages) && request.Messages[prefix].Role == wire.RoleSystem {
		prefix++
	}
	messages := make([]wire.Message, 0, len(request.Messages)+1)
	messages = append(messages, request.Messages[:prefix]...)
	messages = append(messages, message)
	request.Messages = append(messages, request.Messages[prefix:]...)
	return nil
}
func (p *Plugin) OnRunEnd(ctx context.Context, runtime abi.RuntimeContext, _ error) error {
	p.mu.Lock()
	if p.runID == "" || p.runID != runtime.RunID {
		p.mu.Unlock()
		return nil
	}
	p.ending = true
	if p.cancel != nil {
		p.cancel()
	}
	active, idle := p.active, p.idle
	p.mu.Unlock()
	var waitErr error
	if active != 0 {
		select {
		case <-idle:
		case <-ctx.Done():
			waitErr = ctx.Err()
		}
	}
	err := errors.Join(waitErr, p.closeChildren(ctx))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.runID == runtime.RunID && p.active == 0 && waitErr == nil {
		if p.scope != nil {
			p.scope.Complete()
		}
		p.runID = ""
		p.state = nil
		p.life = nil
		p.cancel = nil
		p.ending = false
	}
	return err
}
