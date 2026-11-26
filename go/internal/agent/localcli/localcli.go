// Package localcli runs the oxi2ohip agent through a Claude Code or Codex CLI installed on the
// same PC (phase 10). The CLI uses the user's own login; oxi2ohip stores no key for it. Its
// only tools are oxi2ohip's, served by this exe over MCP (`<exe> mcp`, agent/mcp): the CLI's
// built-in tools (files, shell, web) are switched off.
package localcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/agent"
)

// Kinds of local CLI.
const (
	ClaudeCode = "claude-code"
	Codex      = "codex"
)

// Found is a CLI found on this PC.
type Found struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Version string `json:"version"` // "" when --version failed
}

// Detect looks for Claude Code and Codex: on PATH and in the npm global folder. For an npm
// install the native exe behind the .cmd wrapper is used, so arguments need no cmd.exe quoting.
func Detect(ctx context.Context) []Found {
	var out []Found
	for _, kind := range []string{ClaudeCode, Codex} {
		if p := find(kind); p != "" {
			f := Found{Kind: kind, Path: p}
			vctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			v := exec.CommandContext(vctx, p, "--version")
			hide(v)
			if b, err := v.Output(); err == nil {
				f.Version = strings.TrimSpace(string(b))
			}
			cancel()
			out = append(out, f)
		}
	}
	return out
}

