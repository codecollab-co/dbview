#!/usr/bin/env bash
# Runs the whole dbview command tree against SQLite (always) and PostgreSQL (when DBVIEW_TEST_PG is set).
#
#   scripts/cli-smoke.sh                      build backend/bin/dbview, use SQLite only
#   DBVIEW_TEST_PG='postgres://user:pw@127.0.0.1:55433/appdb' scripts/cli-smoke.sh
#   DBVIEW_BIN=/path/to/dbview scripts/cli-smoke.sh
#   SMOKE_AGENT=1 scripts/cli-smoke.sh        also run runtime, manual transactions (txn), mcp enable and the MCP token (writes keychain entries on macOS)
#
# Everything happens in a throwaway data folder (DBVIEW_HOME, which also holds the drivers folder), and the shell's HOME is only
# swapped for the commands that write into it (completions, skill). The PostgreSQL password goes in on standard
# input, is stored for one connection, and is removed again when the script ends.
#
# Each step has an expected exit code and must print exactly one JSON envelope. The commands tree is read from
# `dbview commands --json`; a command no step ran gets a --help and an unknown-flag check and is listed as
# "not exercised", so a new command is never silently skipped. Exit status: 0 all good, 1 any step failed.
set -u

root=$(cd "$(dirname "$0")/.." && pwd)
BIN=${DBVIEW_BIN:-}
if [ -z "$BIN" ]; then
  (cd "$root/backend" && go build -o bin/dbview ./cmd/dbview) || { echo "build failed" >&2; exit 1; }
  BIN=$root/backend/bin/dbview
fi
command -v python3 >/dev/null || { echo "python3 is needed to check the JSON" >&2; exit 1; }

# Socket paths are limited to about 100 characters, so keep the folder short.
WORK=$(mktemp -d "${SMOKE_TMP:-/tmp}/dbvsmoke.XXXXXX")
export DBVIEW_HOME=$WORK/home
unset DBVIEW_DRIVERS_DIR # the drivers folder is <DBVIEW_HOME>/drivers; the old ~/.dbview/drivers is only read
mkdir -p "$DBVIEW_HOME" "$WORK/uhome" "$WORK/bin"
unset DBVIEW_APP
# Run a private copy, so that "dbview-app next to dbview" is a thing this script controls.
cp "$BIN" "$WORK/bin/dbview" && BIN=$WORK/bin/dbview

FAILS=0
STEPS=0
COVERED="|"
OUT=""
PATHS=$("$BIN" commands --json | python3 -c 'import json,sys; print("\n".join(c["path"] for c in json.load(sys.stdin)["data"]["commands"]))') \
  || { echo "dbview commands failed" >&2; exit 1; }
SORTED_PATHS=$(printf '%s\n' "$PATHS" | awk '{print length, $0}' | sort -rn | cut -d' ' -f2-)

cover() { # mark the longest known command path that starts the arguments
  local p
  while IFS= read -r p; do
    case " $* " in " $p "*) COVERED="$COVERED$p|"; return ;; esac
  done <<<"$SORTED_PATHS"
}

fail() { FAILS=$((FAILS + 1)); printf 'FAIL  %s\n' "$1" >&2; [ -n "${2:-}" ] && printf '      %s\n' "$2" >&2; }

# envelope_state prints "ok", "error:<CODE>" or "bad" for the JSON on stdin.
envelope_state() {
  python3 -c '
import json, sys
s = sys.stdin.read()
try:
    o, i = json.JSONDecoder().raw_decode(s)
    assert s[i:].strip() == "" and isinstance(o["ok"], bool)
except Exception:
    print("bad"); sys.exit()
print("ok" if o["ok"] else "error:" + o["error"]["code"])
'
}

# t <expected exit> <label> <dbview arguments...>: run with --json, check the exit code and the envelope.
t() {
  local want=$1 label=$2 code state
  shift 2
  STEPS=$((STEPS + 1))
  cover "$@"
  OUT=$("$BIN" "$@" --json 2>"$WORK/stderr")
  code=$?
  state=$(printf '%s' "$OUT" | envelope_state)
  if [ "$state" = bad ]; then fail "$label" "exit $code, stdout is not one JSON envelope: $(printf '%s' "$OUT" | head -c 200)"; return 1; fi
  if [ "$code" != "$want" ]; then fail "$label" "exit $code, want $want ($state): $(printf '%s' "$OUT" | head -c 300)"; return 1; fi
  if [ "$want" = 0 ] && [ "$state" != ok ]; then fail "$label" "exit 0 but $state"; return 1; fi
  if [ "$want" != 0 ] && [ "$state" = ok ]; then fail "$label" "exit $code but ok:true"; return 1; fi
  return 0
}

