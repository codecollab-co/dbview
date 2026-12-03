package guard

import "github.com/codecollab-co/dbview/core/domain"

// classifyMariaDB is the MariaDB rule set: the MySQL rules plus what only
// MariaDB has. Each rule below was measured on a mariadb:11 server.
func classifyMariaDB(toks []token, w []string) Kind {
	const d = domain.DialectMariaDB
	switch w[0] {
	case "ANALYZE":
		return classifyMariaDBAnalyze(toks, d)
	case "HANDLER":
		// OPEN, READ and CLOSE never change data; READ ... WHERE can still call functions.
		return functionKind(toks, d)
	case "BEGIN":
		// In sql_mode ORACLE, BEGIN opens a compound block; only plain BEGIN [WORK] is a transaction.
		if len(w) > 2 || len(toks) > len(w) || (len(w) == 2 && w[1] != "WORK") {
			return KindUnknown
		}
	case "BACKUP": // BACKUP STAGE and BACKUP LOCK block commits server-wide
		return KindAdmin
	case "SET":
		if len(w) > 1 && w[1] == "STATEMENT" {
			return classifyMariaDBSetStatement(toks, d)
		}
	}
	return classifyMySQLFamily(toks, w, d)
}

// classifyMariaDBAnalyze: ANALYZE TABLE is maintenance, but ANALYZE [FORMAT=JSON]
// <statement> runs the statement (ANALYZE DELETE deletes), so it counts as that statement.
func classifyMariaDBAnalyze(toks []token, d domain.Dialect) Kind {
	rest := toks[1:]
	if len(rest) >= 3 && rest[0].kind == tokWord && rest[0].text == "FORMAT" && rest[1].kind == tokPunct && rest[1].text == "=" {
		rest = rest[3:]
	}
	if len(rest) == 0 || rest[0].kind != tokWord {
		return KindUnknown
	}
	switch rest[0].text {
	case "TABLE", "LOCAL", "NO_WRITE_TO_BINLOG":
		return KindAdmin
	}
	return classify(statement{tokens: rest}, d)
}

// setStatementVars may be set for one statement without changing what it may do.
// Anything else is admin: SET STATEMENT tx_read_only=0 FOR DELETE ... deletes from a read-only session.
var setStatementVars = map[string]bool{"MAX_STATEMENT_TIME": true, "SQL_SELECT_LIMIT": true, "TIME_ZONE": true, "LOCK_WAIT_TIMEOUT": true}

// classifyMariaDBSetStatement reads SET STATEMENT name=value[, ...] FOR statement.
// The assignments must be plain "word = one token" pairs, so a FOR inside a value
// (NEXT VALUE FOR s) cannot make the guard cut the text at the wrong place.
func classifyMariaDBSetStatement(toks []token, d domain.Dialect) Kind {
	kind := KindRead
	i := 2
	for {
		if i+2 >= len(toks) || toks[i].kind != tokWord || toks[i+1].kind != tokPunct || toks[i+1].text != "=" {
			return KindUnknown
		}
		if v := toks[i+2]; v.kind != tokNumber && v.kind != tokString && v.kind != tokWord {
			return KindUnknown
		}
		if !setStatementVars[toks[i].text] {
			kind = KindAdmin
		}
		i += 3
		if i < len(toks) && toks[i].kind == tokPunct && toks[i].text == "," {
			i++
			continue
		}
		break
	}
	if i+1 >= len(toks) || toks[i].kind != tokWord || toks[i].text != "FOR" {
		return KindUnknown
	}
	kind = worse(kind, sequenceKind(toks[:i]))
	return worse(kind, classify(statement{tokens: toks[i+1:]}, d))
}

// sequenceKind finds the sequence calls that have no parenthesis for functionKind
// to see: NEXT VALUE FOR s, and Oracle-style s.NEXTVAL. Both advance the sequence.
func sequenceKind(toks []token) Kind {
	for i, t := range toks {
		if t.kind != tokWord {
			continue
		}
		if t.text == "NEXTVAL" || t.text == "SETVAL" ||
			(t.text == "NEXT" && i+2 < len(toks) && toks[i+1].text == "VALUE" && toks[i+2].text == "FOR") {
			return KindWrite
		}
	}
	return KindRead
}
