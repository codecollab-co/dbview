package guard

import (
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
)

// Kind is what a statement does, judged from its text. The rules are
// conservative: anything not recognised is KindUnknown, and unknown is treated
// like a write.
type Kind uint8

// Statement kinds, from harmless to most dangerous.
const (
	KindRead Kind = iota
	KindWrite
	KindDDL
	KindAdmin
	KindUnknown
)

var kindNames = [...]string{"read", "write", "ddl", "admin", "unknown"}

// String returns the name used in JSON, history and error text.
func (k Kind) String() string { return kindNames[k] }

// MarshalText makes kinds appear as names in JSON.
func (k Kind) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

// classify decides the kind of one statement. It reads only tokens, so text
// inside strings, comments and quoted identifiers can never count as a keyword.
func classify(st statement, d domain.Dialect) Kind {
	if st.lexError != "" || len(st.tokens) == 0 {
		return KindUnknown
	}
	toks := stripLeadingParens(st.tokens)
	if len(toks) == 0 || toks[0].kind != tokWord {
		return KindUnknown
	}
	switch d {
	case domain.DialectPostgres:
		return classifyPostgres(toks, words(toks))
	case domain.DialectMySQL:
		return classifyMySQL(toks, words(toks))
	case domain.DialectMariaDB:
		return classifyMariaDB(toks, words(toks))
	case domain.DialectSQLite:
		return classifySQLite(toks, words(toks))
	case domain.DialectMSSQL:
		return classifyTSQL(toks, words(toks))
	case domain.DialectOracle:
		return classifyOracle(toks, words(toks))
	}
	return KindUnknown
}

func classifyPostgres(toks []token, w []string) Kind {
	d := domain.DialectPostgres

	switch w[0] {
	case "SELECT", "VALUES", "TABLE":
		return classifyQuery(toks, d)
	case "WITH":
		return classifyWith(toks, d)
	case "SHOW":
		return KindRead
	case "EXPLAIN":
		return classifyExplain(toks, d)
	case "INSERT", "UPDATE", "DELETE", "MERGE", "CALL", "DO", "LOCK", "REFRESH":
		return KindWrite
	case "CREATE", "DROP":
		if len(w) > 1 && adminObject(w[1:]) {
			return KindAdmin
		}
		return KindDDL
	case "ALTER":
		if len(w) > 1 && (adminObject(w[1:]) || w[1] == "SYSTEM" || w[1] == "DEFAULT") {
			return KindAdmin
		}
		return KindDDL
	case "TRUNCATE", "COMMENT", "SECURITY", "IMPORT":
		return KindDDL
	case "SET", "RESET":
		return classifySet(w)
	case "BEGIN", "START", "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE":
		return classifyTransaction(w)
	case "GRANT", "REVOKE", "REASSIGN", "VACUUM", "ANALYZE", "ANALYSE", "CLUSTER", "REINDEX",
		"CHECKPOINT", "LOAD", "COPY", "DISCARD":
		return KindAdmin
	}
	return KindUnknown
}

// stripLeadingParens skips the opening parentheses of a statement such as (SELECT 1) UNION (SELECT 2).
func stripLeadingParens(toks []token) []token {
	for len(toks) > 0 && toks[0].kind == tokPunct && toks[0].text == "(" {
		toks = toks[1:]
	}
	return toks
}

// words returns the bare words of toks (quoted identifiers and strings are skipped),
// which is what keyword rules look at.
func words(toks []token) []string {
	out := make([]string, 0, len(toks))
	for _, t := range toks {
		if t.kind == tokWord {
			out = append(out, t.text)
		}
	}
	return out
}

// adminObject reports whether the words after CREATE, ALTER or DROP name an
// object that is about accounts or the server rather than the data model.
func adminObject(w []string) bool {
	if len(w) == 0 {
		return false
	}
	switch w[0] {
	case "ROLE", "USER", "GROUP", "EXTENSION", "SERVER", "TABLESPACE", "DATABASE", "PUBLICATION", "SUBSCRIPTION", "EVENT", "LANGUAGE":
		return true
	case "FOREIGN":
		return len(w) > 1 && w[1] == "DATA"
	case "OR": // CREATE OR REPLACE ...
		return len(w) > 2 && adminObject(w[2:])
	}
	return false
}

// funcRules lists the functions that make a read-looking statement dangerous.
// A call is a name followed by "(". A name that starts with an admin prefix makes
// the statement admin; a name in write makes it a write.
type funcRules struct {
	adminPrefixes []string
	write         map[string]bool
}

