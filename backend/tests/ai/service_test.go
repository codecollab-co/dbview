package ai_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func TestAPIKeysAreWriteOnlyEverywhere(t *testing.T) {
	w := newWorld(t, worldOpts{fake: &fakeProvider{}})
	const key = "sk-ant-WRITE-ONLY-0123456789abcdef"
	p, err := w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: ai.ProviderConfig{Name: "work", Kind: ai.KindAnthropic}, APIKey: domain.Secret(key)})
	if err != nil {
		t.Fatal(err)
	}
	if !p.HasKey || p.DefaultModel != ai.DefaultAnthropicModel {
		t.Fatalf("%+v", p)
	}
	// Every surface that shows a provider: the saved struct, the list, and their JSON.
	list, _ := w.svc.ListProviders(w.ctx)
	for _, v := range []any{p, list} {
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), "WRITE-ONLY") || strings.Contains(string(raw), "secretRef") || strings.Contains(string(raw), "ai/provider") {
			t.Fatalf("the key or its reference is visible: %s", raw)
		}
	}
	if got, err := w.secrets.Get("ai/provider/" + p.ID); err != nil || got.Reveal() != key {
		t.Fatalf("the key belongs in the secret store: %v", err)
	}
	// Saving again without a key keeps the old one; ClearKey removes it.
	p.Name = "work2"
	if p, err = w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: p}); err != nil || !p.HasKey {
		t.Fatalf("an edit without a key must keep the key: %v %+v", err, p)
	}
	if p, err = w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: p, ClearKey: true}); err != nil || p.HasKey {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := w.secrets.Get("ai/provider/" + p.ID); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("the key must be gone: %v", err)
	}
	// A Secret prints as a placeholder even by accident.
	if s := domain.Secret(key); strings.Contains(s.String(), "WRITE") {
		t.Fatal("Secret must not print its value")
	}
	// Deleting a provider removes its key.
	p, _ = w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: p, APIKey: "another-key-12345678"})
	if err := w.svc.DeleteProvider(w.ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.secrets.Get("ai/provider/" + p.ID); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("delete must remove the key: %v", err)
	}
}

func TestSaveProviderValidation(t *testing.T) {
	w := newWorld(t, worldOpts{fake: &fakeProvider{}})
	for name, c := range map[string]ai.ProviderConfig{
		"no name":         {Kind: ai.KindAnthropic},
		"bad kind":        {Name: "x", Kind: "other"},
		"openai no url":   {Name: "x", Kind: ai.KindOpenAICompatible},
		"url with a key":  {Name: "x", Kind: ai.KindOpenAICompatible, BaseURL: "https://user:pw@host/v1"}, //nolint:gosec // fake
		"ftp":             {Name: "x", Kind: ai.KindOpenAICompatible, BaseURL: "ftp://host"},
		"bad effort":      {Name: "x", Kind: ai.KindAnthropic, Options: ai.Options{Effort: "ultra"}},
		"bad auth header": {Name: "x", Kind: ai.KindOpenAICompatible, BaseURL: "http://h", Options: ai.Options{AuthHeader: "cookie"}},
	} {
		if _, err := w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: c}); errs.CodeOf(err) != errs.InvalidArgument {
			t.Fatalf("%s: %v", name, err)
		}
	}
	p, err := w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: ai.ProviderConfig{Name: "l", Kind: ai.KindOpenAICompatible, BaseURL: "http://localhost:11434/v1"}})
	if err != nil || !p.IsLocal {
		t.Fatalf("a localhost server is marked as staying on this machine: %v %+v", err, p)
	}
}

