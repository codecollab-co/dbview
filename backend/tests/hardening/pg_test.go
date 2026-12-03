package hardening_test

import (
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver/pg"
)

// F11 (PostgreSQL): functions with side effects that a read-only transaction does not stop.
func TestPostgresSideEffectFunctionsAreNotReads(t *testing.T) {
	cfg := config(t, "DBVIEW_TEST_PG")
	cfg.ReadOnly = true
	s := open(t, pg.Driver{}, cfg)
	agent := guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}

	// control: these three really run inside a read-only session, so only the guard stands in the way.
	for _, q := range []string{"SELECT pg_notify('dbv_hardening', 'x')", "SELECT pg_try_advisory_lock(424242)", "SELECT pg_advisory_unlock_all()"} {
		if _, err := fetch(s, q); err != nil {
			t.Logf("control: %s did not run in a read-only session: %v", q, err)
		}
	}
	// The ones below are not run, even as a control: pg_backup_start leaves the server in backup mode, and
	// pg_stat_reset throws away the statistics of the test server.
	for _, q := range []string{
		"SELECT pg_backup_start('x')", "SELECT pg_backup_stop()", "SELECT pg_start_backup('x')", "SELECT pg_stop_backup()",
		"SELECT pg_stat_reset()", "SELECT pg_stat_reset_shared('bgwriter')", "SELECT pg_stat_reset_single_table_counters(1)",
		"SELECT pg_stat_reset_slru('x')", "SELECT pg_notify('c', 'x')", "SELECT pg_advisory_lock(1)", "SELECT pg_advisory_xact_lock(1, 2)",
		"SELECT pg_try_advisory_lock(1)", "SELECT pg_advisory_unlock_all()", "SELECT pg_catalog.pg_advisory_lock(1)", `SELECT pg_catalog."pg_advisory_lock"(1)`,
		"SELECT lowrite(0, 'x'::bytea)", "SELECT loread(0, 1)", "SELECT brin_summarize_new_values('x'::regclass)",
		"SELECT gin_clean_pending_list('x'::regclass)", "WITH x AS (SELECT pg_notify('c', 'x')) SELECT * FROM x",
		"SELECT * FROM pg_notify('c', 'x')", "SELECT PG_ADVISORY_LOCK(1)",
	} {
		for _, c := range []guard.Caller{agent, {Type: guard.CallerUI}} {
			if blocked, err := guarded(t, s, domain.DialectPostgres, c, domain.ModeReadOnly, q); !blocked || err != nil {
				t.Errorf("%s as %s: blocked=%v err=%v", q, c.Type, blocked, err)
			}
		}
	}
	// plain reads that look similar stay reads
	for _, q := range []string{"SELECT pg_stat_get_numscans(1)", "SELECT count(*) FROM pg_stat_activity", "SELECT pg_is_in_recovery()", "SELECT 'pg_notify(x)'"} {
		if blocked, err := guarded(t, s, domain.DialectPostgres, agent, domain.ModeReadOnly, q); blocked || err != nil {
			t.Errorf("%s: blocked=%v err=%v", q, blocked, err)
		}
	}
}

// F3 through the driver: a session opened read-only refuses a write that the guard cannot see (a user function).
func TestPostgresReadOnlySessionStopsAFunctionThatWrites(t *testing.T) {
	cfg := config(t, "DBVIEW_TEST_PG")
	rw := open(t, pg.Driver{}, cfg)
	suffix := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	table, fn := "hd_t_"+suffix, "hd_f_"+suffix
	exec(t, rw, "CREATE TABLE "+table+" (n int)")
	t.Cleanup(func() {
		exec(t, rw, "DROP FUNCTION IF EXISTS "+fn+"()")
		exec(t, rw, "DROP TABLE IF EXISTS "+table)
	})
	exec(t, rw, "CREATE FUNCTION "+fn+"() RETURNS int LANGUAGE sql AS 'INSERT INTO "+table+" VALUES (1) RETURNING n'")

	ro := cfg
	ro.ReadOnly = true
	s := open(t, pg.Driver{}, ro)
	agent := guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}
	blocked, err := guarded(t, s, domain.DialectPostgres, agent, domain.ModeAsk, "SELECT "+fn+"()")
	if blocked || err == nil || !strings.Contains(strings.ToLower(err.Error()), "read-only") {
		t.Fatalf("the guard cannot see inside the function, the read-only session must stop it: blocked=%v err=%v", blocked, err)
	}
	if n := count(t, rw, table); n != 0 {
		t.Fatalf("%d rows were written", n)
	}
}
