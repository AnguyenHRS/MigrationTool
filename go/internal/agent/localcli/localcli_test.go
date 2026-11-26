package localcli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"oxi2ohip/internal/agent"
)

// TestHelperProcess plays Claude Code: it prints a stream-json conversation (a tool call, its
// result, the answer) and records its arguments and stdin.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("FAKE_CLAUDE") != "1" {
		return
	}
	in, _ := io.ReadAll(os.Stdin)
	os.WriteFile(os.Getenv("FAKE_LOG"), []byte(strings.Join(os.Args, "\x00")+"\x00STDIN="+string(in)), 0o644)
	if errFile := os.Getenv("FAKE_SERVER_ERR"); errFile != "" {
		// The app's MCP server stopped at start and wrote why (main.go serveMCP).
		os.WriteFile(errFile, []byte("licence: no licence for this hotel\n"), 0o644)
		fmt.Println(`{"type":"system","subtype":"init","session_id":"s-1","mcp_servers":[{"name":"oxi2ohip","status":"failed"}]}`)
		fmt.Println(`{"type":"result","is_error":false,"result":"no tools","session_id":"s-1"}`)
		os.Exit(0)
	}
	fmt.Println(`{"type":"system","subtype":"init","session_id":"s-1","mcp_servers":[{"name":"oxi2ohip","status":"connected"}]}`)
	fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__oxi2ohip__list_mapping_files","input":{}}]}}`)
	fmt.Println(`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"[LanguageMappings.json]"}]}]}}`)
	fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"You have 1 mapping file."}]}}`)
	fmt.Println(`{"type":"result","is_error":false,"result":"You have 1 mapping file.","session_id":"s-1"}`)
	os.Exit(0)
}

func fakeClaude(t *testing.T, log string) func(ctx context.Context, name string, args ...string) *exec.Cmd {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestHelperProcess", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "FAKE_CLAUDE=1", "FAKE_LOG="+log)
		return cmd
	}
}

// TestAskClaude: Claude Code gets oxi2ohip's MCP tools and web search / fetch (fetch on
// docs.oracle.com only; files and shell off), the prompt on
// stdin and the system prompt; its stream becomes events; the next ask resumes the session.
func TestAskClaude(t *testing.T) {
	dir := t.TempDir()
	log := dir + "/args.log"
	c := &Client{Kind: ClaudeCode, Exe: "claude.exe", Server: []string{"oxi2ohip-ui.exe", "mcp", "--mapping", "m"}, Dir: dir + "/s", Command: fakeClaude(t, log)}
	var events []agent.Event
	if err := c.Ask(context.Background(), "how many mapping files?", func(e agent.Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Kind != agent.KindToolCall || events[0].Tool != "list_mapping_files" || events[2].Text != "You have 1 mapping file." {
		t.Fatalf("events %+v", events)
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	for _, want := range []string{"\x00--strict-mcp-config\x00", "\x00--tools\x00WebSearch,WebFetch\x00", "\x00--allowedTools\x00mcp__oxi2ohip\x00WebSearch\x00WebFetch(domain:docs.oracle.com)\x00", "STDIN=how many mapping files?", "\x00--append-system-prompt\x00You are the AI assistant built into V5OC (oxi2ohip)"} {
		if !strings.Contains(got, want) {
			t.Errorf("Claude Code call lacks %q", strings.ReplaceAll(want, "\x00", " "))
		}
	}
	if cfg, err := os.ReadFile(dir + "/s/mcp.json"); err != nil || !strings.Contains(string(cfg), `"oxi2ohip-ui.exe"`) {
		t.Errorf("mcp.json %s %v", cfg, err)
	}
	c.Ask(context.Background(), "and now?", func(agent.Event) {})
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), "\x00--resume\x00s-1") {
		t.Error("the second question did not resume the session")
	}

	// The session goes on in another client (the assistant's own window).
	st, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	other := &Client{Kind: ClaudeCode, Exe: "claude.exe", Server: c.Server, Dir: dir + "/s", Command: fakeClaude(t, log)}
	if err := other.Restore(st); err != nil {
		t.Fatal(err)
	}
	os.Remove(log)
	other.Ask(context.Background(), "still there?", func(agent.Event) {})
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), "\x00--resume\x00s-1") {
		t.Error("the restored client did not resume the session")
	}
}

// TestAskClaudeServerFailed: when Claude Code reports the app's MCP server failed, the chat
// gets one error with the reason the server wrote, and an old reason is not reused.
func TestAskClaudeServerFailed(t *testing.T) {
	dir := t.TempDir()
	errFile := dir + "/mcp-error.txt"
	os.WriteFile(errFile, []byte("an old reason"), 0o644)
	c := &Client{Kind: ClaudeCode, Exe: "claude.exe", Server: []string{"oxi2ohip-ui.exe", "mcp"}, Dir: dir + "/s", ServerErr: errFile,
		Command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := fakeClaude(t, dir+"/args.log")(ctx, name, args...)
			cmd.Env = append(cmd.Env, "FAKE_SERVER_ERR="+errFile)
			return cmd
		}}
	var errs []string
	if err := c.Ask(context.Background(), "read profile 1", func(e agent.Event) {
		if e.Kind == agent.KindError {
			errs = append(errs, e.Text)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(errs) != 1 || !strings.Contains(errs[0], "tools did not start") || !strings.Contains(errs[0], "licence: no licence for this hotel") {
		t.Fatalf("errors %q", errs)
	}
}
