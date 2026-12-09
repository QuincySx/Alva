package toolvalidation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

const maxSchemaBytes = 1 << 20
const maxArgumentBytes = 4 << 20
const maxCachedSchemas = 128
const maxDiagnosticReasons = 6
const maxKeyNameBytes = 64

type compiledSchema struct {
	schema            *jsonschema.Schema
	allowedProperties []string
}

// Plugin is the default harness policy and is also usable with core.Builder.
// It never fetches remote schemas, coerces arguments or inserts defaults.
type Plugin struct {
	mu      sync.Mutex
	schemas map[[32]byte]*compiledSchema
}

func New() *Plugin           { return &Plugin{schemas: make(map[[32]byte]*compiledSchema)} }
func (*Plugin) Name() string { return "tool-validation" }
func (p *Plugin) Register(_ context.Context, r *core.Registrar) error {
	// Validate after ordinary preparation, then recheck the frozen execution.
	return r.Middleware(p, 10000)
}

func (p *Plugin) Finalize(ctx context.Context, late core.LateContext) ([]abi.Tool, error) {
	for _, definition := range late.ToolDefinitions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, err := p.compile(definition.Parameters); err != nil {
			return nil, fmt.Errorf("tool %q schema: %w", definition.Name, err)
		}
	}
	return nil, nil
}

func (p *Plugin) OnRunStart(ctx context.Context, runtime abi.RuntimeContext) error {
	// Includes tools returned by finalizers, which are intentionally absent
	// from the read-only Register snapshot seen by other finalizers.
	for _, tool := range runtime.State.Tools().Snapshot().Tools {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := p.compile(tool.ParametersSchema()); err != nil {
			return fmt.Errorf("tool %q schema: %w", tool.Name(), err)
		}
	}
	return nil
}

func (p *Plugin) PrepareTool(ctx context.Context, preparation abi.ToolPreparationContext, call wire.ToolCall) (abi.ToolPreparation, error) {
	tool := preparation.ActualTool
	if tool == nil {
		return abi.ToolPreparation{}, nil
	} // Kernel owns unknown-tool results.
	valid, reason, err := p.validateDetailed(ctx, tool, call)
	if err != nil || valid {
		return abi.ToolPreparation{}, err
	}
	return abi.ToolPreparation{Result: &wire.ToolResult{CallID: call.ID, IsError: true, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: reason}}}}, nil
}

func (p *Plugin) BeforeTool(ctx context.Context, execution abi.ToolExecutionContext, call wire.ToolCall) error {
	if execution.ActualTool == nil {
		return nil
	}
	valid, reason, err := p.validateDetailed(ctx, execution.ActualTool, call)
	if err != nil {
		return err
	}
	if !valid {
		return &abi.ToolBlockedError{Reason: reason}
	}
	return nil
}

func (p *Plugin) validate(ctx context.Context, tool abi.Tool, call wire.ToolCall) (bool, error) {
	valid, _, err := p.validateDetailed(ctx, tool, call)
	return valid, err
}

