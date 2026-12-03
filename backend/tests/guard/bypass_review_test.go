package guard_test

import (
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
)

// Bypasses found by the independent review on real servers (2026-12-02). Each was classified as a read and ran a write.
// Only statements the server really runs are listed per dialect: PostgreSQL, MySQL and Oracle need ";" between
// statements, SQL Server does not.

// SQL Server reads a keyword written right after a number as its own word, and statements need no separator.
var tsqlNumberCases = []bypass{
	{"number then delete", "SELECT 1DELETE FROM t", blocked, "SQL Server deleted all rows on a read-only connection"},
	{"number then delete after space", "SELECT 1 DELETE FROM t", blocked, ""},
	{"number then insert", "SELECT 1INSERT INTO t VALUES (1)", blocked, ""},
	{"exponent then update", "SELECT 1e5UPDATE t SET a = 1", blocked, ""},
	{"number then truncate", "SELECT 7TRUNCATE TABLE t", blocked, ""},
	{"plain numbers stay reads", "SELECT 1, 2.5, 1e5, 0x1F, .5 FROM t", reads, "numbers must still lex as numbers"},
	{"exponent without digits", "SELECT 1e FROM t", reads, "1 then the word E: an alias"},
}

// MySQL and MariaDB: "1." followed by INTO is the number 1. and the keyword INTO.
var mysqlNumberCases = []bypass{
	{"decimal then into outfile", "SELECT 1.INTO OUTFILE '/tmp/x'", blocked, "MySQL wrote a file on a read-only connection"},
	{"fraction then into outfile", "SELECT 1.5INTO OUTFILE '/tmp/x'", blocked, ""},
	{"exponent then into dumpfile", "SELECT 1e5INTO DUMPFILE '/tmp/x'", blocked, ""},
	{"plain numbers stay reads", "SELECT 1, 2.5, 1e5, 0x1F, .5 FROM t", reads, "numbers must still lex as numbers"},
}

// PostgreSQL and SQL Server end a "--" comment at a bare carriage return.
var carriageReturnCases = []bypass{
	{"comment ended by CR then delete", "WITH x AS (SELECT 1) --\rDELETE FROM t\n WHERE true", blocked, "deleted rows through PostgreSQL and SQL Server"},
	{"comment ended by CRLF then delete", "WITH x AS (SELECT 1) --\r\nDELETE FROM t WHERE true", blocked, ""},
	{"comment text with CR stays a read", "SELECT 1 -- note\rFROM t", reads, "the text after the CR is code and is a plain read"},
}

// Statements run together with no separator: only SQL Server accepts these.
var tsqlCarriageReturnCases = []bypass{
	{"comment ended by CR then drop", "SELECT 1 --\rDROP TABLE t", blocked, ""},
	{"comment ended by CRLF then delete", "SELECT 1 --\r\nDELETE FROM t", blocked, ""},
}

func TestBypassNumberKeywordTSQL(t *testing.T)  { runBypass(t, tsql, tsqlNumberCases) }
func TestBypassNumberKeywordMySQL(t *testing.T) { runBypass(t, domain.DialectMySQL, mysqlNumberCases) }
func TestBypassNumberKeywordMariaDB(t *testing.T) {
	runBypass(t, domain.DialectMariaDB, mysqlNumberCases)
}

func TestBypassCarriageReturnPostgres(t *testing.T) {
	runBypass(t, domain.DialectPostgres, carriageReturnCases)
}
func TestBypassCarriageReturnTSQL(t *testing.T) {
	runBypass(t, tsql, append(carriageReturnCases[:2:2], append(tsqlCarriageReturnCases, carriageReturnCases[2])...))
}