# tx is t, then the output must contain a text (a fixed string).
tx() { local want=$1 label=$2 needle=$3; shift 3; t "$want" "$label" "$@" || return 1; case $OUT in *"$needle"*) ;; *) fail "$label" "output lacks '$needle': $(printf '%s' "$OUT" | head -c 300)" ;; esac; }

# field prints one top-level field of data in the last output ($OUT).
field() { printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"][sys.argv[1]])' "$1"; }

# round_trip <connection> <table> <copy> [--schema S]: export a table, import it into a new table, compare the counts, read the tasks.
round_trip() {
  local c=$1 table=$2 copy=$3 label=$4 file=$WORK/$3.csv n1 n2 id
  shift 4
  tx 0 "$label: export" '"state":"succeeded"' transfer export "$c" --table "$table" --out "$file" --overwrite "$@" || return
  id=$(field id)
  t 0 "$label: tasks get" tasks get "$id"
  tx 0 "$label: tasks log" '"' tasks log "$id"
  tx 0 "$label: tasks list" "$id" tasks list --connection "$c" --kind export
  t 0 "$label: import preview" transfer preview "$file" --connection "$c" --table "$table" "$@"
  t 4 "$label: import needs approval" transfer import "$c" "$file" --table "$copy" --create "$@"
  t 0 "$label: import dry run" transfer import "$c" "$file" --table "$copy" --create --dry-run "$@"
  tx 0 "$label: import" '"state":"succeeded"' transfer import "$c" "$file" --table "$copy" --create --allow-write --yes "$@" || return
  t 0 "$label: count source" sql count "$c" --sql "SELECT * FROM ${PFX:-}$table" && n1=$(field count)
  t 0 "$label: count copy" sql count "$c" --sql "SELECT * FROM ${PFX:-}$copy" && n2=$(field count)
  [ "$n1" = "$n2" ] && [ -n "$n1" ] || fail "$label: the copy has $n2 rows, the source $n1"
}

# tt runs a command that prints text, not an envelope (completions, logs).
tt() {
  local want=$1 label=$2 code
  shift 2
  STEPS=$((STEPS + 1))
  cover "$@"
  OUT=$("$BIN" "$@" 2>"$WORK/stderr")
  code=$?
  [ "$code" = "$want" ] || fail "$label" "exit $code, want $want: $(head -c 300 "$WORK/stderr")"
}

# json_field prints a path of the last output ($OUT), for example: json_field data approvalId
json_field() { printf '%s' "$OUT" | python3 -c 'import json,sys; v=json.load(sys.stdin)
for k in sys.argv[1:]: v=v[k]
print(v)' "$@"; }

# w4_suite <connection (ask mode)> <label> <qualifier, e.g. "myschema." or ""> [--schema S]: runs ddl, data apply, diff, groups,
# approvals, charts (and txn when the runtime is up) on a scratch table w4_t, then drops it. $2 labels each step.
# For diff it needs ${SUITE_DIFF[@]}: the arguments after "diff compare" (two sources that differ in w4_t by one column).
w4_suite() {
  local c=$1 L=$2 Q=$3 spec1 spec2 chg1 chg2 id
  shift 3
  local SCH=("$@")
  set +u # bash 3.2 (macOS) calls an empty "${SCH[@]}" unbound
  spec1=$WORK/w4_spec1.json spec2=$WORK/w4_spec2.json chg1=$WORK/w4_chg1.json chg2=$WORK/w4_chg2.json
  printf '{"action":"create_table","table":{"name":"w4_t","columns":[{"name":"id","type":"integer","notNull":true},{"name":"label","type":"text"}],"primaryKey":{"columns":["id"]}}}' >"$spec1"
  printf '{"action":"alter_table","table":{"name":"w4_t","columns":[{"name":"id","type":"integer","notNull":true},{"name":"label","type":"text"},{"name":"note","type":"text"}],"primaryKey":{"columns":["id"]}}}' >"$spec2"
  printf '{"table":"w4_t","changes":[{"op":"insert","set":{"id":1,"label":"a"}},{"op":"insert","set":{"id":2,"label":"b"}}]}' >"$chg1"
  printf '{"table":"w4_t","changes":[{"op":"update","key":{"id":1},"old":{"label":"a"},"set":{"label":"A"}}]}' >"$chg2"
  [ "${#SCH[@]}" -gt 0 ] && for f in "$chg1" "$chg2"; do python3 - "$f" "${SCH[1]}" <<'PY'
import json, sys
d = json.load(open(sys.argv[1])); d["schema"] = sys.argv[2]; json.dump(d, open(sys.argv[1], "w"))
PY
  done

  # ddl: create, alter, view, objects, definition
  tx 0 "$L: ddl types" integer ddl types $c
  tx 0 "$L: ddl plan create" w4_t ddl plan $c --file "$spec1" "${SCH[@]}"
  t 4 "$L: ddl apply needs --yes" ddl apply $c --file "$spec1" "${SCH[@]}"
  t 0 "$L: ddl apply create" ddl apply $c --file "$spec1" --yes "${SCH[@]}"
  tx 0 "$L: ddl table" label ddl table $c w4_t "${SCH[@]}"
  tx 0 "$L: ddl plan alter" note ddl plan $c --file "$spec2" "${SCH[@]}"
  t 0 "$L: ddl apply alter" ddl apply $c --file "$spec2" --yes "${SCH[@]}"
  tx 0 "$L: ddl table shows the new column" note ddl table $c w4_t "${SCH[@]}"
  t 0 "$L: ddl apply create view" ddl apply $c --action create-view --name w4_v --definition "SELECT id, label FROM ${Q}w4_t" --yes "${SCH[@]}"
  tx 0 "$L: ddl objects" w4_v ddl objects $c --kind view "${SCH[@]}"
  tx 0 "$L: ddl definition" id ddl definition $c w4_v --kind view "${SCH[@]}"
  t 0 "$L: ddl apply drop view" ddl apply $c --action drop-view --name w4_v --yes "${SCH[@]}"
  t 2 "$L: ddl plan with an unknown field" ddl plan $c --file "$chg1" "${SCH[@]}"

  # data apply
  tx 0 "$L: data apply dry run" INSERT data apply $c --file "$chg1" --dry-run
  t 4 "$L: data apply needs --yes" data apply $c --file "$chg1"
  t 0 "$L: data apply" data apply $c --file "$chg1" --yes
  tx 0 "$L: rows are there" b sql query $c --sql "SELECT * FROM ${Q}w4_t ORDER BY id"
  t 0 "$L: data apply update" data apply $c --file "$chg2" --yes
  t 1 "$L: data apply stale old value" data apply $c --file "$chg2" --yes
  tx 0 "$L: data copy-as insert" INSERT data copy-as $c --sql "SELECT * FROM ${Q}w4_t ORDER BY id" --format insert
  tx 0 "$L: data copy-as csv" id data copy-as $c --sql "SELECT * FROM ${Q}w4_t ORDER BY id" --format csv

  # diff: SUITE_DIFF are the two sources (the second lacks the column "note")
  tx 0 "$L: diff compare" '"changed"' diff compare "${SUITE_DIFF[@]}"
  tx 0 "$L: diff plan" '"steps"' diff plan "${SUITE_DIFF[@]}"
  tt 0 "$L: diff plan --sql" diff plan "${SUITE_DIFF[@]}" --sql
  case $OUT in *w4_t*) ;; *) fail "$L: diff plan --sql prints no script" "$OUT" ;; esac
  tx 0 "$L: diff compare the same" '"identical":true' diff compare $c $c "${SCH[@]/#--schema/--source-schema}" "${SCH[@]/#--schema/--target-schema}"

  # groups
  t 0 "$L: groups create" connections groups create W4Group --colour red
  tx 0 "$L: groups list" W4Group connections groups list
  t 0 "$L: update --group" connections update $c --group W4Group
  tx 0 "$L: list --group" $c connections list --group W4Group
  t 0 "$L: groups rename" connections groups rename W4Group W4Renamed
  tx 0 "$L: list --group by the new name" $c connections list --group W4Renamed
  t 0 "$L: take it out of the group" connections update $c --group ""
  t 4 "$L: groups delete needs --yes" connections groups delete W4Renamed
  t 0 "$L: groups delete" connections groups delete W4Renamed --yes
  t 5 "$L: unknown group" connections list --group W4Renamed

  # approvals: an agent's write waits for the user
  t 0 "$L: mcp policy" mcp policy $c write-with-approval
  t 4 "$L: agent write is held" mcp call run_query --args-json "{\"connection\":\"$c\",\"sql\":\"DELETE FROM ${Q}w4_t WHERE id = 2\"}" && true
  id=$(json_field data approvalId 2>/dev/null)
  if [ -z "$id" ]; then fail "$L: the held write has no approvalId"; else
    tx 0 "$L: approvals list" "$id" approvals list
    t 4 "$L: approvals approve needs --yes" approvals approve "$id"
    t 0 "$L: approvals approve" approvals approve "$id" --yes
    t 1 "$L: approvals approve twice" approvals approve "$id" --yes
    t 0 "$L: the approved write runs" mcp call run_query --args-json "{\"connection\":\"$c\",\"sql\":\"DELETE FROM ${Q}w4_t WHERE id = 2\",\"approvalId\":\"$id\"}"
    t 0 "$L: sql count after the agent delete" sql count $c --sql "SELECT * FROM ${Q}w4_t"
    [ "$(json_field data count)" = 1 ] || fail "$L: the approved delete did not run"
  fi
  t 4 "$L: a second write to reject" mcp call run_query --args-json "{\"connection\":\"$c\",\"sql\":\"DELETE FROM ${Q}w4_t\"}" && true
  id=$(json_field data approvalId 2>/dev/null)
  t 0 "$L: approvals reject" approvals reject "$id"
  t 0 "$L: mcp policy back" mcp policy $c read

  # charts: a chart is made in the app; the smoke script writes the row the app would
  local cid
  t 0 "$L: connection id" connections get $c && cid=$(json_field data id)
  python3 - "$DBVIEW_HOME/app.db" "$cid" "$Q" <<'PY'
import sqlite3, sys, json, datetime
db, cid, q = sys.argv[1:4]
now = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.000000000Z")
c = sqlite3.connect(db)
c.execute("DELETE FROM dashboard WHERE name = 'W4 board'")
c.execute("DELETE FROM chart WHERE name LIKE 'W4 %'")
for cid_, name, sql in (("w4-chart-1", "W4 rows", f"SELECT id, label FROM {q}w4_t ORDER BY id"), ("w4-chart-2", "W4 danger", f"DELETE FROM {q}w4_t")):
    c.execute("INSERT INTO chart (id, name, connection_id, sql, type, created_at, updated_at) VALUES (?,?,?,?,?,?,?)", (cid_, name, cid, sql, "table", now, now))
tiles = [{"id": "t1", "kind": "chart", "chartId": "w4-chart-1", "x": 0, "y": 0, "w": 12, "h": 4}]
c.execute("INSERT INTO dashboard (id, name, tiles_json, created_at, updated_at) VALUES (?,?,?,?,?)", ("w4-board", "W4 board", json.dumps(tiles), now, now))
c.commit()
PY
  tx 0 "$L: charts list" "W4 rows" charts list
  tx 0 "$L: charts run" label charts run "W4 rows"
  tx 0 "$L: charts run cached" label charts run "W4 rows" --cached
  t 0 "$L: charts run limit" charts run "W4 rows" --limit 1
  t 4 "$L: charts run refuses a write" charts run "W4 danger"
  t 5 "$L: charts run unknown" charts run no-such-chart
  t 0 "$L: charts export" charts export "W4 board" --file "$WORK/w4_board_$L.json" --force
  [ -s "$WORK/w4_board_$L.json" ] || fail "$L: charts export wrote nothing"

  if [ "${SMOKE_AGENT:-}" = 1 ]; then w4_txn "$c" "$L" "$Q"; fi

  # clean up the scratch table
  t 4 "$L: ddl drop needs --yes" ddl apply $c --action drop-table --name w4_t "${SCH[@]}"
  t 0 "$L: ddl apply drop" ddl apply $c --action drop-table --name w4_t --yes "${SCH[@]}"
  set -u
}

