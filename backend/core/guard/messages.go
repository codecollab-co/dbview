package guard

import (
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// statementStarts are the words a statement may start with in any supported dialect. A statement whose first
// word is not here is not SQL the Guard could judge (usually a mistyped keyword). The list only picks the
// wording of a refusal; it never decides whether a statement runs.
var statementStarts = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`SELECT WITH VALUES TABLE INSERT UPDATE DELETE MERGE REPLACE UPSERT COPY LOAD TRUNCATE
		CREATE ALTER DROP RENAME COMMENT GRANT REVOKE DENY ANALYZE VACUUM REINDEX CLUSTER REFRESH OPTIMIZE REPAIR CHECK CHECKSUM
		EXPLAIN DESCRIBE DESC SHOW USE SET RESET PRAGMA ATTACH DETACH BEGIN START COMMIT END ROLLBACK ABORT SAVEPOINT RELEASE
		LOCK UNLOCK CALL DO EXEC EXECUTE PREPARE DEALLOCATE DECLARE FETCH CLOSE MOVE LISTEN NOTIFY UNLISTEN DISCARD CHECKPOINT
		IMPORT HANDLER FLUSH KILL PURGE XA BACKUP RESTORE DBCC WAITFOR PRINT RAISERROR GO IF WHILE RETURN SECURITY SHUTDOWN
		INSTALL UNINSTALL CHANGE RESET STOP SIGNAL GET RESIGNAL TABLESAMPLE SAVE FLASHBACK PURGE AUDIT NOAUDIT ASSOCIATE
		DISASSOCIATE LOGOFF DELIMITER SOURCE`) {
		statementStarts[w] = true
	}
}

// notRecognised reports whether st looks like mistyped text rather than SQL: plain ASCII whose first word is
// not a statement keyword. Text with other characters keeps the stricter wording, because a look-alike
// character in a keyword is exactly how a write is hidden.
func notRecognised(st statement) (first string, ok bool) {
	if st.lexError != "" || len(st.tokens) == 0 || st.tokens[0].kind != tokWord {
		return "", false
	}
	for i := 0; i < len(st.sql); i++ {
		if st.sql[i] >= 0x80 {
			return "", false
		}
	}
	first = st.tokens[0].text // upper-case
	if statementStarts[first] {
		return "", false
	}
	// show the word as the user typed it
	if end := strings.IndexAny(st.sql, " \t\r\n;("); end > 0 {
		return st.sql[:end], true
	}
	return st.sql, true
}

// unrecognisedReason is the text for a statement notRecognised accepted, for the connection's mode.
func unrecognisedReason(first string, blocked bool) string {
	if len(first) > 40 {
		first = first[:40] + "…"
	}
	msg := "“" + first + "” is not recognised as the start of a SQL statement. Check the spelling of the first word."
	if blocked {
		msg += " A read-only connection does not send text it cannot recognise to the server, so the server's own syntax message is not shown; " +
			"fix the first word, or use a connection in ask or full mode to see it."
	}
	return msg
}

// refine rewrites the refusal of a mistyped statement so it says what is wrong. The verdict never changes; a
// read-only block of such text is reported as SYNTAX_ERROR instead of READONLY_BLOCKED, because the connection's
// mode is not the reason.
func refine(st statement, kind Kind, v Verdict, code errs.Code, reason string) (errs.Code, string) {
	if kind != KindUnknown || v == Allow || code == errs.PermissionDenied {
		return code, reason
	}
	first, ok := notRecognised(st)
	if !ok {
		return code, reason
	}
	if v == Block {
		return errs.SyntaxError, unrecognisedReason(first, true)
	}
	return code, unrecognisedReason(first, false) + " The connection asks before running statements it cannot recognise."
}
