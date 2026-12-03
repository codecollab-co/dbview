package ai_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/cli"
)

type oneID struct{}

func (oneID) New() string { return "00000000-0000-7000-8000-000000000001" }

func runCLI(t *testing.T, svc *ai.Service, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	env := cli.Env{
		In: strings.NewReader(stdin), Out: &out, Err: &errb, Now: func() time.Time { return now }, IDs: oneID{},
		OS: "testos", Arch: "testarch", GoVer: "go-test",
		Open: func(context.Context) (*cli.Services, func() error, error) {
			return &cli.Services{AI: svc}, func() error { return nil }, nil
		},
	}
	code = cli.Execute(t.Context(), args, env)
	return out.String(), errb.String(), code
}

type envelope struct {
	OK    bool                   `json:"ok"`
	Data  json.RawMessage        `json:"data"`
	Error *struct{ Code string } `json:"error"`
}

func parse(t *testing.T, s string) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal([]byte(s), &e); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, s)
	}
	return e
}

func TestCLIProvidersAddListAndKeysStayOut(t *testing.T) {
	w := newWorld(t, worldOpts{fake: &fakeProvider{}})
	t.Setenv("MY_AI_KEY", "sk-ant-api03-FROMENVIRONMENT123456")

	out, errOut, code := runCLI(t, w.svc, "", "ai", "providers", "add", "--name", "env-one", "--key-env", "MY_AI_KEY", "--json")
	if code != 0 || strings.Contains(out+errOut, "FROMENVIRONMENT") {
		t.Fatalf("code %d\n%s\n%s", code, out, errOut)
	}
	out, _, code = runCLI(t, w.svc, "sk-ant-api03-FROMSTDIN1234567890\n", "ai", "providers", "add", "--name", "stdin-one", "--key-stdin", "--json")
	if code != 0 || strings.Contains(out, "FROMSTDIN") {
		t.Fatalf("code %d\n%s", code, out)
	}
	for _, args := range [][]string{{"ai", "providers", "list", "--json"}, {"ai", "providers", "list"}} {
		out, errOut, code = runCLI(t, w.svc, "", args...)
		if code != 0 || strings.Contains(out+errOut, "FROMENV") || strings.Contains(out+errOut, "FROMSTDIN") || strings.Contains(out+errOut, "ai/provider/") {
			t.Fatalf("list %v: code %d\n%s", args, code, out+errOut)
		}
	}
	if !strings.Contains(out, "env-one") || !strings.Contains(out, "saved") {
		t.Fatalf("human list:\n%s", out)
	}
	if got, err := w.secrets.Get("ai/provider/" + findID(t, w.svc, "stdin-one")); err != nil || got.Reveal() != "sk-ant-api03-FROMSTDIN1234567890" {
		t.Fatalf("the key must land in the secret store: %v", err)
	}
	// An unset variable and conflicting flags are caller mistakes.
	for _, args := range [][]string{
		{"ai", "providers", "add", "--name", "a", "--key-env", "NOT_SET_ANYWHERE"},
		{"ai", "providers", "add", "--name", "a", "--key-env", "MY_AI_KEY", "--key-stdin"},
		{"ai", "providers", "add", "--name", "a", "--kind", "openai-compatible"},
	} {
		if _, _, code := runCLI(t, w.svc, "", args...); code != errs.InvalidArgument.ExitCode() {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}

func findID(t *testing.T, s *ai.Service, name string) string {
	t.Helper()
	list, _ := s.ListProviders(t.Context())
	for _, p := range list {
		if p.Name == name {
			return p.ID
		}
	}
	t.Fatalf("no provider %s", name)
	return ""
}

type brokenProvider struct{}

func (brokenProvider) ListModels(context.Context) ([]ai.Model, error) {
	return nil, errs.New(errs.AIProviderError, "Claude rejected the API key.")
}
func (brokenProvider) Stream(context.Context, ai.ChatRequest) (<-chan ai.Event, error) {
	return nil, errs.New(errs.AIProviderError, "Claude rejected the API key.")
}

func TestCLIProvidersTest(t *testing.T) {
	w := newWorld(t, worldOpts{fake: &fakeProvider{}})
	out, _, code := runCLI(t, w.svc, "", "ai", "providers", "test", "fake", "--json")
	if e := parse(t, out); code != 0 || !e.OK {
		t.Fatalf("code %d %s", code, out)
	}

	bad := ai.New(ai.Deps{Repo: w.db.AI(), Secrets: w.secrets, IDs: domain.UUIDv7{}, Now: time.Now,
		Factory: func(ai.ProviderConfig, domain.Secret) (ai.Provider, error) { return brokenProvider{}, nil }})
	out, _, code = runCLI(t, bad, "", "ai", "providers", "test", "fake", "--json")
	e := parse(t, out)
	if code == 0 || e.OK || e.Error == nil || e.Error.Code != "AI_PROVIDER_ERROR" || !strings.Contains(string(e.Data), "rejected") {
		t.Fatalf("a failed test exits non-zero and still reports data: code %d\n%s", code, out)
	}
	if _, _, code := runCLI(t, w.svc, "", "ai", "providers", "test", "nobody"); code != errs.NotFound.ExitCode() {
		t.Fatalf("unknown provider: exit %d", code)
	}
	if _, _, code := runCLI(t, w.svc, "", "ai", "providers", "delete", "fake"); code != 0 {
		t.Fatal("delete")
	}
	if list, _ := w.svc.ListProviders(t.Context()); len(list) != 0 {
		t.Fatalf("%+v", list)
	}
}

func TestCLIAskStreamsTheAnswerAndReturnsProposals(t *testing.T) {
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{say("```sql\nSELECT COUNT(*) FROM customers;\n```")}}
	w := newWorld(t, worldOpts{fake: fp})
	out, errOut, code := runCLI(t, w.svc, "", "ai", "ask", "--provider", "fake", "--connection", "shop", "--intent", "text_to_sql", "--table", "customers", "how many customers?")
	if code != 0 || !strings.Contains(out, "SELECT COUNT(*) FROM customers;") || !strings.Contains(errOut, "tokens in/out: 100/20") {
		t.Fatalf("code %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if got := fp.request(0).Messages[0].Text(); !strings.Contains(got, "customers(id integer pk") {
		t.Fatalf("the schema should have been sent:\n%s", got)
	}

	out, _, code = runCLI(t, w.svc, "", "ai", "ask", "--provider", "fake", "--json", "--connection", "shop", "again")
	e := parse(t, out)
	var data struct {
		SQL        []string `json:"sql"`
		StopReason string   `json:"stopReason"`
		Usage      struct{ InputTokens int }
	}
	_ = json.Unmarshal(e.Data, &data)
	if code != 0 || !e.OK || len(data.SQL) != 1 || data.StopReason != "end_turn" {
		t.Fatalf("code %d\n%s", code, out)
	}
	for _, args := range [][]string{
		{"ai", "ask", "--provider", "fake", "--intent", "tell_jokes", "x"},
		{"ai", "ask", "--provider", "fake", "--agent", "x"}, // agent needs a connection
		{"ai", "ask", "--provider", "ghost", "x"},
	} {
		_, _, code := runCLI(t, w.svc, "", args...)
		want := errs.InvalidArgument.ExitCode()
		if args[3] == "ghost" {
			want = errs.NotFound.ExitCode()
		}
		if code != want {
			t.Fatalf("%v: exit %d, want %d", args, code, want)
		}
	}
}

func TestCLIAgentWriteIsRefusedWithoutAnApprovalChannel(t *testing.T) {
	fp := &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{
		callTool("c1", "run_query", `{"sql":"DELETE FROM reviews"}`),
		say("I could not delete."),
	}}
	w := newWorld(t, worldOpts{fake: fp})
	out, errOut, code := runCLI(t, w.svc, "", "ai", "ask", "--provider", "fake", "--connection", "shop", "--agent", "delete all reviews")
	if code != 0 || !strings.Contains(out, "could not delete") || !strings.Contains(errOut, "tool: run_query") {
		t.Fatalf("code %d\n%s\n%s", code, out, errOut)
	}
	if n := w.count("SELECT COUNT(*) FROM reviews"); n != 18 {
		t.Fatalf("reviews %d", n)
	}
}
