package ai_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/errs"
)

const oaiKey = "sk-proj-SECRETSECRETSECRET0123456789"

func oaiCfg(base string, o ai.Options) ai.ProviderConfig {
	return ai.ProviderConfig{Name: "oai", Kind: ai.KindOpenAICompatible, BaseURL: base, DefaultModel: "gpt-x", Options: o}
}

func chunk(w http.ResponseWriter, data string) { writeSSE(w, "", data) }

func oaiText(w http.ResponseWriter, parts ...string) {
	for _, p := range parts {
		d, _ := json.Marshal(p)
		chunk(w, `{"choices":[{"index":0,"delta":{"content":`+string(d)+`}}]}`)
	}
	chunk(w, `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
	chunk(w, `{"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":4}}`)
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	flush(w)
}

func oaiReq(text string) ai.ChatRequest {
	return ai.ChatRequest{Model: "gpt-x", System: "be brief", Messages: []ai.Message{ai.UserText(text)}}
}

func TestOpenAIStreamsTextWithUsage(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		oaiText(w, "SELECT ", "2;")
	})
	p := provider(t, oaiCfg(srv.URL+"/v1", ai.Options{}), oaiKey)
	res, err := collect(t, p, oaiReq("hi"))
	if err != nil || res.Text != "SELECT 2;" || res.Done.Stop != ai.StopEnd {
		t.Fatalf("%v %+v", err, res)
	}
	if res.Done.Usage.InputTokens != 11 || res.Done.Usage.OutputTokens != 4 {
		t.Fatalf("usage %+v", res.Done.Usage)
	}
	if srv.url(0) != "/v1/chat/completions" || srv.head(0).Get("Authorization") != "Bearer "+oaiKey {
		t.Fatalf("url %s auth %q", srv.url(0), srv.head(0).Get("Authorization"))
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(srv.body(0)), &body)
	if body["max_tokens"] == nil || body["max_completion_tokens"] != nil || body["stream"] != true {
		t.Fatalf("body %v", body)
	}
	for _, banned := range []string{"temperature", "top_p"} {
		if _, ok := body[banned]; ok {
			t.Fatalf("%s must not be sent", banned)
		}
	}
}

func TestOpenAIToolCallsAssembleAcrossChunks(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		chunk(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_9","type":"function","function":{"name":"run_query","arguments":""}}]}}]}`)
		chunk(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"sql\":\"SEL"}}]}}]}`)
		chunk(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ECT 1\"}"}}]}}]}`)
		chunk(w, `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})
	p := provider(t, oaiCfg(srv.URL, ai.Options{}), oaiKey)
	res, err := collect(t, p, oaiReq("hi"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Done.Stop != ai.StopToolUse || len(res.Calls) != 1 || res.Calls[0].ID != "call_9" || string(res.Calls[0].Input) != `{"sql":"SELECT 1"}` {
		t.Fatalf("%+v", res)
	}
}

func TestOpenAISendsToolResultsAsToolMessages(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		oaiText(w, "ok")
	})
	p := provider(t, oaiCfg(srv.URL, ai.Options{}), oaiKey)
	req := oaiReq("hi")
	req.Messages = append(req.Messages,
		ai.Message{Role: ai.RoleAssistant, Blocks: []ai.Block{ai.ToolUseBlock{ID: "c1", Name: "list_tables", Input: json.RawMessage(`{}`)}}},
		ai.Message{Role: ai.RoleUser, Blocks: []ai.Block{ai.ToolResultBlock{ToolUseID: "c1", Content: "2 tables"}}})
	if _, err := collect(t, p, req); err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal([]byte(srv.body(0)), &body)
	roles := []string{}
	for _, m := range body.Messages {
		roles = append(roles, m["role"].(string))
	}
	if strings.Join(roles, ",") != "system,user,assistant,tool" || body.Messages[3]["tool_call_id"] != "c1" {
		t.Fatalf("%v", body.Messages)
	}
}

func TestOpenAIMalformedToolArgumentsAreRejected(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		chunk(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c","function":{"name":"run_query","arguments":"{\"sql\": "}}]}}]}`)
		chunk(w, `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
	})
	p := provider(t, oaiCfg(srv.URL, ai.Options{MaxRetries: -1}), oaiKey)
	_, err := collect(t, p, oaiReq("hi"))
	if errs.CodeOf(err) != errs.AIProviderError {
		t.Fatalf("want AI_PROVIDER_ERROR, got %v", err)
	}
}

func TestOpenAITruncatedStreamIsAnError(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		chunk(w, `{"choices":[{"delta":{"content":"half an ans"}}]}`) // no finish_reason, no DONE
	})
	p := provider(t, oaiCfg(srv.URL, ai.Options{MaxRetries: -1}), oaiKey)
	_, err := collect(t, p, oaiReq("hi"))
	if e, ok := errs.As(err); !ok || e.Code != errs.AIProviderError || !e.Retryable {
		t.Fatalf("got %#v", err)
	}
}

func TestOpenAIMalformedChunkAndMidStreamError(t *testing.T) {
	for name, payload := range map[string]string{
		"not json":     `{"choices":[{"delta":`,
		"error object": `{"error":{"message":"model overloaded ` + oaiKey + `","type":"server_error"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
				sseHeaders(w)
				chunk(w, payload)
			})
			p := provider(t, oaiCfg(srv.URL, ai.Options{MaxRetries: -1}), oaiKey)
			_, err := collect(t, p, oaiReq("hi"))
			e, ok := errs.As(err)
			if !ok || e.Code != errs.AIProviderError {
				t.Fatalf("got %#v", err)
			}
			if strings.Contains(e.Message+e.Detail+e.Error(), "SECRETSECRET") {
				t.Fatal("key leaked")
			}
		})
	}
}

