package ai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/errs"
)

const testKey = "sk-ant-api03-SECRET-KEY-0123456789abcdef"

func anthropicCfg(base string, o ai.Options) ai.ProviderConfig {
	return ai.ProviderConfig{Name: "claude", Kind: ai.KindAnthropic, BaseURL: base, DefaultModel: "claude-opus-5-5", Options: o}
}

func msgStart(w http.ResponseWriter, in int) {
	writeSSE(w, "message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude-opus-5-5","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":`+itoa(in)+`,"output_tokens":1}}}`)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func textBlock(w http.ResponseWriter, idx int, parts ...string) {
	writeSSE(w, "content_block_start", `{"type":"content_block_start","index":`+itoa(idx)+`,"content_block":{"type":"text","text":""}}`)
	for _, p := range parts {
		d, _ := json.Marshal(p)
		writeSSE(w, "content_block_delta", `{"type":"content_block_delta","index":`+itoa(idx)+`,"delta":{"type":"text_delta","text":`+string(d)+`}}`)
	}
	writeSSE(w, "content_block_stop", `{"type":"content_block_stop","index":`+itoa(idx)+`}`)
}

func msgEnd(w http.ResponseWriter, stop string, out int, extra string) {
	writeSSE(w, "message_delta", `{"type":"message_delta","delta":{"stop_reason":"`+stop+`","stop_sequence":null`+extra+`},"usage":{"output_tokens":`+itoa(out)+`}}`)
	writeSSE(w, "message_stop", `{"type":"message_stop"}`)
}

func simpleReq(text string) ai.ChatRequest {
	return ai.ChatRequest{Model: "claude-opus-5-5", System: "be brief", Messages: []ai.Message{ai.UserText(text)}}
}

func TestAnthropicStreamsTextAndUsageWithTheRightRequest(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		msgStart(w, 42)
		textBlock(w, 0, "SELECT ", "1;")
		msgEnd(w, "end_turn", 7, "")
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{}), testKey)
	var seen []string
	ch, err := p.Stream(t.Context(), ai.ChatRequest{
		Model: "claude-opus-5-5", System: "be brief", Messages: []ai.Message{ai.UserText("hi")},
		Tools: []ai.ToolSpec{{Name: "run_query", Description: "run", Schema: map[string]any{"type": "object", "properties": map[string]any{"sql": map[string]any{"type": "string"}}, "required": []string{"sql"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ai.Collect(ch, func(ev ai.Event) {
		if e, ok := ev.(ai.TextEvent); ok {
			seen = append(seen, e.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(seen, "|") != "SELECT |1;" || res.Text != "SELECT 1;" || res.Done.Stop != ai.StopEnd {
		t.Fatalf("events %v result %+v", seen, res)
	}
	if res.Done.Usage.InputTokens != 42 || res.Done.Usage.OutputTokens != 7 {
		t.Fatalf("usage %+v", res.Done.Usage)
	}

	var body map[string]any
	if err := json.Unmarshal([]byte(srv.body(0)), &body); err != nil {
		t.Fatal(err)
	}
	if body["model"] != "claude-opus-5-5" || body["stream"] != true {
		t.Fatalf("body %v", body)
	}
	if th, _ := body["thinking"].(map[string]any); th["type"] != "adaptive" || th["budget_tokens"] != nil {
		t.Fatalf("thinking must be adaptive without a budget: %v", body["thinking"])
	}
	if oc, _ := body["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Fatalf("effort must be set explicitly: %v", body["output_config"])
	}
	for _, banned := range []string{"temperature", "top_p", "top_k", "tool_choice"} {
		if _, ok := body[banned]; ok {
			t.Fatalf("%s must not be sent", banned)
		}
	}
	if mt, _ := body["max_tokens"].(float64); mt < 16000 {
		t.Fatalf("max_tokens %v is too low for long answers", body["max_tokens"])
	}
	tools, _ := body["tools"].([]any)
	if tool, _ := tools[0].(map[string]any); tool["strict"] != true {
		t.Fatalf("tools must be strict: %v", tools)
	}
	if got := srv.head(0).Get("Authorization"); got != "Bearer "+testKey {
		t.Fatalf("auth header %q", got)
	}
}

func TestAnthropicDoesNotSendThinkingToOldModels(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		msgStart(w, 1)
		textBlock(w, 0, "ok")
		msgEnd(w, "end_turn", 1, "")
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{}), testKey)
	req := simpleReq("hi")
	req.Model = "claude-haiku-4-5"
	if _, err := collect(t, p, req); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(srv.body(0)), &body)
	if _, ok := body["thinking"]; ok {
		t.Fatalf("an older model must not get adaptive thinking: %v", body["thinking"])
	}
	if _, ok := body["output_config"]; ok {
		t.Fatalf("an older model must not get effort: %v", body["output_config"])
	}
}

func TestAnthropicThinkingAndToolTurnRoundTripsThinkingUnchanged(t *testing.T) {
	srv := newServer(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		msgStart(w, 10)
		if n == 0 {
			writeSSE(w, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`)
			writeSSE(w, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Need the orders table."}}`)
			writeSSE(w, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"SIG-abc"}}`)
			writeSSE(w, "content_block_stop", `{"type":"content_block_stop","index":0}`)
			writeSSE(w, "content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"describe_table","input":{}}}`)
			writeSSE(w, "content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"table\":"}}`)
			writeSSE(w, "content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"orders\"}"}}`)
			writeSSE(w, "content_block_stop", `{"type":"content_block_stop","index":1}`)
			msgEnd(w, "tool_use", 30, "")
			return
		}
		textBlock(w, 0, "done")
		msgEnd(w, "end_turn", 3, "")
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{}), testKey)
	first, err := collect(t, p, simpleReq("describe orders"))
	if err != nil {
		t.Fatal(err)
	}
	if first.Done.Stop != ai.StopToolUse || len(first.Calls) != 1 || string(first.Calls[0].Input) != `{"table":"orders"}` {
		t.Fatalf("%+v", first)
	}
	if first.Thought != "Need the orders table." {
		t.Fatalf("thinking summary %q", first.Thought)
	}
	history := []ai.Message{
		ai.UserText("describe orders"),
		{Role: ai.RoleAssistant, Blocks: first.Done.Content},
		{Role: ai.RoleUser, Blocks: []ai.Block{ai.ToolResultBlock{ToolUseID: "toolu_1", Content: "orders(id integer pk)"}}},
	}
	if _, err := collect(t, p, ai.ChatRequest{Model: "claude-opus-5-5", Messages: history}); err != nil {
		t.Fatal(err)
	}
	second := srv.body(1)
	for _, want := range []string{`"type":"thinking"`, `"signature":"SIG-abc"`, `"thinking":"Need the orders table."`, `"type":"tool_use"`, `"tool_use_id":"toolu_1"`} {
		if !strings.Contains(second, want) {
			t.Fatalf("second request misses %s:\n%s", want, second)
		}
	}
}

