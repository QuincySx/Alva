package artideck

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	mcpProtocolVersion    = "2024-11-05"
	maxConcurrentMCPCalls = 16
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func mcpTools() []mcpTool {
	return []mcpTool{
		{
			Name:        "deck_init_demo",
			Description: "Create 4 starter interactive artifacts (artboard, decision, whiteboard, report) in .alva-deck/.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_list",
			Description: "List collaboration artifacts in .alva-deck/ with revision and feedback watermark status.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_read",
			Description: "Read a single artifact by id from .alva-deck/.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Artifact ID"},
				},
				"required":             []string{"id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_write",
			Description: "Validate and atomically write an artifact (with optional expected_revision CAS) into .alva-deck/<id>.json.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"artifact": map[string]any{"type": "object", "description": "Artifact JSON object (id, kind, title, optional expected_revision, and kind-specific fields)"},
				},
				"required":             []string{"artifact"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_get_feedback",
			Description: "Read persisted user feedback, immutable event history, agent watermarks, summary, and safe envelope for an artifact id.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Artifact ID"},
				},
				"required":             []string{"id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_wait_feedback",
			Description: "Wait for a user feedback submission event on an artifact (bounded timeout 0..20000ms, cancellable via notifications/cancelled).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":              map[string]any{"type": "string", "description": "Artifact ID"},
					"min_seq":         map[string]any{"type": "integer", "description": "Wait for event seq >= min_seq (default: acked_seq + 1)"},
					"target_revision": map[string]any{"type": "integer", "description": "Optional target artifact revision recorded on waiter lease"},
					"timeout_ms":      map[string]any{"type": "integer", "description": "Wait timeout in ms (default 15000, clamped 0..20000; 0 = nonblocking poll)"},
					"auto_ack":        map[string]any{"type": "boolean", "description": "Automatically acknowledge matched feedback event (default false)"},
					"waiter_id":       map[string]any{"type": "string", "description": "Optional waiter lease identifier"},
					"by":              map[string]any{"type": "string", "description": "Optional actor name when auto_ack is true"},
				},
				"required":             []string{"id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_ack_feedback",
			Description: "Idempotently acknowledge delivery of a feedback event sequence for an artifact.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":  map[string]any{"type": "string", "description": "Artifact ID"},
					"seq": map[string]any{"type": "integer", "description": "Feedback sequence number"},
					"by":  map[string]any{"type": "string", "description": "Optional actor name"},
				},
				"required":             []string{"id", "seq"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_apply_feedback",
			Description: "Idempotently mark a feedback event sequence as applied by the agent (also advances acked_seq).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":  map[string]any{"type": "string", "description": "Artifact ID"},
					"seq": map[string]any{"type": "integer", "description": "Feedback sequence number"},
					"by":  map[string]any{"type": "string", "description": "Optional actor name"},
				},
				"required":             []string{"id", "seq"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "deck_panel_view",
			Description: "Return the declarative alva.panel.v1 JSON view snapshot of .alva-deck/.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
	}
}

func canonicalRPCID(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return "s:" + s
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if dec.Decode(&n) == nil {
		return "n:" + n.String()
	}
	return string(trimmed)
}

type inflightCall struct {
	cancel    context.CancelFunc
	cancelled atomic.Bool
}

