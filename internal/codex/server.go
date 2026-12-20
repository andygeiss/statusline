// Package codex serves the statusline UI resource over stdio MCP.
package codex

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
)

const (
	toolName   = "statusline"
	uri        = "ui://statusline/footer"
	mimeType   = "application/json"
	rpcVersion = "2.0"
)

type request struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Method  string         `json:"method"`
	Params  jsontext.Value `json:"params"`
}

type response struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Result  any            `json:"result,omitempty"`
	Error   *rpcError      `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve reads one request per line and exits on EOF or cancellation.
func Serve(ctx context.Context, in io.Reader, out io.Writer, home, version string) error {
	done := make(chan error, 1)
	go func() { done <- serve(in, out, home, version) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return err
	}
}

func serve(in io.Reader, out io.Writer, home, version string) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 1<<20)
	encoder := jsontext.NewEncoder(out)
	for scanner.Scan() {
		line := jsontext.Value(scanner.Bytes())
		reply := response{JSONRPC: rpcVersion}
		var req request
		switch {
		case !line.IsValid():
			reply.Error = &rpcError{-32700, "Parse error"}
		case json.Unmarshal(line, &req) != nil || req.JSONRPC != rpcVersion || req.Method == "":
			reply.Error = &rpcError{-32600, "Invalid request"}
		case req.ID == nil:
			continue // JSON-RPC notifications do not get a reply.
		default:
			reply.ID = req.ID
			reply.Result, reply.Error = dispatch(req, home, version)
		}
		if err := json.MarshalEncode(encoder, reply); err != nil {
			return fmt.Errorf("writing Codex MCP response: %w", err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("reading Codex MCP request: %w", err)
	}
	return nil
}

func dispatch(req request, home, version string) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{"tools": map[string]any{}, "resources": map[string]any{}},
			"serverInfo":      map[string]string{"name": toolName, "version": version},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": []any{map[string]any{
			"name":        toolName,
			"title":       "Statusline",
			"description": "Show session information in the Codex footer.",
			"inputSchema": map[string]string{"type": "object"},
			"annotations": map[string]bool{"readOnlyHint": true, "openWorldHint": false},
			"_meta": map[string]any{"openai/ui": map[string]any{
				"entrypoints": []any{map[string]string{"type": "statusline", "resourceUri": uri}},
			}},
		}}}, nil
	case "tools/call":
		var params struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(req.Params, &params) != nil || params.Name != toolName {
			return nil, &rpcError{-32602, "Unknown statusline tool"}
		}
		return map[string]any{"content": []any{map[string]string{
			"type": "text",
			"text": "Choose Statusline in /statusline to display the footer.",
		}}}, nil
	case "resources/list":
		return map[string]any{"resources": []any{map[string]string{
			"name": "footer", "uri": uri, "mimeType": mimeType,
		}}}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil
	case "resources/read":
		return readFooter(req.Params, home)
	default:
		return nil, &rpcError{-32601, "Method not found"}
	}
}

func readFooter(raw jsontext.Value, home string) (any, *rpcError) {
	var params struct {
		URI  string `json:"uri"`
		Meta struct {
			State snapshot `json:"com.openai/codex-statusline-state"`
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &params) != nil || params.URI != uri {
		return nil, &rpcError{-32602, "Invalid statusline resource parameters"}
	}
	tree, err := params.Meta.State.render(home)
	if err != nil {
		return nil, &rpcError{-32603, "Could not render the status line"}
	}
	return map[string]any{"contents": []any{map[string]string{
		"uri": uri, "mimeType": mimeType, "text": string(tree),
	}}}, nil
}
