package harness

import (
	"context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/memory"
	"github.com/QuincySx/Alva/sdk/kernel/bus"
)

type MemoryPlugin struct{ service *memory.Service }

func NewMemoryPlugin() *MemoryPlugin {
	return &MemoryPlugin{service: memory.NewService(memory.NewInMemoryBackend(), memory.NoopEmbeddingProvider{})}
}
func (*MemoryPlugin) Name() string { return PluginMemory }
func (p *MemoryPlugin) Register(_ context.Context, r *core.Registrar) error {
	return bus.Provide(r.BusWriter(), p.service)
}

type SystemContextPlugin struct{}

func (SystemContextPlugin) Name() string { return PluginSystemContext }
func (SystemContextPlugin) Register(_ context.Context, r *core.Registrar) error {
	return r.SystemPrompt("Alva Go. Use only the tools and capabilities actually present in this session; never claim unexecuted tools, approvals, or persisted changes. Stored context references are not full raw content — retrieve them with context_read or context_search only when relevant.")
}
