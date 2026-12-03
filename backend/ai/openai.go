package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// openaiProvider speaks the chat-completions API that OpenAI, Azure OpenAI,
// Ollama, LM Studio, vLLM, OpenRouter and many others share.
type openaiProvider struct {
	base   string
	key    string
	opts   Options
	hc     *http.Client
	retry  RetryPolicy
	maxTok string
}

func newOpenAI(baseURL, key string, o Options, hc *http.Client) *openaiProvider {
	field := o.MaxTokensField
	if field == "" {
		field = "max_tokens"
		if u, err := url.Parse(baseURL); err == nil && u.Hostname() == "api.openai.com" {
			field = "max_completion_tokens"
		}
	}
	return &openaiProvider{
		base: strings.TrimRight(baseURL, "/"), key: key, opts: o, hc: hc, maxTok: field,
		retry: RetryPolicy{MaxRetries: o.retries()},
	}
}

func (p *openaiProvider) newRequest(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, withQuery(p.base+path, p.opts.QueryParams), r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	setAuth(req, p.opts, p.key)
	return req, nil
}

// ListModels reads GET /models.
func (p *openaiProvider) ListModels(ctx context.Context) ([]Model, error) {
	resp, err := p.retry.do(ctx, p.hc, "The model server", []string{p.key}, func() (*http.Request, error) {
		return p.newRequest(ctx, http.MethodGet, "/models", nil)
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return nil, errs.Wrap(errs.AIProviderError, "The model server sent a model list DBView could not read.", err)
	}
	models := make([]Model, 0, len(out.Data))
	for _, m := range out.Data {
		models = append(models, Model{ID: m.ID})
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models, nil
}

type oaiToolCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    *string       `json:"content"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

func str(s string) *string { return &s }

func toOpenAIMessages(system string, msgs []Message) []oaiMessage {
	var out []oaiMessage
	if system != "" {
		out = append(out, oaiMessage{Role: "system", Content: str(system)})
	}
	for _, m := range msgs {
		if m.Role == RoleAssistant {
			am := oaiMessage{Role: "assistant"}
			var text string
			for _, b := range m.Blocks {
				switch v := b.(type) {
				case TextBlock:
					text += v.Text
				case ToolUseBlock:
					tc := oaiToolCall{ID: v.ID, Type: "function"}
					tc.Function.Name = v.Name
					tc.Function.Arguments = string(v.Input)
					if tc.Function.Arguments == "" {
						tc.Function.Arguments = "{}"
					}
					am.ToolCalls = append(am.ToolCalls, tc)
				}
			}
			if text != "" || len(am.ToolCalls) == 0 {
				am.Content = str(text)
			}
			out = append(out, am)
			continue
		}
		var text string
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case ToolResultBlock:
				out = append(out, oaiMessage{Role: "tool", ToolCallID: v.ToolUseID, Content: str(v.Content)})
			case TextBlock:
				text += v.Text
			}
		}
		if text != "" {
			out = append(out, oaiMessage{Role: "user", Content: str(text)})
		}
	}
	return out
}

// Stream sends one streamed chat-completions request.
func (p *openaiProvider) Stream(ctx context.Context, req ChatRequest) (<-chan Event, error) {
	if req.Model == "" {
		return nil, errs.New(errs.InvalidArgument, "No model is set for this provider.").WithDetail("field: model")
	}
	max := req.MaxTokens
	if max <= 0 {
		max = p.opts.MaxTokens
	}
	if max <= 0 {
		max = DefaultMaxTokens
	}
	body := map[string]any{
		"model":          req.Model,
		"messages":       toOpenAIMessages(req.System, req.Messages),
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		p.maxTok:         max,
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
				"name": t.Name, "description": t.Description, "parameters": t.Schema,
			}})
		}
		body["tools"] = tools
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not build the request.", err)
	}
	return runStream(ctx, p.opts.idle(), func(ctx context.Context, emit func(Event) bool) error {
		resp, err := p.retry.do(ctx, p.hc, "The model server", []string{p.key}, func() (*http.Request, error) {
			r, err := p.newRequest(ctx, http.MethodPost, "/chat/completions", raw)
			if err == nil {
				r.Header.Set("Accept", "text/event-stream")
			}
			return r, err
		})
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()

		var (
			text    strings.Builder
			calls   = map[int]*oaiToolCall{}
			usage   Usage
			finish  string
			sawData bool
		)
		err = sseLines(resp.Body, func(data []byte) error {
			sawData = true
			emit(nil)
			var chunk struct {
				Error   json.RawMessage `json:"error"`
				Choices []struct {
					Delta struct {
						Content   string        `json:"content"`
						Reasoning string        `json:"reasoning_content"`
						Think     string        `json:"reasoning"`
						ToolCalls []oaiToolCall `json:"tool_calls"`
					} `json:"delta"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
				Usage *struct {
					Prompt     int `json:"prompt_tokens"`
					Completion int `json:"completion_tokens"`
				} `json:"usage"`
			}
			if err := json.Unmarshal(data, &chunk); err != nil {
				return errs.Wrap(errs.AIProviderError, "The model server sent a stream chunk DBView could not read.", err).
					WithDetail(scrub(string(data[:min(len(data), 200)]), p.key))
			}
			if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
				return statusError("The model server", http.StatusBadGateway, string(chunk.Error), "", []string{p.key})
			}
			if chunk.Usage != nil {
				usage = Usage{InputTokens: chunk.Usage.Prompt, OutputTokens: chunk.Usage.Completion}
			}
			for _, c := range chunk.Choices {
				if c.Delta.Content != "" {
					text.WriteString(c.Delta.Content)
					emit(TextEvent{Text: c.Delta.Content})
				}
				if r := c.Delta.Reasoning + c.Delta.Think; r != "" {
					emit(ThinkingEvent{Text: r})
				}
				for _, tc := range c.Delta.ToolCalls {
					cur := calls[tc.Index]
					if cur == nil {
						cur = &oaiToolCall{}
						calls[tc.Index] = cur
					}
					if tc.ID != "" {
						cur.ID = tc.ID
					}
					cur.Function.Name += tc.Function.Name
					cur.Function.Arguments += tc.Function.Arguments
				}
				if c.FinishReason != "" {
					finish = c.FinishReason
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if !sawData {
			return errs.New(errs.AIProviderError, "The model server sent an empty answer.").AsRetryable()
		}

		done := DoneEvent{Usage: usage}
		if text.Len() > 0 {
			done.Content = append(done.Content, TextBlock{Text: text.String()})
		}
		idx := make([]int, 0, len(calls))
		for i := range calls {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for _, i := range idx {
			c := calls[i]
			args := strings.TrimSpace(c.Function.Arguments)
			if args == "" {
				args = "{}"
			}
			if !json.Valid([]byte(args)) {
				return errs.New(errs.AIProviderError, "The model sent a tool call with malformed arguments.").
					WithDetail("tool " + c.Function.Name).WithHint("Try again or pick a model that supports tools well.")
			}
			id := c.ID
			if id == "" {
				id = "call_" + strconv.Itoa(i+1)
			}
			call := ToolUseBlock{ID: id, Name: c.Function.Name, Input: json.RawMessage(args)}
			done.Content = append(done.Content, call)
			emit(ToolCallEvent{Call: call})
		}
		if finish == "" {
			return errs.New(errs.AIProviderError, "The model server ended the stream before it finished.").AsRetryable()
		}
		switch {
		case len(idx) > 0:
			done.Stop = StopToolUse // some servers report "stop" even with tool calls
		case finish == "length":
			done.Stop = StopMaxTokens
		case finish == "content_filter":
			done.Stop = StopRefusal
			done.StopDetail = "content_filter"
		case finish == "stop":
			done.Stop = StopEnd
		default:
			done.Stop = StopOther
		}
		emit(done)
		return nil
	}), nil
}
