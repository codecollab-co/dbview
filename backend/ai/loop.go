package ai

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/codecollab-co/dbview/core/errs"
)

// Update is one live event for the UI or the CLI. Type is token, thinking,
// toolcall, pending, done or error; the other fields depend on it.
type Update struct {
	Type      string `json:"type"`
	MessageID string `json:"messageId,omitempty"`
	Kind      string `json:"kind,omitempty"` // token: text or thinking
	Text      string `json:"text,omitempty"`
	// toolcall
	CallID  string          `json:"callId,omitempty"`
	Tool    string          `json:"tool,omitempty"`
	Input   json.RawMessage `json:"input,omitempty"`
	State   string          `json:"state,omitempty"` // running, done, failed
	Preview string          `json:"resultPreview,omitempty"`
	// pending
	ActionID     string `json:"actionId,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
	SQL          string `json:"sql,omitempty"`
	// done and error
	StopReason string      `json:"stopReason,omitempty"`
	Usage      *Usage      `json:"usage,omitempty"`
	Error      *errs.Error `json:"error,omitempty"`
}

// ToolBox is the set of tools the model may call. Call never returns an
// error: a failure is a ToolResultBlock with IsError, so the model can react.
type ToolBox interface {
	Specs() []ToolSpec
	Call(ctx context.Context, call ToolUseBlock) ToolResultBlock
}

// Loop limits.
const (
	DefaultMaxTurns    = 12
	DefaultTokenBudget = 400_000
)

// Stop reasons the loop adds to the provider's own.
const (
	StopMaxTurns    = "max_turns"
	StopTokenBudget = "token_budget"
)

// Loop is the manual model loop we own: call the model, run its tool calls,
// repeat. With no ToolBox it is a single call. Approval gates live in the
// tools, so every step stays visible here.
type Loop struct {
	Provider  Provider
	Model     string
	Effort    Effort
	MaxTokens int
	Tools     ToolBox
	// MaxTurns is the most rounds of tool calls per user message (default 12).
	MaxTurns int
	// TokenBudget stops the loop once input plus output tokens of all calls reach it (default 400,000).
	TokenBudget int
	Emit        func(Update)
}

// Turn is one message the loop produced, with what it cost.
type Turn struct {
	Message    Message
	Usage      Usage
	Stop       string
	StopDetail string
}

// LoopResult is everything a run produced. On error it still holds the turns
// completed so far, so a caller can save them.
type LoopResult struct {
	Turns []Turn
	Usage Usage
	// Stop is the provider's stop reason, or max_turns, token_budget.
	Stop       string
	StopDetail string
	// Request is the last request sent: the exact record of what the model saw.
	Request ChatRequest
}

func (l *Loop) emit(u Update) {
	if l.Emit != nil {
		l.Emit(u)
	}
}

// Run sends history (which must end with a user message) and loops until the
// model stops asking for tools, a limit is hit, or ctx is cancelled.
func (l *Loop) Run(ctx context.Context, system string, history []Message) (LoopResult, error) {
	maxTurns, budget := l.MaxTurns, l.TokenBudget
	if maxTurns <= 0 {
		maxTurns = DefaultMaxTurns
	}
	if budget <= 0 {
		budget = DefaultTokenBudget
	}
	var specs []ToolSpec
	if l.Tools != nil {
		specs = l.Tools.Specs()
	}
	msgs := append([]Message(nil), history...)
	var res LoopResult

	for rounds := 0; ; {
		req := ChatRequest{Model: l.Model, System: system, Messages: msgs, Tools: specs, MaxTokens: l.MaxTokens, Effort: l.Effort}
		res.Request = req
		ch, err := l.Provider.Stream(ctx, req)
		if err != nil {
			return res, err
		}
		got, err := Collect(ch, func(ev Event) {
			switch e := ev.(type) {
			case TextEvent:
				l.emit(Update{Type: "token", Kind: "text", Text: e.Text})
			case ThinkingEvent:
				l.emit(Update{Type: "token", Kind: "thinking", Text: e.Text})
			}
		})
		if err != nil {
			return res, err
		}
		assistant := Message{Role: RoleAssistant, Blocks: got.Done.Content}
		res.Turns = append(res.Turns, Turn{Message: assistant, Usage: got.Done.Usage, Stop: string(got.Done.Stop), StopDetail: got.Done.StopDetail})
		res.Usage.Add(got.Done.Usage)
		msgs = append(msgs, assistant)
		res.Stop, res.StopDetail = string(got.Done.Stop), got.Done.StopDetail

		calls := toolCalls(got.Done.Content)
		if got.Done.Stop != StopToolUse || len(calls) == 0 || l.Tools == nil {
			return res, nil
		}
		limit := ""
		switch {
		case rounds >= maxTurns:
			limit = StopMaxTurns
		case res.Usage.Total() >= budget:
			limit = StopTokenBudget
		}

		// Every tool call needs a result, even when we stop, so the saved
		// conversation stays valid for the next message.
		results := make([]Block, 0, len(calls))
		for _, call := range calls {
			var r ToolResultBlock
			switch {
			case limit != "":
				r = ToolResultBlock{ToolUseID: call.ID, IsError: true, Content: "Not run: the step or token limit for this message was reached."}
			case ctx.Err() != nil:
				r = ToolResultBlock{ToolUseID: call.ID, IsError: true, Content: "Not run: the request was cancelled."}
			default:
				l.emit(Update{Type: "toolcall", CallID: call.ID, Tool: call.Name, Input: call.Input, State: "running"})
				r = l.Tools.Call(ctx, call)
				r.ToolUseID = call.ID
				state := "done"
				if r.IsError {
					state = "failed"
				}
				l.emit(Update{Type: "toolcall", CallID: call.ID, Tool: call.Name, Input: call.Input, State: state, Preview: preview(r.Content)})
			}
			results = append(results, r)
		}
		toolMsg := Message{Role: RoleUser, Blocks: results}
		res.Turns = append(res.Turns, Turn{Message: toolMsg})
		msgs = append(msgs, toolMsg)
		if limit != "" {
			res.Stop = limit
			return res, nil
		}
		if err := ctx.Err(); err != nil {
			return res, ctxError(ctx, err)
		}
		rounds++
	}
}

func preview(s string) string {
	const n = 300
	if len(s) <= n {
		return s
	}
	return fmt.Sprintf("%s... (%d more bytes)", s[:n], len(s)-n)
}

// toolCalls reads the calls from the assistant content, the one source of truth
// (ToolCallEvents are only a live preview).
func toolCalls(content []Block) []ToolUseBlock {
	var out []ToolUseBlock
	for _, b := range content {
		if c, ok := b.(ToolUseBlock); ok {
			out = append(out, c)
		}
	}
	return out
}