func TestAnthropicRefusalIsReportedWithItsCategory(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		msgStart(w, 5)
		msgEnd(w, "refusal", 0, `,"stop_details":{"type":"refusal","category":"cyber","explanation":"no"}`)
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{}), testKey)
	res, err := collect(t, p, simpleReq("hi"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Done.Stop != ai.StopRefusal || res.Done.StopDetail != "cyber" {
		t.Fatalf("%+v", res.Done)
	}
}

func TestAnthropicMaxTokensIsReported(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		msgStart(w, 5)
		textBlock(w, 0, "cut off")
		msgEnd(w, "max_tokens", 9, "")
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{}), testKey)
	res, err := collect(t, p, simpleReq("hi"))
	if err != nil || res.Done.Stop != ai.StopMaxTokens {
		t.Fatalf("%v %+v", err, res.Done)
	}
}

func TestAnthropicErrorsMapToCodesAndNeverLeakTheKey(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		header    map[string]string
		code      errs.Code
		retryable bool
	}{
		{"bad key", 401, nil, errs.AIProviderError, false},
		{"unknown model", 404, nil, errs.AIProviderError, false},
		{"rate limited", 429, map[string]string{"retry-after": "30"}, errs.AIRateLimited, true},
		{"overloaded", 529, nil, errs.AIProviderError, true},
		{"bad request", 400, nil, errs.AIProviderError, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				// A hostile or sloppy server may echo the key back.
				jsonError(w, c.status, "problem with key "+testKey)
			})
			p := provider(t, anthropicCfg(srv.URL, ai.Options{MaxRetries: -1}), testKey)
			_, err := collect(t, p, simpleReq("hi"))
			e, ok := errs.As(err)
			if !ok || e.Code != c.code || e.Retryable != c.retryable {
				t.Fatalf("got %#v, want %s retryable=%v", err, c.code, c.retryable)
			}
			if all := e.Message + e.Detail + e.Hint + e.Error(); strings.Contains(all, "SECRET-KEY") {
				t.Fatalf("the key leaked into the error: %s", all)
			}
		})
	}
}

