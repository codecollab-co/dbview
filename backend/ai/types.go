// Package ai is DBView's bring-your-own-model layer: providers behind one
// port, the context builder, intents, chat storage ports and the agent loop.
//
// Keys live only in the secret store. Nothing here prints or returns one.
package ai

import (
	"context"
	"encoding/json"
)

// ProviderKind names a provider family.
type ProviderKind string

// The provider families.
const (
	KindAnthropic        ProviderKind = "anthropic"
	KindOpenAICompatible ProviderKind = "openai-compatible"
	KindGemini           ProviderKind = "gemini"
)

// Valid reports whether k is a known family.
func (k ProviderKind) Valid() bool {
	return k == KindAnthropic || k == KindOpenAICompatible || k == KindGemini
}

// Role is who wrote a message. Tool results travel in user messages.
type Role string

// The roles.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Block is one piece of a message: text, thinking, a tool call or a tool result.
type Block interface{ isBlock() }

// TextBlock is plain text.
type TextBlock struct{ Text string }

// ThinkingBlock is model reasoning. Signature (or RedactedData) must be sent
// back unchanged in later turns of the same conversation.
type ThinkingBlock struct {
	Text         string
	Signature    string
	RedactedData string
}

// ToolUseBlock is a tool call from the model. Signature is an opaque provider
// token that must be echoed back (Gemini thought signatures).
type ToolUseBlock struct {
	ID        string
	Name      string
	Input     json.RawMessage
	Signature string
}

// ToolResultBlock is the answer to one ToolUseBlock.
type ToolResultBlock struct {
	ToolUseID string
	Content   string
	IsError   bool
}

func (TextBlock) isBlock()       {}
func (ThinkingBlock) isBlock()   {}
func (ToolUseBlock) isBlock()    {}
func (ToolResultBlock) isBlock() {}

// Message is one turn of a conversation.
type Message struct {
	Role   Role
	Blocks []Block
}

// UserText returns a user message with one text block.
func UserText(s string) Message { return Message{Role: RoleUser, Blocks: []Block{TextBlock{Text: s}}} }

// Text joins the text blocks of m.
func (m Message) Text() string {
	var out string
	for _, b := range m.Blocks {
		if t, ok := b.(TextBlock); ok {
			out += t.Text
		}
	}
	return out
}

// ToolSpec describes a tool the model may call. Schema is a JSON Schema object
// kept to the common subset (type, properties, required, enum, description).
type ToolSpec struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Effort is how hard a model should think, where the model supports it.
type Effort string

// The effort levels.
const (
	EffortLow    Effort = "low"
	EffortMedium Effort = "medium"
	EffortHigh   Effort = "high"
	EffortXHigh  Effort = "xhigh"
	EffortMax    Effort = "max"
)

// Valid reports whether e is empty (provider default) or a known level.
func (e Effort) Valid() bool {
	switch e {
	case "", EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax:
		return true
	}
	return false
}

// ChatRequest is one model call. Sampling parameters are deliberately absent:
// newer Claude models reject them.
type ChatRequest struct {
	Model     string
	System    string
	Messages  []Message
	Tools     []ToolSpec
	MaxTokens int // 0 means the provider's configured default
	Effort    Effort
}

// Usage counts tokens for one call.
type Usage struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	CacheReadTokens  int `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
}

// Add adds o to u.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadTokens += o.CacheReadTokens
	u.CacheWriteTokens += o.CacheWriteTokens
}

// Total is input plus output tokens.
func (u Usage) Total() int { return u.InputTokens + u.OutputTokens }

// StopReason says why a model call ended.
type StopReason string

// The stop reasons.
const (
	StopEnd       StopReason = "end_turn"
	StopToolUse   StopReason = "tool_use"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
	StopOther     StopReason = "other"
)

// Event is one item of a model stream. The stream ends with exactly one
// DoneEvent or ErrorEvent, then the channel closes.
type Event interface{ isEvent() }

// TextEvent is a piece of answer text.
type TextEvent struct{ Text string }

// ThinkingEvent is a piece of reasoning summary.
type ThinkingEvent struct{ Text string }

// ToolCallEvent is a complete tool call.
type ToolCallEvent struct{ Call ToolUseBlock }

// DoneEvent ends a successful stream. Content is the whole assistant turn,
// including thinking blocks, ready to append to the history.
type DoneEvent struct {
	Stop StopReason
	// StopDetail is the refusal category when Stop is StopRefusal.
	StopDetail string
	Usage      Usage
	Content    []Block
}

// ErrorEvent ends a failed stream. Err is an *errs.Error.
type ErrorEvent struct{ Err error }

func (TextEvent) isEvent()     {}
func (ThinkingEvent) isEvent() {}
func (ToolCallEvent) isEvent() {}
func (DoneEvent) isEvent()     {}
func (ErrorEvent) isEvent()    {}

// Model is one model a provider offers.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Provider is the one port every model family implements.
type Provider interface {
	ListModels(ctx context.Context) ([]Model, error)
	// Stream starts a call. The error is only for a request that is invalid
	// before anything is sent; failures during the call arrive as ErrorEvent.
	// Cancelling ctx stops the call.
	Stream(ctx context.Context, req ChatRequest) (<-chan Event, error)
}
