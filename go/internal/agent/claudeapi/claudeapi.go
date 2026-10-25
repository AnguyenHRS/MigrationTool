// Package claudeapi runs the oxi2ohip agent through the Claude API (Messages API with tool use,
// streamed). The key comes from .env (AI_API_KEY, hard rule 3) and is never logged.
package claudeapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"

	"oxi2ohip/internal/agent"
	"oxi2ohip/internal/agent/tools"
)

// DefaultModel is Claude Opus 5.5; Claude Sonnet 5.5 can be chosen in the settings.
const DefaultModel = "claude-opus-5-5"

// maxTurns bounds one Ask: model calls in its tool loop.
const maxTurns = 25

// Client is one conversation with the Claude API.
type Client struct {
	api   anthropic.Client
	model string
	env   tools.Env

	mu      sync.Mutex
	history []anthropic.BetaMessageParam
}

// New returns a conversation; opts are for tests (e.g. option.WithBaseURL).
func New(key, model string, env tools.Env, opts ...option.RequestOption) *Client {
	if model == "" {
		model = DefaultModel
	}
	opts = append([]option.RequestOption{option.WithAPIKey(key)}, opts...)
	return &Client{api: anthropic.NewClient(opts...), model: model, env: env}
}

func toolParams(env tools.Env) []anthropic.BetaToolUnionParam {
	var out []anthropic.BetaToolUnionParam
	for _, t := range tools.AllFor(env) {
		req, _ := t.Schema["required"].([]string)
		tp := anthropic.BetaToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			InputSchema: anthropic.BetaToolInputSchemaParam{
				Properties:  t.Schema["properties"],
				Required:    req,
				ExtraFields: map[string]any{"additionalProperties": false},
			},
			// Inputs stream as they are generated; tools.Call checks every input against the schema,
			// so a truncated one is refused, never run.
			EagerInputStreaming: anthropic.Bool(true),
		}
		out = append(out, anthropic.BetaToolUnionParam{OfTool: &tp})
	}
	// Oracle documentation (phase 10c): Anthropic's web search and fetch, on docs.oracle.com only.
	out = append(out,
		anthropic.BetaToolUnionParam{OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{AllowedDomains: OracleDocs, MaxUses: anthropic.Int(5)}},
		anthropic.BetaToolUnionParam{OfWebFetchTool20260209: &anthropic.BetaWebFetchTool20260209Param{AllowedDomains: OracleDocs, MaxUses: anthropic.Int(5)}},
	)
	return out
}

// OracleDocs is the only site the agent may search or read on the web.
var OracleDocs = []string{"docs.oracle.com"}

// State is the conversation so far (the messages as the API takes them).
func (c *Client) State() (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.Marshal(c.history)
}

// Restore continues a conversation from State.
func (c *Client) Restore(b json.RawMessage) error {
	var h []anthropic.BetaMessageParam
	if err := json.Unmarshal(b, &h); err != nil {
		return fmt.Errorf("reading the conversation: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history = h
	return nil
}

// Ask sends the user's message and runs the tool loop until the model answers.
func (c *Client) Ask(ctx context.Context, prompt string, emit func(agent.Event)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history = append(c.history, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(prompt)))
	for turn := 0; turn < maxTurns; turn++ {
		msg, err := c.stream(ctx, emit)
		if err != nil {
			c.history = c.history[:len(c.history)-1] // the failed message is not part of the conversation
			return err
		}
		switch msg.StopReason {
		case anthropic.BetaStopReasonRefusal:
			c.history = append(c.history, msg.ToParam())
			return errors.New("the model declined this request")
		case anthropic.BetaStopReasonMaxTokens:
			c.history = append(c.history, msg.ToParam())
			return errors.New("the answer reached the length limit; ask for a shorter answer")
		}
		c.history = append(c.history, msg.ToParam())
		var results []anthropic.BetaContentBlockParamUnion
		for _, block := range msg.Content {
			if srv, ok := block.AsAny().(anthropic.BetaServerToolUseBlock); ok {
				// Run by Anthropic (web search / fetch); shown in the trace, nothing to answer.
				input, _ := json.Marshal(srv.Input)
				emit(agent.Event{Kind: agent.KindToolCall, Tool: string(srv.Name), Input: string(input)})
				continue
			}
			use, ok := block.AsAny().(anthropic.BetaToolUseBlock)
			if !ok {
				continue
			}
			input, _ := json.Marshal(use.Input)
			emit(agent.Event{Kind: agent.KindToolCall, Tool: use.Name, Input: string(input)})
			out, err := tools.Call(ctx, c.env, use.Name, input)
			if err != nil {
				emit(agent.Event{Kind: agent.KindToolResult, Tool: use.Name, Text: "error: " + err.Error()})
				results = append(results, anthropic.NewBetaToolResultBlock(use.ID, err.Error(), true))
				continue
			}
			emit(agent.Event{Kind: agent.KindToolResult, Tool: use.Name, Text: agent.Preview(out)})
			results = append(results, anthropic.NewBetaToolResultBlock(use.ID, out, false))
		}
		if msg.StopReason != anthropic.BetaStopReasonToolUse && msg.StopReason != anthropic.BetaStopReasonPauseTurn {
			return nil
		}
		if len(results) > 0 {
			// All results of one turn go back in a single user message.
			c.history = append(c.history, anthropic.NewBetaUserMessage(results...))
		}
	}
	return fmt.Errorf("stopped after %d model calls without a final answer", maxTurns)
}

// stream sends the conversation and passes the answer text on as it arrives.
func (c *Client) stream(ctx context.Context, emit func(agent.Event)) (anthropic.BetaMessage, error) {
	params := anthropic.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: 64000,
		// The system prompt and the tools never change: one cache breakpoint covers both.
		System:   []anthropic.BetaTextBlockParam{{Text: agent.SystemPrompt, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
		Tools:    toolParams(c.env),
		Messages: c.history,
		// A request a safety classifier declines is answered by the fallback model chosen by
		// refusal category, inside the same call.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()},
	}
	st := c.api.Beta.Messages.NewStreaming(ctx, params)
	var msg anthropic.BetaMessage
	for st.Next() {
		ev := st.Current()
		if err := msg.Accumulate(ev); err != nil {
			return msg, err
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok && t.Text != "" {
				emit(agent.Event{Kind: agent.KindText, Text: t.Text})
			}
		}
	}
	if err := st.Err(); err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case 401, 403:
				return msg, errors.New("the Claude API refused the key (AI_API_KEY): check it on the AI assistant screen")
			case 429:
				return msg, errors.New("the Claude API rate limit was reached; wait a moment and ask again")
			}
			return msg, fmt.Errorf("Claude API error %d", apiErr.StatusCode)
		}
		return msg, fmt.Errorf("Claude API: %w", err)
	}
	return msg, nil
}
