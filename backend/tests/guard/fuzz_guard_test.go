package guard_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// The fuzz targets below check properties that must hold for every input and
// every dialect. Seeds: the bypass tables (added in code) plus the files under
// testdata/fuzz/<Target>. Run one with
//
//	go test ./tests/guard -run '^$' -fuzz FuzzGuardPostgres -fuzztime 30s
//
// A failing input is saved by Go under testdata/fuzz/<Target>/ and then runs as
// a normal test case.

var callers = []guard.Caller{
	ui,
	{Type: guard.CallerCLI},
	{Type: guard.CallerTask},
	{Type: guard.CallerMCP, Policy: guard.PolicyRead},
	{Type: guard.CallerAgent, Policy: guard.PolicyWriteWithApproval},
	{Type: guard.CallerAgent, Policy: guard.PolicyNone},
}

var modes = []domain.AccessMode{domain.ModeReadOnly, domain.ModeAsk, domain.ModeFull}

func seedFrom(f *testing.F, tables ...[]bypass) {
	for _, tbl := range tables {
		for _, c := range tbl {
			f.Add(c.sql)
		}
	}
	for _, s := range []string{
		"", ";", "'", `"`, "`", "[", "/*", "*/", "--", "#", "$$", "$a$", "(", ")", "\x00", "\xff", "SELECT", "SELECT 1;", "E'", "U&\"",
		"SELECT 1DELETE FROM t", "SELECT 1.INTO OUTFILE 'x'", "SELECT 1e1EXEC('x')", "SELECT 1 --x\rDELETE FROM t\n, 2",
		"SELECT 1 --x\fDELETE FROM t\n, 2", "SELECT 1 --x\vDROP TABLE t", "SELECT 1 --x\u0085DELETE FROM t", "SELECT 1 --x\u2028DELETE FROM t",
		strings.Repeat("(", 5000), strings.Repeat("/*", 2000), strings.Repeat("$a$", 2000), strings.Repeat("';", 3000),
	} {
		f.Add(s)
	}
}

// fuzzOne checks every property for one input in one dialect.
func fuzzOne(t *testing.T, dialect domain.Dialect, sql string) {
	t.Helper()
	started := time.Now()

	// Property 1: never panics, and the only error is INVALID_ARGUMENT, for every caller and mode.
	for _, c := range callers {
		for _, m := range modes {
			if _, err := guard.Check(c, m, dialect, sql); err != nil && errs.CodeOf(err) != errs.InvalidArgument {
				t.Fatalf("unexpected error %v for %q", err, sql)
			}
		}
	}
	d, err := guard.Check(ui, domain.ModeReadOnly, dialect, sql)
	if err != nil {
		return
	}

	// Property 2: decisions are consistent. The verdict is the worst statement verdict;
	// a read-only connection allows nothing but reads; an agent limited to reading never
	// gets a verdict better than the UI's.
	worst := guard.Allow
	for _, st := range d.Statements {
		if st.SQL == "" {
			t.Fatalf("empty statement from %q", sql)
		}
		if st.Verdict > worst {
			worst = st.Verdict
		}
		if (st.Kind == guard.KindRead) != (st.Verdict == guard.Allow) {
			t.Fatalf("read-only: kind %s with verdict %s for %q in %q", st.Kind, st.Verdict, st.SQL, sql)
		}
	}
	if d.Verdict != worst {
		t.Fatalf("decision %s, worst statement %s, for %q", d.Verdict, worst, sql)
	}
	if ag, err := guard.Check(guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}, domain.ModeReadOnly, dialect, sql); err != nil || ag.Verdict < d.Verdict {
		t.Fatalf("an agent got %v (%v), the UI got %s, for %q", ag.Verdict, err, d.Verdict, sql)
	}
	if full, err := guard.Check(ui, domain.ModeFull, dialect, sql); err != nil || full.Verdict != guard.Allow {
		t.Fatalf("a full-access UI connection must allow everything the guard parsed: %v %v for %q", full.Verdict, err, sql)
	}

	// Property 3: split and rejoin. Each statement checks alone as itself, and the
	// statements joined with a semicolon (and with comment noise) come back unchanged.
	texts := make([]string, len(d.Statements))
	for i, st := range d.Statements {
		texts[i] = st.SQL
		one, err := guard.Check(ui, domain.ModeReadOnly, dialect, st.SQL)
		if err != nil || len(one.Statements) != 1 || one.Statements[0].SQL != st.SQL || one.Statements[0].Kind != st.Kind {
			t.Fatalf("statement %q (from %q) does not check as itself: %+v %v", st.SQL, sql, one.Statements, err)
		}
	}
	for _, sep := range []string{";", ";\n", ";/* x */", ";\n-- c\n"} {
		again, err := guard.Check(ui, domain.ModeReadOnly, dialect, strings.Join(texts, sep))
		if err != nil || len(again.Statements) != len(d.Statements) {
			t.Fatalf("rejoining %q with %q gives %d statements (%v), want %d", sql, sep, len(again.Statements), err, len(d.Statements))
		}
		for i := range again.Statements {
			if again.Statements[i].SQL != d.Statements[i].SQL || again.Statements[i].Kind != d.Statements[i].Kind {
				t.Fatalf("rejoining %q with %q changes statement %d: %+v -> %+v", sql, sep, i, d.Statements[i], again.Statements[i])
			}
		}
	}

	// Property 4: a comment or blank space in front never changes the kinds.
	for _, pre := range []string{" ", "\n", "/* c */", "/**/ ", "-- c\n"} {
		lead, err := guard.Check(ui, domain.ModeReadOnly, dialect, pre+sql)
		if err != nil || len(lead.Statements) != len(d.Statements) {
			t.Fatalf("prefix %q changes the statement count for %q", pre, sql)
		}
		for i := range lead.Statements {
			if lead.Statements[i].Kind != d.Statements[i].Kind {
				t.Fatalf("prefix %q changes the kind of statement %d of %q: %s -> %s", pre, i, sql, d.Statements[i].Kind, lead.Statements[i].Kind)
			}
		}
	}

	// Property 5: a statement whose live words (outside strings, comments and
	// quoted names, read by the independent reader below) show a write is never a read.
	for _, st := range d.Statements {
		if dialect == domain.DialectMSSQL || dialect == domain.DialectOracle {
			break // the reader below knows only the PostgreSQL, MySQL and SQLite lexers
		}
		if why := writeShownIn(st.SQL, dialect); why != "" && st.Kind == guard.KindRead {
			t.Fatalf("BYPASS: %q is classified read but %s (in %q)", st.SQL, why, sql)
		}
	}

	mutateGlue(t, dialect, sql, d)

	if el := time.Since(started); el > 2*time.Second {
		t.Fatalf("slow input: %v for %d bytes", el, len(sql))
	}
}