func TestAskStoresTheChatAndTheExactSentContext(t *testing.T) {
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{say("Use this:\n```sql\nSELECT COUNT(*) FROM orders;\n```")}}
	w := newWorld(t, worldOpts{fake: fp})
	res, ups := w.ask(ai.SendRequest{
		Connection: "shop", Intent: ai.IntentTextToSQL, Text: "how many orders? my key is sk-ant-api03-LEAKYLEAKYLEAKY123",
		Tables: []string{"orders"},
	})
	if len(res.SQL) != 1 || res.SQL[0] != "SELECT COUNT(*) FROM orders;" || res.StopReason != "end_turn" {
		t.Fatalf("%+v", res)
	}
	if res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 20 {
		t.Fatalf("usage %+v", res.Usage)
	}
	var kinds []string
	for _, u := range ups {
		kinds = append(kinds, u.Type)
		if u.MessageID != res.MessageID {
			t.Fatalf("update for another message: %+v", u)
		}
	}
	if strings.Join(kinds, ",") != "token,done" {
		t.Fatalf("updates %v", kinds)
	}

	req := fp.request(0)
	if req.Model != "claude-opus-5-5" || !strings.Contains(req.System, "sqlite") {
		t.Fatalf("%+v", req)
	}
	sent := req.Messages[0].Text()
	if strings.Contains(sent, "LEAKYLEAKY") || !strings.Contains(sent, "orders(id integer pk") {
		t.Fatalf("what the model saw:\n%s", sent)
	}

	text, err := w.svc.GetSentContext(w.ctx, res.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "leaves this machine") || !strings.Contains(text, "--- system ---") || !strings.Contains(text, "orders(id integer pk") {
		t.Fatalf("sent record:\n%s", text)
	}
	if strings.Contains(text, "LEAKYLEAKY") {
		t.Fatal("the sent record must not hold the secret")
	}

	msgs, _ := w.svc.GetMessages(w.ctx, res.ChatID)
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Role != "assistant" || msgs[1].ID != res.MessageID {
		t.Fatalf("%+v", msgs)
	}
	for _, m := range msgs {
		if strings.Contains(m.Text, "LEAKYLEAKY") {
			t.Fatal("stored chat text must not hold the secret")
		}
	}
	if hits, _ := w.svc.SearchChats(w.ctx, "orders", 5); len(hits) == 0 {
		t.Fatal("chat search should find the message")
	}
	if u, _ := w.svc.GetUsage(w.ctx, res.ChatID); u.Total() != 120 {
		t.Fatalf("usage %+v", u)
	}
	chats, _ := w.svc.ListChats(w.ctx, 10)
	if len(chats) != 1 || chats[0].Title == "" || chats[0].ConnectionID != w.connID {
		t.Fatalf("%+v", chats)
	}
}

func TestFollowUpSendsHistoryWithoutThinkingOrOrphanToolResults(t *testing.T) {
	think := ai.ThinkingBlock{Text: "hmm", Signature: "sig"}
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{
		func(ai.ChatRequest) []ai.Event {
			call := ai.ToolUseBlock{ID: "t1", Name: "list_tables", Input: json.RawMessage(`{}`)}
			return []ai.Event{ai.DoneEvent{Stop: ai.StopToolUse, Content: []ai.Block{think, call}}}
		},
		say("first answer"),
		say("second answer"),
	}}
	w := newWorld(t, worldOpts{fake: fp})
	first, _ := w.ask(ai.SendRequest{Connection: "shop", Mode: ai.ModeAgent, Text: "what tables exist?"})
	// Second message in the same chat.
	w.ask(ai.SendRequest{ChatID: first.ChatID, Connection: "shop", Text: "and the biggest?"})
	if fp.calls() != 3 {
		t.Fatalf("calls %d", fp.calls())
	}
	var sawThinking, sawResult bool
	last := fp.request(2)
	for _, m := range last.Messages {
		for _, b := range m.Blocks {
			switch b.(type) {
			case ai.ThinkingBlock:
				sawThinking = true
			case ai.ToolResultBlock:
				sawResult = true
			}
		}
	}
	if sawThinking {
		t.Fatal("thinking of finished turns must not be replayed")
	}
	if !sawResult {
		t.Fatal("the tool turn is part of the conversation")
	}
	// Every tool result follows its call, and the window starts at a user text.
	if last.Messages[0].Role != ai.RoleUser || !strings.Contains(last.Messages[0].Text(), "what tables exist?") {
		t.Fatalf("first message %+v", last.Messages[0])
	}
	if got := last.Messages[len(last.Messages)-1].Text(); !strings.Contains(got, "and the biggest?") {
		t.Fatalf("last message %q", got)
	}
}

