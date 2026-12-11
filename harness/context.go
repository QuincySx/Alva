package harness

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/QuincySx/Alva/extension/files"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const resultInlineLimit = 4 << 10
const referenceStoreLimit = 8 << 20

// Explicit context budgeting is a replaceable harness default. The pure SDK
// opts in through Middleware(BudgetAdmission), independently of soft preparation.
type contextBudgetPlugin struct{ system *abi.ContextSystem }

func (contextBudgetPlugin) Name() string { return PluginContextBudget }
func (p contextBudgetPlugin) Register(_ context.Context, r *core.Registrar) error {
	return r.Middleware(agentcontext.BudgetAdmission{System: p.system})
}

type ContextRetrievalPlugin struct {
	sessionID string
	backend   agentcontext.ReferenceBackend
}

func NewContextRetrievalPlugin(sessionID string, backend agentcontext.ReferenceBackend) *ContextRetrievalPlugin {
	return &ContextRetrievalPlugin{sessionID: sessionID, backend: backend}
}
func (*ContextRetrievalPlugin) Name() string { return PluginContextRetrieval }
func (p *ContextRetrievalPlugin) ownedTools() []abi.Tool {
	return []abi.Tool{agentcontext.NewReferenceReadTool(p.backend, p.sessionID), agentcontext.NewReferenceSearchTool(p.backend, p.sessionID)}
}
func (p *ContextRetrievalPlugin) Register(_ context.Context, r *core.Registrar) error {
	if p.sessionID == "" || p.backend == nil {
		return errors.New("explicit actual-session reference backend required")
	}
	if err := r.Middleware(referenceProjection{sessionID: p.sessionID, backend: p.backend}); err != nil {
		return err
	}
	for _, tool := range p.ownedTools() {
		if err := r.Tool(tool); err != nil {
			return err
		}
	}
	return nil
}

type referenceProjection struct {
	sessionID string
	backend   agentcontext.ReferenceBackend
}

type callPosition struct{ message, block int }

const historicalArgumentsNotice = "Historical tool call with a recorded result. The reference contains the original arguments verbatim. Use context_read/context_search for any original fields needed in a new call."

var (
	estimatedReferenceStub = wire.Reference{
		URI:        "memory-ref://00000000000000000000000000000000/0000000000000000000000000000000000000000000000000000000000000000",
		MediaType:  "text/plain; charset=utf-8",
		SHA256:     "0000000000000000000000000000000000000000000000000000000000000000",
		Processing: "Complete UTF-8 text stored in bounded volatile session memory; lost at restart; reference only, no media processing",
	}
	estimatedRetainedArgsStub = func() json.RawMessage {
		data, _ := json.Marshal(struct {
			Reference wire.Reference `json:"alva_retained_arguments"`
			Notice    string         `json:"source_notice"`
		}{estimatedReferenceStub, historicalArgumentsNotice})
		return data
	}()
)

func executedToolCalls(messages []wire.Message) ([]callPosition, map[*wire.ToolResult]bool) {
	inlineFileResults := make(map[*wire.ToolResult]bool)
	pending := map[string][]callPosition{}
	var executed []callPosition
	for messageIndex, message := range messages {
		for blockIndex, block := range message.Content {
			if message.Role == wire.RoleAssistant && block.ToolCall != nil {
				pending[block.ToolCall.ID] = append(pending[block.ToolCall.ID], callPosition{messageIndex, blockIndex})
			}
			if message.Role == wire.RoleTool && block.ToolResult != nil {
				matches := pending[block.ToolResult.CallID]
				if len(matches) == 1 {
					pos := matches[0]
					executed = append(executed, pos)
					if files.IsInlineFileResult(messages[pos.message].Content[pos.block].ToolCall.Name, block.ToolResult) {
						inlineFileResults[block.ToolResult] = true
					}
				}
				delete(pending, block.ToolResult.CallID)
			}
		}
	}
	return executed, inlineFileResults
}

// projectedForEstimate returns a shallow copy of messages with blocks that
// referenceProjection will replace substituted by representative reference
// stubs, without storing bytes or mutating the caller's slice.
func projectedForEstimate(messages []wire.Message) []wire.Message {
	executed := make(map[callPosition]bool)
	positions, inlineFileResults := executedToolCalls(messages)
	for _, pos := range positions {
		call := messages[pos.message].Content[pos.block].ToolCall
		if len(call.Arguments) > resultInlineLimit && !files.IsInlineFileCall(call) {
			executed[pos] = true
		}
	}
	var out []wire.Message
	ensureOut := func() {
		if out == nil {
			out = append([]wire.Message(nil), messages...)
		}
	}
	for messageIndex, message := range messages {
		var content []wire.ContentBlock
		ensureContent := func() {
			if content == nil {
				ensureOut()
				content = append([]wire.ContentBlock(nil), message.Content...)
				out[messageIndex].Content = content
			}
		}
		for blockIndex, block := range message.Content {
			if message.Role == wire.RoleAssistant && block.ToolCall != nil && executed[callPosition{messageIndex, blockIndex}] {
				ensureContent()
				callCopy := *block.ToolCall
				callCopy.Arguments = estimatedRetainedArgsStub
				content[blockIndex].ToolCall = &callCopy
				continue
			}
			if message.Role != wire.RoleTool || block.ToolResult == nil || inlineFileResults[block.ToolResult] {
				continue
			}
			textBytes := 0
			hasMedia := false
			for _, result := range block.ToolResult.Content {
				switch result.Kind {
				case wire.ContentText:
					textBytes += len(result.Text)
				case wire.ContentImage, wire.ContentAudio, wire.ContentVideo:
					hasMedia = true
				}
			}
			if !hasMedia && textBytes <= resultInlineLimit {
				continue
			}
			var resultContent []wire.ContentBlock
			for resultIndex, result := range block.ToolResult.Content {
				var stub *wire.Reference
				switch result.Kind {
				case wire.ContentImage, wire.ContentAudio, wire.ContentVideo:
					ref := estimatedReferenceStub
					ref.Processing = "Complete tool " + string(result.Kind) + " DTO retained as JSON, including original bytes/URL and supplied provenance. Not decoded, compressed, fetched, selected or delivered as media. Use bounded text retrieval for metadata; explicit media selection is separate."
					stub = &ref
				case wire.ContentText:
					if textBytes > resultInlineLimit && result.Text != "" {
						ref := estimatedReferenceStub
						ref.Bytes = int64(len(result.Text))
						stub = &ref
					}
				}
				if stub != nil {
					if resultContent == nil {
						ensureContent()
						resCopy := *block.ToolResult
						resultContent = append([]wire.ContentBlock(nil), block.ToolResult.Content...)
						resCopy.Content = resultContent
						content[blockIndex].ToolResult = &resCopy
					}
					resultContent[resultIndex] = wire.ContentBlock{Kind: wire.ContentReference, Reference: stub}
				}
			}
		}
	}
	if out == nil {
		return messages
	}
	return out
}

