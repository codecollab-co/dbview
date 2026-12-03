package app

import (
	"encoding/json"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
)

// Event names of AI generation (_design_docs/03, section 3).
const (
	EventAIToken    = "ai.token"
	EventAIToolCall = "ai.toolcall"
	EventAIPending  = "ai.pending"
	EventAIDone     = "ai.done"
	EventAIFailed   = "ai.failed"
)

// AITokenEvent is one piece of the answer (kind text) or of the model's reasoning (kind thinking).
type AITokenEvent struct {
	ChatID    domain.ChatID `json:"chatId"`
	MessageID string        `json:"messageId"`
	Kind      string        `json:"kind"`
	Text      string        `json:"text"`
}

// EventName implements events.Event.
func (AITokenEvent) EventName() string { return EventAIToken }

// AIToolCallEvent reports a tool the agent runs: running first, then done or failed.
type AIToolCallEvent struct {
	ChatID        domain.ChatID   `json:"chatId"`
	MessageID     string          `json:"messageId"`
	CallID        string          `json:"callId"`
	Tool          string          `json:"tool"`
	Input         json.RawMessage `json:"input,omitempty"`
	State         string          `json:"state"` // running, done or failed
	ResultPreview string          `json:"resultPreview,omitempty"`
}

// EventName implements events.Event.
func (AIToolCallEvent) EventName() string { return EventAIToolCall }

// AIPendingEvent says the agent waits for a person to approve one statement. The same request also
// arrives as approval.waiting; use ApprovalService.Approve or Reject with ActionID.
type AIPendingEvent struct {
	ChatID       domain.ChatID       `json:"chatId"`
	MessageID    string              `json:"messageId"`
	ActionID     string              `json:"actionId"`
	ConnectionID domain.ConnectionID `json:"connectionId"`
	SQL          string              `json:"sql"`
}

// EventName implements events.Event.
func (AIPendingEvent) EventName() string { return EventAIPending }

// AIDoneEvent ends a generation that produced an answer (also one that stopped on a limit; see StopReason).
type AIDoneEvent struct {
	ChatID     domain.ChatID       `json:"chatId"`
	MessageID  string              `json:"messageId"`
	StopReason string              `json:"stopReason"`
	StopDetail string              `json:"stopDetail,omitempty"`
	Usage      ai.Usage            `json:"usage"`
	Text       string              `json:"text"`
	SQL        []string            `json:"sql"`             // code blocks of the answer: proposals, never run by DBView
	Chart      *ai.ChartSuggestion `json:"chart,omitempty"` // make_chart only
}

// EventName implements events.Event.
func (AIDoneEvent) EventName() string { return EventAIDone }

// AIFailedEvent ends a generation that failed or was cancelled (code CANCELLED).
type AIFailedEvent struct {
	ChatID    domain.ChatID `json:"chatId"`
	MessageID string        `json:"messageId"`
	Error     ErrorBody     `json:"error"`
}

// EventName implements events.Event.
func (AIFailedEvent) EventName() string { return EventAIFailed }
