# Driver and dialect architecture

How 68 database types sit behind one interface. Detail of types is in `_design_docs/02-backend-lld.md`.

## 1. Three separate ideas

| Idea | Question it answers | Where |
|---|---|---|
| **Driver** | How do I talk to the server? (connect, run, cancel, fetch) | `driver/<family>/` |
| **Dialect** | How does this database write SQL? (quoting, paging, types, DDL, system catalogs) | `dialect/<name>/` |
| **Capabilities** | What can this database do? (transactions, schemas, explain, cancel, read-only session) | declared by each database type |

A database type (for example TimescaleDB) is a **driver family + dialect + capabilities + defaults** entry in the Registry. TimescaleDB reuses the PostgreSQL driver and dialect with its own display name, port and small overrides.

## 2. Registry

```go
type DatabaseType struct {
    ID           string         // "timescaledb"
    Name         string         // "TimescaleDB"
    Family       Family         // postgres | mysql | mssql | native | jdbc
    DriverID     string         // which driver implements it
    Dialect      dialect.Dialect
    Caps         Capabilities
    Defaults     ConnDefaults   // port, user, sample url, default database
    Hierarchy    []ObjectLevel  // [database, schema] or [database] or [schema]
    Model        DataModel      // relational | keyvalue | document | search
}
```

The 68 entries are listed in `_plan_docs/00-feature-list.md`. Adding a database is one registry entry, plus a driver only if no family fits.

## 3. Families

| Family | Types | Driver |
|---|---|---|
| postgres | 15 | `pgx`; differences (CockroachDB, Redshift, GaussDB, ...) are dialect and capability overrides |
| mysql | 8 | `go-sql-driver/mysql` |
| mssql | 2 | `go-mssqldb` |
| native | 18 | one adapter each (Oracle, SQLite, MongoDB, Redis, ...) |
| jdbc | 25 | the Java bridge, see `04-jdbc-bridge-architecture.md` |

A family member that does not work with the family driver (for example a PostgreSQL-compatible server with a non-standard login) is moved to `jdbc` by changing one registry field. Nothing else changes.

## 4. Capabilities

Booleans and small enums. The UI and guard read them; nothing branches on database name.

`Transactions, Schemas, Catalogs, Explain, CancelStatement, ReadOnlySession, MultiStatement, ReturningClause, PagingStyle (limit | offset-fetch | rownum | top | none), IdentifierCase, SupportsDDLInTransaction, SupportsComments, SupportsRoutines, SupportsTriggers, SupportsViews, UserAdmin, ImportBulk (copy | multi-insert | none)`.

## 5. Dialect

Pure functions, no I/O, fully unit-testable.

```go
type Dialect interface {
    QuoteIdent(string) string
    QuoteString(string) string
    Paginate(sql string, limit, offset int) (string, bool) // false if cannot wrap
    TypeName(ColumnType) string
    BuildCreateTable(TableDesign) []string
    BuildAlterTable(old, new TableDesign) []string
    BuildInsert / BuildUpdate / BuildDelete(...)
    DropStatement(ObjectRef) string
    Tokenizer() Tokenizer          // for statement splitting and kind detection
}
```

Everything that builds SQL from user data goes through `QuoteIdent` and parameters. No string concatenation of identifiers anywhere else.

## 6. Metadata

Drivers return a normalised model; the dialect-specific catalog queries live inside the driver.

```
Catalog? → Schema? → Table | View | Routine | Trigger | Sequence
Table → Column*, Index*, Key* (primary, foreign, unique, check), Stats
```

Reads are lazy: `ListCatalogs`, `ListSchemas`, `ListObjects(kind, page)`, then `GetTable` on demand. Results are cached per connection with a version counter; `RefreshMetadata` bumps it.

## 7. Row values

Rows travel as typed cells so the grid can render and edit correctly:

