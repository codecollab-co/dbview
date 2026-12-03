#!/usr/bin/env bash
# Seeds the DBView demo databases into the test containers. Idempotent: a database that already holds the
# current demo version is skipped; --force rebuilds everything (make demo-reset).
#   seed.sh [--force] [pg mysql mariadb sqlite mssql oracle]    (no names: every target whose container runs)
# PostgreSQL, MySQL and MariaDB are required; SQL Server and Oracle are seeded only when their containers run.
set -euo pipefail
cd "$(dirname "$0")"
HERE=$(pwd)
ROOT=$(cd ../.. && pwd)
DEMO_DIR=${DEMO_DIR:-$ROOT/.dbview-demo}
VERSION=1   # bump when a seed file changes; seed.sh then rebuilds that database
FORCE=0
[ "${1:-}" = "--force" ] && { FORCE=1; shift; }
TARGETS=${*:-pg mysql mariadb sqlite mssql oracle}
LOGDIR=$(mktemp -d)
trap 'rm -rf "$LOGDIR"' EXIT

PG=dbview-test-pg; MYSQL=dbview-test-mysql; MARIADB=dbview-test-mariadb; MSSQL=dbview-test-mssql; ORACLE=dbview-test-oracle
ROOTPASS='p@ss w/rd:1'; MSSQLPASS='DbView_Test1!'; ORAPASS='DbView_Test1'

running() { docker ps --format '{{.Names}}' | grep -qx "$1"; }
quiet_pw() { grep -v 'Using a password on the command line' || true; }

# --- PostgreSQL ---------------------------------------------------------------------------------
psqlx() { docker exec -i "$PG" psql -v ON_ERROR_STOP=1 -q -X "$@"; }
pg_current() { [ "$(psqlx -U demo -d "$1" -tAc "select v from public._demo_meta where k='version'" 2>/dev/null || true)" = "$VERSION" ]; }
seed_pg() {
  if [ $FORCE = 0 ] && pg_current demo && pg_current demo_bad; then echo "postgres: demo and demo_bad are current (skipped)"; return; fi
  psqlx -U postgres -d postgres <<'SQL' 2>&1 | grep -v '^NOTICE' || true
DO $$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'demo') THEN CREATE ROLE demo LOGIN PASSWORD 'demo'; END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'demo_ro') THEN CREATE ROLE demo_ro LOGIN PASSWORD 'demo_ro'; END IF;
END $$;
DROP DATABASE IF EXISTS demo WITH (FORCE);
DROP DATABASE IF EXISTS demo_bad WITH (FORCE);
CREATE DATABASE demo OWNER demo;
CREATE DATABASE demo_bad OWNER demo;
SQL
  psqlx -U demo -d demo < "$HERE/postgres.sql"
  psqlx -U demo -d demo_bad < "$HERE/postgres-bad.sql"
  echo "postgres: demo and demo_bad ready on 55433 (user demo / demo, read-only user demo_ro / demo_ro)"
}

# --- MySQL and MariaDB (the files drop and create their own databases) ------------------------------
mysqlx() { docker exec -i "$MYSQL" mysql -uroot -p"$ROOTPASS" --default-character-set=utf8mb4 "$@" 2>&1 | quiet_pw; }
mariadbx() { docker exec -i "$MARIADB" mariadb -uroot -p"$ROOTPASS" --default-character-set=utf8mb4 "$@" 2>&1 | quiet_pw; }
seed_mysql() {
  if [ $FORCE = 0 ] && [ "$(mysqlx -N -e "select v from demo._demo_meta where k='version'" 2>/dev/null; true)" = "$VERSION" ] \
     && [ "$(mysqlx -N -e "select v from demo_bad._demo_meta where k='version'" 2>/dev/null; true)" = "$VERSION" ]; then echo "mysql: demo and demo_bad are current (skipped)"; return; fi
  out=$(mysqlx < "$HERE/mysql.sql" && mysqlx < "$HERE/mysql-bad.sql") ; check_sql_errors mysql "$out"
  echo "mysql: demo and demo_bad ready on 55434 (user demo / demo, read-only user demo_ro / demo_ro)"
}
seed_mariadb() {
  if [ $FORCE = 0 ] && [ "$(mariadbx -N -e "select v from demo._demo_meta where k='version'" 2>/dev/null; true)" = "$VERSION" ] \
     && [ "$(mariadbx -N -e "select v from demo_bad._demo_meta where k='version'" 2>/dev/null; true)" = "$VERSION" ]; then echo "mariadb: demo and demo_bad are current (skipped)"; return; fi
  out=$(mariadbx < "$HERE/mariadb.sql" && mariadbx < "$HERE/mariadb-bad.sql") ; check_sql_errors mariadb "$out"
  echo "mariadb: demo and demo_bad ready on 55435 (user demo / demo, read-only user demo_ro / demo_ro)"
}
check_sql_errors() { if printf '%s' "$2" | grep -q '^ERROR'; then printf '%s\n' "$2" | grep '^ERROR' >&2; echo "$1: seed failed" >&2; return 1; fi; }

