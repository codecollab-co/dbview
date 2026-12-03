# Agent 2: bridge (status)

## Done

1. **Spike D** (`_plan_docs/08-spike-results.md`): sidecar answers `hello` and runs H2 queries over framed JSON-RPC. 45 ms to `hello`, 40 MB resident idle (about 100 MB after 1M rows), 29 us ping, 62 us `SELECT 1`, about 1M rows/s. JVM flags chosen by measurement. A07 confirmed in `09-architecture-decisions.md`; A08 notes SQL Server and Oracle ride the bridge.
2. **Java sidecar** `backend/bridge/` (Main, Handlers, Json; `build.sh`; 18 KB jar, no dependencies, Java 17 bytecode, built with `JAVA_HOME=/opt/homebrew/opt/openjdk@25 backend/bridge/build.sh`). The first draft (Maven, Jackson) was dropped; reasons in `_architecture_docs/04`, which is rewritten with the measured design.
3. **Go driver** `backend/driver/jdbc/`: process manager (start on first connect, idle stop after 10 minutes, restart after a crash, kill after a 5 s unanswered cancel, exit when the parent dies), framed client, `Driver`/`Session`/`Cursor` with streaming, cancel (`Statement.cancel`), timeouts, `SESSION_BUSY`, typed cells, `DatabaseMetaData` metadata, error mapping (vendor codes, then SQLState), Java search with `JAVA_MISSING` and a hint, driver jar install with pinned SHA-256 (`Bridge.InstallDriver`), `DRIVER_MISSING` with the download address, a second read-only layer (Guard rules) for drivers that ignore `setReadOnly`. Database types are `Spec` data: `jdbc.SQLServer`, `jdbc.Oracle`, `jdbc.H2`, `jdbc.HSQLDB`.
4. **Guard**: `core/guard/classify_tsql.go`, `classify_oracle.go` (default deny); tokenizer got three rules (T-SQL `]]` in brackets, Oracle `q'[...]'` strings, Oracle block comments do not nest); `DialectMSSQL` and `DialectOracle` added to `domain/dialect.go` and the dispatch switch. Tests: `tests/guard/tsql_test.go` (118 classification cases, split and hidden-write tests), `oracle_test.go` (111 cases plus split, no-nesting and hidden-write tests). `go test -race ./tests/guard` passes (all guard tests, including other agents' fuzz seeds).
5. **Registered** in `internal/app/app.go`: `jdbc.Default.Register(r, jdbc.SQLServer)` and `jdbc.Oracle` (two lines plus the import).
6. **Tests** `backend/tests/jdbc/` with `-race`: contract suite on H2 (all 18 cases that run pass, 3 skip with a reason) and HSQLDB (same), plus 15 bridge tests: Java missing, driver missing, jar missing, URL fields checked, password never in an error, unreachable server, cell types, large cells cut, metadata, transaction keywords, exit on closed stdin, crash with a call in flight, hung cancel kills the bridge, idle stop, clean stop. Real servers, gated by `DBVIEW_TEST_MSSQL` and `DBVIEW_TEST_ORACLE`:
   - SQL Server 2022 (amd64 under emulation, port 55436): contract suite passes with `-race` (18 run, paging, type round trip and large cells skip). Cell types checked against 16 SQL Server types.
   - Oracle Free 23ai (arm64, port 55437): contract suite passes except "values keep their types" (Oracle stores `''` as NULL; the suite asserts it does not). Cell types checked against 13 Oracle types.
   - Both containers are still running (`dbview-test-mssql`, `dbview-test-oracle`); remove with `docker rm -f`.
7. **Feature list**: bridge row `[x]`, SQL Server `[x]`, Oracle `[~]` (one contract case), H2 and HSQLDB `[~]` (not registered in the app; the box rule says they count only for the bridge row).

Test counts (`-race`): `./tests/jdbc` 54 passing and 11 skipped without servers (the server suites, the measurement, and the contract cases a type cannot do), 3 more server tests (SQL Server contract and types, Oracle types) pass with the environment set and the Oracle contract passes but for one case; `./tests/guard` 3,739 passing (118 T-SQL and 111 Oracle classification cases among them); lint (`golangci-lint run --build-tags desktop`) reports 0 issues on `driver/jdbc`, `tests/jdbc`, `core/guard`, `tests/guard`.

## Open

- Oracle contract: needs an "empty string is NULL" feature in `driver/contract` (see Needs). Until then Oracle stays `[~]`.
- SQL Server has no `Pager`: `OFFSET/FETCH` needs the `ORDER BY` at the end of the statement itself, which needs a token-level helper from the Guard (it is private to `core/guard`). Paged runs answer `NOT_SUPPORTED`.
- Not built: runtime download (jlink image) and the driver-install UI; the bridge jar is not embedded in the app binary (found next to the executable, in `~/.dbview/bridge/`, or by `DBVIEW_BRIDGE_JAR`; the app build needs a step that runs `backend/bridge/build.sh` and ships the jar); `meta.routines`; SSH tunnel through the bridge; Azure SQL Database type (same driver, own `Spec`); the other 23 JDBC types; the fake-driver protocol test of the first plan.
- Untested: TLS on SQL Server and Oracle (`tcps` URL), Windows login, SQL Server named instances, Oracle wallet, SYSDBA.
- PL/SQL blocks and T-SQL `GO` batches are refused by the Guard (default deny); the Guard splits at semicolons, so blocks need a block form first.
- H2 and HSQLDB are not registered in the app (no Guard dialect for them; H2 has file functions such as `CSVWRITE` that the PostgreSQL rules do not know).
- The failure-notes file `~/.claude-failures/dbview.md` is over 40 lines after my seven entries; the orchestrator should merge stale lines.

## Files touched outside my ownership

- `backend/core/domain/dialect.go` (added `DialectMSSQL`, `DialectOracle`; one-line edits)
- `backend/core/guard/classify.go` (two `case` lines in the dispatch switch), `backend/core/guard/tokenizer.go` (lexer rules: `bracketEscape`, `qQuotes`, T-SQL and Oracle branches in `rulesFor`, `skipQQuoted`)
- `backend/internal/app/app.go` (import and two register lines)
- `backend/tests/guard/mysql_test.go` (`TestUnknownDialectIsRejected` used "oracle" as its unknown dialect; now "db2")
- `_plan_docs/00-feature-list.md` (five rows), `_architecture_docs/09-architecture-decisions.md` (rows A07, A08)

## Needs from other agents

- **testing**: in `driver/contract`, compare identifiers without case (`strings.EqualFold`) or add a flag for databases that fold names to upper case (Oracle, HSQLDB, H2 by default), and add a feature for "empty string is NULL" (Oracle). My HSQLDB and Oracle tests use a shim (`foldSession` in `tests/jdbc/contract_test.go`) that lower-cases names; it can go when the suite is case-aware. Also a `Paging` feature, so SQL Server's skip reads as "unsupported: reason" instead of "no wrapper". Makefile: `mssql-up`, `oracle-up`, `test-mssql`, `test-oracle` targets using the commands below.
- **app-api / orchestrator**: ship `dbview-bridge.jar` with the app (build step), and register nothing else for the bridge; `jdbc.Default` is the shared instance. `dbview types` goldens (CLI tests) will list `mssql` and `oracle`.
- **cli**: `tests/cli` golden for `types` may need regenerating after my two registrations (the suite currently fails for another reason, `references/commands.md`).

## Docker commands used

```
docker run -d --name dbview-test-mssql --platform linux/amd64 -e ACCEPT_EULA=Y -e MSSQL_SA_PASSWORD='DbView_Test1!' -p 127.0.0.1:55436:1433 mcr.microsoft.com/mssql/server:2022-latest
docker run -d --name dbview-test-oracle -e ORACLE_PASSWORD='DbView_Test1' -e APP_USER=dbview -e APP_USER_PASSWORD='DbView_Test1' -p 127.0.0.1:55437:1521 gvenzl/oracle-free:23-slim-faststart
DBVIEW_TEST_MSSQL='sqlserver://sa:DbView_Test1%21@127.0.0.1:55436/master' DBVIEW_TEST_ORACLE='oracle://dbview:DbView_Test1@127.0.0.1:55437/FREEPDB1' go test -race -count=1 ./tests/jdbc
```

SQL Server takes about 45 s to be ready, Oracle about 2 minutes on first start. Measure the Spike D numbers again with `DBVIEW_BRIDGE_MEASURE=1 go test -count=1 -v -run TestMeasure ./tests/jdbc`.
