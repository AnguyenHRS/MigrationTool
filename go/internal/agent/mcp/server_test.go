package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"oxi2ohip/internal/agent/tools"
)

// TestServe: initialize, tools/list and tools/call answer as MCP expects; a notification gets
// no answer; a failing tool is a result with isError, an unknown method a JSON-RPC error.
func TestServe(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"validate","arguments":{"folder":"x"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_xml","arguments":{"file":"a.txt"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`,
	}, "\n")
	env := tools.Env{Run: func(_ context.Context, args []string) ([]byte, string, int) {
		return []byte(`["` + strings.Join(args, " ") + `"]`), "", 0
	}}
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(in), &out, env, "test"); err != nil {
		t.Fatal(err)
	}
	var answers []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var a map[string]any
		json.Unmarshal([]byte(line), &a)
		answers = append(answers, a)
	}
	if len(answers) != 5 {
		t.Fatalf("%d answers: %s", len(answers), out.String())
	}
	if r := answers[0]["result"].(map[string]any); r["protocolVersion"] != ProtocolVersion {
		t.Errorf("initialize %v", r)
	}
	if list := answers[1]["result"].(map[string]any)["tools"].([]any); len(list) != len(tools.AllFor(env)) || len(list) != len(tools.All())-5 { // the 5 XML tools (read_xml, propose_xml_change(s), check_emails, fix_emails)
		t.Errorf("tools/list has %d tools", len(list))
	}
	call := answers[2]["result"].(map[string]any)
	if call["isError"] != false || !strings.Contains(call["content"].([]any)[0].(map[string]any)["text"].(string), "validate x --offline") {
		t.Errorf("tools/call %v", call)
	}
	if answers[3]["result"].(map[string]any)["isError"] != true {
		t.Errorf("a failing tool must be isError: %v", answers[3])
	}
	if answers[4]["error"] == nil {
		t.Errorf("unknown method: %v", answers[4])
	}
}