func TestOpenAIRateLimitRetriesThenGivesUpWithTheRightCode(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "0.001")
		jsonError(w, 429, "slow down")
	})
	p := provider(t, oaiCfg(srv.URL, ai.Options{MaxRetries: 2}), oaiKey)
	_, err := collect(t, p, oaiReq("hi"))
	e, ok := errs.As(err)
	if !ok || e.Code != errs.AIRateLimited || !e.Retryable {
		t.Fatalf("got %#v", err)
	}
	if srv.count() != 3 {
		t.Fatalf("1 try and 2 retries expected, got %d requests", srv.count())
	}
}

func TestOpenAILongRetryAfterIsNotWaitedFor(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "120")
		jsonError(w, 429, "daily quota")
	})
	p := provider(t, oaiCfg(srv.URL, ai.Options{}), oaiKey)
	_, err := collect(t, p, oaiReq("hi"))
	if errs.CodeOf(err) != errs.AIRateLimited || srv.count() != 1 {
		t.Fatalf("err %v after %d requests", err, srv.count())
	}
}

func TestOpenAIRetriesAServerErrorWithBackoff(t *testing.T) {
	srv := newServer(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 0 {
			jsonError(w, 503, "warming up")
			return
		}
		sseHeaders(w)
		oaiText(w, "back")
	})
	p := provider(t, oaiCfg(srv.URL, ai.Options{}), oaiKey)
	res, err := collect(t, p, oaiReq("hi"))
	if err != nil || res.Text != "back" || srv.count() != 2 {
		t.Fatalf("%v %q %d", err, res.Text, srv.count())
	}
}

func TestOpenAIAuthAndBadModelErrors(t *testing.T) {
	for status, wantHint := range map[int]string{401: "API key", 404: "model"} {
		srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) { jsonError(w, status, "nope") })
		p := provider(t, oaiCfg(srv.URL, ai.Options{}), oaiKey)
		_, err := collect(t, p, oaiReq("hi"))
		e, ok := errs.As(err)
		if !ok || e.Code != errs.AIProviderError || e.Retryable || !strings.Contains(e.Hint+e.Message, wantHint) || srv.count() != 1 {
			t.Fatalf("status %d: %#v after %d requests", status, err, srv.count())
		}
	}
}

func TestAzureStyleHeaderQueryAndOpenAIMaxTokensField(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		oaiText(w, "ok")
	})
	o := ai.Options{AuthHeader: "api-key", QueryParams: map[string]string{"api-version": "2024-10-21"}, MaxTokensField: "max_completion_tokens"}
	p := provider(t, oaiCfg(srv.URL+"/openai/deployments/d1", o), oaiKey)
	if _, err := collect(t, p, oaiReq("hi")); err != nil {
		t.Fatal(err)
	}
	if srv.head(0).Get("api-key") != oaiKey || srv.head(0).Get("Authorization") != "" {
		t.Fatalf("headers %v", srv.head(0))
	}
	if srv.url(0) != "/openai/deployments/d1/chat/completions?api-version=2024-10-21" {
		t.Fatalf("url %s", srv.url(0))
	}
	if !strings.Contains(srv.body(0), `"max_completion_tokens"`) {
		t.Fatalf("body %s", srv.body(0))
	}
}

func TestLocalServerNeedsNoKeyAndListsModels(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qwen2.5-coder"},{"id":"llama3.2"}]}`))
	})
	cfg := oaiCfg(srv.URL+"/v1", ai.Options{})
	cfg.IsLocal = ai.LooksLocal(srv.URL)
	if !cfg.IsLocal {
		t.Fatal("127.0.0.1 is local")
	}
	p, err := ai.NewProvider(cfg, "")
	if err != nil {
		t.Fatalf("a local server must not need a key: %v", err)
	}
	models, err := p.ListModels(t.Context())
	if err != nil || len(models) != 2 || models[0].ID != "llama3.2" {
		t.Fatalf("%v %+v", err, models)
	}
	if srv.head(0).Get("Authorization") != "" {
		t.Fatal("no key, so no auth header")
	}
	// A hosted provider without a key is refused early.
	cfg.IsLocal = false
	if _, err := ai.NewProvider(cfg, ""); errs.CodeOf(err) != errs.AuthFailed {
		t.Fatalf("want AUTH_FAILED, got %v", err)
	}
}
