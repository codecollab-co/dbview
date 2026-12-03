package api

import (
	"context"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/internal/app"
)

// AIService is bring-your-own-model chat and the agent. API keys are write-only: they go in
// through SaveProvider and never come back. An answer streams as ai.* events; the call that
// started it returns at once with the ids to match them.
type AIService struct{ a *app.App }

// ListProvidersResponse lists saved providers. They carry hasKey, never a key.
type ListProvidersResponse struct {
	Items []ai.ProviderConfig `json:"items"`
}

// ListProviders returns the saved providers.
func (s *AIService) ListProviders(ctx context.Context, _ Empty) (ListProvidersResponse, error) {
	return do(ctx, s.a, "AIService.ListProviders", func(ctx context.Context) (ListProvidersResponse, error) {
		list, err := s.a.AI.ListProviders(ctx)
		return ListProvidersResponse{Items: nonNil(list)}, err
	})
}

// SaveProviderRequest creates (empty provider.id) or updates a provider. APIKey absent or empty keeps
// the stored key; ClearKey removes it.
type SaveProviderRequest struct {
	Provider ai.ProviderConfig `json:"provider"`
	APIKey   *string           `json:"apiKey,omitempty"`
	ClearKey bool              `json:"clearKey,omitempty"`
}

// SaveProvider validates and stores a provider and its key.
func (s *AIService) SaveProvider(ctx context.Context, req SaveProviderRequest) (ai.ProviderConfig, error) {
	return do(ctx, s.a, "AIService.SaveProvider", func(ctx context.Context) (ai.ProviderConfig, error) {
		in := ai.SaveProviderInput{Config: req.Provider, ClearKey: req.ClearKey}
		if req.APIKey != nil {
			in.APIKey = domain.Secret(*req.APIKey)
		}
		return s.a.AI.SaveProvider(ctx, in)
	})
}

// ProviderIDRequest names one provider.
type ProviderIDRequest struct {
	ProviderID string `json:"providerId"`
}

// TestProvider checks the key, URL and model with a short call. A failed test is a normal answer (ok false).
func (s *AIService) TestProvider(ctx context.Context, req ProviderIDRequest) (ai.TestResult, error) {
	return do(ctx, s.a, "AIService.TestProvider", func(ctx context.Context) (ai.TestResult, error) {
		return s.a.AI.TestProvider(ctx, req.ProviderID)
	})
}

// DeleteProvider removes a provider and its key. A missing id is fine.
func (s *AIService) DeleteProvider(ctx context.Context, req ProviderIDRequest) (Empty, error) {
	return do(ctx, s.a, "AIService.DeleteProvider", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.AI.DeleteProvider(ctx, req.ProviderID)
	})
}

// ListModelsResponse lists the models a provider offers.
type ListModelsResponse struct {
	Items []ai.Model `json:"items"`
}

// ListModels asks the provider for its models.
func (s *AIService) ListModels(ctx context.Context, req ProviderIDRequest) (ListModelsResponse, error) {
	return do(ctx, s.a, "AIService.ListModels", func(ctx context.Context) (ListModelsResponse, error) {
		list, err := s.a.AI.ListModels(ctx, req.ProviderID)
		return ListModelsResponse{Items: nonNil(list)}, err
	})
}

// SendMessageRequest is one user message. Intent is text_to_sql, explain_sql, optimize_sql, fix_error,
// rewrite_sql, make_chart or free_chat (the default). Mode agent needs a connection and lets the model
// call tools within the connection's agent policy.
type SendMessageRequest struct {
	ChatID     domain.ChatID `json:"chatId,omitempty"` // empty starts a new chat
	ProviderID string        `json:"providerId"`
	Model      string        `json:"model,omitempty"`      // empty: the provider's default
	Effort     ai.Effort     `json:"effort,omitempty"`     // low, medium, high, xhigh or max
	Connection string        `json:"connection,omitempty"` // connection name or id
	Intent     ai.Intent     `json:"intent,omitempty"`
	Text       string        `json:"text"`
	Tables     []string      `json:"tables,omitempty"`
	EditorSQL  string        `json:"editorSql,omitempty"`
	LastError  string        `json:"lastError,omitempty"`
	Mode       ai.Mode       `json:"mode,omitempty"` // chat (default) or agent
	PresetID   string        `json:"presetId,omitempty"`
}