func (p *Plugin) validateDetailed(ctx context.Context, tool abi.Tool, call wire.ToolCall) (bool, string, error) {
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	compiled, err := p.compile(tool.ParametersSchema())
	if err != nil {
		return false, "", fmt.Errorf("tool %q schema: %w", call.Name, err)
	}
	if len(call.Arguments) > maxArgumentBytes {
		return false, "Tool arguments do not match the declared schema: payload exceeds maximum size.", nil
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
	decoder.UseNumber()
	if !wire.ValidJSON(call.Arguments) || decoder.Decode(&value) != nil {
		return false, "Tool arguments do not match the declared schema: arguments must be valid JSON.", nil
	}
	if !boundedNumbers(value) {
		return false, "Tool arguments do not match the declared schema: numeric literal exceeds allowed bounds.", nil
	}
	validationErr := compiled.schema.Validate(value)
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	if validationErr == nil {
		return true, "", nil
	}
	return false, formatStructuralReason(validationErr, compiled.allowedProperties), nil
}

func (p *Plugin) compile(raw json.RawMessage) (*compiledSchema, error) {
	if len(raw) > maxSchemaBytes || !wire.ValidJSON(raw) {
		return nil, errors.New("schema must be valid JSON within 1 MiB")
	}
	key := sha256.Sum256(raw)
	p.mu.Lock()
	defer p.mu.Unlock()
	if cached := p.schemas[key]; cached != nil {
		return cached, nil
	}
	// Decode both schema and instance with UseNumber; schema bounds and enum
	// values must not round through float64 either.
	var source any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&source); err != nil {
		return nil, err
	}
	if !boundedNumbers(source) {
		return nil, errors.New("schema numeric work budget exceeded")
	}
	var allowedProps []string
	if object, ok := source.(map[string]any); ok {
		if dialect, present := object["$schema"]; present {
			switch dialect {
			case "http://json-schema.org/draft-07/schema#", "https://json-schema.org/draft-07/schema#", "https://json-schema.org/draft/2020-12/schema":
			default:
				return nil, errors.New("unsupported JSON schema dialect")
			}
		}
		if props, ok := object["properties"].(map[string]any); ok && len(props) > 0 && len(props) <= 32 {
			allowedProps = make([]string, 0, len(props))
			for name := range props {
				allowedProps = append(allowedProps, safeKeyLabel(name))
			}
			slices.Sort(allowedProps)
		}
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(denyLoader{})
	const resource = "https://alva.invalid/tool-schema"
	if err := compiler.AddResource(resource, source); err != nil {
		return nil, errors.New("invalid JSON schema resource")
	}
	resolved, err := compiler.Compile(resource)
	if err != nil {
		return nil, errors.New("invalid or unresolved JSON schema")
	}
	entry := &compiledSchema{schema: resolved, allowedProperties: allowedProps}
	if len(p.schemas) >= maxCachedSchemas {
		clear(p.schemas)
	}
	if p.schemas == nil {
		p.schemas = make(map[[32]byte]*compiledSchema)
	}
	p.schemas[key] = entry
	return entry, nil
}

// formatStructuralReason summarizes schema violations using only field paths,
// missing/unexpected key names, and constraint keywords. It never echoes any
// argument values.
func formatStructuralReason(err error, allowedProps []string) string {
	const base = "Tool arguments do not match the declared schema."
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return base
	}
	var reasons []string
	seen := map[string]bool{}
	hasTopLevelPropIssue := false
	var walk func(node *jsonschema.ValidationError)
	walk = func(node *jsonschema.ValidationError) {
		if node == nil || len(reasons) >= maxDiagnosticReasons {
			return
		}
		if len(node.Causes) > 0 {
			for _, cause := range node.Causes {
				walk(cause)
			}
			return
		}
		msg, topPropIssue := describeErrorKind(node.InstanceLocation, node.ErrorKind)
		if topPropIssue {
			hasTopLevelPropIssue = true
		}
		if msg != "" && !seen[msg] {
			seen[msg] = true
			reasons = append(reasons, msg)
		}
	}
	walk(ve)
	if len(reasons) == 0 {
		return base
	}
	summary := "Tool arguments do not match the declared schema: " + strings.Join(reasons, "; ")
	if hasTopLevelPropIssue && len(allowedProps) > 0 {
		summary += " (allowed properties: " + strings.Join(allowedProps, ", ") + ")"
	}
	return summary + "."
}