var funcRulesByDialect = map[domain.Dialect]funcRules{
	domain.DialectPostgres: {
		adminPrefixes: []string{
			"DBLINK", "LO_", "PG_READ_", "PG_LS_", "PG_STAT_FILE", "PG_TERMINATE_", "PG_CANCEL_", "PG_RELOAD_",
			"PG_ROTATE_", "PG_SWITCH_", "PG_CREATE_", "PG_DROP_", "PG_REPLICATION_", "PG_PROMOTE", "PG_WAL_REPLAY_",
			"SET_CONFIG", "PG_FILE_", "PG_EXPORT_", "PG_IMPORT_", "PG_LOGICAL_",
			// side effects that a read-only transaction does not stop (checked on PostgreSQL 18)
			"PG_BACKUP_", "PG_START_BACKUP", "PG_STOP_BACKUP", "PG_STAT_RESET", "PG_NOTIFY", "PG_ADVISORY_", "PG_TRY_ADVISORY_",
			"LOWRITE", "LOREAD", "BRIN_SUMMARIZE_", "BRIN_DESUMMARIZE_", "GIN_CLEAN_PENDING_LIST", "PG_COPY_", "PG_LOG_BACKEND_",
			// catalogue statistics and server state (PostgreSQL 15-18; found by scanning pg_proc for volatile pg_* functions)
			"PG_RESTORE_", "PG_CLEAR_", "PG_SET_", "PG_LOG_STANDBY", "PG_NEXTOID", "PG_SYNC_", "PG_STOP_MAKING_", "PG_EXTENSION_CONFIG_DUMP",
			"PG_STAT_STATEMENTS_RESET", "PG_PREWARM", "BINARY_UPGRADE_",
		},
		write: map[string]bool{"NEXTVAL": true, "SETVAL": true},
	},
	domain.DialectSQLite: {
		adminPrefixes: []string{"LOAD_EXTENSION", "READFILE", "WRITEFILE", "EDIT", "FTS3_TOKENIZER"},
		write:         map[string]bool{},
	},
	domain.DialectMySQL: {
		adminPrefixes: []string{"LOAD_FILE", "BENCHMARK", "SYS_EXEC", "SYS_EVAL", "MASTER_POS_WAIT", "SOURCE_POS_WAIT", "WAIT_FOR_EXECUTED_GTID_SET", "WAIT_UNTIL_SQL_THREAD_AFTER_GTIDS"},
		write:         map[string]bool{"GET_LOCK": true, "RELEASE_LOCK": true, "RELEASE_ALL_LOCKS": true, "NEXTVAL": true, "SETVAL": true},
	},
	domain.DialectMariaDB: {
		adminPrefixes: []string{"LOAD_FILE", "BENCHMARK", "SYS_EXEC", "SYS_EVAL", "MASTER_POS_WAIT", "MASTER_GTID_WAIT", "SPIDER_"},
		write:         map[string]bool{"GET_LOCK": true, "RELEASE_LOCK": true, "RELEASE_ALL_LOCKS": true, "NEXTVAL": true, "SETVAL": true},
	},
}

// functionKind scans for calls to functions that make a read-looking statement
// dangerous. It returns KindRead when there are none.
func functionKind(toks []token, d domain.Dialect) Kind {
	rules := funcRulesByDialect[d]
	kind := KindRead
	for i := 0; i+1 < len(toks); i++ {
		t := toks[i]
		if (t.kind != tokWord && t.kind != tokQuoted) || toks[i+1].kind != tokPunct || toks[i+1].text != "(" {
			continue
		}
		name := strings.ToUpper(t.text)
		for _, p := range rules.adminPrefixes {
			if strings.HasPrefix(name, p) {
				return KindAdmin
			}
		}
		if rules.write[name] {
			kind = KindWrite
		}
	}
	if d == domain.DialectMariaDB {
		kind = worse(kind, sequenceKind(toks))
	}
	return kind
}

// worse returns the more dangerous of two kinds (unknown counts as most dangerous).
func worse(a, b Kind) Kind {
	if b > a {
		return b
	}
	return a
}

