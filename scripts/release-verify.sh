#!/usr/bin/env bash
# Checks of a built release binary, run by .github/workflows/release.yml on the runner that built it.
#   scripts/release-verify.sh cli <path-to-dbview> [expected-version]
#   scripts/release-verify.sh app <path-to-dbview-app> [expected-version]   hidden desktop self-test (DBVIEW_SELFTEST=1)
# Every line goes to stdout and, in CI, to the job summary. Exit status 0 only when every check passed.
# The self-test shows no window; on Linux run it under `xvfb-run` and `dbus-run-session`.
set -uo pipefail
MODE=${1:?mode: cli or app}
BIN=${2:?path to the program}
WANT=${3:-}
fail=0
say() { printf '%s\n' "$1"; [ -z "${GITHUB_STEP_SUMMARY:-}" ] || printf '%s\n' "$1" >> "$GITHUB_STEP_SUMMARY"; }
ok() { say "- PASS: $1"; }
bad() { say "- FAIL: $1"; fail=1; }
check() { if eval "$2" >/dev/null 2>&1; then ok "$1"; else bad "$1"; fi; }
native() { if command -v cygpath >/dev/null 2>&1; then cygpath -m "$1"; else printf '%s' "$1"; fi; }
tmo() { if command -v timeout >/dev/null 2>&1; then timeout "$@"; else shift; "$@"; fi; }

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
export DBVIEW_HOME
DBVIEW_HOME=$(native "$WORK/home")
mkdir -p "$WORK/home"

if [ "$MODE" = cli ]; then
  say "#### CLI \`$(basename "$BIN")\`"
  OUT=$("$BIN" version 2>&1); echo "$OUT"
  check "\`dbview version\` prints a version${WANT:+ ($WANT)}" "printf '%s' \"\$OUT\" | grep -q '${WANT:-dbview}'"
  HELP=$("$BIN" --help 2>&1)
  check "\`dbview --help\` lists the commands" "printf '%s' \"\$HELP\" | grep -q 'Available Commands'"
  DB=$WORK/t.db
  : > "$DB" # an empty file is an empty SQLite database; DBView never creates database files
  "$BIN" --headless connections create --name smoke --type sqlite --database "$(native "$DB")" --mode ask --json >/dev/null 2>&1
  RES=$("$BIN" --headless sql query smoke --sql "select 1+1 as two, sqlite_version() as v" --json 2>&1); echo "$RES"
  check "SQLite query on a temp database returns the row [2, version]" "printf '%s' \"\$RES\" | grep -q '\"ok\":true' && printf '%s' \"\$RES\" | grep -q '\"rows\":\[\[2,'"
  "$BIN" --headless connections delete smoke --yes --json >/dev/null 2>&1
else
  say "#### Desktop app \`$(basename "$BIN")\` hidden self-test"
  # The self-test lasts about 30 s; 120 s covers a slow runner.
  DBVIEW_SELFTEST=${DBVIEW_SELFTEST:-1} tmo 120 "$BIN" >"$WORK/stdout.txt" 2>&1
  code=$?
  LOG=$WORK/home/logs/dbview.log
  inlog() { grep -Eq -- "$1" "$LOG"; }
  check "the app exited cleanly (status $code)" "[ $code -eq 0 ]"
  check "first run created the data folder, database and log" "[ -f '$WORK/home/app.db' ] && [ -f '$LOG' ]"
  check "the window runtime started" "inlog 'msg=\"window runtime ready\"'"
  check "the UI rendered (ui ready line with page text)" "inlog 'msg=\"ui ready\".*No connections yet'"
  check "no uncaught error, rejection, console error or CSP violation in the web view" "! inlog 'selftest page error'"
  check "settings dialog opened (Shortcuts page listed)" "inlog 'step..:..settings.*Appearance.*Shortcuts'"
  check "a console opened with the Monaco editor" "inlog 'step..:..console.*monaco..:[1-9]'"
  check "a blob worker starts under the page policy" "inlog 'blob-worker.*ok'"
  check "shutdown ran" "inlog 'msg=\"shutting down\"'"
  check "no crash log" "[ ! -s '$WORK/home/logs/crash.log' ]"
  if [ $fail != 0 ]; then
    echo "--- app output"; head -c 4000 "$WORK/stdout.txt"; echo "--- log tail"; tail -n 40 "$LOG" 2>/dev/null
  fi
fi
exit $fail