// ServeMCP serves newline-delimited JSON-RPC 2.0 MCP requests over in/out with
// concurrent per-request cancellation (supporting notifications/cancelled) and
// mutex-serialized stdout writes.
func ServeMCP(ctx context.Context, root string, in io.Reader, out io.Writer) error {
	var writeMu sync.Mutex
	enc := json.NewEncoder(out)
	writeResp := func(resp rpcResponse) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return enc.Encode(resp)
	}

	var inflightMu sync.Mutex
	inflight := map[string]*inflightCall{}
	sem := make(chan struct{}, maxConcurrentMCPCalls)
	var wg sync.WaitGroup
	var writeErrMu sync.Mutex
	var firstWriteErr error
	recordWriteErr := func(err error) {
		if err == nil {
			return
		}
		writeErrMu.Lock()
		if firstWriteErr == nil {
			firstWriteErr = err
		}
		writeErrMu.Unlock()
	}

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			if wErr := writeResp(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			}); wErr != nil {
				recordWriteErr(wErr)
				break
			}
			continue
		}
		idKey := canonicalRPCID(req.ID)
		if idKey == "" {
			if req.Method == "notifications/cancelled" {
				var params struct {
					RequestID json.RawMessage `json:"requestId"`
				}
				if json.Unmarshal(req.Params, &params) == nil {
					if target := canonicalRPCID(params.RequestID); target != "" {
						inflightMu.Lock()
						if call, ok := inflight[target]; ok {
							call.cancelled.Store(true)
							call.cancel()
						}
						inflightMu.Unlock()
					}
				}
			}
			continue
		}

		if req.Method == "ping" {
			if wErr := writeResp(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]any{},
			}); wErr != nil {
				recordWriteErr(wErr)
				break
			}
			continue
		}

		select {
		case sem <- struct{}{}:
		default:
			if wErr := writeResp(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32000, Message: "too many concurrent requests"},
			}); wErr != nil {
				recordWriteErr(wErr)
			}
			continue
		}

		reqCtx, cancel := context.WithCancel(ctx)
		call := &inflightCall{cancel: cancel}
		inflightMu.Lock()
		inflight[idKey] = call
		inflightMu.Unlock()

		wg.Add(1)
		go func(r rpcRequest, key string, c *inflightCall, rCtx context.Context) {
			defer wg.Done()
			defer func() {
				<-sem
				inflightMu.Lock()
				if cur, ok := inflight[key]; ok && cur == c {
					delete(inflight, key)
				}
				inflightMu.Unlock()
				c.cancel()
			}()
			resp := handleRPC(rCtx, root, r)
			if c.cancelled.Load() {
				return
			}
			if ctx.Err() != nil {
				return
			}
			recordWriteErr(writeResp(resp))
		}(req, idKey, call, reqCtx)
	}

	wg.Wait()
	if err := scanner.Err(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	writeErrMu.Lock()
	defer writeErrMu.Unlock()
	return firstWriteErr
}

func handleRPC(ctx context.Context, root string, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "alva-deck", "version": "1.0.0"},
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": mcpTools()}}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}}
		}
		result := callTool(ctx, root, params.Name, params.Arguments)
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method}}
	}
}

func toolJSONResult(v any) mcpToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolErrorResult(err)
	}
	return mcpToolResult{Content: []mcpContent{{Type: "text", Text: string(b)}}}
}

func toolErrorResult(err error) mcpToolResult {
	return mcpToolResult{
		Content: []mcpContent{{Type: "text", Text: err.Error()}},
		IsError: true,
	}
}

