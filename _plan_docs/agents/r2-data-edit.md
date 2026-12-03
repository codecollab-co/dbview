# Status: data-edit (round 2)

Scope: edit data safely (stage, preview, commit), copy as, manual transactions, in the core, the app API and the CLI. Built for PostgreSQL, MySQL, MariaDB and SQLite; SQL Server and Oracle answer NOT_SUPPORTED for row edits. Parity rows R28, R29 and R75 are now Built (not Passing: no behaviour pass against the reference yet; the grid UI is not built).

## Done
1. **Parameter binding in the port** (shared files, add-only): `driver.Statement` is now `{SQL, Args []domain.Cell}`; `driver/args.go` has `HexBytes` and `TextArg`; pg (text args in `QueryExecModeExec`, so the server infers types), mysql and sqlite (`bindArgs`) bind them; jdbc returns NOT_SUPPORTED when args are given.
2. **`core/dataedit`**:
   - Table introspection per dialect (`Describe`): columns, defaults, identity/generated, primary key, unique keys over NOT NULL columns (partial, expression and prefix indexes excluded); views and missing tables are refused.
   - Source table of a result: from `Column.Table` (query-features) or, for a plain single-table SELECT, `ResolveSourceTable`.
   - `Coerce` turns JSON into typed cells per column type (exact big integers, decimals, booleans, dates, JSON, `\x` bytes, PG arrays, NaN/Infinity strings, `{"$default":true}`).
   - Staged change sets (update, insert, delete) with key selection (primary, unique, or chosen columns with an explicit risk acceptance), old values in the WHERE, atomic Stage, no-op detection.
   - Preview: exact SQL, bound args, a display form with values, a read-only match count per update/delete, the Guard verdict.
   - Commit: one transaction (`BEGIN IMMEDIATE` on SQLite); per row a lock-and-count query (0 or 2+ rows is CONFLICT), then the DML, then the affected-rows check; results per row (ok, rolled-back, failed, missing, skipped); idempotent second commit; history records placeholder SQL, never values.
   - Guard on everything: read-only never writes (READONLY_BLOCKED even with confirm), `ask` needs confirm, CLI and agent callers always need confirm, MCP policy applies.
   - `Apply` (open, stage, preview, optional commit) for a whole change file.
   - `CopyAs`: insert, update, delete, in, csv, tsv, json, markdown, values, with dialect quoting.
3. **`core/txn`**: `Tx` (begin, commit, rollback, savepoints, status with open-since and statement count, PG aborted state, hand-typed BEGIN/COMMIT noticed, idle timeout, rollback on close with a warning, SESSION_BUSY mapped with a hint) and `Manager` (sessions the runtime pins per connection for the CLI; Guard gating like `query.Run`; notes why a transaction is gone).
4. **App**: `app.App` gains `DataEdit` and `Txn`; console sessions carry a `txn.Tx` (`internal/app/txn.go`), statements are counted in `Execution.conclude`, `SetScope` is refused while a transaction is open, closing a session or shutting down rolls back with a `txn.rolledback` event. New services `DataEditService` (Open, SetKey, Stage, Unstage, Preview, Commit, Discard, CopyAs) and `TxnService` (Status, SetManual, Begin, Commit, Rollback, Savepoint, RollbackTo, Release); events `txn.state`, `txn.rolledback`, `dataedit.progress`. New setting `txn.idleTimeout` (default 15m).
5. **Runtime and CLI**: `runtime.RegisterTxn` (`txn.run`, `txn.control`, `txn.list`; caller forced to CLI) with Client methods; `dbview data apply --file changes.json|- [--dry-run] [--yes]` (strict decoding, exit 4 without `--yes`, failed commit keeps per-change data in the error envelope), `data copy-as`, `txn commit|rollback|status|savepoint|rollback-to|release|list`, `sql query --manual [--session]`.
6. **Docs**: `_design_docs/08-cli-and-agent-skill-design.md` (command tree and new section 10: change file format, copy-as, manual transactions), `_design_docs/09-e2e-adapter-contract.md` (3.10 DataEditService, 3.11 TxnService, three events, 3.9 trimmed), `_plan_docs/13-user-test-guide.md` section, parity rows R28/R29/R75.