# --- SQLite (files under .dbview-demo, git-ignored) --------------------------------------------------
seed_sqlite() {
  command -v sqlite3 >/dev/null || { echo "sqlite: the sqlite3 command is missing, skipped" >&2; return 1; }
  mkdir -p "$DEMO_DIR"
  cd "$DEMO_DIR"
  cur() { [ -f "$1" ] && [ "$(sqlite3 "$1" "select v from _demo_meta where k='version'" 2>/dev/null || true)" = "$VERSION" ]; }
  if [ $FORCE = 0 ] && cur shop.db && cur bad.db && [ -f reference-readonly.db ]; then echo "sqlite: shop.db and bad.db are current (skipped)"; return; fi
  chmod u+w reference-readonly.db 2>/dev/null || true
  rm -f shop.db shop.db-wal shop.db-shm bad.db bad.db-wal bad.db-shm reference-readonly.db
  sqlite3 -bail shop.db < "$HERE/sqlite.sql" > /dev/null
  sqlite3 -bail bad.db < "$HERE/sqlite-bad.sql" > /dev/null
  chmod a-w reference-readonly.db
  echo "sqlite: $DEMO_DIR/shop.db, bad.db and reference-readonly.db (no write permission) ready"
}

# --- SQL Server and Oracle (only when their containers run; slow to seed) -----------------------------
sqlcmdx() { docker exec -i "$MSSQL" /opt/mssql-tools18/bin/sqlcmd -C -S localhost -U sa -P "$MSSQLPASS" -f 65001 -b "$@"; }
seed_mssql() {
  if ! running "$MSSQL"; then echo "mssql: container $MSSQL is not running (make mssql-up), skipped"; return; fi
  if [ $FORCE = 0 ] && [ "$(sqlcmdx -h -1 -W -Q "SET NOCOUNT ON; SELECT v FROM demo.dbo._demo_meta WHERE k='version'" 2>/dev/null | head -1 | tr -d '\r')" = "$VERSION" ] \
     && [ "$(sqlcmdx -h -1 -W -Q "SET NOCOUNT ON; SELECT v FROM demo_bad.dbo._demo_meta WHERE k='version'" 2>/dev/null | head -1 | tr -d '\r')" = "$VERSION" ]; then echo "mssql: demo and demo_bad are current (skipped)"; return; fi
  sqlcmdx < "$HERE/mssql.sql" > /dev/null
  sqlcmdx < "$HERE/mssql-bad.sql" > /dev/null
  echo "mssql: demo and demo_bad ready on 55436 (user demo / Demo_Pass1!, read-only user demo_ro / Demo_Ro_Pass1!)"
}
sqlplusx() { docker exec -i -e NLS_LANG=AMERICAN_AMERICA.AL32UTF8 "$ORACLE" sqlplus -s "$@"; }
seed_oracle() {
  if ! running "$ORACLE"; then echo "oracle: container $ORACLE is not running (make oracle-up), skipped"; return; fi
  cur() { [ "$(printf 'set heading off feedback off\nselect v from %s.demo_meta where k=%s;\n' "$1" "'version'" | sqlplusx system/"$ORAPASS"@//localhost/FREEPDB1 2>/dev/null | tr -d ' \r\n')" = "$VERSION" ]; }
  if [ $FORCE = 0 ] && cur demo && cur demo_bad; then echo "oracle: DEMO and DEMO_BAD are current (skipped)"; return; fi
  out=$(sqlplusx system/"$ORAPASS"@//localhost/FREEPDB1 < "$HERE/oracle.sql" 2>&1; sqlplusx system/"$ORAPASS"@//localhost/FREEPDB1 < "$HERE/oracle-bad.sql" 2>&1)
  # the deliberate compile error of demo_bad.p_does_not_compile prints ORA-00942 too, so only real statement errors count
  if printf '%s' "$out" | grep -q -E '^(ERROR at line|SP2-)'; then printf '%s\n' "$out" | grep -B3 -A3 -E '^(ERROR at line|SP2-)' >&2; echo "oracle: seed failed" >&2; return 1; fi
  echo "oracle: DEMO and DEMO_BAD ready on 55437 (user demo / demo, read-only user demo_ro / demo_ro)"
}

# --- run the targets in parallel (they use different servers), report in order ---------------------------
for t in $TARGETS; do
  case $t in
    pg) running "$PG" || { echo "$PG is not running: start it with make pg-up or make demo-up" >&2; exit 1; } ;;
    mysql) running "$MYSQL" || { echo "$MYSQL is not running: start it with make mysql-up or make demo-up" >&2; exit 1; } ;;
    mariadb) running "$MARIADB" || { echo "$MARIADB is not running: start it with make mariadb-up or make demo-up" >&2; exit 1; } ;;
    sqlite|mssql|oracle) ;;
    *) echo "unknown target $t" >&2; exit 2 ;;
  esac
done
pids=""
for t in $TARGETS; do "seed_$t" > "$LOGDIR/$t.log" 2>&1 & pids="$pids $t:$!"; done
fail=0
for p in $pids; do
  t=${p%%:*}; pid=${p##*:}
  if wait "$pid"; then cat "$LOGDIR/$t.log"; else cat "$LOGDIR/$t.log" >&2; echo "$t: FAILED" >&2; fail=1; fi
done
exit $fail