// classifyQuery handles SELECT, VALUES and TABLE: reading, unless the statement
// creates a table (INTO), takes row locks (FOR UPDATE and friends) or calls a
// function with side effects.
func classifyQuery(toks []token, d domain.Dialect) Kind {
	kind := functionKind(toks, d)
	for i, t := range toks {
		if t.kind != tokWord {
			continue
		}
		switch t.text {
		case "INTO":
			kind = worse(kind, KindWrite)
			if mysqlFamily(d) && i+1 < len(toks) && toks[i+1].kind == tokWord &&
				(toks[i+1].text == "OUTFILE" || toks[i+1].text == "DUMPFILE") {
				kind = worse(kind, KindAdmin) // writes a file on the server
			}
		case "LOCK":
			// MySQL: SELECT ... LOCK IN SHARE MODE takes row locks.
			if mysqlFamily(d) {
				kind = worse(kind, KindWrite)
			}
		case "FOR":
			if i+1 < len(toks) && toks[i+1].kind == tokWord {
				switch toks[i+1].text {
				case "UPDATE", "SHARE", "NO", "KEY":
					kind = worse(kind, KindWrite)
				}
			}
		}
	}
	return kind
}

// classifyWith handles WITH: a data-changing keyword anywhere makes it a write.
func classifyWith(toks []token, d domain.Dialect) Kind {
	kind := classifyQuery(toks, d)
	for _, w := range words(toks) {
		switch w {
		case "INSERT", "UPDATE", "DELETE", "MERGE":
			kind = worse(kind, KindWrite)
		}
	}
	return kind
}

// classifyExplain: EXPLAIN only plans, but EXPLAIN ANALYZE runs the statement,
// so it counts as that statement. Any mention of ANALYZE in the options counts
// as analyze, even "ANALYZE false".
func classifyExplain(toks []token, d domain.Dialect) Kind {
	rest := toks[1:]
	isAnalyze := func(t token) bool { return t.kind == tokWord && (t.text == "ANALYZE" || t.text == "ANALYSE") }
	analyze := false
	if len(rest) > 0 && rest[0].kind == tokPunct && rest[0].text == "(" {
		// EXPLAIN (option, ...) statement: the options end at the matching parenthesis.
		depth, end := 0, -1
		for i, t := range rest {
			if t.kind == tokPunct && t.text == "(" {
				depth++
			} else if t.kind == tokPunct && t.text == ")" {
				depth--
				if depth == 0 {
					end = i
					break
				}
			}
			analyze = analyze || isAnalyze(t)
		}
		if end < 0 {
			return KindUnknown // unbalanced parentheses
		}
		rest = rest[end+1:]
	} else {
		// EXPLAIN [ANALYZE] [VERBOSE] statement
		for len(rest) > 0 && (isAnalyze(rest[0]) || (rest[0].kind == tokWord && rest[0].text == "VERBOSE")) {
			analyze = analyze || isAnalyze(rest[0])
			rest = rest[1:]
		}
	}
	if !analyze {
		return KindRead
	}
	if len(rest) == 0 {
		return KindUnknown
	}
	return classify(statement{tokens: rest}, d)
}

// harmlessSettings may be changed with SET or RESET; they affect formatting and
// name lookup but not what the session may do.
var harmlessSettings = map[string]bool{
	"SEARCH_PATH": true, "TIMEZONE": true, "DATESTYLE": true, "INTERVALSTYLE": true,
	"EXTRA_FLOAT_DIGITS": true, "APPLICATION_NAME": true,
}

// classifySet allows only the harmless settings. Anything else could switch the
// session out of read-only mode (SET default_transaction_read_only, SET ROLE...).
func classifySet(w []string) Kind {
	i := 1
	if i < len(w) && (w[i] == "SESSION" || w[i] == "LOCAL") {
		i++
	}
	if i >= len(w) {
		return KindAdmin
	}
	if w[i] == "TIME" && i+1 < len(w) && w[i+1] == "ZONE" {
		return KindRead
	}
	if harmlessSettings[w[i]] {
		return KindRead
	}
	return KindAdmin
}

// classifyTransaction allows transaction control but not switching to READ WRITE,
// which would defeat a read-only session, and not two-phase commit.
func classifyTransaction(w []string) Kind {
	for i, x := range w {
		if x == "PREPARED" || x == "PREPARE" {
			return KindUnknown
		}
		if x == "READ" && i+1 < len(w) && w[i+1] == "WRITE" {
			return KindAdmin
		}
	}
	return KindRead
}

// pageable reports whether the statement can be wrapped in a subquery for paging.
func pageable(st statement) bool {
	toks := stripLeadingParens(st.tokens)
	if len(toks) == 0 || toks[0].kind != tokWord {
		return false
	}
	switch toks[0].text {
	case "SELECT", "WITH", "VALUES", "TABLE":
		return true
	}
	return false
}