## Verification (2026-12-02)
- `go vet` clean on my packages and the touched shared ones; `go vet -tags desktop ./cmd/dbview-app` clean.
- `golangci-lint --build-tags desktop` on core/dataedit, core/txn, tests/dataedit, runtime, internal/cli, internal/app, driver, tests/cli, tests/app: nothing in my files (one issue left, G304 in `tests/app/r2_queryfeatures_test.go`, query-features).
- `go test -race -count=1 ./tests/dataedit` against PostgreSQL 55433, MySQL 55434, MariaDB 55435 and SQLite temp files: 129 passing (sub)tests, 3 skips (the PG-only NaN/Infinity case on the other dialects). Covers nasty data (quotes, backslashes, emoji, bidi, 1.4 MB text, 2^53+1, NaN, timestamptz, empty vs NULL, bytes, JSON), rollback midway, two goroutines racing one row (exactly one wins), stale old value, read-only/ask/CLI/MCP modes, no-key tables, generated and identity columns, views, copy-as round trip, and the whole of `core/txn` (commit/rollback visibility, savepoints, PG aborted state, idle timeout, close warning, SESSION_BUSY with an open cursor, Manager, read-only).
- `tests/app` (SQLite): `TestDataEditStagePreviewCommit`, `TestDataEditFromAResultAndCopyAs`, `TestDataEditModes`, `TestTxnManualMode` pass with `-race`. The package-level failures left are other agents' (`TestEveryEventIsRegisteredForBindings` for the task events, `TestZZEveryMethodIsCalled` for methods of other services). Every method of my two services is called.
- `tests/cli`: `TestDataApplyDryRunApplyAndApproval`, `TestDataApplyRefusals`, `TestDataCopyAs`, `TestManualTransactionAcrossCommands` with 18 new goldens (ids and times scrubbed) pass with `-race`.

## Open
- SQL Server and Oracle: row edits are NOT_SUPPORTED (the bridge cannot bind arguments). Manual transactions and copy as work there as plain SQL but were not run against those servers.
- MySQL and MariaDB old values on text columns (char, varchar, text) are compared byte for byte plus `CHAR_LENGTH` (fixed after review; key columns keep the plain comparison). ENUM/SET and BINARY(n) padding are not special-cased.
- A cell cut by the result size limit cannot be used as an old value or copied; it is refused, not shortened.
- Staged edits live in memory per process (50 at most, dropped after an hour); a restart loses them. No `store/dataedit.go` and no migration were needed.
- No frontend: the grid edit bar, the status-bar transaction indicator and the copy-as menu do not call the new methods yet. Bindings not regenerated (`make bindings` was not to be run), so the two services and three events are not in the generated TypeScript.
- A hand-typed `BEGIN` in a console is tracked through the statement text only; a transaction opened by a script inside one statement batch is counted but not reconciled with the server.
- A manual transaction in the CLI belongs to the runtime process: `runtime stop` or an idle stop rolls it back (with a log line); there is no resume.
- Parity counts line in `04-parity-matrix.md` was not updated (other agents edit it); rows R28, R29, R75 now say Built, so Designed/Open/Built totals are off by those three.

## Files touched outside my ownership (small, add-only unless noted)
`driver/driver.go` (Statement), `driver/args.go` (new), `driver/{pg,mysql,sqlite}/query.go`, `driver/jdbc/session.go`, `core/settings/settings.go` (key `txn.idleTimeout`), `internal/app/{app,sessions,execution,executions}.go`, `internal/app/api/api.go`, `cmd/dbview-app/{main,events}.go`, `cmd/dbview/main.go`, `internal/cli/{root,runtime,sql}.go`, `runtime/txn.go` (new).

## Needs from other agents
- query-features: `domain.Column.Table/Schema/SourceName` is used as it landed (the app Open and CopyAs read it); nothing else.
- Frontend: wire the grid edit bar to DataEditService and the status bar to TxnService/`txn.*` events.
