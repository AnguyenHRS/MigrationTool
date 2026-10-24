// Package mcp serves the agent tools (agent/tools) over the Model Context Protocol on stdio, so
// a Claude Code or Codex installed on the same PC uses exactly the tools the Claude API agent
// uses. JSON-RPC 2.0, one message per line; only what a tool server needs: initialize, ping,
// tools/list and tools/call.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"

	"oxi2ohip/internal/agent/tools"
)

// ProtocolVersion is the MCP revision this server speaks.
const ProtocolVersion = "2025-06-18"

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers requests from in until it is closed or ctx ends. Tool calls run one at a time.
func Serve(ctx context.Context, in io.Reader, out io.Writer, env tools.Env, version string) error {
	var mu sync.Mutex
	enc := json.NewEncoder(out)
	send := func(r response) {
		mu.Lock()
		defer mu.Unlock()
		enc.Encode(r)
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var req request
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			send(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification (notifications/initialized, cancelled): nothing to answer
		}
		result, rerr := handle(ctx, env, version, req)
		send(response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr})
	}
	return sc.Err()
}

func handle(ctx context.Context, env tools.Env, version string, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "oxi2ohip", "version": version},
			"instructions": "Tools of the oxi2ohip migration tool (OPERA V5 OXI XML to OPERA Cloud). They read the mapping files, " +
				"the catalogue, exports, validation problems and run reports; their output is masked (no card numbers, no personal data).",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		var list []map[string]any
		for _, t := range tools.AllFor(env) {
			list = append(list, map[string]any{
				"name": t.Name, "description": t.Description, "inputSchema": t.Schema,
				"annotations": map[string]any{"readOnlyHint": t.ReadOnly},
			})
		}
		return map[string]any{"tools": list}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid params"}
		}
		if _, ok := tools.Find(p.Name); !ok {
			return nil, &rpcError{Code: -32602, Message: "unknown tool " + p.Name}
		}
		text, err := tools.Call(ctx, env, p.Name, p.Arguments)
		if err != nil {
			return map[string]any{"content": []map[string]any{{"type": "text", "text": err.Error()}}, "isError": true}, nil
		}
		return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": false}, nil
	}
	return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}
}
