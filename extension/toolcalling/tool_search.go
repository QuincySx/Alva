package toolcalling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// MaxDirectTools caps the number of tools exposed directly in a single plugin
// or catalog before requiring Two-Stage Discovery (list_tools + call_tool).
const MaxDirectTools = 48

// CatalogToolEntry describes one discoverable tool in a category.
type CatalogToolEntry struct {
	Name        string         `json:"name"`
	Category    string         `json:"category"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	RuleKeys    []string       `json:"rules,omitempty"`
	AlwaysLoad  bool           `json:"alwaysLoad,omitempty"`
	Handler     func(ctx context.Context, args map[string]any) (any, error) `json:"-"`
}

// TwoStageCatalog implements both:
//  1. Prefix-cache-safe Monotonic ToolSearch (core tools stay fixed; newly
//     discovered tools append monotonically and blind calls to unloaded tools
//     auto-load and return a self-healing retry hint);
//  2. Two-Stage Discovery (list_tools(category?) + call_tool(name, args)) with
//     deduplicated category RULES delivered alongside tool definitions so
//     models never blow up context on 50+ endpoint-level tools.
type TwoStageCatalog struct {
	mu           sync.RWMutex
	tools        map[string]CatalogToolEntry
	order        []string
	rules        map[string]string
	loadedOrder  []string
	loadedSet    map[string]bool
	categoryList []string
}

func NewTwoStageCatalog() *TwoStageCatalog {
	return &TwoStageCatalog{
		tools:     make(map[string]CatalogToolEntry),
		rules:     make(map[string]string),
		loadedSet: make(map[string]bool),
	}
}

// RegisterRule stores a reusable category rule body referenced by RuleKeys.
func (c *TwoStageCatalog) RegisterRule(key, body string) {
	key = strings.TrimSpace(key)
	body = strings.TrimSpace(body)
	if key == "" || body == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rules[key] = body
}

// RegisterTool adds a tool to the catalog. AlwaysLoad tools are immediately
// appended to the monotonic active set.
func (c *TwoStageCatalog) RegisterTool(entry CatalogToolEntry) error {
	entry.Name = strings.TrimSpace(entry.Name)
	entry.Category = strings.TrimSpace(entry.Category)
	if entry.Name == "" {
		return errors.New("tool name is required")
	}
	if entry.Category == "" {
		entry.Category = "general"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.tools[entry.Name]; !exists {
		c.order = append(c.order, entry.Name)
	}
	c.tools[entry.Name] = entry
	if entry.AlwaysLoad && !c.loadedSet[entry.Name] {
		c.loadedSet[entry.Name] = true
		c.loadedOrder = append(c.loadedOrder, entry.Name)
	}
	c.rebuildCategoriesLocked()
	return nil
}

func (c *TwoStageCatalog) rebuildCategoriesLocked() {
	seen := map[string]bool{}
	var cats []string
	for _, name := range c.order {
		cat := c.tools[name].Category
		if !seen[cat] {
			seen[cat] = true
			cats = append(cats, cat)
		}
	}
	sort.Strings(cats)
	c.categoryList = cats
}

// RequiresTwoStage reports whether the registered tool count exceeds the hard
// direct-declaration cap (MaxDirectTools = 48).
func (c *TwoStageCatalog) RequiresTwoStage() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.tools) > MaxDirectTools
}

// ActiveToolNames returns the monotonically growing list of loaded tool names
// in exact insertion order (preserving Prompt Prefix Cache ordering across turns).
func (c *TwoStageCatalog) ActiveToolNames() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]string(nil), c.loadedOrder...)
}

// LoadTool monotonically loads a registered tool by name (never removes or
// reorders previously loaded tools).
func (c *TwoStageCatalog) LoadTool(name string) bool {
	name = strings.TrimSpace(name)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.tools[name]; !ok {
		return false
	}
	if !c.loadedSet[name] {
		c.loadedSet[name] = true
		c.loadedOrder = append(c.loadedOrder, name)
	}
	return true
}

// HandleBlindCall catches a model's call to a registered-but-unloaded tool,
// monotonically loads it, and returns a clean self-healing hint so the model
// can immediately retry with the same input.
func (c *TwoStageCatalog) HandleBlindCall(name string) (loaded bool, retryHint string) {
	if !c.LoadTool(name) {
		return false, ""
	}
	return true, fmt.Sprintf("Tool %q was not loaded yet; it is loaded now. Call it again with the same input.", strings.TrimSpace(name))
}

// CategoryOverview summarizes one category when list_tools is called without category.
type CategoryOverview struct {
	Category string `json:"category"`
	Count    int    `json:"count"`
}

// ListToolsResponse is the standard two-stage discovery payload.
type ListToolsResponse struct {
	Categories []CategoryOverview `json:"categories,omitempty"`
	Category   string             `json:"category,omitempty"`
	Tools      []CatalogToolEntry `json:"tools,omitempty"`
	Rules      map[string]string  `json:"rules,omitempty"`
}

// ListTools implements the standard `list_tools(category?)` meta-tool.
// Without category it returns a compact category overview; with category it
// returns all tools in that category PLUS deduplicated category RULES in the
// same response so the model reads rules before calling.
func (c *TwoStageCatalog) ListTools(category string) (ListToolsResponse, error) {
	category = strings.TrimSpace(category)
	c.mu.RLock()
	defer c.mu.RUnlock()

	if category == "" {
		counts := map[string]int{}
		for _, name := range c.order {
			counts[c.tools[name].Category]++
		}
		overview := make([]CategoryOverview, 0, len(c.categoryList))
		for _, cat := range c.categoryList {
			overview = append(overview, CategoryOverview{Category: cat, Count: counts[cat]})
		}
		return ListToolsResponse{Categories: overview}, nil
	}

	var matched []CatalogToolEntry
	rules := map[string]string{}
	for _, name := range c.order {
		entry := c.tools[name]
		if entry.Category != category {
			continue
		}
		matched = append(matched, entry)
		for _, rk := range entry.RuleKeys {
			if body, ok := c.rules[rk]; ok {
				rules[rk] = body
			}
		}
	}
	if len(matched) == 0 {
		return ListToolsResponse{}, fmt.Errorf("unknown category %q; available categories: %s", category, strings.Join(c.categoryList, ", "))
	}
	return ListToolsResponse{
		Category: category,
		Tools:    matched,
		Rules:    rules,
	}, nil
}

// CallTool implements the standard `call_tool(name, args)` meta-tool.
// On unknown tool names it hints available categories; on missing required args
// it returns the exact schema and applicable rules for single-turn self-correction.
func (c *TwoStageCatalog) CallTool(ctx context.Context, name string, args map[string]any) (any, error) {
	name = strings.TrimSpace(name)
	c.mu.RLock()
	entry, ok := c.tools[name]
	cats := append([]string(nil), c.categoryList...)
	entryRules := map[string]string{}
	if ok {
		for _, rk := range entry.RuleKeys {
			if body, exists := c.rules[rk]; exists {
				entryRules[rk] = body
			}
		}
	}
	c.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("unknown tool %q; call list_tools(category) from [%s]", name, strings.Join(cats, ", "))
	}
	if missing := missingRequiredArgs(entry.Parameters, args); len(missing) > 0 {
		schemaBytes, _ := json.Marshal(entry.Parameters)
		ruleBytes, _ := json.Marshal(entryRules)
		return nil, fmt.Errorf("invalid arguments for %q: missing required %v; schema=%s; rules=%s", name, missing, string(schemaBytes), string(ruleBytes))
	}
	if entry.Handler == nil {
		return nil, fmt.Errorf("tool %q has no handler bound", name)
	}
	c.LoadTool(name)
	return entry.Handler(ctx, args)
}

func missingRequiredArgs(schema map[string]any, args map[string]any) []string {
	if schema == nil {
		return nil
	}
	reqRaw, ok := schema["required"]
	if !ok {
		return nil
	}
	var required []string
	switch v := reqRaw.(type) {
	case []string:
		required = v
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				required = append(required, s)
			}
		}
	}
	var missing []string
	for _, field := range required {
		if args == nil {
			missing = append(missing, field)
			continue
		}
		if _, present := args[field]; !present {
			missing = append(missing, field)
		}
	}
	return missing
}

// MetaTools exposes the Two-Stage Discovery catalog as two native abi.Tool
// implementations (`list_tools` and `call_tool`) that can be registered on any
// core.Builder to keep prompt tool schemas tiny while preserving full capability.
func (c *TwoStageCatalog) MetaTools() []abi.Tool {
	return []abi.Tool{
		&catalogMetaTool{
			name:        "list_tools",
			description: "List available tool categories, or pass category to inspect tool names, schemas, and category rules.",
			schema:      json.RawMessage(`{"type":"object","properties":{"category":{"type":"string","description":"Optional category name to expand."}}}`),
			readOnly:    true,
			exec: func(_ context.Context, raw json.RawMessage) (string, error) {
				var in struct {
					Category string `json:"category"`
				}
				if len(raw) > 0 {
					_ = json.Unmarshal(raw, &in)
				}
				resp, err := c.ListTools(in.Category)
				if err != nil {
					return "", err
				}
				b, err := json.Marshal(resp)
				return string(b), err
			},
		},
		&catalogMetaTool{
			name:        "call_tool",
			description: "Invoke any discovered tool by exact name and JSON arguments object.",
			schema:      json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"args":{"type":"object"}},"required":["name"]}`),
			readOnly:    false,
			exec: func(ctx context.Context, raw json.RawMessage) (string, error) {
				var in struct {
					Name string         `json:"name"`
					Args map[string]any `json:"args"`
				}
				if err := json.Unmarshal(raw, &in); err != nil {
					return "", err
				}
				out, err := c.CallTool(ctx, in.Name, in.Args)
				if err != nil {
					return "", err
				}
				b, err := json.Marshal(out)
				return string(b), err
			},
		},
	}
}