// SendMessageResponse identifies the generation whose ai.* events follow.
type SendMessageResponse struct {
	ChatID    domain.ChatID `json:"chatId"`
	MessageID string        `json:"messageId"`
}

// SendMessage stores the message and starts the answer in the background. The answer arrives as ai.token,
// ai.toolcall and ai.pending events and ends with ai.done or ai.failed.
func (s *AIService) SendMessage(ctx context.Context, req SendMessageRequest) (SendMessageResponse, error) {
	return do(ctx, s.a, "AIService.SendMessage", func(ctx context.Context) (SendMessageResponse, error) {
		ready := make(chan struct{}) // events wait until the caller has the ids
		defer close(ready)
		var chatID domain.ChatID
		sink := func(u ai.Update) {
			<-ready
			s.publish(chatID, u)
		}
		h, err := s.a.AI.SendMessage(ctx, ai.SendRequest{
			ChatID: req.ChatID, ProviderID: req.ProviderID, Model: req.Model, Effort: req.Effort, Connection: req.Connection,
			Intent: req.Intent, Text: req.Text, Tables: req.Tables, EditorSQL: req.EditorSQL, LastError: req.LastError,
			Mode: req.Mode, PresetID: req.PresetID,
		}, sink)
		if err != nil {
			return SendMessageResponse{}, err
		}
		chatID = h.ChatID // set before ready closes; the sink only reads it after
		go s.finish(h)
		return SendMessageResponse{ChatID: h.ChatID, MessageID: h.MessageID}, nil
	})
}

// publish turns a streamed update into its event. done and error come from finish instead.
func (s *AIService) publish(chat domain.ChatID, u ai.Update) {
	switch u.Type {
	case "token":
		s.a.Bus.Publish(app.AITokenEvent{ChatID: chat, MessageID: u.MessageID, Kind: u.Kind, Text: u.Text})
	case "toolcall":
		s.a.Bus.Publish(app.AIToolCallEvent{ChatID: chat, MessageID: u.MessageID, CallID: u.CallID, Tool: u.Tool,
			Input: u.Input, State: u.State, ResultPreview: u.Preview})
	case "pending":
		s.a.Bus.Publish(app.AIPendingEvent{ChatID: chat, MessageID: u.MessageID, ActionID: u.ActionID,
			ConnectionID: domain.ConnectionID(u.ConnectionID), SQL: u.SQL})
	}
}

// finish publishes the last event of a generation.
func (s *AIService) finish(h ai.SendHandle) {
	res := <-h.Done
	if res.Err != nil {
		s.a.Bus.Publish(app.AIFailedEvent{ChatID: h.ChatID, MessageID: h.MessageID, Error: app.ToErrorBody(res.Err, "")})
		return
	}
	s.a.Bus.Publish(app.AIDoneEvent{ChatID: h.ChatID, MessageID: h.MessageID, StopReason: res.StopReason, StopDetail: res.StopDetail,
		Usage: res.Usage, Text: res.Text, SQL: nonNil(res.SQL), Chart: res.Chart})
}

// MessageIDRequest names one message.
type MessageIDRequest struct {
	MessageID string `json:"messageId"`
}

// CancelGeneration stops a running generation and any statement it started. One that already ended is fine.
func (s *AIService) CancelGeneration(ctx context.Context, req MessageIDRequest) (Empty, error) {
	return do(ctx, s.a, "AIService.CancelGeneration", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.AI.CancelGeneration(ctx, req.MessageID)
	})
}