func find(kind string) string {
	npm := filepath.Join(os.Getenv("APPDATA"), "npm")
	var candidates []string
	switch kind {
	case ClaudeCode:
		candidates = []string{
			filepath.Join(npm, "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe"),
			filepath.Join(os.Getenv("USERPROFILE"), ".local", "bin", "claude.exe"),
		}
		if p, err := exec.LookPath("claude"); err == nil {
			candidates = append(candidates, p)
		}
	case Codex:
		if p, err := exec.LookPath("codex"); err == nil {
			candidates = append(candidates, p)
		}
		candidates = append(candidates, filepath.Join(npm, "codex.cmd"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// Client is one conversation through a local CLI.
type Client struct {
	Kind    string
	Exe     string   // the CLI
	Server  []string // the MCP server command: this exe and its arguments (mcp + global flags)
	Dir     string   // the session folder (working directory of the CLI; masked material only)
	Model   string   // "" for the CLI's default
	Command func(ctx context.Context, name string, args ...string) *exec.Cmd
	// ServerErr is the file where the MCP server writes why it stopped at start (main.go
	// serveMCP); shown in the chat when Claude Code reports the server failed. "" = none.
	ServerErr string

	mu      sync.Mutex
	session string // Claude Code session ID, to continue the conversation
}

func (c *Client) cmd(ctx context.Context, args ...string) *exec.Cmd {
	if c.Command != nil {
		return c.Command(ctx, c.Exe, args...)
	}
	cmd := exec.CommandContext(ctx, c.Exe, args...)
	hide(cmd)
	return cmd
}

// State is the Claude Code session ID ("" for Codex, which starts each question afresh).
func (c *Client) State() (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.Marshal(c.session)
}

// Restore continues the session from State (`--resume` on the next question).
func (c *Client) Restore(b json.RawMessage) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("reading the conversation: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session = s
	return nil
}

// Ask sends the user's message to the CLI and passes its steps on as events.
func (c *Client) Ask(ctx context.Context, prompt string, emit func(agent.Event)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return err
	}
	if c.Kind == Codex {
		return c.askCodex(ctx, prompt, emit)
	}
	return c.askClaude(ctx, prompt, emit)
}

// writeMCPConfig writes the MCP server entry Claude Code starts: this exe in mcp mode.
func (c *Client) writeMCPConfig() (string, error) {
	cfg := map[string]any{"mcpServers": map[string]any{"oxi2ohip": map[string]any{"command": c.Server[0], "args": c.Server[1:]}}}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	path := filepath.Join(c.Dir, "mcp.json")
	return path, os.WriteFile(path, b, 0o644)
}

func (c *Client) askClaude(ctx context.Context, prompt string, emit func(agent.Event)) error {
	mcpConfig, err := c.writeMCPConfig()
	if err != nil {
		return err
	}
	args := []string{"-p", "--output-format", "stream-json", "--verbose",
		"--mcp-config", mcpConfig, "--strict-mcp-config",
		// Built-in tools: web search and fetch only (files and shell stay off); fetching is
		// allowed on docs.oracle.com only, and the prompt keeps searches on that site.
		"--tools", "WebSearch,WebFetch",
		"--allowedTools", "mcp__oxi2ohip", "WebSearch", "WebFetch(domain:docs.oracle.com)",
		"--permission-mode", "dontAsk",
		"--append-system-prompt", agent.SystemPrompt} // the exe is started directly: no shell quoting
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	if c.session != "" {
		args = append(args, "--resume", c.session)
	}
	cmd := c.cmd(ctx, args...)
	cmd.Dir = c.Dir
	cmd.Stdin = strings.NewReader(prompt) // the prompt on stdin: no quoting of the user's text
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if c.ServerErr != "" {
		os.Remove(c.ServerErr) // a reason left from an earlier question is not this one's
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting Claude Code: %w", err)
	}
	failed := ""
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var ev struct {
			Type       string `json:"type"`
			Subtype    string `json:"subtype"`
			MCPServers []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"mcp_servers"`
			SessionID string `json:"session_id"`
			IsError   bool   `json:"is_error"`
			Result    string `json:"result"`
			Message   struct {
				Content []struct {
					Type    string          `json:"type"`
					Text    string          `json:"text"`
					Name    string          `json:"name"`
					Input   json.RawMessage `json:"input"`
					Content json.RawMessage `json:"content"`
					IsError bool            `json:"is_error"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.SessionID != "" {
			c.session = ev.SessionID
		}
		switch ev.Type {
		case "system":
			for _, srv := range ev.MCPServers {
				if ev.Subtype == "init" && srv.Name == "oxi2ohip" && srv.Status == "failed" {
					emit(agent.Event{Kind: agent.KindError, Text: c.serverFailed()})
				}
			}
		case "assistant":
			for _, b := range ev.Message.Content {
				switch b.Type {
				case "text":
					emit(agent.Event{Kind: agent.KindText, Text: b.Text})
				case "tool_use":
					emit(agent.Event{Kind: agent.KindToolCall, Tool: strings.TrimPrefix(b.Name, "mcp__oxi2ohip__"), Input: string(b.Input)})
				}
			}
		case "user":
			for _, b := range ev.Message.Content {
				if b.Type == "tool_result" {
					emit(agent.Event{Kind: agent.KindToolResult, Text: agent.Preview(resultText(b.Content))})
				}
			}
		case "result":
			if ev.IsError {
				failed = ev.Result
			}
		}
	}
	waitErr := cmd.Wait()
	switch {
	case failed != "":
		return errors.New("Claude Code: " + failed)
	case waitErr != nil && ctx.Err() != nil:
		return ctx.Err()
	case waitErr != nil:
		return fmt.Errorf("Claude Code stopped: %v %s", waitErr, lastLine(stderr.String()))
	}
	return nil
}

// serverFailed says the app's tools did not start, with the reason the server wrote if any.
func (c *Client) serverFailed() string {
	msg := "The app's tools did not start, so the assistant cannot read the job store, the mapping or the XML files"
	reason := ""
	if c.ServerErr != "" {
		// The server writes the file just before it exits; Claude Code may report it a moment
		// earlier, so wait briefly for it.
		for i := 0; i < 10 && reason == ""; i++ {
			if b, err := os.ReadFile(c.ServerErr); err == nil {
				reason = strings.TrimSpace(string(b))
			} else {
				time.Sleep(100 * time.Millisecond)
			}
		}
	}
	if reason == "" {
		return msg + " (no reason given)."
	}
	if lines := strings.Split(reason, "\n"); len(lines) > 5 {
		reason = strings.Join(lines[:5], "\n")
	}
	return msg + ": " + reason
}

// askCodex runs `codex exec --json` with the oxi2ohip MCP server. Not tried on a PC with Codex
// yet (phase 10a): the flags follow Codex's documented exec mode.
func (c *Client) askCodex(ctx context.Context, prompt string, emit func(agent.Event)) error {
	server, _ := json.Marshal(c.Server[0])
	srvArgs, _ := json.Marshal(c.Server[1:])
	args := []string{"exec", "--json", "--skip-git-repo-check",
		"-c", "mcp_servers.oxi2ohip.command=" + string(server),
		"-c", "mcp_servers.oxi2ohip.args=" + string(srvArgs)}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	args = append(args, "-") // the prompt on stdin
	cmd := c.cmd(ctx, args...)
	cmd.Dir = c.Dir
	cmd.Stdin = strings.NewReader(agent.SystemPrompt + "\n\n" + prompt)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting Codex: %w", err)
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var ev struct {
			Type string `json:"type"`
			Item struct {
				Type      string          `json:"type"`
				Text      string          `json:"text"`
				Tool      string          `json:"tool"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"item"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "item.completed" {
			continue
		}
		switch ev.Item.Type {
		case "agent_message":
			emit(agent.Event{Kind: agent.KindText, Text: ev.Item.Text})
		case "mcp_tool_call":
			emit(agent.Event{Kind: agent.KindToolCall, Tool: ev.Item.Tool, Input: string(ev.Item.Arguments)})
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("Codex stopped: %v %s", err, lastLine(stderr.String()))
	}
	return nil
}

// resultText reads an MCP tool result's content (a string or a list of text blocks).
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		parts = append(parts, b.Text)
	}
	return strings.Join(parts, "\n")
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