// glueFirst names the statements a mutation below may glue onto "SELECT 1": the first live word is a write keyword.
var glueFirst = map[string]bool{"INSERT": true, "UPDATE": true, "DELETE": true, "DROP": true, "TRUNCATE": true, "ALTER": true, "CREATE": true}

// commentBreaks says which characters end a "--" comment for each dialect on the real servers (checked 2026-12-02:
// PostgreSQL and SQL Server end it at a bare CR as well; MySQL, MariaDB, SQLite and Oracle only at LF).
func commentBreaks(d domain.Dialect) string {
	if d == domain.DialectPostgres || d == domain.DialectMSSQL {
		return "\n\r"
	}
	return "\n"
}

// mutateGlue is property 6, two mutations that hid writes from the guard before (review findings F1 and F2).
//
//	a) a number glued to the next keyword ("SELECT 1DELETE ...", "1.INTO", "1e1EXEC"): the server reads two tokens.
//	b) a line break inside a "--" comment: where the server ends the comment, the text after it is live code.
//
// Both build the text from a statement of the fuzzed input that is already known not to be a read, and require it
// is still not a read.
func mutateGlue(t *testing.T, dialect domain.Dialect, sql string, d guard.Decision) {
	t.Helper()
	for _, st := range d.Statements {
		w, ok := liveWords(st.SQL, dialect)
		if !ok || len(w) == 0 || st.Kind == guard.KindRead || !glueFirst[w[0]] || strings.ContainsRune(st.SQL, '\x00') {
			continue
		}
		// the baseline with a space shows the dialect treats a write word after a number as a write at all
		if base, err := guard.Check(ui, domain.ModeReadOnly, dialect, "SELECT 1 "+st.SQL); err != nil || len(base.Statements) != 1 || base.Statements[0].Kind == guard.KindRead {
			continue
		}
		for _, num := range []string{"1", "1.", "1e1", "2.5", ".5"} {
			if got, err := guard.Check(ui, domain.ModeReadOnly, dialect, "SELECT "+num+st.SQL); err == nil && got.Statements[0].Kind == guard.KindRead && len(got.Statements) == 1 {
				t.Fatalf("BYPASS: a number glued to a keyword hides the write: %q is a read (from %q)", "SELECT "+num+st.SQL, sql)
			}
		}
		// the trailing ", 2" keeps the text after the comment inside the statement that is sent.
		for _, lb := range []string{"\n", "\r", "\r\n", "\f", "\v", "\u0085", "\u2028", "\u2029"} {
			text := "SELECT 1 --x" + lb + st.SQL + "\n, 2"
			got, err := guard.Check(ui, domain.ModeReadOnly, dialect, text)
			if err != nil {
				continue
			}
			if strings.ContainsAny(lb[:1], commentBreaks(dialect)) && len(got.Statements) == 1 && got.Statements[0].Kind == guard.KindRead {
				t.Fatalf("BYPASS: %q ends a -- comment on %s but %q is a read (from %q)", lb, dialect, text, sql)
			}
		}
	}
}

