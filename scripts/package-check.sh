#!/usr/bin/env bash
# Verifies bin/DBView.app (made by `make package`): contents, Info.plist, signature, the bridge jar, and a launch of the
# real binary in the real web view with DBVIEW_SELFTEST=1 and a throwaway data folder.
#   scripts/package-check.sh [--no-launch] [path/to/DBView.app]
# The launch is hidden (DBVIEW_SELFTEST makes the app an accessory with a hidden window: nothing appears on screen). Exit status 0 only when every check passed.
set -uo pipefail
cd "$(dirname "$0")/.."
LAUNCH=1
APP=bin/DBView.app
for a in "$@"; do case $a in --no-launch) LAUNCH=0 ;; *) APP=$a ;; esac; done
MACOS=$APP/Contents/MacOS
PLIST=$APP/Contents/Info.plist
fail=0
ok() { printf '  ok    %s\n' "$1"; }
bad() { printf '  FAIL  %s\n' "$1"; fail=1; }
check() { if eval "$2" >/dev/null 2>&1; then ok "$1"; else bad "$1"; fi; }

# macOS has no `timeout` unless coreutils is installed (Homebrew names it gtimeout).
TIMEOUT=(); for t in timeout gtimeout; do command -v $t >/dev/null && { TIMEOUT=($t 90); break; }; done
[ -d "$APP" ] || { echo "no bundle at $APP: run make package first" >&2; exit 1; }
VERSION=${VERSION:-$(sed -n 's/^[[:space:]]*Version = "\(.*\)".*/\1/p' backend/internal/buildinfo/buildinfo.go | head -1)}
CONFIG_ID=$(sed -n 's/^[[:space:]]*productIdentifier: "\(.*\)".*/\1/p' build/config.yml)

echo "contents"
check "Contents/MacOS/dbview-app is an executable Mach-O" "[ -x '$MACOS/dbview-app' ] && file '$MACOS/dbview-app' | grep -q Mach-O"
check "Contents/MacOS/dbview (the command line tool) is an executable Mach-O" "[ -x '$MACOS/dbview' ] && file '$MACOS/dbview' | grep -q Mach-O"
check "Contents/MacOS/dbview-bridge.jar resolves to a real jar" "[ -f '$MACOS/dbview-bridge.jar' ] && unzip -l '$MACOS/dbview-bridge.jar' | grep META-INF/MANIFEST.MF >/dev/null"
check "Contents/Resources/icons.icns is an icon" "file '$APP/Contents/Resources/icons.icns' | grep -q 'Mac OS X icon'"
check "the frontend is embedded in dbview-app (index.html with #root)" "grep -aq 'id=\"root\"' '$MACOS/dbview-app'"
check "architecture of both programs matches" "[ \"\$(lipo -archs '$MACOS/dbview-app')\" = \"\$(lipo -archs '$MACOS/dbview')\" ]"

echo "Info.plist"
check "plutil -lint" "plutil -lint '$PLIST'"
plist() { plutil -extract "$1" raw -o - "$PLIST" 2>/dev/null; }
check "CFBundleIdentifier is dev.dbview.app and matches build/config.yml" "[ \"\$(plist CFBundleIdentifier)\" = dev.dbview.app ] && [ '$CONFIG_ID' = dev.dbview.app ]"
check "CFBundleExecutable names an existing program" "[ -x '$MACOS/'\$(plist CFBundleExecutable) ]"
check "CFBundleShortVersionString is the buildinfo version ($VERSION)" "[ \"\$(plist CFBundleShortVersionString)\" = '$VERSION' ]"
check "CFBundleIconFile exists" "[ -f '$APP/Contents/Resources/'\$(plist CFBundleIconFile).icns ]"
check "CFBundleName is DBView" "[ \"\$(plist CFBundleName)\" = DBView ]"

echo "signature"
check "codesign --verify --deep --strict" "codesign --verify --deep --strict '$APP'"
printf '        %s\n' "$(codesign -dv "$APP" 2>&1 | grep -E '^(Signature|Authority|Identifier)=' | tr '\n' ' ')"
check "the bundled CLI reports the same version" "'$MACOS/dbview' version | grep -q '$VERSION'"

echo "bridge jar (found next to the program)"
THROW=$(mktemp -d)
OUT=$(printf x | DBVIEW_HOME=$THROW DBVIEW_DRIVERS_DIR=${DBVIEW_DRIVERS_DIR:-$PWD/backend/bridge/build/drivers} "$MACOS/dbview" --headless --json connections test --type mssql --host 127.0.0.1 --port 1 --user sa --password-stdin 2>&1)
if printf '%s' "$OUT" | grep -q 'bridge file (dbview-bridge.jar) was not found'; then bad "the CLI inside the bundle did not find dbview-bridge.jar"; else ok "the CLI inside the bundle finds the jar (it got as far as the database: $(printf '%s' "$OUT" | sed -n 's/.*"code":"\([A-Z_]*\)".*/\1/p' | head -1))"; fi
rm -rf "$THROW"

if [ $LAUNCH = 1 ]; then
  echo "launch (hidden window, DBVIEW_SELFTEST=1, throwaway DBVIEW_HOME; takes about 30 s)"
  HOME_DIR=$(mktemp -d)
  DBVIEW_HOME=$HOME_DIR DBVIEW_SELFTEST=1 ${TIMEOUT[@]+"${TIMEOUT[@]}"} "$MACOS/dbview-app" >"$HOME_DIR/stdout.txt" 2>&1
  code=$?
  LOG=$HOME_DIR/logs/dbview.log
  check "the app exited cleanly (status $code)" "[ $code -eq 0 ]"
  check "first run created the data folder, database and log" "[ -f '$HOME_DIR/app.db' ] && [ -f '$LOG' ]"
  inlog() { grep -Eq -- "$1" "$LOG"; }  # the page report is JSON inside the log line, with backslash-escaped quotes
  check "the window runtime started" "inlog 'msg=\"window runtime ready\"'"
  check "the UI rendered (ui ready line with page text)" "inlog 'msg=\"ui ready\".*No connections yet'"
  check "no uncaught error, rejection, console error or CSP violation in the web view" "! inlog 'selftest page error'"
  check "settings dialog opened (Shortcuts page listed)" "inlog 'step..:..settings.*Appearance.*Shortcuts'"
  check "a console opened with the Monaco editor" "inlog 'step..:..console.*monaco..:[1-9]'"
  check "a blob worker starts under the page policy" "inlog 'blob-worker.*ok'"
  check "shutdown ran" "grep -q 'msg=\"shutting down\"' '$LOG'"
  check "no crash log" "[ ! -s '$HOME_DIR/logs/crash.log' ]"
  [ $fail = 0 ] && rm -rf "$HOME_DIR" || echo "  (kept $HOME_DIR for inspection)"
fi

[ $fail = 0 ] && echo "ALL CHECKS PASSED" || echo "SOME CHECKS FAILED"
exit $fail
