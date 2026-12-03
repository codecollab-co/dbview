# Backend commands run inside backend/ (the Go module root); frontend commands inside frontend/.
.PHONY: bridge e2e-adapter build test lint vet frontend-check check bindings app pg-up pg-down test-pg mysql-up mysql-down test-mysql mariadb-up mariadb-down test-mariadb
build:
	cd backend && go build -o bin/dbview ./cmd/dbview
test:
	cd backend && go test -race ./...
vet:
	cd backend && go vet -tags desktop ./...
lint:
	cd backend && golangci-lint run --build-tags desktop ./...
frontend-check:
	cd frontend && pnpm typecheck && pnpm lint && pnpm test
check: vet lint test frontend-check
bindings:
	cd backend && wails3 generate bindings -d ../frontend/src/bindings -ts -i -f '-tags desktop' ./cmd/dbview-app
	node scripts/bindings-post.mjs frontend/src/bindings
# The end-to-end adapter exists only with -tags e2e; no other target builds it.
e2e-adapter:
	cd backend && go build -tags e2e -o bin/dbview-e2e ./cmd/dbview-e2e
# dbview-bridge.jar (the SQL Server and Oracle bridge) goes next to the app binary, where the driver looks first.
# Building it needs a JDK 17 or newer (javac and jar): set JAVA_HOME, for example JAVA_HOME=/opt/homebrew/opt/openjdk@25.
# The finished app needs only a Java 17+ runtime, and only when a bridge database is opened.
bridge:
	backend/bridge/build.sh
	mkdir -p backend/bin
	cp backend/bridge/build/dbview-bridge.jar backend/bin/dbview-bridge.jar

app: bindings bridge
	cd frontend && pnpm build
	find backend/cmd/dbview-app/web -mindepth 1 ! -name .keep -delete
	cp -R frontend/dist/. backend/cmd/dbview-app/web/
	cd backend && go build -tags desktop -o bin/dbview-app ./cmd/dbview-app

# Integration tests need a real PostgreSQL. Port 55433 avoids clashing with other local databases.
PG_NAME := dbview-test-pg
PG_PORT := 55433
PG_PASS := p@ss w/rd:1
pg-up:
	-docker rm -f $(PG_NAME) >/dev/null 2>&1
	docker run -d --name $(PG_NAME) -e POSTGRES_PASSWORD='$(PG_PASS)' -e POSTGRES_DB=appdb -p 127.0.0.1:$(PG_PORT):5432 postgres:18 -c max_connections=300 >/dev/null
	@until docker exec $(PG_NAME) pg_isready -U postgres -d appdb >/dev/null 2>&1; do sleep 1; done; echo "postgres ready on $(PG_PORT)"
pg-down:
	-docker rm -f $(PG_NAME)
test-pg:
	cd backend && DBVIEW_TEST_PG='postgres://postgres:p%40ss%20w%2Frd%3A1@127.0.0.1:$(PG_PORT)/appdb' go test -race -count=1 ./tests/pg

MYSQL_NAME := dbview-test-mysql
MYSQL_PORT := 55434
MYSQL_PASS := p@ss w/rd:1
mysql-up:
	-docker rm -f $(MYSQL_NAME) >/dev/null 2>&1
	docker run -d --name $(MYSQL_NAME) -e MYSQL_ROOT_PASSWORD='$(MYSQL_PASS)' -e MYSQL_DATABASE=appdb -p 127.0.0.1:$(MYSQL_PORT):3306 mysql:8.0 --skip-log-bin >/dev/null
	@until docker exec $(MYSQL_NAME) mysql -h127.0.0.1 -uroot -p'$(MYSQL_PASS)' appdb -e 'select 1' >/dev/null 2>&1; do sleep 2; done; echo "mysql ready on $(MYSQL_PORT)"
mysql-down:
	-docker rm -f $(MYSQL_NAME)
test-mysql:
	cd backend && DBVIEW_TEST_MYSQL='mysql://root:p%40ss%20w%2Frd%3A1@127.0.0.1:$(MYSQL_PORT)/appdb' go test -race -count=1 ./tests/mysql

MARIADB_NAME := dbview-test-mariadb
MARIADB_PORT := 55435
MARIADB_PASS := p@ss w/rd:1
mariadb-up:
	-docker rm -f $(MARIADB_NAME) >/dev/null 2>&1
	docker run -d --name $(MARIADB_NAME) -e MARIADB_ROOT_PASSWORD='$(MARIADB_PASS)' -e MARIADB_DATABASE=appdb -p 127.0.0.1:$(MARIADB_PORT):3306 mariadb:11 >/dev/null
	@until docker exec $(MARIADB_NAME) mariadb -h127.0.0.1 -uroot -p'$(MARIADB_PASS)' appdb -e 'select 1' >/dev/null 2>&1; do sleep 2; done; echo "mariadb ready on $(MARIADB_PORT)"
mariadb-down:
	-docker rm -f $(MARIADB_NAME)
test-mariadb:
	cd backend && DBVIEW_TEST_MARIADB='mariadb://root:p%40ss%20w%2Frd%3A1@127.0.0.1:$(MARIADB_PORT)/appdb' go test -race -count=1 ./tests/mariadb