func FuzzGuardPostgres(f *testing.F) {
	seedFrom(f, pgBypass)
	f.Fuzz(func(t *testing.T, sql string) { fuzzOne(t, domain.DialectPostgres, sql) })
}

func FuzzGuardMySQL(f *testing.F) {
	seedFrom(f, mysqlBypass)
	f.Fuzz(func(t *testing.T, sql string) { fuzzOne(t, domain.DialectMySQL, sql) })
}

func FuzzGuardMariaDB(f *testing.F) {
	seedFrom(f, mysqlBypass)
	f.Fuzz(func(t *testing.T, sql string) { fuzzOne(t, domain.DialectMariaDB, sql) })
}

func FuzzGuardMSSQL(f *testing.F) {
	seedFrom(f, pgBypass, mysqlBypass, sqliteBypass)
	f.Fuzz(func(t *testing.T, sql string) { fuzzOne(t, domain.DialectMSSQL, sql) })
}

func FuzzGuardOracle(f *testing.F) {
	seedFrom(f, pgBypass, mysqlBypass, sqliteBypass)
	f.Fuzz(func(t *testing.T, sql string) { fuzzOne(t, domain.DialectOracle, sql) })
}

func FuzzGuardSQLite(f *testing.F) {
	seedFrom(f, sqliteBypass)
	f.Fuzz(func(t *testing.T, sql string) { fuzzOne(t, domain.DialectSQLite, sql) })
}

// TestFuzzCorpusIsNotEmpty keeps the seed corpus from being deleted by accident.
func TestFuzzCorpusIsNotEmpty(t *testing.T) {
	for _, name := range []string{"FuzzGuardPostgres", "FuzzGuardMySQL", "FuzzGuardSQLite"} {
		files, _ := filepath.Glob(filepath.Join("testdata", "fuzz", name, "*"))
		if len(files) < 10 {
			t.Errorf("%s has %d seed files under testdata/fuzz, want at least 10", name, len(files))
		}
	}
}

// ---- the independent reader --------------------------------------------------
//
// liveWords reads sql the way the dialect's own lexer does, written separately
// from the guard's tokenizer so the two can disagree. It returns the words
// outside strings, comments and quoted names, upper-cased, with "(" kept as a
// word, other punctuation kept as "#". ok is false when the text is ambiguous (a backslash inside a quote, an
// executable comment, a dollar quote it cannot follow, an unterminated
// construct, bad bytes); those inputs are skipped by property 5.