// ListChatsRequest limits the list (default and maximum 1000).
type ListChatsRequest struct {
	Limit int `json:"limit,omitempty"`
}

// ListChatsResponse lists chats, newest first.
type ListChatsResponse struct {
	Items []ai.Chat `json:"items"`
}

// ListChats returns saved chats, most recently updated first.
func (s *AIService) ListChats(ctx context.Context, req ListChatsRequest) (ListChatsResponse, error) {
	return do(ctx, s.a, "AIService.ListChats", func(ctx context.Context) (ListChatsResponse, error) {
		list, err := s.a.AI.ListChats(ctx, req.Limit)
		return ListChatsResponse{Items: nonNil(list)}, err
	})
}

// ChatIDRequest names one chat.
type ChatIDRequest struct {
	ChatID domain.ChatID `json:"chatId"`
}

// GetMessagesResponse holds the saved messages of a chat in order.
type GetMessagesResponse struct {
	Items []ai.StoredMessage `json:"items"`
}

// GetMessages returns the saved messages of a chat.
func (s *AIService) GetMessages(ctx context.Context, req ChatIDRequest) (GetMessagesResponse, error) {
	return do(ctx, s.a, "AIService.GetMessages", func(ctx context.Context) (GetMessagesResponse, error) {
		list, err := s.a.AI.GetMessages(ctx, req.ChatID)
		return GetMessagesResponse{Items: nonNil(list)}, err
	})
}

// RenameChatRequest gives a chat a new title (1 to 200 characters).
type RenameChatRequest struct {
	ChatID domain.ChatID `json:"chatId"`
	Title  string        `json:"title"`
}

// RenameChat changes a chat's title.
func (s *AIService) RenameChat(ctx context.Context, req RenameChatRequest) (Empty, error) {
	return do(ctx, s.a, "AIService.RenameChat", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.AI.RenameChat(ctx, req.ChatID, req.Title)
	})
}

// DeleteChat removes a chat and its messages.
func (s *AIService) DeleteChat(ctx context.Context, req ChatIDRequest) (Empty, error) {
	return do(ctx, s.a, "AIService.DeleteChat", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.AI.DeleteChat(ctx, req.ChatID)
	})
}

// SearchChatsRequest searches message text by words.
type SearchChatsRequest struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

// SearchChatsResponse lists matching messages.
type SearchChatsResponse struct {
	Items []ai.SearchHit `json:"items"`
}

// SearchChats finds chat messages by words.
func (s *AIService) SearchChats(ctx context.Context, req SearchChatsRequest) (SearchChatsResponse, error) {
	return do(ctx, s.a, "AIService.SearchChats", func(ctx context.Context) (SearchChatsResponse, error) {
		list, err := s.a.AI.SearchChats(ctx, req.Query, req.Limit)
		return SearchChatsResponse{Items: nonNil(list)}, err
	})
}

// SentContextResponse is the exact text sent to the model for an answer.
type SentContextResponse struct {
	Text string `json:"text"`
}

// GetSentContext returns what was sent to the model for an answer (NOT_FOUND when nothing is recorded).
func (s *AIService) GetSentContext(ctx context.Context, req MessageIDRequest) (SentContextResponse, error) {
	return do(ctx, s.a, "AIService.GetSentContext", func(ctx context.Context) (SentContextResponse, error) {
		t, err := s.a.AI.GetSentContext(ctx, req.MessageID)
		return SentContextResponse{Text: t}, err
	})
}

// GetUsage sums the tokens of a chat.
func (s *AIService) GetUsage(ctx context.Context, req ChatIDRequest) (ai.Usage, error) {
	return do(ctx, s.a, "AIService.GetUsage", func(ctx context.Context) (ai.Usage, error) {
		return s.a.AI.GetUsage(ctx, req.ChatID)
	})
}
