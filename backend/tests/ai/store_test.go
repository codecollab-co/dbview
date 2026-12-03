package ai_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/store"
)

func openStore(t *testing.T) *store.AI {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "d", "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.AI()
}

func TestStoreProvidersAndPresets(t *testing.T) {
	r, ctx := openStore(t), t.Context()
	p := ai.ProviderConfig{
		ID: "p1", Kind: ai.KindOpenAICompatible, Name: "Ollama", BaseURL: "http://localhost:11434/v1", DefaultModel: "llama3.2",
		SecretRef: "ai/provider/p1", IsLocal: true, UpdatedAt: time.Now(),
		Options: ai.Options{MaxRetries: 1, QueryParams: map[string]string{"api-version": "x"}},
	}
	if err := r.SaveProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetProvider(ctx, "p1")
	if err != nil || got.Name != "Ollama" || !got.HasKey || !got.IsLocal || got.Options.QueryParams["api-version"] != "x" {
		t.Fatalf("%v %+v", err, got)
	}
	p.Name, p.SecretRef = "Renamed", ""
	if err := r.SaveProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetProvider(ctx, "p1"); got.Name != "Renamed" || got.HasKey {
		t.Fatalf("%+v", got)
	}
	if _, err := r.GetProvider(ctx, "ghost"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("%v", err)
	}
	if err := r.DeleteProvider(ctx, "p1"); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteProvider(ctx, "p1"); err != nil {
		t.Fatalf("deleting a missing provider is fine: %v", err)
	}

	if err := r.SavePreset(ctx, ai.Preset{ID: "s1", Name: "Terse", SystemText: "Be short.", DefaultIntent: ai.IntentChat}); err != nil {
		t.Fatal(err)
	}
	list, err := r.ListPresets(ctx)
	if err != nil || len(list) != 1 || list[0].SystemText != "Be short." {
		t.Fatalf("%v %+v", err, list)
	}
}

func TestStoreChatsSearchAndDelete(t *testing.T) {
	r, ctx := openStore(t), t.Context()
	now := time.Now()
	if err := r.CreateChat(ctx, ai.Chat{ID: "c1", Title: "Revenue", ConnectionID: "k1", Model: "m", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateChat(ctx, ai.Chat{ID: "c2", Title: "Other", Model: "m", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	add := func(id string, chat domain.ChatID, role, text string, u ai.Usage) {
		t.Helper()
		_, err := r.AppendMessage(ctx, ai.StoredMessage{
			ID: id, ChatID: chat, Role: role, Text: text, Usage: u, CreatedAt: now,
			Blocks: []ai.Block{ai.TextBlock{Text: text}, ai.ThinkingBlock{Text: "t", Signature: "sig"}, ai.ToolUseBlock{ID: "u1", Name: "x", Input: []byte(`{"a":1}`)}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	add("m1", "c1", ai.StoredUser, "Which customers ordered the most expensive products?", ai.Usage{})
	add("m2", "c1", ai.StoredAssistant, "Join customers to orders; the revenue is in orders.total.", ai.Usage{InputTokens: 100, OutputTokens: 30})
	add("m3", "c2", ai.StoredUser, "What is a foreign key?", ai.Usage{})

	msgs, err := r.ListMessages(ctx, "c1")
	if err != nil || len(msgs) != 2 || msgs[0].Seq != 1 || msgs[1].Seq != 2 {
		t.Fatalf("%v %+v", err, msgs)
	}
	if tb, ok := msgs[0].Blocks[1].(ai.ThinkingBlock); !ok || tb.Signature != "sig" {
		t.Fatalf("blocks must round-trip: %+v", msgs[0].Blocks)
	}
	if u, _ := r.ChatUsage(ctx, "c1"); u.InputTokens != 100 || u.OutputTokens != 30 {
		t.Fatalf("usage %+v", u)
	}

	hits, err := r.SearchChats(ctx, "revenue ORDER", 10)
	if err != nil || len(hits) != 1 || hits[0].ChatID != "c1" || hits[0].MessageID != "m2" || !strings.Contains(hits[0].Excerpt, "revenue") {
		t.Fatalf("%v %+v", err, hits)
	}
	if hits, _ := r.SearchChats(ctx, "custom", 10); len(hits) != 2 { // prefix match, both messages of c1
		t.Fatalf("prefix search: %+v", hits)
	}
	// Operators and quotes typed by a person must not break the query.
	for _, q := range []string{`"`, `a OR`, `NEAR(`, `x*"y`, `)`} {
		if _, err := r.SearchChats(ctx, q, 10); err != nil {
			t.Fatalf("query %q: %v", q, err)
		}
	}

	if err := r.SetSentContext(ctx, "m2", "the prompt"); err != nil {
		t.Fatal(err)
	}
	if m, _ := r.GetMessage(ctx, "m2"); m.SentContext != "the prompt" {
		t.Fatalf("%+v", m)
	}
	if err := r.SetSentContext(ctx, "ghost", "x"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("%v", err)
	}

	if err := r.RenameChat(ctx, "c1", "Renamed", now); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteChat(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if hits, _ := r.SearchChats(ctx, "revenue", 10); len(hits) != 0 {
		t.Fatalf("deleted messages must leave the search index: %+v", hits)
	}
	if msgs, _ := r.ListMessages(ctx, "c1"); len(msgs) != 0 {
		t.Fatalf("messages must go with the chat: %d", len(msgs))
	}
	if hits, _ := r.SearchChats(ctx, "foreign", 10); len(hits) != 1 {
		t.Fatalf("other chats stay searchable: %+v", hits)
	}
	if err := r.DeleteChat(ctx, "c1"); err != nil {
		t.Fatalf("deleting a missing chat is fine: %v", err)
	}
}

func TestStoreContextPolicy(t *testing.T) {
	r, ctx := openStore(t), t.Context()
	if _, ok, err := r.GetContextPolicy(ctx, "k1"); err != nil || ok {
		t.Fatalf("none saved: %v %v", ok, err)
	}
	want := ai.ContextPolicy{SchemaTokenBudget: 1234, AllowSampleRows: true, DenyColumns: []string{"*.email"}}
	if err := r.SetContextPolicy(ctx, "k1", want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := r.GetContextPolicy(ctx, "k1")
	if err != nil || !ok || got.SchemaTokenBudget != 1234 || !got.AllowSampleRows || got.DenyColumns[0] != "*.email" {
		t.Fatalf("%v %v %+v", err, ok, got)
	}
}
