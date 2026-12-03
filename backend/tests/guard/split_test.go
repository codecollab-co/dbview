package guard_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

func texts(t *testing.T, sql string) []string {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeFull, domain.DialectPostgres, sql)
	if err != nil {
		t.Fatalf("Check(%q): %v", sql, err)
	}
	out := make([]string, len(d.Statements))
	for i, s := range d.Statements {
		out[i] = s.SQL
	}
	return out
}

func TestSplitStatements(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []string
	}{
		{"one", "SELECT 1", []string{"SELECT 1"}},
		{"trailing semicolon", "SELECT 1;", []string{"SELECT 1"}},
		{"two", "SELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"empty statements dropped", ";; SELECT 1 ;;; SELECT 2 ;", []string{"SELECT 1", "SELECT 2"}},
		{"comment-only statements dropped", "-- a\n; /* b */ ; SELECT 1", []string{"SELECT 1"}},
		{"leading and trailing comments trimmed", "/* a */ SELECT 1 /* b */ ; -- c", []string{"SELECT 1"}},
		{"inner comment kept", "SELECT /* x */ 1", []string{"SELECT /* x */ 1"}},
		{"semicolon in string", "SELECT 'a;b'; SELECT 2", []string{"SELECT 'a;b'", "SELECT 2"}},
		{"semicolon in quoted identifier", `SELECT "a;b"; SELECT 2`, []string{`SELECT "a;b"`, "SELECT 2"}},
		{"semicolon in line comment", "SELECT 1 -- ;\n; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"semicolon in block comment", "SELECT 1 /* ; */; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"semicolon in nested comment", "SELECT /* a /* ; */ ; */ 1; SELECT 2", []string{"SELECT /* a /* ; */ ; */ 1", "SELECT 2"}},
		{"semicolon in dollar quote", "SELECT $$a;b$$; SELECT 2", []string{"SELECT $$a;b$$", "SELECT 2"}},
		{"semicolon in tagged dollar quote", "SELECT $q$a;$$;b$q$; SELECT 2", []string{"SELECT $q$a;$$;b$q$", "SELECT 2"}},
		{"escaped quote in string", "SELECT 'it''s;'; SELECT 2", []string{"SELECT 'it''s;'", "SELECT 2"}},
		{"backslash escape in E string", `SELECT E'a\';b'; SELECT 2`, []string{`SELECT E'a\';b'`, "SELECT 2"}},
		{"newlines and tabs", "SELECT 1;\n\tSELECT\n2\n;", []string{"SELECT 1", "SELECT\n2"}},
		{"crlf", "SELECT 1;\r\nSELECT 2;\r\n", []string{"SELECT 1", "SELECT 2"}},
		{"positional parameter is not a dollar quote", "SELECT $1; SELECT $2", []string{"SELECT $1", "SELECT $2"}},
		{"dollar inside identifier", "SELECT a$b$c; SELECT 2", []string{"SELECT a$b$c", "SELECT 2"}},
		{"unicode", "SELECT 'é;'; SELECT 'ü'", []string{"SELECT 'é;'", "SELECT 'ü'"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := texts(t, tc.sql); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestEmptyInputIsRejected(t *testing.T) {
	for _, sql := range []string{"", "   ", "\n\t", ";", ";;;", "-- only a comment", "/* only */", "/* a */ -- b\n ;"} {
		if _, err := guard.Check(ui, domain.ModeFull, domain.DialectPostgres, sql); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("Check(%q): want INVALID_ARGUMENT, got %v", sql, err)
		}
	}
}

func TestTooManyStatements(t *testing.T) {
	ok := strings.Repeat("SELECT 1;", guard.MaxStatements)
	if _, err := guard.Check(ui, domain.ModeFull, domain.DialectPostgres, ok); err != nil {
		t.Fatalf("%d statements must be accepted: %v", guard.MaxStatements, err)
	}
	if _, err := guard.Check(ui, domain.ModeFull, domain.DialectPostgres, ok+"SELECT 1"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("one more must be rejected, got %v", err)
	}
}

func TestInvalidModeIsRejected(t *testing.T) {
	if _, err := guard.Check(ui, "root", domain.DialectPostgres, "SELECT 1"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("got %v", err)
	}
}

// Whatever a statement's text, each statement the guard returns must classify
// the same when checked alone. If splitting and classification ever disagreed,
// the text that runs would differ from the text that was approved.
func checkRoundTrip(t *testing.T, sql string) {
	t.Helper()
	d, err := guard.Check(ui, domain.ModeReadOnly, domain.DialectPostgres, sql)
	if err != nil {
		return
	}
	for _, st := range d.Statements {
		// Only ASCII whitespace is whitespace to PostgreSQL, so a statement made of, say,
		// an em space is a stray symbol: it must be non-empty and must classify as unknown.
		if st.SQL == "" {
			t.Fatalf("empty statement from %q", sql)
		}
		if strings.TrimSpace(st.SQL) == "" && st.Kind != guard.KindUnknown {
			t.Fatalf("blank-looking statement %q from %q classified as %s", st.SQL, sql, st.Kind)
		}
		again, err := guard.Check(ui, domain.ModeReadOnly, domain.DialectPostgres, st.SQL)
		if err != nil || len(again.Statements) != 1 {
			t.Fatalf("statement %q (from %q) re-checks as %d statements, err %v", st.SQL, sql, len(again.Statements), err)
		}
		if again.Statements[0].Kind != st.Kind || again.Statements[0].SQL != st.SQL {
			t.Fatalf("statement %q (from %q) changes on re-check: %v -> %v", st.SQL, sql, st.Kind, again.Statements[0].Kind)
		}
	}
	if d.Verdict == guard.Allow {
		for _, st := range d.Statements {
			if st.Kind != guard.KindRead {
				t.Fatalf("read-only allowed a %s statement %q in %q", st.Kind, st.SQL, sql)
			}
		}
	}
}

func TestRoundTripOnTrickyInputs(t *testing.T) {
	for _, sql := range []string{
		"SELECT 1; DROP TABLE t", "SELECT 'a'; -- x\nDROP TABLE t", "/*/ SELECT 1 */ DROP TABLE t",
		"SELECT $a$ ; $a$ ; DROP TABLE t", "SELECT E'\\'' ; DROP TABLE t; --'", "SELECT 1/**/;/**/DROP TABLE t",
		"S/**/ELECT 1", "SELECT 1 /* ; DROP TABLE t", "\x00SELECT 1", "SELECT 1\x00; DROP TABLE t",
		"SELECT '\xff'; DROP TABLE t", "SELECT \xff FROM t", "SELECT $$$$; DROP TABLE t", "SELECT $$ $ $$ ; DROP TABLE t",
	} {
		checkRoundTrip(t, sql)
	}
}

func FuzzCheck(f *testing.F) {
	for _, s := range []string{
		"SELECT 1", "SELECT 1; DROP TABLE t", "SELECT 'a;b'", "/* x */ SELECT $$;$$", "EXPLAIN (ANALYZE) DELETE FROM t",
		"SET default_transaction_read_only = off", `SELECT E'\'' ; DELETE FROM t`, "WITH x AS (DELETE FROM t RETURNING 1) SELECT 1",
		"SELECT \"a\"\"b\"", "SELECT $1", "-- c\nSELECT 1", "((SELECT 1))", "SELECT 'é'", "\xff\xfe",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		for _, mode := range []domain.AccessMode{domain.ModeReadOnly, domain.ModeAsk, domain.ModeFull} {
			if _, err := guard.Check(ui, mode, domain.DialectPostgres, sql); err != nil && errs.CodeOf(err) != errs.InvalidArgument {
				t.Fatalf("unexpected error %v", err)
			}
		}
		checkRoundTrip(t, sql)
	})
}

func TestPageableFlag(t *testing.T) {
	cases := map[string]bool{
		"SELECT 1": true, "WITH x AS (SELECT 1) SELECT * FROM x": true, "VALUES (1)": true, "TABLE t": true,
		"(SELECT 1)": true, "SHOW x": false, "EXPLAIN SELECT 1": false, "SELECT * INTO t FROM s": false, "INSERT INTO t VALUES (1)": false,
	}
	for sql, want := range cases {
		d, _ := guard.Check(ui, domain.ModeFull, domain.DialectPostgres, sql)
		if got := d.Statements[0].Pageable; got != want {
			t.Errorf("%q: pageable %v, want %v", sql, got, want)
		}
	}
	_ = fmt.Sprint
}
