package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// DefaultGeminiBase is the Google AI Studio endpoint.
const DefaultGeminiBase = "https://generativelanguage.googleapis.com/v1beta"

type geminiProvider struct {
	base  string
	key   string
	opts  Options
	hc    *http.Client
	retry RetryPolicy
}

func newGemini(baseURL, key string, o Options, hc *http.Client) *geminiProvider {
	if baseURL == "" {
		baseURL = DefaultGeminiBase
	}
	return &geminiProvider{base: strings.TrimRight(baseURL, "/"), key: key, opts: o, hc: hc, retry: RetryPolicy{MaxRetries: o.retries()}}
}

func (p *geminiProvider) newRequest(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, withQuery(p.base+path, p.opts.QueryParams), r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", p.key) // a header, so the key never lands in a URL or a log
	return req, nil
}

// ListModels lists the models that can generate content.
func (p *geminiProvider) ListModels(ctx context.Context) ([]Model, error) {
	var out []Model
	token := ""
	for page := 0; page < 10; page++ {
		path := "/models?pageSize=100"
		if token != "" {
			path += "&pageToken=" + url.QueryEscape(token)
		}
		resp, err := p.retry.do(ctx, p.hc, "Gemini", []string{p.key}, func() (*http.Request, error) {
			return p.newRequest(ctx, http.MethodGet, path, nil)
		})
		if err != nil {
			return nil, err
		}
		var body struct {
			Models []struct {
				Name        string   `json:"name"`
				DisplayName string   `json:"displayName"`
				Methods     []string `json:"supportedGenerationMethods"`
			} `json:"models"`
			Next string `json:"nextPageToken"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, errs.Wrap(errs.AIProviderError, "Gemini sent a model list DBView could not read.", err)
		}
		for _, m := range body.Models {
			for _, method := range m.Methods {
				if method == "generateContent" {
					out = append(out, Model{ID: strings.TrimPrefix(m.Name, "models/"), Name: m.DisplayName})
					break
				}
			}
		}
		if body.Next == "" {
			break
		}
		token = body.Next
	}
	return out, nil
}

type gemPart struct {
	Text             string         `json:"text,omitempty"`
	Thought          bool           `json:"thought,omitempty"`
	ThoughtSignature string         `json:"thoughtSignature,omitempty"`
	FunctionCall     *gemCall       `json:"functionCall,omitempty"`
	FunctionResponse *gemFuncResult `json:"functionResponse,omitempty"`
}

type gemCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type gemFuncResult struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type gemContent struct {
	Role  string    `json:"role,omitempty"`
	Parts []gemPart `json:"parts"`
}

func toGeminiContents(msgs []Message) []gemContent {
	names := map[string]string{} // tool call id -> name; Gemini matches results by name
	var out []gemContent
	for _, m := range msgs {
		c := gemContent{Role: "user"}
		if m.Role == RoleAssistant {
			c.Role = "model"
		}
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case TextBlock:
				if v.Text != "" {
					c.Parts = append(c.Parts, gemPart{Text: v.Text})
				}
			case ToolUseBlock:
				names[v.ID] = v.Name
				args := v.Input
				if len(args) == 0 {
					args = json.RawMessage(`{}`)
				}
				c.Parts = append(c.Parts, gemPart{FunctionCall: &gemCall{Name: v.Name, Args: args}, ThoughtSignature: v.Signature})
			case ToolResultBlock:
				key := "result"
				if v.IsError {
					key = "error"
				}
				c.Parts = append(c.Parts, gemPart{FunctionResponse: &gemFuncResult{Name: names[v.ToolUseID], Response: map[string]any{key: v.Content}}})
			}
		}
		if len(c.Parts) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// Stream sends one streamGenerateContent request over server-sent events.
func (p *geminiProvider) Stream(ctx context.Context, req ChatRequest) (<-chan Event, error) {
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
		"contents":         toGeminiContents(req.Messages),
		"generationConfig": map[string]any{"maxOutputTokens": max},
	}
	if req.System != "" {
		body["systemInstruction"] = map[string]any{"parts": []gemPart{{Text: req.System}}}
	}
	if len(req.Tools) > 0 {
		decls := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			decls = append(decls, map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Schema})
		}
		body["tools"] = []map[string]any{{"functionDeclarations": decls}}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not build the request.", err)
	}
	path := "/models/" + url.PathEscape(req.Model) + ":streamGenerateContent?alt=sse"
	return runStream(ctx, p.opts.idle(), func(ctx context.Context, emit func(Event) bool) error {
		resp, err := p.retry.do(ctx, p.hc, "Gemini", []string{p.key}, func() (*http.Request, error) {
			return p.newRequest(ctx, http.MethodPost, path, raw)
		})
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()

		var (
			text    strings.Builder
			calls   []ToolUseBlock
			usage   Usage
			finish  string
			blocked string
			sawData bool
		)
		err = sseLines(resp.Body, func(data []byte) error {
			sawData = true
			emit(nil)
			var chunk struct {
				Error          json.RawMessage `json:"error"`
				PromptFeedback struct {
					BlockReason string `json:"blockReason"`
				} `json:"promptFeedback"`
				Candidates []struct {
					Content      gemContent `json:"content"`
					FinishReason string     `json:"finishReason"`
				} `json:"candidates"`
				Usage *struct {
					Prompt     int `json:"promptTokenCount"`
					Candidates int `json:"candidatesTokenCount"`
					Thoughts   int `json:"thoughtsTokenCount"`
					Cached     int `json:"cachedContentTokenCount"`
				} `json:"usageMetadata"`
			}
			if err := json.Unmarshal(data, &chunk); err != nil {
				return errs.Wrap(errs.AIProviderError, "Gemini sent a stream chunk DBView could not read.", err)
			}
			if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
				return statusError("Gemini", http.StatusBadGateway, string(chunk.Error), "", []string{p.key})
			}
			if chunk.PromptFeedback.BlockReason != "" {
				blocked = chunk.PromptFeedback.BlockReason
			}
			if chunk.Usage != nil {
				usage = Usage{InputTokens: chunk.Usage.Prompt, OutputTokens: chunk.Usage.Candidates + chunk.Usage.Thoughts, CacheReadTokens: chunk.Usage.Cached}
			}
			for _, c := range chunk.Candidates {
				for _, part := range c.Content.Parts {
					switch {
					case part.FunctionCall != nil:
						args := part.FunctionCall.Args
						if len(args) == 0 {
							args = json.RawMessage(`{}`)
						}
						calls = append(calls, ToolUseBlock{
							ID: fmt.Sprintf("call_%d", len(calls)+1), Name: part.FunctionCall.Name, Input: args, Signature: part.ThoughtSignature,
						})
					case part.Thought:
						emit(ThinkingEvent{Text: part.Text})
					case part.Text != "":
						text.WriteString(part.Text)
						emit(TextEvent{Text: part.Text})
					}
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
			return errs.New(errs.AIProviderError, "Gemini sent an empty answer.").AsRetryable()
		}
		done := DoneEvent{Usage: usage}
		if text.Len() > 0 {
			done.Content = append(done.Content, TextBlock{Text: text.String()})
		}
		for _, c := range calls {
			done.Content = append(done.Content, c)
			emit(ToolCallEvent{Call: c})
		}
		switch {
		case blocked != "":
			done.Stop, done.StopDetail = StopRefusal, blocked
		case len(calls) > 0:
			done.Stop = StopToolUse
		case finish == "":
			return errs.New(errs.AIProviderError, "Gemini ended the stream before it finished.").AsRetryable()
		case finish == "STOP":
			done.Stop = StopEnd
		case finish == "MAX_TOKENS":
			done.Stop = StopMaxTokens
		case strings.Contains(finish, "SAFETY") || finish == "RECITATION" || finish == "BLOCKLIST" || finish == "PROHIBITED_CONTENT" || finish == "SPII":
			done.Stop, done.StopDetail = StopRefusal, finish
		default:
			done.Stop = StopOther
		}
		emit(done)
		return nil
	}), nil
}