| Kind | Wire form | Note |
|---|---|---|
| null, bool, float | JSON native | |
| int | JSON number if within ±2^53, else string | avoids silent loss |
| decimal | string | never a float |
| text | string, truncated at 64 KB with `truncated: true` | full value via `GetCellValue` |
| bytes | length + first 256 bytes in hex | download via `GetCellValue` |
| time, date, timestamp | ISO 8601 string with the column's zone rule | |
| json, xml, array, other | string | typed by column type name |

## 8. Non-relational models

`DataModel` drives which UI opens. Redis uses the key-value API (scan, get, set, ttl). MongoDB and Elasticsearch are queried in their own JSON query language through the same `Execute`; the grid shows documents as rows with a JSON detail panel. SQL-only features (DDL builder, import by column) are disabled by capability, not by name checks.

## 9. Testing rule

Measured rules from Spike C (`_plan_docs/08-spike-results.md`): pgx connections use `CancelRequestContextWatcherHandler` so a cancelled query keeps its connection; the pgx default closes it. Every type is mapped to a typed cell by an explicit table (no fallback to text); JSON is read as raw text; int64 beyond 2^53 and decimals are sent as strings.

**Measured rules from the MySQL driver** (`driver/mysql`, tests in `tests/mysql`, MySQL 8.0):
- The library's own context cancellation closes the connection, as pgx's default does. The driver gives the library a context that never ends and watches the caller's context itself: on cancel it sends `KILL QUERY <id>` from a second connection. The connection stays usable. The watcher is stopped, and any kill in flight waited for, before the session is released, so a late kill cannot hit the next statement (tested 20 times in a row).
- `KILL QUERY` makes `SLEEP()` return 1 instead of failing, so the statement "succeeds". The cursor therefore remembers that a kill was sent and reports the cancel or timeout even when the server returned no error.
- Multi-statement mode stays off; the server itself refuses stacked statements (second layer behind the Guard).
- At open the session's `sql_mode` loses `NO_BACKSLASH_ESCAPES` and `ANSI_QUOTES`. With either one the server would read strings and identifiers differently from the Guard's tokenizer. Tested by setting both globally and checking the session.
- Read-only sessions run `SET SESSION TRANSACTION READ ONLY`; the server then refuses writes with error 1792 (`READONLY_BLOCKED`). The Guard blocks `START TRANSACTION READ WRITE` and `SET ... TRANSACTION`, the ways to undo it.
- Results use the text protocol (`sql.RawBytes`), so decimals, dates and times keep the server's own text. An unsigned `BIGINT` above int64 becomes an exact decimal cell. Binary values are shown in hex like PostgreSQL's `\x` form. NULL and the empty string stay different.
- MySQL has no level between a database and its tables: `Schemas()` returns the database itself as the one schema, and there are no sequences.
- A join of several copies of a table (`FROM a, b, c, d`) is not streamed by the MySQL 8.0 server (it stayed "executing" with no header for over a minute), and a recursive CTE is materialised. Tests of huge streams use a real table scan.
- `SELECT 1/0` is NULL with a warning, not an error, in MySQL.