# w4_txn <connection> <label> <qualifier>: manual transactions across commands (needs the runtime).
w4_txn() {
  local c=$1 L=$2 Q=$3
  t 0 "$L: runtime start" runtime start
  t 0 "$L: manual delete" sql query $c --manual --sql "DELETE FROM ${Q}w4_t" --allow-write --yes
  tx 0 "$L: txn status" '"open":true' txn status $c
  t 0 "$L: txn savepoint" txn savepoint $c sp1
  t 0 "$L: manual insert" sql query $c --manual --sql "INSERT INTO ${Q}w4_t (id, label) VALUES (9, 'z')" --allow-write --yes
  t 0 "$L: txn rollback-to" txn rollback-to $c sp1
  t 0 "$L: txn release" txn release $c sp1
  tx 0 "$L: txn list" $c txn list
  t 4 "$L: runtime stop needs --yes while a transaction is open" runtime stop
  t 0 "$L: txn rollback" txn rollback $c
  t 0 "$L: rows are back" sql count $c --sql "SELECT * FROM ${Q}w4_t"
  [ "$(json_field data count)" = 1 ] || fail "$L: the rollback did not restore the row"
  t 0 "$L: manual delete again" sql query $c --manual --sql "DELETE FROM ${Q}w4_t WHERE id = 1" --allow-write --yes
  t 0 "$L: txn commit" txn commit $c
  t 0 "$L: count after commit" sql count $c --sql "SELECT * FROM ${Q}w4_t"
  [ "$(json_field data count)" = 0 ] || fail "$L: the commit did not keep the delete"
  t 0 "$L: manual open then runtime stop --yes" sql query $c --manual --sql "SELECT 1" --allow-write --yes
  t 0 "$L: runtime stop --yes" runtime stop --yes
}

