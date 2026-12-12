package telemetry

import "github.com/QuincySx/Alva/sdk/llm/wire"

// RequestProfile describes the effective logical request after BeforeModel.
// Text counts are UTF-8 bytes of the named fields, without JSON framing.
// SchemaBytes covers the ordered, encoded wire definitions used by the
// fingerprint. No prompt, argument, schema body or reference is retained.
type RequestProfile struct {
	Names          []string `json:"tool_names,omitempty"`
	SchemaBytes    int      `json:"tool_schema_bytes"`
	SystemBytes    int      `json:"system_text_bytes"`
	UserBytes      int      `json:"user_text_bytes"`
	AssistantBytes int      `json:"assistant_text_bytes"`
	ReasoningBytes int      `json:"reasoning_text_bytes"`
	ArgumentBytes  int      `json:"tool_argument_bytes"`
	ResultBytes    int      `json:"tool_result_text_bytes"`
	References     int      `json:"references"`
}

func (p *RequestProfile) definition(name string, encoded int) {
	p.SchemaBytes += encoded
	// Keep at most 64 ordinary identifiers in declaration order. The count
	// and fingerprint still cover every definition.
	if len(p.Names) < 64 && ValidToolIdentifier(name) {
		p.Names = append(p.Names, name)
	}
}

// ValidToolIdentifier restricts the audit list to short displayable names.
func ValidToolIdentifier(name string) bool {
	if len(name) == 0 || len(name) > 96 {
		return false
	}
	for _, b := range name {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.' || b == ':') {
			return false
		}
	}
	return true
}

func (p *RequestProfile) message(m wire.Message) {
	for i := range m.Content {
		b := &m.Content[i]
		switch b.Kind {
		case wire.ContentText:
			switch m.Role {
			case wire.RoleSystem:
				p.SystemBytes += len(b.Text)
			case wire.RoleUser:
				p.UserBytes += len(b.Text)
			case wire.RoleAssistant:
				p.AssistantBytes += len(b.Text)
			case wire.RoleTool:
				p.ResultBytes += len(b.Text)
			}
		case wire.ContentToolCall:
			if b.ToolCall != nil {
				p.ArgumentBytes += len(b.ToolCall.Arguments)
			}
		case wire.ContentToolResult:
			if b.ToolResult != nil {
				for j := range b.ToolResult.Content {
					result := &b.ToolResult.Content[j]
					if result.Kind == wire.ContentText {
						p.ResultBytes += len(result.Text)
					}
					if result.Kind == wire.ContentReference {
						p.References++
					}
				}
			}
		case wire.ContentReasoning:
			if b.Reasoning != nil {
				p.ReasoningBytes += len(b.Reasoning.Text)
			}
		case wire.ContentReference:
			p.References++
		}
	}
}