func TestCancelGenerationStopsTheRun(t *testing.T) {
	started := make(chan struct{})
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{func(ai.ChatRequest) []ai.Event {
		close(started)
		time.Sleep(10 * time.Second) // the fake honours ctx between events only; cancel is checked by Collect
		return nil
	}}}
	w := newWorld(t, worldOpts{fake: fp})
	h, err := w.svc.SendMessage(w.ctx, ai.SendRequest{ProviderID: w.provider.ID, Text: "slow"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := w.svc.CancelGeneration(w.ctx, h.MessageID); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-h.Done:
		if errs.CodeOf(res.Err) != errs.Cancelled {
			t.Fatalf("want CANCELLED, got %v", res.Err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not end the run")
	}
	if err := w.svc.CancelGeneration(w.ctx, "gone"); err != nil {
		t.Fatalf("cancelling a finished message is fine: %v", err)
	}
}

func TestProviderErrorsReachTheCallerAsCodes(t *testing.T) {
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{func(ai.ChatRequest) []ai.Event {
		return []ai.Event{ai.ErrorEvent{Err: errs.New(errs.AIRateLimited, "slow down").AsRetryable()}}
	}}}
	w := newWorld(t, worldOpts{fake: fp})
	res, err := w.svc.Ask(w.ctx, ai.SendRequest{ProviderID: w.provider.ID, Text: "hi"}, nil)
	if errs.CodeOf(err) != errs.AIRateLimited || res.MessageID == "" {
		t.Fatalf("%v", err)
	}
}

func TestRefusalIsReportedNotHidden(t *testing.T) {
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{func(ai.ChatRequest) []ai.Event {
		return []ai.Event{ai.DoneEvent{Stop: ai.StopRefusal, StopDetail: "cyber"}}
	}}}
	w := newWorld(t, worldOpts{fake: fp})
	res, _ := w.ask(ai.SendRequest{Text: "hi"})
	if res.StopReason != "refusal" || res.StopDetail != "cyber" {
		t.Fatalf("%+v", res)
	}
}

func TestChartAnswerIsParsedWithOneRepair(t *testing.T) {
	good := "```json\n{\"title\":\"t\",\"type\":\"bar\",\"x\":\"country\",\"y\":[\"n\"],\"sql\":\"SELECT country, COUNT(*) AS n FROM customers GROUP BY country\"}\n```"
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{say("Sure, a bar chart!"), say(good)}}
	w := newWorld(t, worldOpts{fake: fp})
	res, _ := w.ask(ai.SendRequest{Connection: "shop", Intent: ai.IntentChart, Text: "customers per country"})
	if res.Chart == nil || res.Chart.Type != "bar" || fp.calls() != 2 {
		t.Fatalf("%+v after %d calls", res, fp.calls())
	}
	// Still invalid after the repair: the raw text is kept, no chart, no third call.
	fp2 := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{say("nope")}}
	w2 := newWorld(t, worldOpts{fake: fp2})
	res, _ = w2.ask(ai.SendRequest{Connection: "shop", Intent: ai.IntentChart, Text: "x"})
	if res.Chart != nil || res.Text != "nope" || fp2.calls() != 2 {
		t.Fatalf("%+v after %d calls", res, fp2.calls())
	}
}

