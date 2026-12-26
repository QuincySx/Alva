package ailoom

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const mcpProtocolVersion = "2024-11-05"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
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

var mcpTools = []mcpTool{
	{
		Name:        "ailoom_init",
		Description: "Initialize a repo-local .ailoom/notes knowledge base if none exists.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
	},
	{
		Name:        "ailoom_list",
		Description: "List Markdown knowledge base notes sorted pinned-first.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
	},
	{
		Name:        "ailoom_search",
		Description: "Search knowledge base titles and content.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Search terms"},
			},
			"required":             []string{"query"},
			"additionalProperties": false,
		},
	},
	{
		Name:        "ailoom_read",
		Description: "Read one validated Markdown note by relative path.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Relative note path (e.g. .ailoom/notes/overview.md or wiki/changes.md)"},
			},
			"required":             []string{"path"},
			"additionalProperties": false,
		},
	},
	{
		Name:        "ailoom_write",
		Description: "Atomically create or update a Markdown note inside .ailoom/notes/ or wiki/.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string"},
				"title":   map[string]any{"type": "string"},
				"content": map[string]any{"type": "string"},
			},
			"required":             []string{"path", "content"},
			"additionalProperties": false,
		},
	},
	{
		Name:        "ailoom_pin",
		Description: "Pin or unpin a knowledge base note.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":   map[string]any{"type": "string"},
				"pinned": map[string]any{"type": "boolean"},
			},
			"required":             []string{"path", "pinned"},
			"additionalProperties": false,
		},
	},
}

// ServeMCP runs a newline-delimited JSON-RPC 2.0 stdio MCP server scoped to root.
func ServeMCP(ctx context.Context, root string, in io.Reader, out io.Writer) error {
	if _, err := resolveRoot(root); err != nil {
		return err
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	enc := json.NewEncoder(out)
	write := func(resp rpcResponse) error {
		resp.JSONRPC = "2.0"
		return enc.Encode(resp)
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			if err := write(rpcResponse{Error: &rpcError{Code: -32700, Message: "parse error"}}); err != nil {
				return err
			}
			continue
		}
		switch req.Method {
		case "notifications/initialized":
			continue
		case "initialize":
			if err := write(rpcResponse{ID: req.ID, Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "alva-ailoom", "version": "1.0.0"},
			}}); err != nil {
				return err
			}
		case "ping":
			if err := write(rpcResponse{ID: req.ID, Result: map[string]any{}}); err != nil {
				return err
			}
		case "tools/list":
			if err := write(rpcResponse{ID: req.ID, Result: map[string]any{"tools": mcpTools}}); err != nil {
				return err
			}
		case "tools/call":
			var call struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &call); err != nil {
				if err := write(rpcResponse{ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}}); err != nil {
					return err
				}
				continue
			}
			payload, callErr := dispatchMCPTool(root, call.Name, call.Arguments)
			res := map[string]any{
				"content": []map[string]any{{"type": "text", "text": payload}},
			}
			if callErr != nil {
				res["isError"] = true
			}
			if err := write(rpcResponse{ID: req.ID, Result: res}); err != nil {
				return err
			}
		default:
			if len(req.ID) == 0 {
				continue
			}
			if err := write(rpcResponse{ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found"}}); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}

func dispatchMCPTool(root, name string, raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	marshal := func(v any, err error) (string, error) {
		if err != nil {
			return err.Error(), err
		}
		b, mErr := json.MarshalIndent(v, "", "  ")
		if mErr != nil {
			return mErr.Error(), mErr
		}
		return string(b), nil
	}
	switch name {
	case "ailoom_init":
		return marshal(Init(root))
	case "ailoom_list":
		return marshal(List(root))
	case "ailoom_search":
		var args struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return "invalid arguments", err
		}
		return marshal(Search(root, args.Query))
	case "ailoom_read":
		var args struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return "invalid arguments", err
		}
		return marshal(Read(root, args.Path))
	case "ailoom_write":
		var args struct {
			Path    string `json:"path"`
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return "invalid arguments", err
		}
		return marshal(Write(root, args.Path, args.Title, args.Content))
	case "ailoom_pin":
		var args struct {
			Path   string `json:"path"`
			Pinned bool   `json:"pinned"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return "invalid arguments", err
		}
		if err := SetPinned(root, args.Path, args.Pinned); err != nil {
			return err.Error(), err
		}
		return marshal(map[string]any{"path": args.Path, "pinned": args.Pinned}, nil)
	default:
		err := fmt.Errorf("unknown tool: %s", name)
		return err.Error(), errors.Join(err)
	}
}