func callTool(ctx context.Context, root, name string, rawArgs json.RawMessage) mcpToolResult {
	switch name {
	case "deck_init_demo":
		items, err := InitDemo(root)
		if err != nil {
			return toolErrorResult(err)
		}
		return toolJSONResult(map[string]any{"artifacts": items})

	case "deck_list":
		items, err := List(root)
		if err != nil {
			return toolErrorResult(err)
		}
		if items == nil {
			items = []ArtifactSummary{}
		}
		return toolJSONResult(map[string]any{"artifacts": items})

	case "deck_read":
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.ID) == "" {
			return toolErrorResult(errors.New("deck_read requires string argument id"))
		}
		a, err := Read(root, args.ID)
		if err != nil {
			return toolErrorResult(err)
		}
		return toolJSONResult(a)

	case "deck_write":
		var args struct {
			Artifact *Artifact `json:"artifact"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.Artifact == nil {
			return toolErrorResult(errors.New("deck_write requires object argument artifact"))
		}
		written, err := Write(root, *args.Artifact)
		if err != nil {
			return toolErrorResult(err)
		}
		return toolJSONResult(written)

	case "deck_get_feedback":
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.ID) == "" {
			return toolErrorResult(errors.New("deck_get_feedback requires string argument id"))
		}
		fb, found, err := ReadFeedback(root, args.ID)
		if err != nil {
			return toolErrorResult(err)
		}
		agent, _ := ReadAgentState(root, args.ID)
		events, _ := ListFeedbackEvents(root, args.ID)
		var latestSeq uint64
		if len(events) > 0 {
			latestSeq = events[len(events)-1].Seq
		} else if fb.Seq > 0 {
			latestSeq = fb.Seq
		}
		if !found && len(events) == 0 {
			return toolJSONResult(map[string]any{
				"artifact_id": args.ID,
				"submitted":   false,
				"latest_seq":  0,
				"acked_seq":   agent.AckedSeq,
				"applied_seq": agent.AppliedSeq,
			})
		}
		summary := ""
		if a, err := Read(root, args.ID); err == nil {
			summary = FormatFeedbackSummary(a, fb)
		}
		var env *FeedbackEnvelope
		if len(events) > 0 {
			_, e := FormatFeedbackEnvelope(events[len(events)-1])
			env = &e
		}
		out := map[string]any{
			"artifact_id": args.ID,
			"submitted":   true,
			"latest_seq":  latestSeq,
			"acked_seq":   agent.AckedSeq,
			"applied_seq": agent.AppliedSeq,
			"feedback":    fb,
			"summary":     summary,
			"events":      events,
		}
		if env != nil {
			out["envelope"] = env
		}
		return toolJSONResult(out)

	case "deck_wait_feedback":
		var args struct {
			ID             string `json:"id"`
			MinSeq         uint64 `json:"min_seq"`
			TargetRevision uint64 `json:"target_revision"`
			TimeoutMS      *int   `json:"timeout_ms"`
			AutoAck        bool   `json:"auto_ack"`
			WaiterID       string `json:"waiter_id"`
			By             string `json:"by"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.ID) == "" {
			return toolErrorResult(errors.New("deck_wait_feedback requires string argument id"))
		}
		timeoutMS := DefaultWaitTimeoutMS
		if args.TimeoutMS != nil {
			timeoutMS = *args.TimeoutMS
		}
		res, err := WaitFeedback(ctx, WaitRequest{
			Root:           root,
			ArtifactID:     args.ID,
			MinSeq:         args.MinSeq,
			TargetRevision: args.TargetRevision,
			TimeoutMS:      timeoutMS,
			AutoAck:        args.AutoAck,
			WaiterID:       args.WaiterID,
			By:             args.By,
		})
		if err != nil {
			return toolErrorResult(err)
		}
		return toolJSONResult(res)

	case "deck_ack_feedback":
		var args struct {
			ID  string `json:"id"`
			Seq uint64 `json:"seq"`
			By  string `json:"by"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.ID) == "" || args.Seq == 0 {
			return toolErrorResult(errors.New("deck_ack_feedback requires string id and positive integer seq"))
		}
		st, err := AckFeedback(root, args.ID, args.Seq, args.By)
		if err != nil {
			return toolErrorResult(err)
		}
		return toolJSONResult(st)

	case "deck_apply_feedback":
		var args struct {
			ID  string `json:"id"`
			Seq uint64 `json:"seq"`
			By  string `json:"by"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.ID) == "" || args.Seq == 0 {
			return toolErrorResult(errors.New("deck_apply_feedback requires string id and positive integer seq"))
		}
		st, err := ApplyFeedback(root, args.ID, args.Seq, args.By)
		if err != nil {
			return toolErrorResult(err)
		}
		return toolJSONResult(st)

	case "deck_panel_view":
		view, err := PanelView(root)
		if err != nil {
			return toolErrorResult(err)
		}
		return toolJSONResult(view)

	default:
		return toolErrorResult(fmt.Errorf("unknown tool %q", name))
	}
}
