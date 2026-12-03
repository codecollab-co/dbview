package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/codecollab-co/dbview/core/errs"
)

// DefaultAnthropicModel is used when a provider has no model set.
const DefaultAnthropicModel = "claude-opus-5-5"

// DefaultMaxTokens is the per-call output ceiling when none is configured. It
// is high on purpose: a cut-off SQL answer is worse than a long one.
const DefaultMaxTokens = 32000

// adaptiveModels are the Claude families that take adaptive thinking and the
// effort setting. Older ones (Haiku 4.5, Sonnet 4.5 and before) reject them.
var adaptiveModels = regexp.MustCompile(`^claude-(opus-(4-[6-9]|5)|sonnet-(4-6|5)|haiku-5|fable|mythos)`)

type anthropicProvider struct {
	client anthropic.Client
	key    string
	opts   Options
}

func newAnthropic(baseURL, key string, o Options, hc *http.Client) *anthropicProvider {
	opts := []option.RequestOption{
		option.WithAPIKey(key),
		option.WithHTTPClient(hc),
		option.WithMaxRetries(o.retries()),
	}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return &anthropicProvider{client: anthropic.NewClient(opts...), key: key, opts: o}
}

// ListModels reads the Models API.
func (p *anthropicProvider) ListModels(ctx context.Context) ([]Model, error) {
	var out []Model
	it := p.client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	for it.Next() && len(out) < 500 {
		m := it.Current()
		out = append(out, Model{ID: m.ID, Name: m.DisplayName})
	}
	if err := it.Err(); err != nil {
		return nil, p.mapError(ctx, err)
	}
	return out, nil
}

// Stream sends one streamed Messages request. The thinking mode is adaptive
// and no sampling parameter or thinking budget is sent.
func (p *anthropicProvider) Stream(ctx context.Context, req ChatRequest) (<-chan Event, error) {
	params, err := p.params(req)
	if err != nil {
		return nil, err
	}
	return runStream(ctx, p.opts.idle(), func(ctx context.Context, emit func(Event) bool) error {
		stream := p.client.Messages.NewStreaming(ctx, params)
		defer func() { _ = stream.Close() }()
		var msg anthropic.Message
		for stream.Next() {
			ev := stream.Current()
			if err := msg.Accumulate(ev); err != nil {
				return errs.Wrap(errs.AIProviderError, "Claude sent a stream event DBView could not read.", err)
			}
			if d, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent); ok {
				switch v := d.Delta.AsAny().(type) {
				case anthropic.TextDelta:
					if !emit(TextEvent{Text: v.Text}) {
						return nil
					}
				case anthropic.ThinkingDelta:
					if !emit(ThinkingEvent{Text: v.Thinking}) {
						return nil
					}
				}
			} else {
				emit(nil) // keeps the idle watchdog alive on pings and block starts
			}
		}
		if err := stream.Err(); err != nil {
			return p.mapError(ctx, err)
		}
		done := DoneEvent{Usage: Usage{
			InputTokens: int(msg.Usage.InputTokens), OutputTokens: int(msg.Usage.OutputTokens),
			CacheReadTokens: int(msg.Usage.CacheReadInputTokens), CacheWriteTokens: int(msg.Usage.CacheCreationInputTokens),
		}}
		for _, b := range msg.Content {
			switch v := b.AsAny().(type) {
			case anthropic.TextBlock:
				done.Content = append(done.Content, TextBlock{Text: v.Text})
			case anthropic.ThinkingBlock:
				done.Content = append(done.Content, ThinkingBlock{Text: v.Thinking, Signature: v.Signature})
			case anthropic.RedactedThinkingBlock:
				done.Content = append(done.Content, ThinkingBlock{RedactedData: v.Data})
			case anthropic.ToolUseBlock:
				call := ToolUseBlock{ID: v.ID, Name: v.Name, Input: json.RawMessage(v.Input)}
				done.Content = append(done.Content, call)
				if !emit(ToolCallEvent{Call: call}) {
					return nil
				}
			}
		}
		switch msg.StopReason {
		case anthropic.StopReasonEndTurn, anthropic.StopReasonStopSequence:
			done.Stop = StopEnd
		case anthropic.StopReasonToolUse:
			done.Stop = StopToolUse
		case anthropic.StopReasonMaxTokens:
			done.Stop = StopMaxTokens
		case anthropic.StopReasonRefusal:
			done.Stop = StopRefusal
			done.StopDetail = string(msg.StopDetails.Category)
		default:
			done.Stop = StopOther
		}
		emit(done)
		return nil
	}), nil
}