# Tunnel tests start their own OpenSSH container on port 55438 (it forwards to the test PostgreSQL from `make pg-up`); the cloud providers use fake CLIs.
.PHONY: test-tunnel
test-tunnel:
	cd backend && DBVIEW_TEST_SSH=1 DBVIEW_TEST_PG='postgres://postgres:p%40ss%20w%2Frd%3A1@127.0.0.1:$(PG_PORT)/appdb' go test -race -count=1 ./tests/tunnel

# Quality targets (testing agent). Databases are started only when their container is not running, and never torn down.
.PHONY: dbs-up test-all test-contract fuzz bench
TEST_ENV := DBVIEW_TEST_PG='postgres://postgres:p%40ss%20w%2Frd%3A1@127.0.0.1:$(PG_PORT)/appdb' DBVIEW_TEST_MYSQL='mysql://root:p%40ss%20w%2Frd%3A1@127.0.0.1:$(MYSQL_PORT)/appdb' DBVIEW_TEST_MARIADB='mariadb://root:p%40ss%20w%2Frd%3A1@127.0.0.1:$(MARIADB_PORT)/appdb'
dbs-up:
	@docker ps --format '{{.Names}}' | grep -qx $(PG_NAME) || $(MAKE) pg-up
	@docker ps --format '{{.Names}}' | grep -qx $(MYSQL_NAME) || $(MAKE) mysql-up
	@docker ps --format '{{.Names}}' | grep -qx $(MARIADB_NAME) || $(MAKE) mariadb-up
# Everything with the race detector against the real databases; leaves the containers running.
# ./... covers tests/cli, settings, query, runtime, mcp, approval and the rest. The SQL Server and Oracle suites join in only when
# their containers are running (make mssql-up oracle-up first; they are slow to start).
test-all: dbs-up
	cd backend && E=""; \
	docker ps --format '{{.Names}}' | grep -qx $(MSSQL_NAME) && E="$$E DBVIEW_TEST_MSSQL=$(MSSQL_URL)"; \
	docker ps --format '{{.Names}}' | grep -qx $(ORACLE_NAME) && E="$$E DBVIEW_TEST_ORACLE=$(ORACLE_URL)"; \
	env $(TEST_ENV) $$E go test -race -count=1 -timeout 30m ./...

# SQL Server (amd64 under emulation, about 45 s to start) and Oracle Free (about 2 minutes on first start) for the bridge drivers.
.PHONY: mssql-up mssql-down test-mssql oracle-up oracle-down test-oracle
MSSQL_NAME := dbview-test-mssql
MSSQL_PORT := 55436
MSSQL_URL := sqlserver://sa:DbView_Test1%21@127.0.0.1:$(MSSQL_PORT)/master
mssql-up:
	-docker rm -f $(MSSQL_NAME) >/dev/null 2>&1
	docker run -d --name $(MSSQL_NAME) --platform linux/amd64 -e ACCEPT_EULA=Y -e MSSQL_SA_PASSWORD='DbView_Test1!' -p 127.0.0.1:$(MSSQL_PORT):1433 mcr.microsoft.com/mssql/server:2022-latest >/dev/null
	@until docker logs $(MSSQL_NAME) 2>&1 | grep -q 'SQL Server is now ready for client connections'; do sleep 3; done; echo "sql server ready on $(MSSQL_PORT)"
mssql-down:
	-docker rm -f $(MSSQL_NAME)
test-mssql:
	cd backend && DBVIEW_TEST_MSSQL='$(MSSQL_URL)' go test -race -count=1 -run 'SQLServer' ./tests/jdbc

ORACLE_NAME := dbview-test-oracle
ORACLE_PORT := 55437
ORACLE_URL := oracle://dbview:DbView_Test1@127.0.0.1:$(ORACLE_PORT)/FREEPDB1
oracle-up:
	-docker rm -f $(ORACLE_NAME) >/dev/null 2>&1
	docker run -d --name $(ORACLE_NAME) -e ORACLE_PASSWORD='DbView_Test1' -e APP_USER=dbview -e APP_USER_PASSWORD='DbView_Test1' -p 127.0.0.1:$(ORACLE_PORT):1521 gvenzl/oracle-free:23-slim-faststart >/dev/null
	@until docker logs $(ORACLE_NAME) 2>&1 | grep -q 'DATABASE IS READY TO USE'; do sleep 5; done; echo "oracle ready on $(ORACLE_PORT)"
oracle-down:
	-docker rm -f $(ORACLE_NAME)
test-oracle:
	cd backend && DBVIEW_TEST_ORACLE='$(ORACLE_URL)' go test -race -count=1 -run 'Oracle' ./tests/jdbc
# Only the shared driver contract suite (PostgreSQL, MySQL, SQLite).
test-contract: dbs-up
	cd backend && $(TEST_ENV) go test -race -count=1 -run 'TestContract' ./tests/pg ./tests/mysql ./tests/sqlite