# In a swapped HOME: completions and skill write there.
th() { local want=$1 label=$2; shift 2; HOME=$WORK/uhome t "$want" "$label" "$@"; }

cleanup() {
  "$BIN" app stop --force --json >/dev/null 2>&1
  [ -n "${PG_NAME:-}" ] && "$BIN" connections delete "$PG_NAME" --yes --json >/dev/null 2>&1
  [ -n "${PG_SCHEMA:-}" ] && [ -n "${PG_ADMIN:-}" ] && "$BIN" sql query "$PG_ADMIN" --sql "DROP SCHEMA IF EXISTS $PG_SCHEMA CASCADE; DROP SCHEMA IF EXISTS ${PG_SCHEMA}_b CASCADE" --allow-write --yes --json >/dev/null 2>&1
  [ -n "${PG_ADMIN:-}" ] && "$BIN" connections delete "$PG_ADMIN" --yes --json >/dev/null 2>&1
  if [ "${SMOKE_AGENT:-}" = 1 ]; then "$BIN" mcp disable --json >/dev/null 2>&1; "$BIN" runtime stop --json >/dev/null 2>&1; fi
  rm -rf "$WORK"
}
trap cleanup EXIT

# --- basics -----------------------------------------------------------------------------------------------
t 0 "version" version
t 0 "status" status
tx 0 "status shows the app" '"app"' status
t 0 "types" types
t 0 "commands" commands
t 2 "unknown command" frobnicate
t 2 "unknown flag" status --nope
tt 0 "completions bash" completions bash
tt 0 "completions zsh" completions zsh
th 0 "completions --print-path" completions zsh --print-path
t 4 "completions --install needs --yes with --json" completions fish --install
HOME=$WORK/uhome t 0 "completions --install --yes" completions fish --install --yes
[ -s "$WORK/uhome/.config/fish/completions/dbview.fish" ] || fail "completions --install wrote nothing"
tt 0 "logs" logs
t 0 "settings get" settings get
t 0 "settings set" settings set query.limit 500
tx 0 "settings get one" 500 settings get query.limit
t 0 "settings unset" settings unset query.limit
t 2 "settings unknown key" settings set no.such.key 1

