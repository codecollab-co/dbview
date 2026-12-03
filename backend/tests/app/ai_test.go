package app_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
)

const fakeKey = "sk-test-0123456789abcdef0123456789"

// fakeModel is an OpenAI-compatible server on loopback. A prompt containing "@@hang@@" never answers
// until the request is cancelled; any other prompt gets a fenced SQL answer in three chunks.
type fakeModel struct {
	srv     *httptest.Server
	mu      sync.Mutex
	auth    []string
	bodies  []string
	started chan struct{} // receives once for each hanging request that arrived
}

func newFakeModel(t *testing.T) *fakeModel {
	t.Helper()
	f := &fakeModel{started: make(chan struct{}, 8)}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		f.record(r, "")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-x"},{"id":"gpt-y"}]}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.record(r, string(raw))
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		if strings.Contains(string(raw), "@@agent@@") && !strings.Contains(string(raw), `"role":"tool"`) {
			// The agent asks to run a write; the statement then waits for a person.
			_, _ = w.Write([]byte(`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run_query","arguments":"{\"sql\":\"INSERT INTO person VALUES (7,'agent',1)\"}"}}]}}]}` + "\n\n"))
			_, _ = w.Write([]byte(`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			fl.Flush()
			return
		}
		if strings.Contains(string(raw), "@@hang@@") {
			f.started <- struct{}{}
			fl.Flush()
			<-r.Context().Done()
			return
		}
		for _, p := range []string{"```sql\nSELECT ", "1 AS n;", "\n```"} {
			d, _ := json.Marshal(p)
			_, _ = w.Write([]byte(`data: {"choices":[{"index":0,"delta":{"content":` + string(d) + `}}]}` + "\n\n"))
			fl.Flush()
		}
		_, _ = w.Write([]byte(`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":4}}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		fl.Flush()
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeModel) record(r *http.Request, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.bodies = append(f.bodies, body)
}

func (f *fakeModel) lastAuth() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.auth[len(f.auth)-1]
}

func saveProvider(t *testing.T, a *adapter, f *fakeModel) ai.ProviderConfig {
	t.Helper()
	key := fakeKey
	var p ai.ProviderConfig
	a.must("AIService.SaveProvider", api.SaveProviderRequest{
		Provider: ai.ProviderConfig{Name: "fake", Kind: ai.KindOpenAICompatible, BaseURL: f.srv.URL + "/v1", DefaultModel: "gpt-x"}, APIKey: &key,
	}, &p)
	return p
}

func TestAIProvidersWriteOnlyKeys(t *testing.T) {
	f := newFakeModel(t)
	a := start(t, "")
	p := saveProvider(t, a, f)
	if p.ID == "" || !p.HasKey || !p.IsLocal {
		t.Fatalf("saved: %+v", p)
	}

	// The key never comes back, in any response.
	raw, err := http.Post(a.base+"/rpc/AIService.ListProviders", "application/json", strings.NewReader("{}")) //nolint:gosec // local adapter
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(raw.Body)
	_ = raw.Body.Close()
	if strings.Contains(string(body), fakeKey) || !strings.Contains(string(body), `"hasKey":true`) {
		t.Fatalf("list: %s", body)
	}
	var list api.ListProvidersResponse
	a.must("AIService.ListProviders", api.Empty{}, &list)
	if len(list.Items) != 1 {
		t.Fatalf("list: %+v", list)
	}

	var res ai.TestResult
	a.must("AIService.TestProvider", api.ProviderIDRequest{ProviderID: p.ID}, &res)
	if !res.OK || f.lastAuth() != "Bearer "+fakeKey {
		t.Fatalf("test: %+v auth %q", res, f.lastAuth())
	}
	var models api.ListModelsResponse
	a.must("AIService.ListModels", api.ProviderIDRequest{ProviderID: p.ID}, &models)
	if len(models.Items) != 2 {
		t.Fatalf("models: %+v", models)
	}

	// Saving without a key keeps the stored one; clearKey removes it.
	p.Name = "renamed"
	var kept ai.ProviderConfig
	a.must("AIService.SaveProvider", api.SaveProviderRequest{Provider: p}, &kept)
	if !kept.HasKey || kept.Name != "renamed" {
		t.Fatalf("kept: %+v", kept)
	}
	var cleared ai.ProviderConfig
	a.must("AIService.SaveProvider", api.SaveProviderRequest{Provider: kept, ClearKey: true}, &cleared)
	if cleared.HasKey {
		t.Fatalf("cleared: %+v", cleared)
	}
	a.wantCode("AIService.SaveProvider", api.SaveProviderRequest{Provider: ai.ProviderConfig{Kind: ai.KindOpenAICompatible}}, errs.InvalidArgument)

	a.must("AIService.DeleteProvider", api.ProviderIDRequest{ProviderID: p.ID}, nil)
	a.must("AIService.DeleteProvider", api.ProviderIDRequest{ProviderID: p.ID}, nil) // a missing id is fine
	a.must("AIService.ListProviders", api.Empty{}, &list)
	if len(list.Items) != 0 {
		t.Fatalf("after delete: %+v", list)
	}
}

func TestAISendStreamsTokensAndKeepsHistory(t *testing.T) {
	f := newFakeModel(t)
	a := start(t, "")
	p := saveProvider(t, a, f)
	st := a.subscribe()

	var sent api.SendMessageResponse
	a.must("AIService.SendMessage", api.SendMessageRequest{ProviderID: p.ID, Intent: ai.IntentTextToSQL, Text: "how many people are there"}, &sent)
	if sent.ChatID == "" || sent.MessageID == "" {
		t.Fatalf("send: %+v", sent)
	}
	st.waitFor(10*time.Second, "ai.done", func(e event) bool { return e.Name == app.EventAIDone })

	var text strings.Builder
	var names []string
	var done app.AIDoneEvent
	for _, e := range st.all() {
		switch e.Name {
		case app.EventAIToken:
			var tok app.AITokenEvent
			e.into(t, &tok)
			if tok.MessageID != sent.MessageID || tok.ChatID != sent.ChatID || tok.Kind != "text" {
				t.Fatalf("token: %+v", tok)
			}
			text.WriteString(tok.Text)
			names = append(names, e.Name)
		case app.EventAIDone:
			e.into(t, &done)
			names = append(names, e.Name)
		case app.EventAIFailed:
			t.Fatalf("failed: %s", e.Data)
		}
	}
	if text.String() != "```sql\nSELECT 1 AS n;\n```" || names[len(names)-1] != app.EventAIDone {
		t.Fatalf("tokens %q, order %v", text.String(), names)
	}
	if done.MessageID != sent.MessageID || done.StopReason == "" || done.Usage.InputTokens != 11 || done.Usage.OutputTokens != 4 ||
		len(done.SQL) != 1 || !strings.Contains(done.SQL[0], "SELECT 1") {
		t.Fatalf("done: %+v", done)
	}

	// The record of what was sent, and the saved chat.
	var sc api.SentContextResponse
	a.must("AIService.GetSentContext", api.MessageIDRequest{MessageID: sent.MessageID}, &sc)
	if !strings.Contains(sc.Text, "how many people are there") {
		t.Fatalf("sent context: %q", sc.Text)
	}
	a.wantCode("AIService.GetSentContext", api.MessageIDRequest{MessageID: "nope"}, errs.NotFound)
	var msgs api.GetMessagesResponse
	a.must("AIService.GetMessages", api.ChatIDRequest{ChatID: sent.ChatID}, &msgs)
	if len(msgs.Items) != 2 || msgs.Items[0].Role != "user" || msgs.Items[1].Role != "assistant" {
		t.Fatalf("messages: %+v", msgs.Items)
	}
	var usage ai.Usage
	a.must("AIService.GetUsage", api.ChatIDRequest{ChatID: sent.ChatID}, &usage)
	if usage.InputTokens != 11 {
		t.Fatalf("usage: %+v", usage)
	}

	// A second message continues the same chat; chats list, rename, search, delete.
	var second api.SendMessageResponse
	a.must("AIService.SendMessage", api.SendMessageRequest{ChatID: sent.ChatID, ProviderID: p.ID, Text: "and now the average"}, &second)
	st.waitFor(10*time.Second, "second ai.done", func(e event) bool {
		var d app.AIDoneEvent
		return e.Name == app.EventAIDone && json.Unmarshal(e.Data, &d) == nil && d.MessageID == second.MessageID
	})
	if second.ChatID != sent.ChatID {
		t.Fatalf("second message started chat %s, not %s", second.ChatID, sent.ChatID)
	}
	var chats api.ListChatsResponse
	a.must("AIService.ListChats", api.ListChatsRequest{}, &chats)
	if len(chats.Items) != 1 {
		t.Fatalf("chats: %+v", chats.Items)
	}
	a.must("AIService.RenameChat", api.RenameChatRequest{ChatID: sent.ChatID, Title: "People count"}, nil)
	a.wantCode("AIService.RenameChat", api.RenameChatRequest{ChatID: sent.ChatID, Title: " "}, errs.InvalidArgument)
	var hits api.SearchChatsResponse
	a.must("AIService.SearchChats", api.SearchChatsRequest{Query: "average"}, &hits)
	if len(hits.Items) == 0 || hits.Items[0].ChatID != sent.ChatID || hits.Items[0].ChatTitle != "People count" {
		t.Fatalf("hits: %+v", hits.Items)
	}
	a.wantCode("AIService.SearchChats", api.SearchChatsRequest{Query: ""}, errs.InvalidArgument)
	a.must("AIService.DeleteChat", api.ChatIDRequest{ChatID: sent.ChatID}, nil)
	a.must("AIService.ListChats", api.ListChatsRequest{}, &chats)
	if len(chats.Items) != 0 {
		t.Fatalf("chats after delete: %+v", chats.Items)
	}

	a.wantCode("AIService.SendMessage", api.SendMessageRequest{ProviderID: p.ID, Text: "x", Intent: "bogus"}, errs.InvalidArgument)
	a.wantCode("AIService.SendMessage", api.SendMessageRequest{ProviderID: p.ID, Text: "x", Mode: ai.ModeAgent}, errs.InvalidArgument)
	a.wantCode("AIService.SendMessage", api.SendMessageRequest{ProviderID: "missing", Text: "x"}, errs.NotFound)
}

func TestAICancelGeneration(t *testing.T) {
	f := newFakeModel(t)
	a := start(t, "")
	p := saveProvider(t, a, f)
	st := a.subscribe()
	var sent api.SendMessageResponse
	a.must("AIService.SendMessage", api.SendMessageRequest{ProviderID: p.ID, Text: "@@hang@@"}, &sent)
	select {
	case <-f.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the model server never got the request")
	}
	a.must("AIService.CancelGeneration", api.MessageIDRequest{MessageID: sent.MessageID}, nil)
	ev := st.waitFor(10*time.Second, "end of the generation", func(e event) bool { return e.Name == app.EventAIFailed || e.Name == app.EventAIDone })
	if ev.Name != app.EventAIFailed {
		t.Fatalf("a cancelled generation ended with %s: %s", ev.Name, ev.Data)
	}
	var failed app.AIFailedEvent
	ev.into(t, &failed)
	if failed.MessageID != sent.MessageID || failed.Error.Code != errs.Cancelled {
		t.Fatalf("failed: %+v", failed)
	}
	a.must("AIService.CancelGeneration", api.MessageIDRequest{MessageID: sent.MessageID}, nil) // already ended: fine
}