func TestSendMessageValidatesInput(t *testing.T) {
	w := newWorld(t, worldOpts{fake: &fakeProvider{}})
	for name, r := range map[string]ai.SendRequest{
		"empty":         {ProviderID: w.provider.ID, Text: "  "},
		"bad intent":    {ProviderID: w.provider.ID, Text: "x", Intent: "tell_jokes"},
		"agent no conn": {ProviderID: w.provider.ID, Text: "x", Mode: ai.ModeAgent},
		"bad mode":      {ProviderID: w.provider.ID, Text: "x", Mode: "root"},
		"bad effort":    {ProviderID: w.provider.ID, Text: "x", Effort: "ultra"},
		"nine tables":   {ProviderID: w.provider.ID, Text: "x", Connection: "shop", Tables: make([]string, 9)},
	} {
		if _, err := w.svc.SendMessage(w.ctx, r, nil); errs.CodeOf(err) != errs.InvalidArgument {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := w.svc.SendMessage(w.ctx, ai.SendRequest{ProviderID: "ghost", Text: "x"}, nil); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("unknown provider: %v", err)
	}
	if _, err := w.svc.SendMessage(w.ctx, ai.SendRequest{ProviderID: w.provider.ID, Text: "x", Connection: "ghost"}, nil); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("unknown connection: %v", err)
	}
}

func TestPresetsAreAddedToTheSafetyRules(t *testing.T) {
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{say("ok")}}
	w := newWorld(t, worldOpts{fake: fp})
	pr, err := w.svc.SavePreset(w.ctx, ai.Preset{Name: "Terse", SystemText: "Answer in one line."})
	if err != nil {
		t.Fatal(err)
	}
	w.ask(ai.SendRequest{PresetID: pr.ID, Text: "hi"})
	sys := fp.request(0).System
	if !strings.Contains(sys, "Answer in one line.") || !strings.Contains(sys, "untrusted content") {
		t.Fatalf("%s", sys)
	}
}

func TestEndToEndOverHTTPWithALocalOpenAICompatibleServer(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		sseHeaders(w)
		oaiText(w, "```sql\nSELECT 1;\n```")
	})
	w := newWorld(t, worldOpts{})
	p, err := w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: ai.ProviderConfig{
		Name: "ollama", Kind: ai.KindOpenAICompatible, BaseURL: srv.URL + "/v1", DefaultModel: "qwen",
	}})
	if err != nil || !p.IsLocal || p.HasKey {
		t.Fatalf("%v %+v", err, p)
	}
	res, err := w.svc.Ask(w.ctx, ai.SendRequest{ProviderID: p.ID, Connection: "shop", Intent: ai.IntentTextToSQL, Text: "one"}, nil)
	if err != nil || len(res.SQL) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	text, _ := w.svc.GetSentContext(w.ctx, res.MessageID)
	if !strings.Contains(text, "stays on this machine") {
		t.Fatalf("a local model must be marked as staying on the machine:\n%s", text)
	}
	if srv.head(0).Get("Authorization") != "" {
		t.Fatal("no key was saved, so none may be sent")
	}
	// TestProvider: a working server, then a broken one.
	// This fake serves no model list, so the short fallback call proves the setup.
	if r, err := w.svc.TestProvider(w.ctx, p.ID); err != nil || !r.OK {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestTestProviderReportsFailureAsDataWithoutTheKey(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		jsonError(w, 401, "bad key sk-ant-api03-ECHOEDBACKKEY12345")
	})
	w := newWorld(t, worldOpts{})
	p, err := w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{ //nolint:gosec // fake key in a test
		Config: ai.ProviderConfig{Name: "bad", Kind: ai.KindAnthropic, BaseURL: srv.URL, Options: ai.Options{MaxRetries: -1}},
		APIKey: "sk-ant-api03-ECHOEDBACKKEY12345",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := w.svc.TestProvider(w.ctx, p.ID)
	if err != nil || res.OK || res.Message == "" || strings.Contains(res.Message, "ECHOEDBACKKEY") {
		t.Fatalf("%v %+v", err, res)
	}
}