# --- SQLite -----------------------------------------------------------------------------------------------
DB=$WORK/smoke.db
S=smoke_sqlite
python3 -c 'import sqlite3, sys; sqlite3.connect(sys.argv[1]).execute("CREATE TABLE _init (x)").connection.commit()' "$DB" || { echo "cannot make the SQLite file" >&2; exit 1; }
t 0 "sqlite: create" connections create --name $S --type sqlite --database "$DB" --mode ask
t 1 "sqlite: duplicate name" connections create --name $S --type sqlite --database "$DB"
t 0 "sqlite: create dry run" connections create --name other --type sqlite --database "$DB" --dry-run
t 0 "sqlite: list" connections list
t 0 "sqlite: list page" connections list --page-no 1 --page-size 5
t 0 "sqlite: get" connections get $S
t 5 "sqlite: get unknown" connections get nope
t 0 "sqlite: test" connections test $S
t 0 "sqlite: update dry run" connections update $S --env test --dry-run
t 0 "sqlite: update" connections update $S --env test
t 4 "sqlite: write needs approval" sql query $S --sql "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, price REAL)"
t 0 "sqlite: write dry run" sql query $S --sql "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, price REAL)" --dry-run
tx 0 "sqlite: create table" '"approved":true' sql query $S --sql "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, price REAL)" --allow-write --yes
t 0 "sqlite: insert" sql query $S --sql "INSERT INTO items(name, price) VALUES ('apple', 1.5), ('pear', 2.25), ('fig', 9)" --allow-write --yes
tx 0 "sqlite: select" apple sql query $S --sql "SELECT * FROM items ORDER BY id"
t 0 "sqlite: page" sql query $S --sql "SELECT * FROM items ORDER BY id" --page-no 2 --page-size 2
t 0 "sqlite: result set" sql query $S --sql "SELECT 1; SELECT 2" --result-set 2
t 2 "sqlite: result set out of range" sql query $S --sql "SELECT 1" --result-set 5
t 2 "sqlite: empty sql" sql query $S --sql "-- nothing"
t 4 "sqlite: an unknown statement needs approval, nothing runs" sql query $S --sql "SELECT 1; SELEC 2"
t 0 "sqlite: count" sql count $S --sql "SELECT * FROM items"
t 0 "sqlite: explain" sql explain $S --sql "SELECT * FROM items WHERE id = 1"
t 0 "sqlite: format" sql format --sql "select a,b from t where x=1" --dialect sqlite
t 0 "sqlite: meta databases" meta databases $S
t 0 "sqlite: meta schemas" meta schemas $S
t 0 "sqlite: meta tables" meta tables $S
t 0 "sqlite: meta tables paged" meta tables $S --page-no 1 --page-size 10
tx 0 "sqlite: meta table" price meta table $S items
t 5 "sqlite: meta table unknown" meta table $S nope
tx 0 "sqlite: meta ddl" items meta ddl $S items
tx 0 "sqlite: meta search" items meta search $S ite
tx 0 "sqlite: history" items history list --connection $S
t 0 "sqlite: queries save" queries save --name smoke-q --sql "SELECT count(*) FROM items" --connection $S
t 0 "sqlite: queries list" queries list
t 0 "sqlite: queries get" queries get smoke-q
t 4 "sqlite: queries delete needs --yes" queries delete smoke-q
t 0 "sqlite: queries delete" queries delete smoke-q --yes
round_trip $S items items_copy "sqlite: transfer"
printf 'CREATE TABLE from_file (x INTEGER);\nINSERT INTO from_file VALUES (1), (2);\n' >"$WORK/script.sql"
t 4 "sqlite: run-file needs approval" transfer run-file $S "$WORK/script.sql"
tx 0 "sqlite: run-file" '"state":"succeeded"' transfer run-file $S "$WORK/script.sql" --allow-write --yes
# w4: the second SQLite file lacks the column "note" that w4_suite adds, so diff has something to say
S2=smoke_sqlite_b
DB2=$WORK/smoke_b.db
python3 -c 'import sqlite3, sys; c = sqlite3.connect(sys.argv[1]); c.execute("CREATE TABLE w4_t (id INTEGER NOT NULL PRIMARY KEY, label TEXT)"); c.commit()' "$DB2"
t 0 "sqlite: second connection" connections create --name $S2 --type sqlite --database "$DB2" --mode ask
SUITE_DIFF=($S $S2)
w4_suite $S "sqlite" ""
t 0 "sqlite: delete the second connection" connections delete $S2 --yes
t 0 "sqlite: tasks list" tasks list
t 5 "sqlite: tasks get unknown" tasks get 00000000-0000-7000-8000-000000000000
t 5 "sqlite: tasks cancel unknown" tasks cancel 00000000-0000-7000-8000-000000000000
t 0 "sqlite: sql count auto" sql count $S --sql "SELECT * FROM items" --mode auto --cap 10
t 0 "sqlite: sql count estimate" sql count $S --sql "SELECT * FROM items" --mode exact
t 5 "sqlite: update --group unknown" connections update $S --group no-such-group
t 0 "sqlite: list --group none" connections list --group none
t 0 "sqlite: export" connections export --file "$WORK/conns.json"
t 0 "sqlite: import dry run" connections import --file "$WORK/conns.json" --dry-run
t 0 "ai providers list" ai providers list
t 0 "approvals list" approvals list
t 0 "mcp status" mcp status
t 0 "mcp policy" mcp policy $S read
t 0 "mcp tools" mcp tools
tx 0 "mcp call dry run" '"dryRun":true' mcp call run_query --dry-run --args-json "{\"connection\":\"$S\",\"sql\":\"SELECT 1\"}"
tx 0 "mcp call" '"rowCount"' mcp call run_query --args-json "{\"connection\":\"$S\",\"sql\":\"SELECT count(*) AS n FROM items\"}"
t 2 "mcp call unknown tool" mcp call no_such_tool --dry-run
tx 0 "mcp config" claude mcp config --client claude-code
tx 0 "mcp restart while off is a status with a note" '"enabled":false' mcp restart