**Measured rules from the SQLite driver** (`driver/sqlite`, tests in `tests/sqlite`, SQLite 3.54 through `modernc.org/sqlite` 1.64; the tests need no server):
- A connection is a file. The path is checked first (missing is `NOT_FOUND`, a folder is `INVALID_ARGUMENT`, a text file is `CONN_FAILED`) and DBView never creates a database by accident. The path goes into a `file:` URI with proper escaping, so `?`, `#`, `%` and spaces in a path work.
- Read-only has three layers: the Guard, `mode=ro` on the open (the library refuses writes, error `SQLITE_READONLY`, mapped to `READONLY_BLOCKED`), and `PRAGMA query_only`. Tested: with `query_only` switched off by hand the file still refuses writes. Read-write sessions turn `foreign_keys` on, as most tools do, and set a 5 s busy timeout.
- Cancel: the library interrupts a statement through its context only until the first row is ready. A later step (a selective scan that finds its second row after seconds) cannot be interrupted: a cancel 300 ms in was answered after 74 s in the first measurement. The cursor therefore reads on its own goroutine and, when the context ends, returns `CANCELLED` or `TIMEOUT` after a 250 ms grace period while the step finishes in the background. The session reports `SESSION_BUSY` until it has, and `Close` never blocks. The CPU keeps working until the step ends; there is no way to stop it in this library (an upstream or driver change would fix it).
- Values are typed by what is stored, not by the column's declaration: integers, floats, text, blobs (hex, like the other drivers), NULL. The column kind is only a hint from SQLite's affinity rules. The library turns text in `DATE`, `DATETIME` and `TIMESTAMP` columns into a time, so the original text form is lost; times are shown in SQLite's own style (date only at midnight UTC), which can differ from what is stored.
- Metadata: one catalog (the file's path, which opens the same file again), schemas are the attached databases (`main`, `temp` marked system), tables and views come from `pragma_table_list` (virtual tables count as tables; `sqlite_*` and shadow tables are hidden), columns from `pragma_table_xinfo` (generated columns included, hidden virtual-table columns not), the primary key in key order. No sequences. An unknown schema is `NOT_FOUND`.
- Errors are mapped from SQLite's result codes: busy or locked, read-only, interrupt, constraint, cannot-open or not-a-database while opening; the generic code 1 is split by message into `NOT_FOUND` (no such table, column or schema) and `SYNTAX_ERROR`.

**Measured rules from the MariaDB driver** (`driver/mariadb`, tests in `tests/mariadb`, MariaDB 11.8, `make mariadb-up`, port 55435):
- One session implementation, two types. MariaDB speaks the MySQL protocol and `go-sql-driver/mysql` works unchanged, so `driver/mariadb` is a 10-line wrapper: `mysql.Driver{MariaDB: true}` plus its own `DatabaseType` (id `mariadb`, dialect `mariadb`). Cancel (`KILL QUERY` from a second connection), read-only (`SET SESSION TRANSACTION READ ONLY`, error 1792), the multi-statement refusal and paging are shared and passed the whole contract suite unchanged. The reference app does the same (its MariaDB plugin extends its MySQL one and adds value processors).
- What differs, and where it is handled: sequences are rows of `information_schema.TABLES` with `TABLE_TYPE = 'SEQUENCE'` (listed as `KindSequence`); a system-versioned table has `TABLE_TYPE = 'SYSTEM VERSIONED'` (the MySQL query for `BASE TABLE` would hide it) and its primary key in `KEY_COLUMN_USAGE` carries a hidden `row_end` column, which is dropped; `COLUMN_DEFAULT` is SQL text (`'x'`, `current_timestamp()`) and the word `NULL` means no default; `max_statement_time` ends a statement with error 1969 (mapped to `TIMEOUT`); an unknown sequence is error 4091 (`NOT_FOUND`).
- `sql_mode ORACLE` is removed from the session with the two modes MySQL already drops: it turns on `ANSI_QUOTES` and makes `BEGIN` open a compound block. The Guard also refuses `BEGIN` followed by anything but `WORK`.
- JSON columns are `LONGTEXT` on the wire, so a JSON value arrives as text (the contract harness lists JSON as unsupported with this reason). Index and foreign-key lists are not in the metadata model yet (`TableDetail` has columns and the primary key only).
- Measured on the server, each now a Guard rule: `SET STATEMENT tx_read_only=0 FOR DELETE ...` deletes from a read-only session (the session flag is not a fence, the Guard is); `ANALYZE DELETE` and `ANALYZE UPDATE` run the statement (`ANALYZE TABLE` is maintenance); `EXPLAIN SELECT * FROM t WHERE a = NEXTVAL(s)` and `SHOW TABLES WHERE NEXTVAL(s) > 0` advance the sequence, so EXPLAIN and SHOW are scanned for calls too (MySQL gets the same scan); `NEXTVAL` is refused in a read-only transaction by the server; `EXPLAIN ANALYZE` is a syntax error (kept conservative); `/*M!100100 ... */` and `/*!50000 ... */` run, `/*m!` and `/* !` do not; `DELIMITER` is a client command, the server answers with a syntax error.
- MariaDB Guard rules (`classify_mariadb.go`, 259 cases in `tests/guard/mariadb_test.go`, fuzzed): lexing is MySQL's. A version comment (`/*!`, `/*M!`) makes the statement `unknown` whatever the number, because expanding it would need the server version. `NEXTVAL(s)`, `NEXT VALUE FOR s`, `s.NEXTVAL` and `SETVAL` are writes (`LASTVAL`, `PREVIOUS VALUE FOR` and `SELECT * FROM s` are reads); `INSERT/DELETE/REPLACE ... RETURNING` and `DELETE HISTORY` are writes; `CREATE/ALTER/DROP SEQUENCE` and `WITH SYSTEM VERSIONING` are DDL; `FOR SYSTEM_TIME` is a read. `ANALYZE [FORMAT=JSON] stmt` counts as `stmt`; `HANDLER` is a read; `BACKUP`, `KILL`, `INSTALL`/`UNINSTALL SONAME`, and `CREATE FUNCTION ... SONAME` are admin, as are `LOAD_FILE`, `INTO OUTFILE/DUMPFILE`, `MASTER_GTID_WAIT` and `SPIDER_*` calls. `SET STATEMENT name=value[, ...] FOR stmt` is read only when every name is on a short list (`max_statement_time`, `sql_select_limit`, `time_zone`, `lock_wait_timeout`) and the assignments are plain `word = one token`; the result is the worse of that and `stmt`. Anything else (a `FOR` inside a value, a parenthesis, a missing part) is `unknown`. `EXECUTE IMMEDIATE`, `PREPARE`, `SIGNAL` and `GET DIAGNOSTICS` stay `unknown`.

**Guard dialects.** `domain.Dialect` (postgres, mysql, mariadb, sqlite) is carried by `driver.DatabaseType` and chosen per connection. The tokenizer rules differ per dialect (`#` comments, `-- ` needing whitespace, backslash escapes, `"` as a string, backtick identifiers, no dollar quotes, comments that do not nest) and `/*! ... */` executable comments make the statement `unknown`, because the server runs their contents. A bare `--` at the very end of the input is read as two minus signs, not a comment, so a statement text always lexes the same alone as it did inside the whole input. MariaDB reuses the MySQL lexer and the shared MySQL rules, with its own rules on top (see above).

**SQLite Guard rules.** Quoting: `'` strings and `"`, backtick and `[name]` identifiers, no backslash escapes, no `#` comments, comments do not nest, `--` needs no space. Classification: `SELECT`, `VALUES`, `WITH` (by its final verb), `EXPLAIN` (never runs the statement) and transaction control are reads, except `BEGIN IMMEDIATE` and `BEGIN EXCLUSIVE`, which take the write lock and count as writes. `ATTACH`, `DETACH`, `VACUUM` (also `INTO` a file), `REINDEX`, `ANALYZE` and any `PRAGMA` that sets a value are admin; a `PRAGMA` is a read only when it is on a short allow-list and used in a reporting form (`PRAGMA table_info(t)`, `PRAGMA page_size`). `load_extension`, `readfile`, `writefile` and `edit` as functions are admin. Known limit: a `CREATE TRIGGER` body splits at its inner semicolons; the first part is still DDL, so it is blocked in read-only mode.


Every driver family must pass the **contract suite** (`driver/contract`, built; PostgreSQL, MySQL, MariaDB and SQLite pass every check): connect, bad password, ping, metadata walk, type round trip, 100k-row stream, cancel in the middle, paging, transaction commit and rollback, read-only session. A database type may be ticked as supported only when its suite passes against a real server of that type.
