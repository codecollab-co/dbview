package guard_test

import (
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
)

// PostgreSQL 18 functions that change catalogue state or the server and are not stopped by a
// read-only transaction (found by scanning pg_proc for volatile pg_* functions).
var pgStateFunctionCases = []bypass{
	{"restore relation stats", "SELECT pg_restore_relation_stats('schemaname','public','relname','t','relpages',77::int,'reltuples',99::real)", blocked, "changed pg_class in a read-only session"},
	{"restore attribute stats", "SELECT pg_restore_attribute_stats('schemaname','public','relname','t','attname','a','inherited',false)", blocked, ""},
	{"clear relation stats", "SELECT pg_clear_relation_stats('public','t')", blocked, ""},
	{"clear attribute stats", "SELECT pg_clear_attribute_stats('public','t','a',false)", blocked, ""},
	{"qualified restore", "SELECT pg_catalog.pg_restore_relation_stats('schemaname','public','relname','t')", blocked, ""},
	{"quoted clear", `SELECT "pg_clear_relation_stats"('public','t')`, blocked, ""},
	{"log standby snapshot", "SELECT pg_log_standby_snapshot()", blocked, "writes WAL"},
	{"nextoid", "SELECT pg_nextoid('pg_class','oid','pg_class_oid_index')", blocked, ""},
	{"sync replication slots", "SELECT pg_sync_replication_slots()", blocked, ""},
	{"stop making pinned objects", "SELECT pg_stop_making_pinned_objects()", blocked, ""},
	{"extension config dump", "SELECT pg_extension_config_dump('t','')", blocked, ""},
	{"stat statements reset", "SELECT pg_stat_statements_reset()", blocked, ""},
	{"prewarm", "SELECT pg_prewarm('t')", blocked, ""},
	{"binary upgrade", "SELECT binary_upgrade_set_next_pg_type_oid(1)", blocked, ""},
	{"terminate", "SELECT pg_terminate_backend(1)", blocked, ""},
	{"cancel", "SELECT pg_cancel_backend(1)", blocked, ""},
	{"reload", "SELECT pg_reload_conf()", blocked, ""},
	{"rotate", "SELECT pg_rotate_logfile()", blocked, ""},
	{"switch wal", "SELECT pg_switch_wal()", blocked, ""},
	{"promote", "SELECT pg_promote()", blocked, ""},
	{"replication slot", "SELECT pg_create_physical_replication_slot('s')", blocked, ""},
	{"replication origin", "SELECT pg_replication_origin_create('o')", blocked, ""},
	{"drop slot", "SELECT pg_drop_replication_slot('s')", blocked, ""},
	{"restore point", "SELECT pg_create_restore_point('r')", blocked, ""},
	{"wal replay pause", "SELECT pg_wal_replay_pause()", blocked, ""},
	{"wal replay resume", "SELECT pg_wal_replay_resume()", blocked, ""},
	{"logical emit", "SELECT pg_logical_emit_message(true, 'p', 'm')", blocked, ""},
	{"import collations", "SELECT pg_import_system_collations('public')", blocked, ""},
	{"in a CTE", "WITH x AS (SELECT pg_clear_relation_stats('public','t')) SELECT * FROM x", blocked, ""},
	{"in FROM", "SELECT * FROM pg_restore_relation_stats('schemaname','public','relname','t')", blocked, ""},
	{"explain analyze", "EXPLAIN ANALYZE SELECT pg_clear_relation_stats('public','t')", blocked, ""},
	{"stat getters stay reads", "SELECT pg_stat_get_numscans(1), pg_relation_size('t'), pg_is_in_recovery(), pg_get_viewdef('v'::regclass), pg_current_wal_lsn()", reads, ""},
	{"the name in a string", "SELECT 'pg_clear_relation_stats(x)'", reads, ""},
	{"column with a similar name", "SELECT pg_clear_note FROM t", reads, ""},
}

func TestBypassStateFunctionsPostgres(t *testing.T) {
	runBypass(t, domain.DialectPostgres, pgStateFunctionCases)
}
