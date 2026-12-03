package ai

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

// Secrets is where API keys live. The OS keychain implements it; nothing else
// ever stores a key. (Same shape as the connection service's port.)
type Secrets interface {
	Get(ref string) (domain.Secret, error)
	Set(ref string, value domain.Secret) error
	Delete(ref string) error
}

// SchemaReader reads structure. *schema.Service implements it.
type SchemaReader interface {
	Objects(ctx context.Context, ref, database, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error)
	Table(ctx context.Context, ref, database, schema, name string) (domain.TableDetail, error)
}

// SQLRunner runs SQL through the Guard. *query.Service implements it. The AI
// layer has no other way to touch a database.
type SQLRunner interface {
	Run(ctx context.Context, req query.RunRequest) (query.RunResult, error)
}

// Connections resolves saved connections. *conn.Service implements it.
type Connections interface {
	Resolve(ctx context.Context, ref string) (domain.Connection, error)
	List(ctx context.Context) ([]domain.Connection, error)
	Dialect(c domain.Connection) (domain.Dialect, error)
}

// PolicySource gives the agent policy of a connection (none, read,
// write-with-approval). The agent can never be more permissive than this.
type PolicySource interface {
	AgentPolicy(ctx context.Context, id domain.ConnectionID) (guard.AgentPolicy, error)
}

// FixedPolicy is a PolicySource that answers the same for every connection.
type FixedPolicy guard.AgentPolicy

// AgentPolicy implements PolicySource.
func (p FixedPolicy) AgentPolicy(context.Context, domain.ConnectionID) (guard.AgentPolicy, error) {
	return guard.AgentPolicy(p), nil
}

// ApprovalRequest asks a person to approve one statement the agent wants to run.
type ApprovalRequest struct {
	ConnectionID   domain.ConnectionID
	ConnectionName string
	SQL            string
	Reason         string
}

// ApprovalState is how an approval ended.
type ApprovalState string

// The approval outcomes.
const (
	ApprovalApproved ApprovalState = "approved"
	ApprovalRejected ApprovalState = "rejected"
	ApprovalExpired  ApprovalState = "expired"
)

// Approver is the narrow port to the approval service (backend/core/approval).
// Request registers a pending action holding exactly the SQL and returns its
// id. Wait blocks until a person decides, the request expires or ctx ends.
// Consume marks an approved action as used, once, for exactly that connection
// and SQL; only then may the agent run it.
type Approver interface {
	Request(ctx context.Context, req ApprovalRequest) (actionID string, err error)
	Wait(ctx context.Context, actionID string) (ApprovalState, error)
	Consume(ctx context.Context, actionID string, connection domain.ConnectionID, sql string) error
}

// Chat is a saved conversation.
type Chat struct {
	ID           domain.ChatID       `json:"id"`
	Title        string              `json:"title"`
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	ProviderID   string              `json:"providerId,omitempty"`
	Model        string              `json:"model"`
	CreatedAt    time.Time           `json:"createdAt"`
	UpdatedAt    time.Time           `json:"updatedAt"`
}

// Stored message roles. A tool message carries tool results and is sent to a
// model as a user message.
const (
	StoredUser      = "user"
	StoredAssistant = "assistant"
	StoredTool      = "tool"
)

// StoredMessage is one saved turn.
type StoredMessage struct {
	ID          string        `json:"id"`
	ChatID      domain.ChatID `json:"chatId"`
	Seq         int           `json:"seq"`
	Role        string        `json:"role"`
	Blocks      []Block       `json:"-"`
	Text        string        `json:"text"`
	SentContext string        `json:"-"`
	Usage       Usage         `json:"usage"`
	StopReason  string        `json:"stopReason,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
}

// SearchHit is one chat message that matched a search.
type SearchHit struct {
	ChatID    domain.ChatID `json:"chatId"`
	ChatTitle string        `json:"chatTitle"`
	MessageID string        `json:"messageId"`
	Role      string        `json:"role"`
	Excerpt   string        `json:"excerpt"`
}

// Preset is a saved system prompt. It is added to the safety rules, never replaces them.
type Preset struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SystemText    string `json:"systemText"`
	DefaultIntent Intent `json:"defaultIntent"`
}

// Repository stores providers, presets, chats and per-connection AI limits.
// The app database implements it (backend/store/ai.go). It never sees a key.
type Repository interface {
	SaveProvider(ctx context.Context, p ProviderConfig) error
	GetProvider(ctx context.Context, id string) (ProviderConfig, error)
	ListProviders(ctx context.Context) ([]ProviderConfig, error)
	DeleteProvider(ctx context.Context, id string) error

	SavePreset(ctx context.Context, p Preset) error
	GetPreset(ctx context.Context, id string) (Preset, error)
	ListPresets(ctx context.Context) ([]Preset, error)
	DeletePreset(ctx context.Context, id string) error

	CreateChat(ctx context.Context, c Chat) error
	GetChat(ctx context.Context, id domain.ChatID) (Chat, error)
	ListChats(ctx context.Context, limit int) ([]Chat, error)
	RenameChat(ctx context.Context, id domain.ChatID, title string, at time.Time) error
	DeleteChat(ctx context.Context, id domain.ChatID) error

	// AppendMessage assigns Seq and indexes the text for search. Text must already be redacted.
	AppendMessage(ctx context.Context, m StoredMessage) (StoredMessage, error)
	ListMessages(ctx context.Context, id domain.ChatID) ([]StoredMessage, error)
	GetMessage(ctx context.Context, id string) (StoredMessage, error)
	SetSentContext(ctx context.Context, messageID, sent string) error
	SearchChats(ctx context.Context, q string, limit int) ([]SearchHit, error)
	ChatUsage(ctx context.Context, id domain.ChatID) (Usage, error)

	GetContextPolicy(ctx context.Context, id domain.ConnectionID) (ContextPolicy, bool, error)
	SetContextPolicy(ctx context.Context, id domain.ConnectionID, p ContextPolicy) error
}