# A short fuzz pass over the guard (30 s each); long runs: go test ./tests/guard -run '^$$' -fuzz FuzzGuardPostgres -fuzztime 10m
fuzz:
	cd backend && for f in FuzzGuardPostgres FuzzGuardMySQL FuzzGuardMariaDB FuzzGuardSQLite FuzzGuardMSSQL FuzzGuardOracle; do go test ./tests/guard -run '^$$' -fuzz "^$$f$$" -fuzztime 30s || exit 1; done
# Connect time, first-row latency, 1M-row throughput and heap, as a markdown table in _plan_docs/benchmarks/.
bench: dbs-up
	scripts/bench/run.sh

# ---- Demo kit for hand testing (scripts/demo/, guide: _plan_docs/13-user-test-guide.md) ----
# make demo-up && make build-all && make run     (make run-web for a browser instead; make cli for the command line)
# Demo data lives in the existing test containers, in databases demo and demo_bad; SQLite files in .dbview-demo/ (git-ignored).
# SQL Server and Oracle are seeded too when their containers run (make mssql-up oracle-up, or DEMO_BRIDGE=1 make demo-up).
.PHONY: demo-up demo-reset demo-down demo-connections build-all run run-web cli
DEMO_DIR := $(CURDIR)/.dbview-demo
DEMO_HOME := $(DEMO_DIR)/home
DEMO_JDK := /opt/homebrew/opt/openjdk@25
DEMO_ENV := DEMO_DIR='$(DEMO_DIR)' DBVIEW_HOME='$(DEMO_HOME)' DBVIEW_JAVA_HOME='$(DEMO_JDK)' DBVIEW_BRIDGE_JAR='$(CURDIR)/backend/bin/dbview-bridge.jar' DBVIEW_DRIVERS_DIR='$(CURDIR)/backend/bridge/build/drivers'
demo-up: dbs-up
	@if [ -n "$(DEMO_BRIDGE)" ]; then \
	  docker ps --format '{{.Names}}' | grep -qx $(MSSQL_NAME) || $(MAKE) mssql-up; \
	  docker ps --format '{{.Names}}' | grep -qx $(ORACLE_NAME) || $(MAKE) oracle-up; fi
	DEMO_DIR='$(DEMO_DIR)' scripts/demo/seed.sh
demo-reset: dbs-up
	DEMO_DIR='$(DEMO_DIR)' scripts/demo/seed.sh --force
demo-down:
	DEMO_DIR='$(DEMO_DIR)' scripts/demo/down.sh
# A fresh throwaway home with a saved connection for every demo database (the passwords go to the system keychain; demo-down removes them).
demo-connections: build
	$(DEMO_ENV) node scripts/demo/connections.mjs --cli backend/bin/dbview --reset
# CLI, frontend and desktop app with the bridge jar next to it. Does not regenerate the Wails bindings (the orchestrator runs make bindings).
build-all:
	cd frontend && pnpm install --frozen-lockfile
	$(MAKE) build e2e-adapter
	PATH="$$HOME/go/bin:$$PATH" JAVA_HOME=/opt/homebrew/opt/openjdk@25 $(MAKE) -o bindings app
run:
	@test -x backend/bin/dbview-app || { echo "backend/bin/dbview-app is missing: run make build-all first" >&2; exit 1; }
	@test -d '$(DEMO_HOME)' || $(MAKE) demo-connections
	$(DEMO_ENV) backend/bin/dbview-app
# FOR TESTING ONLY: the test adapter plus the built UI on http://127.0.0.1:55460 (no login, loopback only, passwords in memory).
run-web:
	DEMO_DIR='$(DEMO_DIR)' scripts/demo/web.sh
cli: build
	@printf '%s\n' \
	  'Use the demo home so your own DBView data is not touched:' \
	  '  export DBVIEW_HOME=$(DEMO_HOME)' \
	  '  export PATH=$(CURDIR)/backend/bin:$$PATH' \
	  '  dbview --help' \
	  '  dbview connections list' \
	  '  dbview sql query demo-pg --sql "select count(*) from shop.customers"' \
	  '  dbview meta tables demo-pg' \
	  'First run make demo-connections once (it creates the home). More: _plan_docs/13-user-test-guide.md'

# ---- Desktop packaging (build/, Taskfile.yml, scripts/package*.sh; guide: README "Install") ----
# make package        bin/DBView.app for this Mac, ad-hoc signed (wails3 package runs scripts/package.sh through Taskfile.yml)
# make package-dmg    the same plus bin/DBView-<version>-<arch>.dmg
# make package-check  verifies the bundle (contents, plist, signature, bridge jar, a self-test launch)
# make package-icons  re-renders the icon files from build/appicon.svg
.PHONY: package package-dmg package-check package-icons
package:
	PATH="$$HOME/go/bin:$$PATH" JAVA_HOME="$${JAVA_HOME:-/opt/homebrew/opt/openjdk@25}" wails3 package
package-dmg:
	PATH="$$HOME/go/bin:$$PATH" JAVA_HOME="$${JAVA_HOME:-/opt/homebrew/opt/openjdk@25}" wails3 task package:dmg
package-check:
	scripts/package-check.sh
package-icons:
	PATH="$$HOME/go/bin:$$PATH" wails3 task generate:icons
