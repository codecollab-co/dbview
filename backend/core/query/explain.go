package query

import (
	"context"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// ExplainRequest asks for the plan of one statement.
type ExplainRequest struct {
	Connection string
	Database   string
	Schema     string
	SQL        string
	// Analyze runs the statement to measure it. The Guard then treats the call as the
	// statement itself, so ANALYZE of a write needs the same approval as the write.
	Analyze  bool
	Caller   guard.Caller
	Approved bool
	Timeout  time.Duration
}

// ExplainResult is the plan as the database returns it.
type ExplainResult struct {
	Analyze   bool            `json:"analyze"`
	Statement StatementResult `json:"statement"`
}

// Explain prefixes one statement with the dialect's EXPLAIN and runs it through Run.
func (s *Service) Explain(ctx context.Context, req ExplainRequest) (ExplainResult, error) {
	st, dialect, err := s.single(ctx, req.Connection, req.Caller, req.SQL, "Explaining")
	if err != nil {
		return ExplainResult{}, err
	}
	prefix, err := explainPrefix(dialect, req.Analyze)
	if err != nil {
		return ExplainResult{}, err
	}
	res, err := s.Run(ctx, RunRequest{
		Connection: req.Connection, Database: req.Database, Schema: req.Schema, Caller: req.Caller,
		Approved: req.Approved, SQL: prefix + st.SQL, Timeout: req.Timeout,
	})
	if err != nil {
		return ExplainResult{}, err
	}
	return ExplainResult{Analyze: req.Analyze, Statement: res.Statements[0]}, nil
}

func explainPrefix(d domain.Dialect, analyze bool) (string, error) {
	switch {
	case d == domain.DialectSQLite && analyze:
		return "", errs.New(errs.NotSupported, "SQLite has no EXPLAIN ANALYZE.").WithHint("Run without --analyze for the query plan.")
	case d == domain.DialectSQLite:
		return "EXPLAIN QUERY PLAN ", nil
	case d == domain.DialectPostgres && analyze:
		return "EXPLAIN (ANALYZE) ", nil
	case d == domain.DialectMariaDB && analyze:
		return "ANALYZE ", nil // MariaDB runs and measures a statement with ANALYZE, not EXPLAIN ANALYZE
	case analyze: // MySQL
		return "EXPLAIN ANALYZE ", nil
	}
	return "EXPLAIN ", nil
}
