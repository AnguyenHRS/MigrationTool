package claudeapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"

	"oxi2ohip/internal/agent"
	"oxi2ohip/internal/agent/tools"
)

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		typ := e[strings.Index(e, `"type":"`)+8:]
		typ = typ[:strings.Index(typ, `"`)]
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", typ, e)
	}
	return b.String()
}

// TestAskToolLoop: the model calls a tool, gets its (masked) result in one user message, and
// answers; the request carries the fallback and the cached system prompt; events reach the app.
func TestAskToolLoop(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b)+" beta="+r.Header.Get("anthropic-beta"))
		w.Header().Set("content-type", "text/event-stream")
		if len(bodies) == 1 {
			io.WriteString(w, sse(
				`{"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"validate","input":{}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"folder\":\"runs/x\"}"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
				`{"type":"message_stop"}`))
			return
		}
		io.WriteString(w, sse(
			`{"type":"message_start","message":{"id":"m2","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Two problems found."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`))
	}))
	defer srv.Close()

	env := tools.Env{Run: func(_ context.Context, args []string) ([]byte, string, int) {
		return []byte(`[{"problem":"bad e-mail jane@example.com"}]`), "", 0
	}}
	c := New("test-key", "", env, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	var events []agent.Event
	if err := c.Ask(context.Background(), "validate runs/x", func(e agent.Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, ",") != "tool_call,tool_result,text" || events[0].Tool != "validate" || events[2].Text != "Two problems found." {
		t.Fatalf("events %+v", events)
	}
	if len(bodies) != 2 {
		t.Fatalf("%d requests", len(bodies))
	}
	first, second := bodies[0], bodies[1]
	for _, want := range []string{`"model":"claude-opus-5-5"`, `"fallbacks":"default"`, `"cache_control"`, "server-side-fallback-2026-07-01", `"eager_input_streaming":true`,
		`"type":"web_search_20260209"`, `"type":"web_fetch_20260209"`, `"allowed_domains":["docs.oracle.com"]`} {
		if !strings.Contains(first, want) {
			t.Errorf("first request lacks %s", want)
		}
	}
	if !strings.Contains(second, `"tool_use_id":"tu1"`) || strings.Contains(second, "jane@example.com") {
		t.Errorf("tool result missing or not masked: %s", second)
	}
}

// TestStateRestore: a conversation saved with State goes on in another client (the assistant's
// own window) with the whole history: the question, the tool call and result, the answer.
func TestStateRestore(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.Header().Set("content-type", "text/event-stream")
		if len(bodies) == 1 {
			io.WriteString(w, sse(
				`{"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"validate","input":{}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"folder\":\"runs/x\"}"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
				`{"type":"message_stop"}`))
			return
		}
		io.WriteString(w, sse(
			`{"type":"message_start","message":{"id":"m2","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Two problems found."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`))
	}))
	defer srv.Close()
	env := tools.Env{Run: func(_ context.Context, args []string) ([]byte, string, int) { return []byte(`[]`), "", 0 }}
	opts := []option.RequestOption{option.WithBaseURL(srv.URL), option.WithMaxRetries(0)}
	c := New("test-key", "", env, opts...)
	if err := c.Ask(context.Background(), "validate runs/x", func(agent.Event) {}); err != nil {
		t.Fatal(err)
	}
	st, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	other := New("test-key", "", env, opts...)
	if err := other.Restore(st); err != nil {
		t.Fatal(err)
	}
	if err := other.Ask(context.Background(), "and the next one?", func(agent.Event) {}); err != nil {
		t.Fatal(err)
	}
	last := bodies[len(bodies)-1]
	for _, want := range []string{"validate runs/x", `"tool_use_id":"tu1"`, `"id":"tu1"`, "Two problems found.", "and the next one?"} {
		if !strings.Contains(last, want) {
			t.Errorf("restored conversation lacks %s: %s", want, last)
		}
	}
	if err := other.Restore([]byte("not json")); err == nil {
		t.Error("a broken state was accepted")
	}
}

// TestAskBadKey: a refused key is a clear message, and the failed turn leaves no trace.
func TestAskBadKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	}))
	defer srv.Close()
	c := New("bad", "", tools.Env{}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	err := c.Ask(context.Background(), "hi", func(agent.Event) {})
	if err == nil || !strings.Contains(err.Error(), "AI_API_KEY") || len(c.history) != 0 {
		t.Errorf("err %v, history %d", err, len(c.history))
	}
}