# --- skill, drivers, app ----------------------------------------------------------------------------------
t 0 "skill status" skill status
t 0 "skill install dry run" skill install --dir "$WORK/skills" --dry-run
t 0 "skill install" skill install --dir "$WORK/skills"
t 0 "skill update" skill update --dir "$WORK/skills"
t 0 "skill uninstall" skill uninstall --dir "$WORK/skills"

JAR=$WORK/ojdbc17-smoke.jar
printf 'PK\003\004 smoke' >"$JAR"
tx 0 "drivers folder is under the data folder" "$DBVIEW_HOME/drivers" drivers list
t 4 "drivers upload needs --yes" drivers upload oracle "$JAR"
t 0 "drivers upload dry run" drivers upload oracle "$JAR" --dry-run
t 0 "drivers upload" drivers upload oracle "$JAR" --yes
t 0 "drivers download (already installed)" drivers download oracle
t 0 "drivers download dry run" drivers download mssql --dry-run
t 0 "drivers delete dry run" drivers delete oracle --dry-run
t 0 "drivers delete" drivers delete oracle --yes
t 2 "drivers unknown" drivers delete nothing --yes

t 0 "app status without the app" app status
t 5 "app start without the app" app start
case $(uname -s) in
  Darwin | Linux)
    # dbview-app next to dbview is found without DBVIEW_APP
    FAKE=$WORK/bin/dbview-app
    printf '#!/bin/sh\nmkdir -p "$DBVIEW_HOME/logs"\necho "level=INFO msg=started" >> "$DBVIEW_HOME/logs/dbview.log"\ntrap "exit 0" TERM INT\nwhile :; do sleep 0.1; done\n' >"$FAKE"
    chmod +x "$FAKE"
    t 0 "app start (fake app next to dbview)" app start --timeout 20s
    tx 0 "app status says running" '"running":true' app status
    tx 0 "status shows the running app" '"app":{' status
    t 0 "app restart" app restart --timeout 20s
    t 0 "app stop" app stop
    t 0 "app stop again" app stop
    ;;
