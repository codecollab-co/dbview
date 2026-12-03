# Agent report: mariadb

## Done
- Design (measured on `mariadb:11`, 11.8.10, port 55435): MariaDB reuses the MySQL session. `driver/mariadb` is a thin wrapper (`mysql.Driver{MariaDB: true}` plus its own `DatabaseType`, dialect `mariadb`). The Guard gets its own dialect, because the MariaDB-only rules cannot live in the MySQL set.
- `driver/mysql`: `Driver{MariaDB bool}`; sequences (`TABLE_TYPE='SEQUENCE'`), system-versioned tables (`'SYSTEM VERSIONED'`, hidden `row_end` dropped from the key), default text (`NULL` = none), `sql_mode ORACLE` stripped, errors 1969 (timeout) and 4091 (unknown sequence). MySQL behaviour unchanged (its suite still passes).
- Guard: `DialectMariaDB`, `core/guard/classify_mariadb.go`; shared MySQL code made dialect-aware (`classifyMySQLFamily`, `mysqlFamily`). Rules: version comments `/*!` and `/*M!` = unknown; `SET STATEMENT` (strict parse, allow-list, else admin); sequences are writes in every spelling; `ANALYZE stmt` = stmt; `HANDLER` read; `BACKUP`, `KILL`, `INSTALL SONAME`, `CREATE FUNCTION ... SONAME` admin; `RETURNING` write; `FOR SYSTEM_TIME` read; `EXPLAIN` and `SHOW` scanned for function calls (also fixes MySQL); `BEGIN <anything>` unknown.
- Findings that changed the design: `SET STATEMENT tx_read_only=0 FOR DELETE` deletes from a read-only session; `ANALYZE DELETE` deletes; `EXPLAIN SELECT .. WHERE a = NEXTVAL(s)` and `SHOW TABLES WHERE NEXTVAL(s)>0` advance the sequence. `/*m!` and `/* !` are plain comments, `DELIMITER` is a syntax error.
- Tests: `tests/guard/mariadb_test.go` 259 classification cases, split cases, 50 bypass attempts (read-only blocks, ask asks), fuzz (60 s, 6.8M runs, clean). `tests/mariadb`: contract suite (-race) 48 checks pass, 1 skip (JSON: LONGTEXT on the wire, declared in the harness), 1 skip (OpenMissing, as for MySQL); 12 MariaDB tests pass. `make test-mysql`, `tests/guard`, `tests/domain`, `tests/conn`, `tests/query` pass. `go vet`, `golangci-lint --build-tags desktop` clean on my packages.
- Makefile `mariadb-up`, `mariadb-down`, `test-mariadb`; registered in `internal/app/app.go`; feature list ticked (MariaDB, and the driver line); architecture doc 03 has a MariaDB section.

## Open
- Index and foreign-key lists: `domain.TableDetail` has columns and the primary key only, so there is nothing to fill; add fields (all drivers) then read `STATISTICS` and `REFERENTIAL_CONSTRAINTS`.
- JSON cells are text (go-sql-driver does not request MariaDB's extended metadata, which names the JSON type).
- Version comments are always `unknown`; expanding them by server version would let `/*!999999 ... */` count as a comment. Not worth the risk.
- Not tested: MariaDB 10.x (only 11.8), TLS, Oracle-mode packages, Spider/CONNECT engines. Parity rows R11 and R78 (database type list) unchanged: they stay Designed until the app-api list is built.

## Files touched outside my ownership
- `backend/driver/mysql/mysql.go`, `meta.go` (MariaDB flag and differences above); `backend/core/guard/classify.go`, `classify_mysql.go`, `tokenizer.go` (dialect dispatch, MariaDB function rules, `mysqlFamily`; EXPLAIN/SHOW scan and `SONAME`/DEFINER-window fixes also apply to MySQL); `backend/core/domain/dialect.go`; `backend/internal/app/app.go` (2 lines); `Makefile`; `_plan_docs/00-feature-list.md`.

## Needs from other agents
- testing: `contract` treats "MariaDB" as the MySQL flavor and expects JSON cells; my harness skips that case through `Unsupported[JSON]`. Add a MariaDB type list (sequence, versioned table) if wanted.
- bridge: `classify.go` dispatch and `funcRulesByDialect` are edited by two of us; re-read before editing.
- orchestrator: `go vet ./...` currently fails in `store/ai.go` (undefined `notFound`), not my package.