// DirectTools exposes every registered catalog entry directly as an abi.Tool
// (for small catalogs <= MaxDirectTools or direct-vs-twostage ablation comparisons).
func (c *TwoStageCatalog) DirectTools() []abi.Tool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]abi.Tool, 0, len(c.order))
	for _, name := range c.order {
		entry := c.tools[name]
		schemaBytes := json.RawMessage(`{"type":"object","properties":{}}`)
		if entry.Parameters != nil {
			if b, err := json.Marshal(entry.Parameters); err == nil {
				schemaBytes = b
			}
		}
		toolName := entry.Name
		out = append(out, &catalogMetaTool{
			name:        entry.Name,
			description: entry.Description,
			schema:      schemaBytes,
			readOnly:    true,
			exec: func(ctx context.Context, raw json.RawMessage) (string, error) {
				var args map[string]any
				if len(raw) > 0 {
					_ = json.Unmarshal(raw, &args)
				}
				res, err := c.CallTool(ctx, toolName, args)
				if err != nil {
					return "", err
				}
				b, err := json.Marshal(res)
				return string(b), err
			},
		})
	}
	return out
}

type catalogMetaTool struct {
	name        string
	description string
	schema      json.RawMessage
	readOnly    bool
	exec        func(context.Context, json.RawMessage) (string, error)
}

func (t *catalogMetaTool) Name() string                      { return t.name }
func (t *catalogMetaTool) Description() string               { return t.description }
func (t *catalogMetaTool) ParametersSchema() json.RawMessage { return t.schema }
func (t *catalogMetaTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{ConcurrentSafe: t.readOnly}
}
func (t *catalogMetaTool) DescribeEffect(wire.ToolCall) abi.Effect {
	return abi.Effect{Description: t.description}
}
func (t *catalogMetaTool) IsReadOnly(wire.ToolCall) bool { return t.readOnly }
func (t *catalogMetaTool) Execute(ctx context.Context, _ abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	text, err := t.exec(ctx, call.Arguments)
	if err != nil {
		return wire.ToolResult{
			CallID:  call.ID,
			Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: err.Error()}},
			IsError: true,
		}, nil
	}
	return wire.ToolResult{
		CallID:  call.ID,
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: text}},
	}, nil
}