func (p *anthropicProvider) params(req ChatRequest) (anthropic.MessageNewParams, error) {
	if req.Model == "" {
		return anthropic.MessageNewParams{}, errs.New(errs.InvalidArgument, "No model is set for this provider.").WithDetail("field: model")
	}
	msgs, err := toAnthropicMessages(req.Messages)
	if err != nil {
		return anthropic.MessageNewParams{}, err
	}
	max := req.MaxTokens
	if max <= 0 {
		max = p.opts.MaxTokens
	}
	if max <= 0 {
		max = DefaultMaxTokens
	}
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(req.Model),
		MaxTokens: int64(max),
		Messages:  msgs,
	}
	if req.System != "" {
		// The system prompt and tools are stable across a conversation, so they are cached.
		params.System = []anthropic.TextBlockParam{{Text: req.System, CacheControl: anthropic.NewCacheControlEphemeralParam()}}
	}
	for _, t := range req.Tools {
		props, _ := t.Schema["properties"].(map[string]any)
		var required []string
		switch r := t.Schema["required"].(type) {
		case []string:
			required = r
		case []any:
			for _, v := range r {
				if s, ok := v.(string); ok {
					required = append(required, s)
				}
			}
		}
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			Strict:      anthropic.Bool(true),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: props, Required: required,
				ExtraFields: map[string]any{"additionalProperties": false},
			},
		}})
	}
	if p.opts.Thinking != "off" && adaptiveModels.MatchString(req.Model) {
		adaptive := anthropic.ThinkingConfigAdaptiveParam{Display: anthropic.ThinkingConfigAdaptiveDisplaySummarized}
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &adaptive}
		effort := req.Effort
		if effort == "" {
			effort = p.opts.Effort
		}
		if effort == "" {
			effort = EffortHigh // set explicitly: the default differs between models
		}
		params.OutputConfig = anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(effort)}
	}
	return params, nil
}

func toAnthropicMessages(msgs []Message) ([]anthropic.MessageParam, error) {
	out := make([]anthropic.MessageParam, 0, len(msgs))
	for _, m := range msgs {
		var blocks []anthropic.ContentBlockParamUnion
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case TextBlock:
				if strings.TrimSpace(v.Text) != "" {
					blocks = append(blocks, anthropic.NewTextBlock(v.Text))
				}
			case ThinkingBlock:
				switch {
				case v.RedactedData != "":
					blocks = append(blocks, anthropic.NewRedactedThinkingBlock(v.RedactedData))
				case v.Signature != "":
					blocks = append(blocks, anthropic.NewThinkingBlock(v.Signature, v.Text))
				}
			case ToolUseBlock:
				in := v.Input
				if len(in) == 0 {
					in = json.RawMessage(`{}`)
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(v.ID, in, v.Name))
			case ToolResultBlock:
				blocks = append(blocks, anthropic.NewToolResultBlock(v.ToolUseID, v.Content, v.IsError))
			}
		}
		if len(blocks) == 0 {
			continue
		}
		if m.Role == RoleAssistant {
			out = append(out, anthropic.NewAssistantMessage(blocks...))
		} else {
			out = append(out, anthropic.NewUserMessage(blocks...))
		}
	}
	if len(out) == 0 {
		return nil, errs.New(errs.InvalidArgument, "There is nothing to send to the model.")
	}
	return out, nil
}

// mapError turns an SDK error into the shared codes. The SDK already retried
// 408, 409, 429 and 5xx with backoff before this is called.
func (p *anthropicProvider) mapError(ctx context.Context, err error) error {
	var api *anthropic.Error
	if errors.As(err, &api) {
		retryAfter := ""
		if api.Response != nil {
			retryAfter = api.Response.Header.Get("Retry-After")
		}
		e := statusError("Claude", api.StatusCode, `{"message":"`+strings.ReplaceAll(api.Message, `"`, `'`)+`"}`, retryAfter, []string{p.key})
		if api.RequestID != "" {
			e = e.WithDetail(e.Detail + " (request " + api.RequestID + ")")
		}
		return e
	}
	if ctx.Err() != nil {
		return ctxError(ctx, err)
	}
	return errs.Wrap(errs.AIProviderError, "Claude could not be reached.", err).WithDetail(scrub(err.Error(), p.key)).AsRetryable()
}
