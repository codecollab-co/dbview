package ai_test

import (
	"context"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

type failingRunner struct{ err error }

func (f failingRunner) Run(context.Context, query.RunRequest) (query.RunResult, error) {
	return query.RunResult{}, f.err
}

// F9: what an error says to the model must not carry the technical detail (host:port, key and file paths).
func TestToolErrorsDoNotCarryDetailToTheModel(t *testing.T) {
	cause := errs.New(errs.ConnFailed, "Could not connect to the database.").WithDetail("db.internal.example:5432 key /home/u/.ssh/id_ed25519").
		WithHint("Check that the server is running.")
	tools := &ai.DBTools{Connection: domain.Connection{ID: "c1", Name: "main"}, Dialect: domain.DialectPostgres, Policy: guard.PolicyRead, Runner: failingRunner{cause}}
	res := tools.Call(context.Background(), ai.ToolUseBlock{ID: "t1", Name: "run_query", Input: []byte(`{"sql":"SELECT 1"}`)})
	if !res.IsError || !strings.Contains(res.Content, "Could not connect") {
		t.Fatalf("want the error message, got %+v", res)
	}
	for _, leak := range []string{"db.internal.example", "5432", ".ssh"} {
		if strings.Contains(res.Content, leak) {
			t.Errorf("the tool result carries %q: %s", leak, res.Content)
		}
	}
}
