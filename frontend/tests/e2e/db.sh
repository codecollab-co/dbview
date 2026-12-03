#!/bin/sh
# Test database for the UI end-to-end suite. Port 55446 only; test password, never a real one.
set -eu
NAME=dbview-ui-pg
PORT=55446
case "${1:-up}" in
  up)
    if ! docker ps --format '{{.Names}}' | grep -qx "$NAME"; then
      docker rm -f "$NAME" >/dev/null 2>&1 || true
      docker run -d --name "$NAME" -e POSTGRES_PASSWORD=uie2e -e POSTGRES_DB=appdb -p 127.0.0.1:$PORT:5432 postgres:18 >/dev/null
    fi
    until docker exec "$NAME" pg_isready -U postgres -d appdb >/dev/null 2>&1; do sleep 1; done
    # the server restarts once during init; wait for it to settle
    sleep 2; until docker exec "$NAME" pg_isready -U postgres -d appdb >/dev/null 2>&1; do sleep 1; done
    docker exec -i "$NAME" psql -q -U postgres -d appdb -v ON_ERROR_STOP=1 < "$(dirname "$0")/seed.sql"
    echo "ui e2e postgres ready on $PORT" ;;
  down) docker rm -f "$NAME" ;;
esac