esac

if [ "${SMOKE_AGENT:-}" = 1 ]; then
  t 0 "runtime start" runtime start
  t 0 "runtime status" runtime status
  t 0 "mcp enable" mcp enable
  t 0 "mcp restart" mcp restart
  t 0 "mcp disable" mcp disable
  t 0 "runtime stop" runtime stop
else
  echo "note: runtime and mcp enable skipped (they write keychain entries); run with SMOKE_AGENT=1"
fi

t 0 "sqlite: delete dry run" connections delete $S --dry-run
t 4 "sqlite: delete needs --yes" connections delete $S
t 0 "sqlite: delete" connections delete $S --yes
t 5 "sqlite: delete again" connections delete $S --yes

# --- PostgreSQL -------------------------------------------------------------------------------------------
if [ -n "${DBVIEW_TEST_PG:-}" ]; then
  eval "$(python3 - "$DBVIEW_TEST_PG" <<'PY'
import sys, shlex
from urllib.parse import urlparse, unquote
u = urlparse(sys.argv[1])
for k, v in {"PGH": u.hostname, "PGP": str(u.port or 5432), "PGD": u.path.lstrip("/"), "PGU": unquote(u.username or ""), "PGW": unquote(u.password or "")}.items():
    print(f"{k}={shlex.quote(v)}")
