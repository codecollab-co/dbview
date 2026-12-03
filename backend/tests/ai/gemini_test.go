package ai_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/errs"
)

const gemKey = "AIzaSyFAKEFAKEFAKEFAKEFAKEFAKEFAKE12345" //nolint:gosec // fake key

func gemCfg(base string) ai.ProviderConfig {
	return ai.ProviderConfig{Name: "gem", Kind: ai.KindGemini, BaseURL: base, DefaultModel: "gemini-x"}
}

func TestGeminiStreamsTextAndUsageWithKeyInHeaderOnly(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		chunk(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"SELECT "}]}}]}`)
		chunk(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"3;"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":9,"candidatesTokenCount":3,"thoughtsTokenCount":2}}`)
	})
	p := provider(t, gemCfg(srv.URL+"/v1beta"), gemKey)
	res, err := collect(t, p, ai.ChatRequest{Model: "gemini-x", System: "s", Messages: []ai.Message{ai.UserText("hi")}})
	if err != nil || res.Text != "SELECT 3;" || res.Done.Stop != ai.StopEnd {
		t.Fatalf("%v %+v", err, res)
	}
	if res.Done.Usage.InputTokens != 9 || res.Done.Usage.OutputTokens != 5 {
		t.Fatalf("usage %+v", res.Done.Usage)
	}
	if srv.head(0).Get("x-goog-api-key") != gemKey || strings.Contains(srv.url(0), "key=") || strings.Contains(srv.url(0), gemKey) {
		t.Fatalf("the key must travel in a header only: %s %v", srv.url(0), srv.head(0))
	}
	if srv.url(0) != "/v1beta/models/gemini-x:streamGenerateContent?alt=sse" {
		t.Fatalf("url %s", srv.url(0))
	}
}

func TestGeminiFunctionCallAndResult(t *testing.T) {
	srv := newServer(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		if n == 0 {
			chunk(w, `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"run_query","args":{"sql":"SELECT 1"}},"thoughtSignature":"TS1"}]},"finishReason":"STOP"}]}`)
			return
		}
		chunk(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"done"}]},"finishReason":"STOP"}]}`)
	})
	p := provider(t, gemCfg(srv.URL), gemKey)
	first, err := collect(t, p, ai.ChatRequest{Model: "gemini-x", Messages: []ai.Message{ai.UserText("go")},
		Tools: []ai.ToolSpec{{Name: "run_query", Description: "d", Schema: map[string]any{"type": "object"}}}})
	if err != nil || first.Done.Stop != ai.StopToolUse || len(first.Calls) != 1 || string(first.Calls[0].Input) != `{"sql":"SELECT 1"}` {
		t.Fatalf("%v %+v", err, first)
	}
	_, err = collect(t, p, ai.ChatRequest{Model: "gemini-x", Messages: []ai.Message{
		ai.UserText("go"),
		{Role: ai.RoleAssistant, Blocks: first.Done.Content},
		{Role: ai.RoleUser, Blocks: []ai.Block{ai.ToolResultBlock{ToolUseID: first.Calls[0].ID, Content: "1 row"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Contents []struct {
			Role  string                       `json:"role"`
			Parts []map[string]json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	_ = json.Unmarshal([]byte(srv.body(1)), &body)
	if len(body.Contents) != 3 || body.Contents[1].Role != "model" || string(body.Contents[1].Parts[0]["thoughtSignature"]) != `"TS1"` {
		t.Fatalf("%s", srv.body(1))
	}
	fr := string(body.Contents[2].Parts[0]["functionResponse"])
	if !strings.Contains(fr, `"name":"run_query"`) || !strings.Contains(fr, "1 row") {
		t.Fatalf("function response %s", fr)
	}
}

func TestGeminiSafetyBlockIsARefusal(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		chunk(w, `{"promptFeedback":{"blockReason":"SAFETY"}}`)
	})
	p := provider(t, gemCfg(srv.URL), gemKey)
	res, err := collect(t, p, ai.ChatRequest{Model: "gemini-x", Messages: []ai.Message{ai.UserText("x")}})
	if err != nil || res.Done.Stop != ai.StopRefusal || res.Done.StopDetail != "SAFETY" {
		t.Fatalf("%v %+v", err, res.Done)
	}
}

func TestGeminiErrorsAndModelList(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-x","displayName":"X","supportedGenerationMethods":["generateContent"]},{"name":"models/embed","supportedGenerationMethods":["embedContent"]}]}`))
			return
		}
		jsonError(w, 400, "API key not valid "+gemKey)
	})
	p := provider(t, gemCfg(srv.URL), gemKey)
	models, err := p.ListModels(t.Context())
	if err != nil || len(models) != 1 || models[0].ID != "gemini-x" {
		t.Fatalf("%v %+v", err, models)
	}
	_, err = collect(t, p, ai.ChatRequest{Model: "gemini-x", Messages: []ai.Message{ai.UserText("x")}})
	e, ok := errs.As(err)
	if !ok || e.Code != errs.AIProviderError || strings.Contains(e.Message+e.Detail, "FAKEFAKE") {
		t.Fatalf("%#v", err)
	}
}
