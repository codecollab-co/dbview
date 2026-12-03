package guard

import "github.com/codecollab-co/dbview/core/domain"

// classifySQLite is the SQLite rule set. SQLite has no accounts or server, so
// "admin" here means things that reach outside the data: attaching other files,
// vacuuming into a file, extensions, and PRAGMAs that change how the database behaves.
func classifySQLite(toks []token, w []string) Kind {
	const d = domain.DialectSQLite
	switch w[0] {
	case "SELECT", "VALUES":
		return classifyQuery(toks, d)
	case "WITH":
		return classifyWith(toks, d)
	case "EXPLAIN":
		// EXPLAIN and EXPLAIN QUERY PLAN show the plan and never run the statement, but
		// SQLite applies flag pragmas (query_only, foreign_keys, ...) while preparing, so
		// a PRAGMA inside EXPLAIN is judged as that pragma.
		inner := toks[1:]
		if len(inner) > 1 && inner[0].kind == tokWord && inner[0].text == "QUERY" && inner[1].kind == tokWord && inner[1].text == "PLAN" {
			inner = inner[2:]
		}
		if len(inner) == 0 {
			return KindUnknown
		}
		if inner[0].kind == tokWord && (inner[0].text == "PRAGMA" || inner[0].text == "EXPLAIN") {
			return classifySQLite(inner, words(inner))
		}
		return KindRead
	case "PRAGMA":
		return classifySQLitePragma(toks)
	case "INSERT", "UPDATE", "DELETE", "REPLACE":
		return KindWrite
	case "CREATE", "DROP", "ALTER":
		return KindDDL
	case "ATTACH", "DETACH", "VACUUM", "REINDEX", "ANALYZE":
		return KindAdmin
	case "BEGIN":
		// IMMEDIATE and EXCLUSIVE take the write lock at once.
		for _, x := range w[1:] {
			if x == "IMMEDIATE" || x == "EXCLUSIVE" {
				return KindWrite
			}
		}
		return KindRead
	case "COMMIT", "END", "ROLLBACK", "SAVEPOINT", "RELEASE":
		return KindRead
	}
	return KindUnknown
}

// Pragmas that only report when written bare, as in "PRAGMA page_size".
var sqliteReadPragmas = map[string]bool{
	"TABLE_LIST": true, "DATABASE_LIST": true, "COLLATION_LIST": true, "COMPILE_OPTIONS": true, "FUNCTION_LIST": true,
	"MODULE_LIST": true, "PRAGMA_LIST": true, "SCHEMA_VERSION": true, "USER_VERSION": true, "APPLICATION_ID": true,
	"PAGE_COUNT": true, "PAGE_SIZE": true, "MAX_PAGE_COUNT": true, "FREELIST_COUNT": true, "ENCODING": true,
	"FOREIGN_KEYS": true, "JOURNAL_MODE": true, "QUERY_ONLY": true, "DATA_VERSION": true, "INTEGRITY_CHECK": true,
	"QUICK_CHECK": true, "FOREIGN_KEY_CHECK": true, "AUTO_VACUUM": true, "CACHE_SIZE": true, "SYNCHRONOUS": true,
	"TEMP_STORE": true, "BUSY_TIMEOUT": true, "LOCKING_MODE": true, "READ_UNCOMMITTED": true, "RECURSIVE_TRIGGERS": true,
	"SECURE_DELETE": true, "DEFER_FOREIGN_KEYS": true,
}

// Pragmas whose argument in parentheses only says which table or index to describe.
var sqliteArgPragmas = map[string]bool{
	"TABLE_INFO": true, "TABLE_XINFO": true, "TABLE_LIST": true, "INDEX_LIST": true, "INDEX_INFO": true,
	"INDEX_XINFO": true, "FOREIGN_KEY_LIST": true, "FOREIGN_KEY_CHECK": true, "INTEGRITY_CHECK": true, "QUICK_CHECK": true,
}

// classifySQLitePragma reads PRAGMA [schema.]name, PRAGMA name(arg) or PRAGMA name = value.
// Only reporting forms are reads; any assignment, and any pragma not listed
// (wal_checkpoint, optimize, writable_schema, ...), is admin.
func classifySQLitePragma(toks []token) Kind {
	i := 1
	// optional "schema ." prefix
	if i+2 < len(toks) && toks[i+1].kind == tokPunct && toks[i+1].text == "." {
		i += 2
	}
	if i >= len(toks) || toks[i].kind != tokWord {
		return KindAdmin
	}
	name := toks[i].text
	rest := toks[i+1:]
	switch {
	case len(rest) == 0:
		if sqliteReadPragmas[name] {
			return KindRead
		}
	case rest[0].kind == tokPunct && rest[0].text == "(" && rest[len(rest)-1].kind == tokPunct && rest[len(rest)-1].text == ")":
		if sqliteArgPragmas[name] && functionKind(rest, domain.DialectSQLite) == KindRead {
			return KindRead
		}
	}
	return KindAdmin
}
