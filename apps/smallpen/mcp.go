package smallpen

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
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

type mcpCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type mcpToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ServeMCP runs a newline-delimited JSON-RPC 2.0 MCP server over in/out scoped
// strictly to root.
func ServeMCP(ctx context.Context, root string, in io.Reader, out io.Writer) error {
	absRoot, err := cleanRoot(root)
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	enc := json.NewEncoder(out)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			return nil
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		if req.Method == "notifications/initialized" || len(req.ID) == 0 {
			continue
		}
		resp := handleRPC(absRoot, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
}

func handleRPC(root string, req rpcRequest) rpcResponse {
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "alva-smallpen",
				"version": "1.0.0",
			},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": mcpTools()}
	case "tools/call":
		var params mcpCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
			return resp
		}
		resp.Result = callMCPTool(root, params.Name, params.Arguments)
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp
}

func mcpTools() []mcpTool {
	obj := func(props map[string]any, req ...string) map[string]any {
		schema := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			schema["required"] = req
		}
		return schema
	}
	strProp := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	boolProp := func(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }

	return []mcpTool{
		{
			Name:        "smallpen_discover",
			Description: "Discover *.smallpen design packages in the workspace root.",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "smallpen_inspect",
			Description: "Inspect a *.smallpen package (summary, tokens, components, pages, reviews).",
			InputSchema: obj(map[string]any{"pkg": strProp("Relative path to *.smallpen package (optional if only one exists)")}),
		},
		{
			Name:        "smallpen_tokens",
			Description: "Read Light/Dark design tokens from a *.smallpen package.",
			InputSchema: obj(map[string]any{
				"pkg":        strProp("Relative path to *.smallpen package"),
				"appearance": strProp("Optional filter: light or dark"),
			}),
		},
		{
			Name:        "smallpen_list_pages",
			Description: "List pages in a *.smallpen package.",
			InputSchema: obj(map[string]any{"pkg": strProp("Relative path to *.smallpen package")}),
		},
		{
			Name:        "smallpen_list_components",
			Description: "List components in a *.smallpen package.",
			InputSchema: obj(map[string]any{"pkg": strProp("Relative path to *.smallpen package")}),
		},
		{
			Name:        "smallpen_read_item",
			Description: "Read structured metadata and bounded HTML source for one page or component.",
			InputSchema: obj(map[string]any{
				"pkg":      strProp("Relative path to *.smallpen package"),
				"kind":     strProp("page or component"),
				"rel_path": strProp("Item path relative to the *.smallpen package"),
			}, "rel_path"),
		},
		{
			Name:        "smallpen_review_add",
			Description: "Add a companion review note in <pkg>/.alva-reviews.json without modifying design HTML/CSS.",
			InputSchema: obj(map[string]any{
				"pkg":         strProp("Relative path to *.smallpen package"),
				"target_kind": strProp("page, component, token, or package"),
				"target":      strProp("Target page/component/token identifier"),
				"body":        strProp("Review feedback text"),
				"author":      strProp("Optional author label"),
			}, "body"),
		},
		{
			Name:        "smallpen_review_list",
			Description: "List companion review notes in <pkg>/.alva-reviews.json.",
			InputSchema: obj(map[string]any{"pkg": strProp("Relative path to *.smallpen package")}),
		},
		{
			Name:        "smallpen_review_resolve",
			Description: "Resolve or reopen a companion review note by ID.",
			InputSchema: obj(map[string]any{
				"pkg":      strProp("Relative path to *.smallpen package"),
				"id":       strProp("Review note ID"),
				"resolved": boolProp("True to resolve (default), false to reopen"),
			}, "id"),
		},
	}
}

func callMCPTool(root, name string, rawArgs json.RawMessage) mcpToolResult {
	var args map[string]any
	if len(strings.TrimSpace(string(rawArgs))) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolErr("invalid arguments: " + err.Error())
		}
	}
	str := func(k string) string {
		if v, ok := args[k].(string); ok {
			return v
		}
		return ""
	}
	switch name {
	case "smallpen_discover":
		pkgs, err := Discover(root)
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(map[string]any{"packages": pkgs})
	case "smallpen_inspect":
		detail, err := Inspect(root, str("pkg"))
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(detail)
	case "smallpen_tokens":
		detail, err := Inspect(root, str("pkg"))
		if err != nil {
			return toolErr(err.Error())
		}
		switch strings.ToLower(strings.TrimSpace(str("appearance"))) {
		case "light":
			return toolJSON(map[string]any{"appearance": "light", "tokens": detail.Tokens.Light})
		case "dark":
			return toolJSON(map[string]any{"appearance": "dark", "tokens": detail.Tokens.Dark})
		default:
			return toolJSON(detail.Tokens)
		}
	case "smallpen_list_pages":
		detail, err := Inspect(root, str("pkg"))
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(map[string]any{"package": detail.Summary.RelPath, "pages": detail.Pages})
	case "smallpen_list_components":
		detail, err := Inspect(root, str("pkg"))
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(map[string]any{"package": detail.Summary.RelPath, "components": detail.Components})
	case "smallpen_read_item":
		relPath := str("rel_path")
		if strings.TrimSpace(relPath) == "" {
			return toolErr("rel_path is required")
		}
		item, err := ReadItem(root, str("pkg"), str("kind"), relPath)
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(item)
	case "smallpen_review_add":
		note, err := AddReview(root, str("pkg"), str("target_kind"), str("target"), str("body"), str("author"))
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(note)
	case "smallpen_review_list":
		reviews, err := ListReviews(root, str("pkg"))
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(map[string]any{"reviews": reviews})
	case "smallpen_review_resolve":
		id := str("id")
		if strings.TrimSpace(id) == "" {
			return toolErr("id is required")
		}
		resolved := true
		if v, ok := args["resolved"].(bool); ok {
			resolved = v
		}
		note, err := ResolveReview(root, str("pkg"), id, resolved)
		if err != nil {
			return toolErr(err.Error())
		}
		return toolJSON(note)
	default:
		return toolErr(fmt.Sprintf("unknown tool: %s", name))
	}
}

func toolJSON(v any) mcpToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolErr(err.Error())
	}
	return mcpToolResult{
		Content: []mcpContent{{Type: "text", Text: string(b)}},
	}
}

func toolErr(msg string) mcpToolResult {
	return mcpToolResult{
		Content: []mcpContent{{Type: "text", Text: msg}},
		IsError: true,
	}
}
