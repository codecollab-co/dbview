package guard

import "strings"

// classifyTSQL is the SQL Server (T-SQL) rule set, default deny.
//
// T-SQL lets statements follow each other with no semicolon ("SELECT 1 DELETE FROM t"
// is two statements), so the first word alone proves nothing. A statement is read
// only when its first word is a reading one AND no word anywhere in it names a
// change (tsqlScan). Quoted names and strings are not words, so they never count.
func classifyTSQL(toks []token, w []string) Kind {
	kind := KindUnknown
	switch w[0] {
	case "SELECT", "WITH", "DECLARE", "PRINT", "RAISERROR", "THROW":
		kind = KindRead
	case "WAITFOR":
		// DELAY and TIME only wait; WAITFOR (RECEIVE ...) takes messages off a queue.
		if len(w) > 1 && (w[1] == "DELAY" || w[1] == "TIME") {
			kind = KindRead
		}
	case "BEGIN":
		if len(w) > 1 && (w[1] == "TRAN" || w[1] == "TRANSACTION") {
			kind = KindRead
		}
	case "COMMIT", "ROLLBACK", "SAVE":
		kind = tsqlTransaction(w)
	case "SET":
		kind = tsqlSet(toks, w)
	case "EXEC", "EXECUTE":
		kind = tsqlExec(toks, w)
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		kind = KindWrite
	case "CREATE", "ALTER", "DROP", "TRUNCATE", "ENABLE", "DISABLE":
		kind = KindDDL
	case "GRANT", "REVOKE", "DENY", "BACKUP", "RESTORE", "DBCC", "KILL", "SHUTDOWN", "RECONFIGURE", "BULK",
		"USE", "SETUSER", "REVERT", "CHECKPOINT":
		kind = KindAdmin
	}
	return worse(kind, tsqlScan(w[1:])) // the first word is judged above
}

// tsqlTransaction allows plain transaction control: COMMIT [TRAN|TRANSACTION|WORK],
// ROLLBACK [...] and SAVE TRAN name. Distributed transactions and DELAYED_DURABILITY are not plain.
func tsqlTransaction(w []string) Kind {
	if w[0] == "SAVE" {
		if len(w) > 1 && (w[1] == "TRAN" || w[1] == "TRANSACTION") {
			return KindRead
		}
		return KindUnknown
	}
	if len(w) > 1 && w[1] != "TRAN" && w[1] != "TRANSACTION" && w[1] != "WORK" {
		return KindUnknown
	}
	for _, x := range w[1:] {
		if x == "DELAYED_DURABILITY" {
			return KindUnknown
		}
	}
	return KindRead
}

// tsqlHarmlessSets are session options that change formatting, limits or what is shown, never what the session may do.
var tsqlHarmlessSets = map[string]bool{
	"NOCOUNT": true, "TEXTSIZE": true, "LANGUAGE": true, "DATEFORMAT": true, "DATEFIRST": true, "LOCK_TIMEOUT": true,
	"ROWCOUNT": true, "STATISTICS": true, "TRANSACTION": true,
}

// tsqlSet allows the harmless session options and assignment to variables (SET @x = ...).
// Anything else (IDENTITY_INSERT, IMPLICIT_TRANSACTIONS, XACT_ABORT, ...) is admin.
func tsqlSet(toks []token, w []string) Kind {
	if len(toks) > 1 && toks[1].kind == tokPunct && toks[1].text == "@" {
		return KindRead // the scan still reads the right-hand side for writes
	}
	if len(w) > 1 && tsqlHarmlessSets[w[1]] {
		return KindRead
	}
	return KindAdmin
}

// tsqlReadProcs are system procedures that only report.
var tsqlReadProcs = map[string]bool{
	"SP_HELP": true, "SP_HELPTEXT": true, "SP_HELPINDEX": true, "SP_COLUMNS": true, "SP_TABLES": true,
	"SP_DATABASES": true, "SP_STORED_PROCEDURES": true, "SP_FKEYS": true, "SP_PKEYS": true, "SP_SPACEUSED": true,
}

// tsqlExec: EXEC runs code the guard cannot see, so it is a write, except for the
// reporting system procedures. EXEC (string), sp_executesql and EXEC AS are admin.
func tsqlExec(toks []token, w []string) Kind {
	if len(toks) < 2 {
		return KindUnknown
	}
	next := toks[1]
	switch {
	case next.kind == tokPunct && next.text == "(":
		return KindAdmin // dynamic SQL
	case next.kind == tokWord && next.text == "AS":
		return KindAdmin // impersonation
	case next.kind == tokWord && tsqlReadProcs[next.text]:
		return KindRead
	case next.kind == tokWord && next.text == "SP_EXECUTESQL":
		return KindAdmin
	}
	return KindWrite
}

// tsqlScan reads every word of a statement for ones that change data, structure or
// the server, wherever they stand. A reading statement is one where this returns KindRead.
func tsqlScan(w []string) Kind {
	kind := KindRead
	for i, x := range w {
		if strings.HasPrefix(x, "XP_") || strings.HasPrefix(x, "SP_OA") { // extended procedures reach the operating system
			kind = worse(kind, KindAdmin)
		}
		switch x {
		case "INSERT", "UPDATE", "DELETE", "MERGE", "INTO", "EXEC", "EXECUTE", "UPDLOCK", "XLOCK":
			kind = worse(kind, KindWrite)
		case "NEXT":
			if i+1 < len(w) && w[i+1] == "VALUE" { // NEXT VALUE FOR advances a sequence
				kind = worse(kind, KindWrite)
			}
		case "CREATE", "ALTER", "DROP", "TRUNCATE":
			kind = worse(kind, KindDDL)
		case "SP_CONFIGURE", "CHECKPOINT", "IDENTITY_INSERT", "RECEIVE":
			kind = worse(kind, KindAdmin)
		case "USE": // USE database changes the session's database; OPTION (USE HINT (...)) is a query hint
			if i+1 >= len(w) || (w[i+1] != "HINT" && w[i+1] != "PLAN") {
				kind = worse(kind, KindAdmin)
			}
		case "ENABLE", "DISABLE": // ENABLE TRIGGER, DISABLE TRIGGER
			if i+1 < len(w) && w[i+1] == "TRIGGER" {
				kind = worse(kind, KindDDL)
			}
		case "ADD": // ADD SIGNATURE, ADD COUNTER SIGNATURE: change what a module may do
			if i+1 < len(w) && (w[i+1] == "SIGNATURE" || w[i+1] == "COUNTER") {
				kind = worse(kind, KindAdmin)
			}
		case "SEND": // Service Broker: SEND ON CONVERSATION
			if i+1 < len(w) && w[i+1] == "ON" {
				kind = worse(kind, KindAdmin)
			}
		case "GRANT", "REVOKE", "DENY", "BACKUP", "RESTORE", "DBCC", "KILL", "SHUTDOWN", "RECONFIGURE", "BULK",
			"OPENROWSET", "OPENQUERY", "OPENDATASOURCE", "SETUSER", "REVERT", "WRITETEXT", "UPDATETEXT":
			kind = worse(kind, KindAdmin)
		}
	}
	return kind
}
