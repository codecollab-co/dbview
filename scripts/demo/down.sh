#!/usr/bin/env bash
# Removes everything the demo kit created: the demo databases and accounts in the containers that run, the saved
# demo connections (and their keychain entries), and .dbview-demo/. The containers themselves stay (the test suites use them).
set -uo pipefail
cd "$(dirname "$0")/../.."
ROOT=$PWD
DEMO_DIR=${DEMO_DIR:-$ROOT/.dbview-demo}
running() { docker ps --format '{{.Names}}' | grep -qx "$1"; }
ROOTPASS='p@ss w/rd:1'

if [ -x backend/bin/dbview ] && [ -d "$DEMO_DIR/home" ]; then
  DBVIEW_HOME="$DEMO_DIR/home" DEMO_DIR="$DEMO_DIR" node scripts/demo/connections.mjs --cli backend/bin/dbview --reset --delete-only
fi
if running dbview-test-pg; then
  docker exec -i dbview-test-pg psql -q -X -U postgres -d postgres -c "DROP DATABASE IF EXISTS demo WITH (FORCE)" -c "DROP DATABASE IF EXISTS demo_bad WITH (FORCE)" \
    -c "DROP ROLE IF EXISTS demo" -c "DROP ROLE IF EXISTS demo_ro" 2>&1 | grep -v NOTICE; echo "postgres: demo databases and roles dropped"
fi
for c in "dbview-test-mysql mysql" "dbview-test-mariadb mariadb"; do
  set -- $c
  if running "$1"; then
    docker exec -i "$1" "$2" -uroot -p"$ROOTPASS" -e "DROP DATABASE IF EXISTS demo; DROP DATABASE IF EXISTS demo_bad; DROP USER IF EXISTS 'demo'@'%'; DROP USER IF EXISTS 'demo_ro'@'%'" 2>&1 | grep -v 'Using a password'
    echo "$2: demo databases and users dropped"
  fi
done
if running dbview-test-mssql; then
  docker exec -i dbview-test-mssql /opt/mssql-tools18/bin/sqlcmd -C -S localhost -U sa -P 'DbView_Test1!' -Q "
    IF DB_ID('demo') IS NOT NULL BEGIN ALTER DATABASE demo SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE demo; END
    IF DB_ID('demo_bad') IS NOT NULL BEGIN ALTER DATABASE demo_bad SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE demo_bad; END
    IF EXISTS (SELECT 1 FROM sys.server_principals WHERE name = 'demo') DROP LOGIN demo;
    IF EXISTS (SELECT 1 FROM sys.server_principals WHERE name = 'demo_ro') DROP LOGIN demo_ro;" > /dev/null && echo "mssql: demo databases and logins dropped"
fi
if running dbview-test-oracle; then
  printf '%s\n' "BEGIN FOR u IN (SELECT username FROM dba_users WHERE username IN ('DEMO','DEMO_RO','DEMO_BAD')) LOOP" \
    "FOR s IN (SELECT sid, serial# FROM v\$session WHERE username = u.username) LOOP EXECUTE IMMEDIATE 'ALTER SYSTEM KILL SESSION ''' || s.sid || ',' || s.serial# || ''' IMMEDIATE'; END LOOP;" \
    "EXECUTE IMMEDIATE 'DROP USER ' || u.username || ' CASCADE'; END LOOP; END;" "/" "EXIT" |
    docker exec -i dbview-test-oracle sqlplus -s system/DbView_Test1@//localhost/FREEPDB1 && echo "oracle: DEMO users dropped"
fi
chmod -R u+w "$DEMO_DIR" 2>/dev/null; rm -rf "$DEMO_DIR"
echo "removed $DEMO_DIR"