func (referenceProjection) Name() string { return "reference-first-context" }
func (p referenceProjection) BeforeModel(ctx context.Context, runtime abi.RuntimeContext, request *abi.ModelRequest) error {
	if runtime.State == nil || runtime.State.Session().ID() != p.sessionID {
		return errors.New("reference projection does not belong to this runtime session")
	}
	// A historical assistant call is eligible only when its following result is
	// present. Never rewrite an unresolved/current invocation's arguments.
	positions, inlineFileResults := executedToolCalls(request.Messages)
	for _, location := range positions {
		call := request.Messages[location.message].Content[location.block].ToolCall
		if len(call.Arguments) <= resultInlineLimit || files.IsInlineFileCall(call) {
			continue
		}
		if !json.Valid(call.Arguments) {
			return errors.New("invalid historical tool arguments cannot be projected")
		}
		reference, err := p.backend.StoreText(ctx, string(call.Arguments))
		if err != nil {
			return err
		}
		data, err := json.Marshal(struct {
			Reference wire.Reference `json:"alva_retained_arguments"`
			Notice    string         `json:"source_notice"`
		}{reference, historicalArgumentsNotice})
		if err != nil {
			return err
		}
		call.Arguments = data
	}
	for index := range request.Messages {
		if err := ctx.Err(); err != nil {
			return err
		}
		message := &request.Messages[index]
		if message.Role != wire.RoleTool {
			continue
		}
		for blockIndex := range message.Content {
			block := &message.Content[blockIndex]
			if block.ToolResult == nil || inlineFileResults[block.ToolResult] {
				continue
			}
			textBytes := 0
			for _, result := range block.ToolResult.Content {
				if result.Kind == wire.ContentText {
					textBytes += len(result.Text)
				}
			}
			for resultIndex := range block.ToolResult.Content {
				result := &block.ToolResult.Content[resultIndex]
				switch result.Kind {
				case wire.ContentImage, wire.ContentAudio, wire.ContentVideo:
					if err := p.projectMedia(ctx, result); err != nil {
						return err
					}
				case wire.ContentText:
					if textBytes <= resultInlineLimit || result.Text == "" {
						continue
					}
					if len(result.Text) > referenceStoreLimit {
						return errors.New("tool text exceeds 8 MiB reference projection budget; not delivered")
					}
					reference, err := p.backend.StoreText(ctx, result.Text)
					if err != nil {
						return err
					}
					*result = wire.ContentBlock{Kind: wire.ContentReference, Reference: &reference}
				}
			}
		}
	}
	return nil
}

func (p referenceProjection) projectMedia(ctx context.Context, block *wire.ContentBlock) error {
	if err := block.Validate(); err != nil {
		return err
	}
	// Check byte-bearing fields before base64/JSON allocation. Large files still
	// belong in native artifacts; a tool must return their references directly.
	bytes := 0
	account := func(payload wire.MediaPayload) {
		bytes += len(payload.Data) + len(payload.URL)
	}
	if block.Image != nil {
		account(block.Image.Payload)
	}
	if block.Audio != nil {
		account(block.Audio.Payload)
	}
	if block.Video != nil {
		if len(block.Video.Frames) > 128 {
			return errors.New("tool video exceeds 128 retained-frame projection budget; not delivered")
		}
		if block.Video.Payload != nil {
			account(*block.Video.Payload)
		}
		for _, frame := range block.Video.Frames {
			account(frame.Image.Payload)
		}
	}
	if bytes > referenceStoreLimit*3/4 {
		return errors.New("tool media exceeds bounded reference projection budget; return a native artifact reference instead")
	}
	data, err := json.Marshal(block)
	if err != nil {
		return err
	}
	if len(data) > referenceStoreLimit {
		return errors.New("tool media JSON exceeds 8 MiB reference projection budget; not delivered")
	}
	reference, err := p.backend.StoreText(ctx, string(data))
	if err != nil {
		return err
	}
	reference.Processing = "Complete tool " + string(block.Kind) + " DTO retained as JSON, including original bytes/URL and supplied provenance. Not decoded, compressed, fetched, selected or delivered as media. Use bounded text retrieval for metadata; explicit media selection is separate."
	*block = wire.ContentBlock{Kind: wire.ContentReference, Reference: &reference}
	return nil
}