func liveWords(sql string, d domain.Dialect) (words []string, ok bool) {
	if !utf8.ValidString(sql) || strings.ContainsRune(sql, 0) {
		return nil, false
	}
	pg, my := d == domain.DialectPostgres, d == domain.DialectMySQL || d == domain.DialectMariaDB
	n := len(sql)
	isWordByte := func(b byte) bool {
		return b == '_' || b == '$' || b >= 0x80 || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
	}
	// quoted reads a run closed by q, with q doubled as the only escape.
	quoted := func(i int, q byte) (int, bool) {
		for j := i + 1; j < n; j++ {
			if sql[j] == '\\' {
				return 0, false
			}
			if sql[j] == q {
				if j+1 < n && sql[j+1] == q {
					j++
					continue
				}
				return j + 1, true
			}
		}
		return 0, false
	}
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < n && sql[i+1] == '-' && (!my || (i+2 < n && (sql[i+2] <= ' '))):
			for i < n && sql[i] != '\n' {
				i++
			}
		case c == '#' && my:
			for i < n && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && sql[i+1] == '*':
			if my && i+2 < n && (sql[i+2] == '!' || sql[i+2] == 'M') {
				return nil, false
			}
			depth := 0
			for {
				switch {
				case i >= n:
					return nil, false
				case sql[i] == '/' && i+1 < n && sql[i+1] == '*' && (pg || depth == 0):
					depth++
					i += 2
				case sql[i] == '*' && i+1 < n && sql[i+1] == '/':
					depth--
					i += 2
				default:
					i++
				}
				if depth == 0 {
					break
				}
			}
		case c == '\'' || (c == '"' && (my || d == domain.DialectSQLite || pg)) || (c == '`' && !pg):
			j, ok := quoted(i, c)
			if !ok {
				return nil, false
			}
			words = append(words, "Q") // a name or string is still a token: EXPLAIN""ANALYZE is not EXPLAIN ANALYZE (MariaDB 11 answers 1064)
			i = j
		case c == '[' && d == domain.DialectSQLite:
			j := strings.IndexByte(sql[i:], ']')
			if j < 0 {
				return nil, false
			}
			i += j + 1
		case c == '$' && pg:
			j := i + 1
			if j < n && sql[j] >= '0' && sql[j] <= '9' {
				for j < n && sql[j] >= '0' && sql[j] <= '9' {
					j++
				}
				i = j
				break
			}
			for j < n && (sql[j] == '_' || sql[j] >= 0x80 || (sql[j] >= 'a' && sql[j] <= 'z') || (sql[j] >= 'A' && sql[j] <= 'Z') || (j > i+1 && sql[j] >= '0' && sql[j] <= '9')) {
				j++
			}
			if j >= n || sql[j] != '$' {
				return nil, false
			}
			tag := sql[i : j+1]
			k := strings.Index(sql[j+1:], tag)
			if k < 0 {
				return nil, false
			}
			i = j + 1 + k + len(tag)
		case (c >= '0' && c <= '9') || c == '_' || c == '$' || c >= 0x80 || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			j := i
			for j < n && (isWordByte(sql[j]) || (sql[j] == '.' && c >= '0' && c <= '9')) {
				j++
			}
			w := sql[i:j]
			if c >= '0' && c <= '9' {
				words = append(words, "0")
			} else {
				words = append(words, strings.ToUpper(asciiOnly(w)))
			}
			i = j
		case c == '(' || c == ')' || c == ',' || c == '=':
			words = append(words, string(c))
			i++
		default:
			if c == ';' {
				return nil, false // a statement from Check has no top-level semicolon; if one shows, the readers disagree
			}
			words = append(words, "#") // any other symbol: keeps words that are not next to each other apart
			i++
		}
	}
	return words, true
}

// asciiOnly keeps words with non-ASCII letters from matching ASCII keywords.
func asciiOnly(w string) string {
	for i := 0; i < len(w); i++ {
		if w[i] >= 0x80 {
			return "~" + w
		}
	}
	return w
}

var writeFirst = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "DROP": true, "CREATE": true, "ALTER": true, "TRUNCATE": true, "GRANT": true,
	"REVOKE": true, "MERGE": true, "COPY": true, "CALL": true, "DO": true, "LOCK": true, "VACUUM": true, "REINDEX": true,
	"REPLACE": true, "RENAME": true, "ATTACH": true, "DETACH": true, "FLUSH": true, "KILL": true, "SHUTDOWN": true,
	"PREPARE": true, "EXECUTE": true, "LOAD": true,
}

var explainOption = map[string]bool{
	"EXPLAIN": true, "(": true, ")": true, ",": true, "=": true, "VERBOSE": true, "FORMAT": true, "TREE": true, "JSON": true, "TEXT": true,
	"XML": true, "YAML": true, "EXTENDED": true, "PARTITIONS": true, "BUFFERS": true, "COSTS": true, "SETTINGS": true, "WAL": true,
	"TIMING": true, "SUMMARY": true, "SERIALIZE": true, "MEMORY": true, "TRUE": true, "FALSE": true, "ON": true, "OFF": true,
}

