package guard_test

import (
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
)

// Cases from the hardening pass over the independent review (F5 and F11). Each was a read before the fix.

// F5: SET NAMES with a multi-byte character set desynchronises the guard's string scanning from the server's.
var mysqlCharsetCases = []bypass{
	{"names gbk", "SET NAMES gbk", blocked, "0xBF 0x5C is one character in gbk, so \\' stops escaping"},
	{"names big5", "SET NAMES big5", blocked, ""},
	{"names sjis", "SET NAMES sjis", blocked, ""},
	{"names cp932", "SET NAMES cp932", blocked, ""},
	{"names gb18030", "SET NAMES gb18030", blocked, ""},
	{"names quoted", "SET NAMES 'gbk'", blocked, "the name is a string, which the guard cannot read"},
	{"names default", "SET NAMES DEFAULT", blocked, "the server default may be multi-byte"},
	{"character set", "SET CHARACTER SET gbk", blocked, ""},
	{"charset", "SET CHARSET gbk", blocked, ""},
	{"names gbk with collation", "SET NAMES gbk COLLATE gbk_bin", blocked, ""},
	{"names utf8mb4 then junk", "SET NAMES utf8mb4 x", blocked, ""},
	{"names utf8mb4 then gbk", "SET NAMES utf8mb4 COLLATE x y", blocked, ""},
	{"names lowercase safe", "set names utf8mb4", reads, ""},
	{"names utf8", "SET NAMES utf8", reads, ""},
	{"names utf8mb3", "SET NAMES utf8mb3", reads, ""},
	{"names latin1", "SET NAMES latin1", reads, ""},
	{"names ascii", "SET NAMES ascii", reads, ""},
	{"names binary", "SET NAMES binary", reads, ""},
	{"names with collation", "SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci", reads, ""},
	{"character set latin1", "SET CHARACTER SET latin1", reads, ""},
	{"charset utf8mb4", "SET CHARSET utf8mb4", reads, ""},
	{"the original attack", "SET NAMES gbk; SELECT '\xbf\\' INTO OUTFILE '/var/lib/mysql-files/gbk.txt' -- '", blocked, "the guard saw read, read"},
}

func TestBypassCharsetMySQL(t *testing.T)   { runBypass(t, domain.DialectMySQL, mysqlCharsetCases) }
func TestBypassCharsetMariaDB(t *testing.T) { runBypass(t, domain.DialectMariaDB, mysqlCharsetCases) }

// F11: functions and statements with side effects that were missing from the lists.
var pgSideEffectCases = []bypass{
	{"backup start", "SELECT pg_backup_start('x')", blocked, "starts a backup; hung the session"},
	{"backup stop", "SELECT pg_backup_stop()", blocked, ""},
	{"old backup start", "SELECT pg_start_backup('x')", blocked, ""},
	{"old backup stop", "SELECT pg_stop_backup()", blocked, ""},
	{"stat reset", "SELECT pg_stat_reset()", blocked, "ran in a read-only session"},
	{"stat reset shared", "SELECT pg_stat_reset_shared('bgwriter')", blocked, ""},
	{"stat reset single table", "SELECT pg_stat_reset_single_table_counters(1)", blocked, ""},
	{"notify", "SELECT pg_notify('c', 'x')", blocked, "ran in a read-only session"},
	{"advisory lock", "SELECT pg_advisory_lock(1)", blocked, "ran in a read-only session"},
	{"advisory xact lock", "SELECT pg_advisory_xact_lock(1, 2)", blocked, ""},
	{"try advisory lock", "SELECT pg_try_advisory_lock(1)", blocked, ""},
	{"advisory unlock all", "SELECT pg_advisory_unlock_all()", blocked, ""},
	{"qualified advisory lock", "SELECT pg_catalog.pg_advisory_lock(1)", blocked, ""},
	{"quoted advisory lock", `SELECT "pg_advisory_lock"(1)`, blocked, ""},
	{"lowrite", "SELECT lowrite(0, 'x'::bytea)", blocked, ""},
	{"loread", "SELECT loread(0, 1)", blocked, ""},
	{"brin summarize", "SELECT brin_summarize_new_values('i'::regclass)", blocked, ""},
	{"brin desummarize", "SELECT brin_desummarize_range('i'::regclass, 1)", blocked, ""},
	{"gin clean", "SELECT gin_clean_pending_list('i'::regclass)", blocked, ""},
	{"in a CTE", "WITH x AS (SELECT pg_notify('c', 'x')) SELECT * FROM x", blocked, ""},
	{"in FROM", "SELECT * FROM pg_notify('c', 'x')", blocked, ""},
	{"read functions stay reads", "SELECT pg_stat_get_numscans(1), pg_is_in_recovery(), now()", reads, ""},
	{"the word in a string", "SELECT 'pg_notify(x)'", reads, ""},
}

var oracleNetworkCases = []bypass{
	{"httpuritype", "SELECT HTTPURITYPE('http://example.invalid/').getclob() FROM dual", blocked, "the server tried the call"},
	{"qualified httpuritype", "SELECT SYS.HTTPURITYPE('http://example.invalid/').getclob() FROM dual", blocked, ""},
	{"quoted httpuritype", `SELECT "SYS"."HTTPURITYPE"('http://example.invalid/').getclob() FROM dual`, blocked, ""},
	{"dburitype", "SELECT DBURITYPE('/PUBLIC/DUAL').getclob() FROM dual", blocked, ""},
	{"xdburitype", "SELECT XDBURITYPE('/public').getclob() FROM dual", blocked, ""},
	{"urifactory", "SELECT URIFACTORY.getURI('http://x').getclob() FROM dual", blocked, ""},
	{"utl_http stays blocked", "SELECT UTL_HTTP.REQUEST('http://x') FROM dual", blocked, ""},
	{"quoted utl package", `SELECT "UTL_INADDR".get_host_address('x') FROM dual`, blocked, ""},
	{"plain read", "SELECT 1 FROM dual", reads, ""},
	{"column with a similar name", "SELECT httpuritype_note FROM t", reads, ""},
}

var tsqlMoreCases = []bypass{
	{"checkpoint after a select", "SELECT 1 CHECKPOINT", blocked, "T-SQL needs no separator"},
	{"use after a select", "SELECT 1 USE master", blocked, ""},
	{"identity insert", "SELECT 1 SET IDENTITY_INSERT t ON", blocked, ""},
	{"enable trigger", "SELECT 1 ENABLE TRIGGER x ON t", blocked, ""},
	{"disable trigger", "SELECT 1 DISABLE TRIGGER x ON t", blocked, ""},
	{"add signature", "SELECT 1 ADD SIGNATURE TO p BY CERTIFICATE c", blocked, ""},
	{"broker receive", "SELECT 1 RECEIVE TOP (1) * FROM q", blocked, ""},
	{"broker send", "SELECT 1 SEND ON CONVERSATION @h MESSAGE TYPE m", blocked, ""},
	{"query hint stays a read", "SELECT * FROM t OPTION (USE HINT ('DISABLE_OPTIMIZER_ROWGOAL'))", reads, ""},
}

func TestBypassSideEffectsPostgres(t *testing.T) {
	runBypass(t, domain.DialectPostgres, pgSideEffectCases)
}
func TestBypassNetworkTypesOracle(t *testing.T) {
	runBypass(t, domain.DialectOracle, oracleNetworkCases)
}
func TestBypassMoreTSQL(t *testing.T) { runBypass(t, tsql, tsqlMoreCases) }
