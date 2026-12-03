package guard

import (
	"slices"

	"github.com/codecollab-co/dbview/core/domain"
)

// mysqlFamily reports whether d lexes and mostly classifies like MySQL.
func mysqlFamily(d domain.Dialect) bool {
	return d == domain.DialectMySQL || d == domain.DialectMariaDB
}

// classifyMySQL is the MySQL rule set. Same principle as PostgreSQL: only tokens
// are read, and anything not recognised is unknown.
func classifyMySQL(toks []token, w []string) Kind {
	return classifyMySQLFamily(toks, w, domain.DialectMySQL)
}

// classifyMySQLFamily holds the rules MySQL and MariaDB share; MariaDB's own
// statements are handled in classifyMariaDB before it gets here.
func classifyMySQLFamily(toks []token, w []string, d domain.Dialect) Kind {
	switch w[0] {
	case "SELECT", "VALUES", "TABLE":
		return classifyQuery(toks, d)
	case "WITH":
		return classifyWith(toks, d)
	case "SHOW", "HELP", "USE":
		return functionKind(toks, d) // SHOW ... WHERE evaluates expressions
	case "EXPLAIN", "DESCRIBE", "DESC":
		// The optimizer folds constant calls, so EXPLAIN SELECT NEXTVAL(s) advances the sequence.
		return worse(classifyMySQLExplain(toks, d), functionKind(toks, d))
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "CALL", "DO", "LOCK", "UNLOCK":
		return KindWrite
	case "CREATE", "DROP", "ALTER", "RENAME":
		if mysqlAdminObject(w[1:]) || slices.Contains(w, "SONAME") { // SONAME loads native code
			return KindAdmin
		}
		return KindDDL
	case "TRUNCATE":
		return KindDDL
	case "SET":
		return classifyMySQLSet(toks, w, d)
	case "BEGIN", "START", "COMMIT", "ROLLBACK", "SAVEPOINT", "RELEASE":
		return classifyMySQLTransaction(w)
	case "GRANT", "REVOKE", "FLUSH", "RESET", "PURGE", "KILL", "SHUTDOWN", "RESTART", "INSTALL", "UNINSTALL",
		"ANALYZE", "OPTIMIZE", "REPAIR", "CHECK", "CHECKSUM", "CHANGE", "STOP", "BINLOG", "CACHE", "CLONE",
		"IMPORT", "LOAD":
		return KindAdmin
	}
	return KindUnknown
}

// mysqlAdminObject reports whether the words after CREATE, ALTER, DROP or RENAME
// name something about accounts or the server rather than the data model.
func mysqlAdminObject(w []string) bool {
	for i := 0; i < len(w) && i < 10; i++ { // room for CREATE ALGORITHM=x DEFINER=a@b SQL SECURITY DEFINER VIEW
		switch w[i] {
		case "USER", "ROLE", "SERVER", "TABLESPACE", "DATABASE", "SCHEMA", "EVENT", "RESOURCE", "LOGFILE", "INSTANCE", "SPATIAL", "UNDO":
			return true
		case "TABLE", "VIEW", "INDEX", "PROCEDURE", "FUNCTION", "TRIGGER", "SEQUENCE":
			return false
		}
	}
	return false
}

// classifyMySQLExplain: EXPLAIN and DESCRIBE only plan or describe, but
// EXPLAIN ANALYZE runs the statement, so it counts as that statement. Any
// ANALYZE among the leading options counts.
func classifyMySQLExplain(toks []token, d domain.Dialect) Kind {
	rest := toks[1:]
	analyze := false
	for len(rest) > 0 && rest[0].kind == tokWord {
		switch rest[0].text {
		case "ANALYZE", "ANALYSE":
			analyze = true
			rest = rest[1:]
		case "EXTENDED", "PARTITIONS":
			rest = rest[1:]
		case "FORMAT":
			// FORMAT = value
			if len(rest) >= 3 && rest[1].kind == tokPunct && rest[1].text == "=" {
				rest = rest[3:]
			} else {
				return KindUnknown
			}
		default:
			goto done
		}
	}
done:
	if !analyze {
		return KindRead
	}
	if len(rest) == 0 {
		return KindUnknown
	}
	return classify(statement{tokens: rest}, d)
}

// classifyMySQLSet allows only SET NAMES, SET CHARACTER SET, SET [SESSION] TIME_ZONE
// and user variables (@name). Anything else (global or system variables,
// sql_mode, transaction characteristics, passwords) is admin, and so is any
// SET with a comma, since one SET can mix harmless and dangerous assignments.
func classifyMySQLSet(toks []token, w []string, d domain.Dialect) Kind {
	for _, t := range toks {
		if t.kind == tokPunct && t.text == "," {
			return KindAdmin
		}
	}
	if len(w) < 2 {
		return KindAdmin
	}
	// A user variable is "@" followed directly by a name; "@@" is a system variable.
	if toks[1].kind == tokPunct && toks[1].text == "@" && len(toks) > 2 && toks[2].kind == tokWord {
		return functionKind(toks, d)
	}
	i := 1
	if w[i] == "SESSION" || w[i] == "LOCAL" {
		i++
		if i >= len(w) || w[i] != "TIME_ZONE" {
			return KindAdmin
		}
	}
	switch w[i] {
	case "TIME_ZONE":
		return functionKind(toks, d)
	case "NAMES", "CHARSET":
		if toks[1].kind == tokWord && safeCharset(toks[2:]) {
			return functionKind(toks, d)
		}
	case "CHARACTER":
		if toks[1].kind == tokWord && len(toks) > 2 && toks[2].kind == tokWord && toks[2].text == "SET" && safeCharset(toks[3:]) {
			return functionKind(toks, d)
		}
	}
	return KindAdmin
}

// safeCharset accepts "<name> [COLLATE <name>]" for a character set that reads quotes the way UTF-8 does.
// A multi-byte set such as gbk or sjis makes the server read 0xBF 0x5C as one character, so a backslash no longer
// escapes the quote after it and the guard's view of where a string ends differs from the server's.
func safeCharset(rest []token) bool {
	if len(rest) == 0 || rest[0].kind != tokWord {
		return false
	}
	switch rest[0].text {
	case "UTF8", "UTF8MB3", "UTF8MB4", "LATIN1", "ASCII", "BINARY":
	default:
		return false
	}
	rest = rest[1:]
	return len(rest) == 0 || (len(rest) == 2 && rest[0].kind == tokWord && rest[0].text == "COLLATE" && rest[1].kind == tokWord)
}

// classifyMySQLTransaction allows transaction control but not READ WRITE, which
// would lift a read-only session, and not START followed by anything but
// TRANSACTION (START REPLICA and START SLAVE control replication).
func classifyMySQLTransaction(w []string) Kind {
	if w[0] == "START" && (len(w) < 2 || w[1] != "TRANSACTION") {
		return KindAdmin
	}
	for i, x := range w {
		if x == "READ" && i+1 < len(w) && w[i+1] == "WRITE" {
			return KindAdmin
		}
	}
	return KindRead
}