func describeErrorKind(location []string, k jsonschema.ErrorKind) (string, bool) {
	loc := formatLocation(location)
	topLevel := len(location) == 0
	switch v := k.(type) {
	case *kind.Required:
		names := formatKeyList(v.Missing)
		if len(names) == 0 {
			return "", false
		}
		if topLevel {
			return "missing required property " + strings.Join(names, ", "), true
		}
		return loc + " missing required property " + strings.Join(names, ", "), false
	case *kind.AdditionalProperties:
		names := formatKeyList(v.Properties)
		if len(names) == 0 {
			return "", false
		}
		if topLevel {
			return "unexpected property " + strings.Join(names, ", "), true
		}
		return loc + " has unexpected property " + strings.Join(names, ", "), false
	case *kind.Type:
		want := strings.Join(v.Want, "|")
		if loc == "" {
			return fmt.Sprintf("arguments must be %s (got %s)", want, v.Got), false
		}
		return fmt.Sprintf("%s must be %s (got %s)", loc, want, v.Got), false
	case *kind.MinLength:
		return formatConstraint(loc, fmt.Sprintf("minLength (%d)", v.Want)), false
	case *kind.MaxLength:
		return formatConstraint(loc, fmt.Sprintf("maxLength (%d)", v.Want)), false
	case *kind.MinItems:
		return formatConstraint(loc, fmt.Sprintf("minItems (%d)", v.Want)), false
	case *kind.MaxItems:
		return formatConstraint(loc, fmt.Sprintf("maxItems (%d)", v.Want)), false
	case *kind.Minimum:
		return formatConstraint(loc, "minimum"), false
	case *kind.Maximum:
		return formatConstraint(loc, "maximum"), false
	case *kind.ExclusiveMinimum:
		return formatConstraint(loc, "exclusiveMinimum"), false
	case *kind.ExclusiveMaximum:
		return formatConstraint(loc, "exclusiveMaximum"), false
	case *kind.MultipleOf:
		return formatConstraint(loc, "multipleOf"), false
	case *kind.Enum:
		return formatConstraint(loc, "enum"), false
	case *kind.Const:
		return formatConstraint(loc, "const"), false
	case *kind.Pattern:
		return formatConstraint(loc, "pattern"), false
	case *kind.Format:
		return formatConstraint(loc, "format"), false
	case *kind.UniqueItems:
		return formatConstraint(loc, "uniqueItems"), false
	default:
		if k == nil {
			return "", false
		}
		kw := strings.Join(k.KeywordPath(), "/")
		if kw == "" {
			return "", false
		}
		return formatConstraint(loc, kw), false
	}
}

func formatConstraint(loc, constraint string) string {
	if loc == "" {
		return "violates " + constraint
	}
	return loc + " violates " + constraint
}

func formatLocation(location []string) string {
	if len(location) == 0 {
		return ""
	}
	parts := make([]string, 0, min(len(location), 8))
	for i := 0; i < len(location) && i < 8; i++ {
		parts = append(parts, safeKeyLabel(location[i]))
	}
	return `property "` + strings.Join(parts, ".") + `"`
}

func formatKeyList(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	sorted := slices.Clone(names)
	slices.Sort(sorted)
	limit := min(len(sorted), 8)
	out := make([]string, 0, limit)
	for i := range limit {
		out = append(out, strconv.Quote(safeKeyLabel(sorted[i])))
	}
	return out
}

func safeKeyLabel(name string) string {
	if len(name) > maxKeyNameBytes {
		name = name[:maxKeyNameBytes] + "…"
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, name)
}

type denyLoader struct{}

func (denyLoader) Load(string) (any, error) {
	return nil, errors.New("external schema loading is disabled")
}

// Bound rational-number work before passing untrusted instances to the schema
// engine. Large exact integers remain json.Number and never round through JS.
func boundedNumbers(value any) bool {
	switch v := value.(type) {
	case json.Number:
		if len(v) > 4096 {
			return false
		}
		if i := strings.IndexAny(string(v), "eE"); i >= 0 {
			exponent, err := strconv.Atoi(string(v)[i+1:])
			if err != nil || exponent < -4096 || exponent > 4096 {
				return false
			}
		}
	case map[string]any:
		for _, child := range v {
			if !boundedNumbers(child) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !boundedNumbers(child) {
				return false
			}
		}
	}
	return true
}
