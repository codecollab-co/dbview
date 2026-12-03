#!/usr/bin/env bash
# make run-web: the built UI in a browser, backed by the real core, on 127.0.0.1:55460. FOR TESTING ONLY.
# It uses the end-to-end test adapter (dbview-e2e, built with -tags e2e): loopback only, no login, passwords kept in
# memory (a restart forgets them and the saved connections, so every start begins with a fresh home and the demo connections).
# The real product is the desktop app (make run).
set -euo pipefail
cd "$(dirname "$0")/../.."
ROOT=$PWD
PORT=${DEMO_WEB_PORT:-55460}
DEMO_DIR=${DEMO_DIR:-$ROOT/.dbview-demo}
export PATH="$HOME/go/bin:$PATH"

(cd backend && go build -tags e2e -o bin/dbview-e2e ./cmd/dbview-e2e)
(cd frontend && pnpm install --frozen-lockfile --silent && pnpm exec vite build --mode e2e --outDir "$DEMO_DIR/web" --emptyOutDir --logLevel error)

home="$DEMO_DIR/web-home"
rm -rf "$home"; mkdir -p "$home"
[ -d "$ROOT/backend/bridge/build/drivers" ] && export DBVIEW_DRIVERS_DIR=${DBVIEW_DRIVERS_DIR:-$ROOT/backend/bridge/build/drivers}
export DBVIEW_BRIDGE_JAR=${DBVIEW_BRIDGE_JAR:-$ROOT/backend/bin/dbview-bridge.jar}
[ -d /opt/homebrew/opt/openjdk@25 ] && export DBVIEW_JAVA_HOME=${DBVIEW_JAVA_HOME:-/opt/homebrew/opt/openjdk@25}

backend/bin/dbview-e2e -addr "127.0.0.1:$PORT" -home "$home" -web "$DEMO_DIR/web" &
pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT INT TERM
until curl -fsS "http://127.0.0.1:$PORT/health" >/dev/null 2>&1; do
  kill -0 $pid 2>/dev/null || { echo "the adapter did not start (is port $PORT in use?)" >&2; exit 1; }
  sleep 0.3
done
DEMO_DIR="$DEMO_DIR" node scripts/demo/connections.mjs --rpc "http://127.0.0.1:$PORT"
echo
echo "DBView web test mode: http://127.0.0.1:$PORT   (testing only: no login, loopback only, passwords in memory)"
echo "Press Ctrl-C to stop."
wait $pid