func TestAnthropicRetriesAServerErrorThenSucceeds(t *testing.T) {
	srv := newServer(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 0 {
			w.Header().Set("retry-after-ms", "1")
			jsonError(w, 500, "boom")
			return
		}
		sseHeaders(w)
		msgStart(w, 1)
		textBlock(w, 0, "ok")
		msgEnd(w, "end_turn", 1, "")
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{}), testKey)
	res, err := collect(t, p, simpleReq("hi"))
	if err != nil || res.Text != "ok" || srv.count() != 2 {
		t.Fatalf("err=%v text=%q requests=%d", err, res.Text, srv.count())
	}
}

func TestAnthropicMalformedStreamIsAnErrorNotAPanic(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		msgStart(w, 1)
		writeSSE(w, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"x"`) // cut JSON
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{MaxRetries: -1}), testKey)
	_, err := collect(t, p, simpleReq("hi"))
	if err == nil {
		t.Fatal("a broken stream must fail")
	}
	if code := errs.CodeOf(err); code != errs.AIProviderError {
		t.Fatalf("code %s: %v", code, err)
	}
}

func TestAnthropicStreamThatStallsTimesOut(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		sseHeaders(w)
		msgStart(w, 1)
		<-r.Context().Done() // never finishes
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{MaxRetries: -1, IdleTimeoutSec: 1}), testKey)
	start := time.Now()
	_, err := collect(t, p, simpleReq("hi"))
	if errs.CodeOf(err) != errs.Timeout {
		t.Fatalf("want TIMEOUT, got %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %s", d)
	}
}

func TestAnthropicCancelStopsTheStream(t *testing.T) {
	started := make(chan struct{})
	srv := newServer(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		sseHeaders(w)
		msgStart(w, 1)
		close(started)
		<-r.Context().Done()
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{MaxRetries: -1}), testKey)
	ctx, cancel := context.WithCancel(t.Context())
	ch, err := p.Stream(ctx, simpleReq("hi"))
	if err != nil {
		t.Fatal(err)
	}
	<-started
	cancel()
	done := make(chan error, 1)
	go func() { _, err := ai.Collect(ch, nil); done <- err }()
	select {
	case err := <-done:
		if errs.CodeOf(err) != errs.Cancelled {
			t.Fatalf("want CANCELLED, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop the stream")
	}
}

func TestAnthropicListModels(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5","type":"model","created_at":"2026-01-01T00:00:00Z"}],"has_more":false,"first_id":"a","last_id":"a"}`))
	})
	p := provider(t, anthropicCfg(srv.URL, ai.Options{}), testKey)
	models, err := p.ListModels(t.Context())
	if err != nil || len(models) != 1 || models[0].ID != "claude-opus-5-5" {
		t.Fatalf("%v %+v", err, models)
	}
}