PY
)"
  PG_NAME=smoke_pg
  PG_ADMIN=smoke_pg_admin
  PG_SCHEMA=w4_cli_smoke
  pw() { printf '%s' "$PGW"; }
  create() { pw | "$BIN" connections create --name "$1" --type postgres --host "$PGH" --port "$PGP" --database "$PGD" --user "$PGU" --tls disable --mode "$2" --password-stdin --json; }
  STEPS=$((STEPS + 1)); cover connections create
  if ! create $PG_NAME read-only >"$WORK/pgout" 2>&1 || ! create $PG_ADMIN ask >>"$WORK/pgout" 2>&1; then fail "pg: create connections" "$(head -c 300 "$WORK/pgout")"; else
    t 0 "pg: test" connections test $PG_NAME
    t 0 "pg: test ad hoc" connections test --type postgres --host "$PGH" --port "$PGP" --database "$PGD" --user "$PGU" --tls disable --password-stdin < <(pw)
    t 0 "pg: setup" sql query $PG_ADMIN --sql "CREATE SCHEMA $PG_SCHEMA; CREATE TABLE $PG_SCHEMA.items (id serial PRIMARY KEY, name text NOT NULL, price numeric(8,2)); INSERT INTO $PG_SCHEMA.items(name, price) VALUES ('apple', 1.5), ('pear', 2.25), ('fig', 9)" --allow-write --yes
    t 0 "pg: meta databases" meta databases $PG_NAME
    t 0 "pg: meta schemas" meta schemas $PG_NAME
    tx 0 "pg: meta tables" items meta tables $PG_NAME --schema $PG_SCHEMA
    tx 0 "pg: meta table" numeric meta table $PG_NAME items --schema $PG_SCHEMA
    t 0 "pg: meta ddl" meta ddl $PG_NAME items --schema $PG_SCHEMA
    tx 0 "pg: meta search" items meta search $PG_NAME ite --schema $PG_SCHEMA
    tx 0 "pg: select" apple sql query $PG_NAME --sql "SELECT * FROM $PG_SCHEMA.items ORDER BY id"
    t 0 "pg: page" sql query $PG_NAME --sql "SELECT * FROM $PG_SCHEMA.items ORDER BY id" --page-no 2 --page-size 2
    t 0 "pg: count" sql count $PG_NAME --sql "SELECT * FROM $PG_SCHEMA.items"
    t 0 "pg: explain" sql explain $PG_NAME --sql "SELECT * FROM $PG_SCHEMA.items WHERE id = 1"
    t 4 "pg: read-only refuses a write" sql query $PG_NAME --sql "DELETE FROM $PG_SCHEMA.items" --allow-write --yes
    t 4 "pg: ask mode needs approval" sql query $PG_ADMIN --sql "DELETE FROM $PG_SCHEMA.items WHERE id = 3"
    tx 0 "pg: approved write" '"approved":true' sql query $PG_ADMIN --sql "DELETE FROM $PG_SCHEMA.items WHERE id = 3" --allow-write --yes
    t 6 "pg: timeout" sql query $PG_NAME --sql "SELECT pg_sleep(5)" --timeout 500ms
    t 1 "pg: syntax error" sql query $PG_NAME --sql "SELEC 1"
    t 5 "pg: missing table" meta table $PG_NAME no_such_table --schema $PG_SCHEMA
    PFX="$PG_SCHEMA." round_trip $PG_ADMIN items items_copy "pg: transfer" --schema $PG_SCHEMA
    t 0 "pg: transfer export read-only connection" transfer export $PG_NAME --table items --schema $PG_SCHEMA --out "$WORK/ro.csv" --overwrite
    t 4 "pg: import into a read-only connection" transfer import $PG_NAME "$WORK/ro.csv" --table items_ro --create --schema $PG_SCHEMA --allow-write --yes
    t 0 "pg: setup the second schema" sql query $PG_ADMIN --sql "CREATE SCHEMA ${PG_SCHEMA}_b; CREATE TABLE ${PG_SCHEMA}_b.w4_t (id integer NOT NULL PRIMARY KEY, label text)" --allow-write --yes
    SUITE_DIFF=($PG_ADMIN $PG_ADMIN --source-schema $PG_SCHEMA --target-schema ${PG_SCHEMA}_b)
    w4_suite $PG_ADMIN "pg" "$PG_SCHEMA." --schema $PG_SCHEMA
    t 0 "pg: history" history list --connection $PG_NAME
    t 0 "pg: mcp call dry run" mcp call run_query --dry-run --args-json "{\"connection\":\"$PG_NAME\",\"sql\":\"SELECT 1\"}"
  fi
else
  echo "note: PostgreSQL skipped (set DBVIEW_TEST_PG)"
fi

# --- every command at least answers --help and refuses an unknown flag ---------------------------------------
NOT_RUN=()
while IFS= read -r p; do
  [ -z "$p" ] && continue
  case $COVERED in *"|$p|"*) continue ;; esac
  NOT_RUN+=("$p")
  STEPS=$((STEPS + 1))
  # shellcheck disable=SC2086 # the path is words
  "$BIN" $p --help >/dev/null 2>"$WORK/stderr" || fail "$p --help" "$(head -c 200 "$WORK/stderr")"
  # shellcheck disable=SC2086
  OUT=$("$BIN" $p --no-such-flag --json 2>/dev/null); code=$?
  [ "$code" = 2 ] || fail "$p --no-such-flag" "exit $code, want 2"
done <<<"$PATHS"

# the secret must not be in anything the commands wrote
if [ -n "${PGW:-}" ] && grep -rqF -- "$PGW" "$DBVIEW_HOME/logs" 2>/dev/null; then fail "the PostgreSQL password is in the logs"; fi

printf '\n%d steps, %d failed\n' "$STEPS" "$FAILS"
if [ ${#NOT_RUN[@]} -gt 0 ]; then printf 'not exercised (help and unknown flag only): %s\n' "${NOT_RUN[*]}"; fi
[ "$FAILS" = 0 ]