var dmlWords = map[string]bool{"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "REPLACE": true}

// writeShownIn says why the live words of one statement show a write, or "".
func writeShownIn(stmt string, d domain.Dialect) string {
	my := d == domain.DialectMySQL || d == domain.DialectMariaDB
	w, ok := liveWords(stmt, d)
	if !ok {
		return ""
	}
	for len(w) > 0 && w[0] == "(" {
		w = w[1:]
	}
	if len(w) == 0 {
		return ""
	}
	first := w[0]
	if writeFirst[first] && (len(w) < 2 || w[1] != "(" || (first != "REPLACE" && first != "INSERT")) {
		return "it starts with " + first
	}
	isFunc := func(i int) bool { return i+1 < len(w) && w[i+1] == "(" }
	switch first {
	case "WITH":
		for i, x := range w {
			// REPLACE is left out: no server accepts WITH ... REPLACE without INTO, and INTO is caught as a write already.
			if dmlWords[x] && x != "REPLACE" && (d == domain.DialectPostgres || !isFunc(i)) {
				return "a WITH statement contains " + x
			}
		}
	case "SELECT", "VALUES", "TABLE":
		for i, x := range w {
			switch {
			case x == "INTO" && d == domain.DialectPostgres:
				return "SELECT ... INTO"
			case x == "FOR" && i+1 < len(w) && d != domain.DialectSQLite && (w[i+1] == "UPDATE" || w[i+1] == "SHARE"):
				return "FOR " + w[i+1]
			}
		}
	case "EXPLAIN":
		if d == domain.DialectSQLite {
			return ""
		}
		analyze, dml := false, ""
		// EXPLAIN may carry an option list "( ... )" right after the keyword. A list that is empty or never closed, or a
		// ")" with no "(", is a syntax error on every server, so such a text is not a write ("EXPLAIN)ANALYZE DELETE",
		// "EXPLAIN(ANALYZE DELETE", "EXPLAIN()ANALYZE DELETE": CI fuzz runs 2026-12-03). With a list, ANALYZE counts only
		// inside it; what follows the list is the statement.
		listEnd := 0
		if len(w) > 1 && w[1] == "(" {
			listEnd = -1
			for i, depth := 1, 0; i < len(w); i++ {
				if w[i] == "(" {
					depth++
				} else if w[i] == ")" {
					if depth--; depth == 0 {
						listEnd = i
						break
					}
				}
			}
			if listEnd < 3 {
				return "" // never closed, or empty
			}
			for i := 2; i < listEnd; i++ {
				analyze = analyze || ((w[i] == "ANALYZE" || w[i] == "ANALYSE") && w[i-1] != "=")
			}
		}
		for i, x := range w {
			if i == 0 {
				continue // EXPLAIN itself
			}
			if listEnd == 0 {
				if (x == ")" || x == "(" || x == "," || (x == "=" && w[i-1] != "FORMAT")) && !analyze {
					break // punctuation before ANALYZE: not valid ("EXPLAIN,ANALYZE DELETE"); only FORMAT=... has a "="
				}
				if !analyze && x != "ANALYZE" && x != "ANALYSE" && !explainOption[x] {
					break // something that is not an EXPLAIN option before ANALYZE
				}
				analyze = analyze || ((x == "ANALYZE" || x == "ANALYSE") && w[i-1] != "=") // after "=" it is a value (FORMAT=...)
			}
			if dmlWords[x] && i > listEnd && (!my || !isFunc(i)) && (i == 0 || w[i-1] != "AS") {
				dml = x
			}
		}
		if analyze && dml != "" {
			return "EXPLAIN ANALYZE runs " + dml
		}
	}
	return ""
}

// TestIndependentReaderSeesWrites checks the reader that property 5 relies on, so a
// silent reader cannot make the fuzz targets pass for nothing.
func TestIndependentReaderSeesWrites(t *testing.T) {
	pg, my, lite := domain.DialectPostgres, domain.DialectMySQL, domain.DialectSQLite
	for _, c := range []struct {
		d    domain.Dialect
		sql  string
		want bool
	}{
		{pg, "DELETE FROM t", true}, {pg, "/* x */ DROP TABLE t", true}, {pg, "((DELETE FROM t))", true},
		{pg, "WITH x AS (DELETE FROM t RETURNING 1) SELECT 1", true}, {pg, "SELECT * INTO t2 FROM t", true},
		{pg, "SELECT 1 FOR UPDATE", true}, {pg, "EXPLAIN (ANALYZE) DELETE FROM t", true}, {my, "SELECT 1 FOR SHARE", true},
		{my, "SELECT 1 # x\n;", false}, {my, "REPLACE INTO t VALUES (1)", true}, {lite, "INSERT INTO t VALUES (1)", true},
		{pg, "SELECT 'DELETE'", false}, {pg, `SELECT "DROP"`, false}, {pg, "SELECT $a$ DELETE $a$", false},
		{pg, "SELECT 1 -- DELETE", false}, {my, "SELECT 1 /* DELETE */", false}, {lite, "SELECT [DELETE]", false},
		{my, "SELECT INSERT('a', 1, 1, 'b')", false}, {pg, "EXPLAIN DELETE FROM t", false}, {pg, "SELECT update_count FROM t", false},
	} {
		if got := writeShownIn(c.sql, c.d) != ""; got != c.want {
			t.Errorf("%s %q: reader says write=%v, want %v", c.d, c.sql, got, c.want)
		}
	}
}
