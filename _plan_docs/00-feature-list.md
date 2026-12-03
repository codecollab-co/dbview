# DBView feature list

Personal database client. Phase number = build order. `[ ]` = not built, `[~]` = partly built (note says what), `[x]` = built and tested.

Scope: full single-user, local-first feature set. Hosted accounts, cloud sync, teams and billing are out.

## Phase 1: connect, browse, query

- [~] Connections: create, edit, test, close, group, reorder, colour per connection (core and CLI: create, list, get, test, delete; update is in the core but has no CLI command; colour is stored; no UI)
- [~] SSH tunnel with password or key (done and tested against OpenSSH in Docker, with trust prompt, changed-key refusal and reconnect; no UI or CLI flags to set it yet); advanced driver properties; SSL/TLS
- [~] Driver interface; PostgreSQL, MySQL, MariaDB, SQLite first (interface, registry, PostgreSQL, MySQL, MariaDB and SQLite done: metadata, queries, cancel, read-only)
- [~] Object tree: databases, schemas, tables, views, functions, procedures, triggers; search; pin tables (PostgreSQL databases, schemas, tables, views, sequences and column detail via CLI; no UI)
- [ ] SQL editor: tabs, completion, hover info, parameter hints, format, run, cancel
- [ ] Transactions: auto-commit or manual mode with commit, rollback and an open-transaction warning on close
- [~] Saved queries and execution history (execution history stored and listed via CLI `history list`; saved queries and search come later)
- [ ] Text-file workspace: add local folders of SQL files to the tree; open, edit, reveal in Finder, open in terminal
- [~] Environment label per connection (dev, test, prod, custom) and operation log of what ran (label stored; operation log written for every statement, including blocked ones)
- [ ] Result grid: multiple result tabs, pinning, local filter, row count, large-value viewer and download
- [ ] View DDL
- [~] Read-only by default; production connections visibly marked (Guard, read-only server session and approval flow done and tested; UI marking comes with the UI)
- [~] Passwords and API keys in the OS keychain (connection passwords done; API keys come with AI)

## Phase 2: JDBC bridge, terminal and MCP

- [x] JDBC bridge: separate Java process, started only when needed (sidecar in `backend/bridge`, Go driver `driver/jdbc`; the shared contract suite passes on H2 and HSQLDB with -race, and on SQL Server 2022 and Oracle Free 23ai in Docker, except the one Oracle case noted below; Java check with a clear error, driver jar install with pinned checksum; no runtime download, no driver-install UI yet)
- [ ] Terminal in main tabs, bottom or right panel; shell and theme settings; confirm before close
- [~] MCP server with access token and copy-config; allowlist and read-only/write modes (stdio and loopback HTTP server, token, `mcp config`, per-connection policy, write approvals: done and tested against SQLite and PostgreSQL; the Settings screen comes with the UI)
- [~] CLI: manage connections, read metadata, run queries with paging, JSON output envelope, dry-run and confirm flags, shell completions, logs
- [ ] Agent skill bundle for Claude Code and Codex, installable by the CLI
- [~] Background runtime (core without a window) that keeps tunnels and sessions between CLI commands (control socket, token, `runtime start/stop/status`, Go client done and tested; the CLI switching to attached mode, and session reuse and tunnels inside the runtime, are still open)
- [ ] App lifecycle commands: start, stop, restart, status

## Phase 3: AI

- [ ] Bring your own model (Claude, other hosted providers, local); add, test, delete configs
- [ ] Chat with database context, streaming, file attachments, session history
- [ ] Text to SQL, explain, optimise, convert, generate CRUD
- [ ] Insert into editor with accept or reject
- [ ] Suggested fix on query errors
- [ ] AI table creation, column annotation, chart generation, questions over spreadsheet files
- [ ] Agent mode: skills, external MCP servers, file and terminal tools, with approval
- [ ] AI workspace: full-page chat with history search, reasoning view, tool-call view, table picker (up to 8), pin an answer to a console, charts inside chat
- [ ] AI presets: saved system prompts and personas

## Phase 4: manage data and schema

- [ ] Edit rows: add, delete, revert, preview pending SQL, submit
- [ ] Copy as INSERT, UPDATE or IN list
- [ ] Table designer: columns, indexes, keys, SQL preview
- [ ] Create, alter, delete database and schema (type the name to confirm)
- [ ] Rename, copy (structure, or structure and data), truncate, delete tables
- [ ] Create and edit views; inspect and run routines; migrate routines
- [ ] Users and grants with SQL preview
- [ ] Active transactions
- [ ] Redis key browser: list and tree views, edit values, expiry
- [ ] Generate Java class from table

## Phase 5: move and compare

- [~] Import CSV, spreadsheet, JSON: preview, column mapping, date and number formats, templates, duplicate and error policy (built in the core, app API and CLI on PostgreSQL, MySQL, MariaDB and SQLite: preview, mapping, formats, policies, dry run, rejects file, resume; no mapping templates and no screen yet)
- [x] Import options: duplicate-key policy (skip, replace, fail) and a fast bulk mode
- [x] Export CSV, XLSX, INSERT SQL, structure, structure and data
- [x] Run SQL file
- [~] Background task centre: progress, logs, cancel, resume, artifacts (the durable task engine, `TaskService`, `task.*` events and `dbview tasks` are built; no screen yet)
- [ ] Schema compare and sync
- [ ] ER diagrams with saved positions
- [ ] Import connections from DBeaver, Navicat, DataGrip; export own connections

## Phase 6: dashboards

- [ ] Dashboards: create, edit, export as image, refresh schedule
- [ ] Presentation mode for dashboards
- [ ] Charts from query results: bar, line, area, pie, scatter, funnel, waterfall, histogram, combo, word cloud, table; pin to dashboard

## Phase 7: clouds (DBView requirement)

- [~] AWS (Session Manager, RDS IAM auth): built, tested with fake CLIs; real run pending (`12-aws-real-run.md`)
- [~] Azure (Bastion, Entra ID auth): built, tested with fake CLIs only
- [~] Google Cloud (Cloud SQL Auth Proxy, IAP): built, tested with fake CLIs only; IAP reaches a VM port, not another host
- [~] Oracle Cloud (Bastion): built, tested with fake CLIs only (session create, wait, delete); the SSH leg is the tested SSH code

## Databases

All 68 are required. The route is the plan and each one still has to be proven.

A database counts as supported when connect, browse and query pass against a real server. Mark the box then.

### PostgreSQL driver (15)

- [ ] PostgreSQL
- [ ] CockroachDB
- [ ] Redshift
- [ ] GaussDB
- [ ] TimescaleDB
- [ ] YugabyteDB
- [ ] Greenplum
- [ ] Greengage
- [ ] Apache Cloudberry
- [ ] EDB Postgres Advanced Server
- [ ] CrateDB
- [ ] QuestDB
- [ ] Materialize
- [ ] RisingWave
- [ ] Yellowbrick

### MySQL driver (8)

- [~] MySQL (8.0 tested: connect, metadata, typed values, streaming, cancel, timeout, read-only; no SSH tunnel, no DDL view yet)
- [x] MariaDB (11.8 tested: the shared contract suite with -race, sequences, system-versioned tables, RETURNING, max_statement_time; own Guard dialect; no SSH tunnel, no DDL view, no index list yet)
- [ ] TiDB
- [ ] OceanBase
- [ ] Doris
- [ ] StarRocks
- [ ] MySQL NDB Cluster
- [ ] GreptimeDB

### SQL Server driver (2)

- [x] SQL Server (2022 in Docker through mssql-jdbc: the shared contract suite passes with -race, 18 of 21 cases run and 3 skip with a reason; own Guard dialect; no paging wrapper yet, so paged runs answer NOT_SUPPORTED; TLS, Windows login and named instances untested)
- [ ] Azure SQL Database

### Own native driver (18)

- [~] SQLite (3.54 through `modernc.org/sqlite`, pure Go: open a file, metadata, typed values, streaming, cancel, read-only by `mode=ro`; no create-new-file, no ATTACH browsing yet)
- [~] Oracle (Free 23ai in Docker through ojdbc17: the shared contract suite passes except "values keep their types", which assumes an empty string is not NULL and Oracle stores it as NULL, so the box stays open until the suite has a flag for it; own Guard dialect; PL/SQL blocks are refused; TLS untested)
- [ ] ClickHouse
- [ ] MongoDB
- [ ] Redis
- [ ] Elasticsearch
- [ ] DuckDB
- [ ] Snowflake
- [ ] BigQuery
- [ ] Trino
- [ ] Presto
- [ ] TDengine
- [ ] Databend
- [ ] Vertica
- [ ] SAP HANA
- [ ] Firebird
- [ ] Apache IoTDB
- [ ] TimechoDB

### JDBC bridge (25)

- [ ] Db2
- [ ] Db2 for IBM i
- [~] H2 (runs inside the bridge for the bridge tests and passes the contract suite there; not registered in the app: the Guard has no H2 rules yet)
- [~] HSQLDB (same: bridge tests only; its sessions need a name-case shim in the test because it folds names to upper case)
- [ ] Apache Derby
- [ ] Hive
- [ ] Apache Spark
- [ ] Apache Kylin
- [ ] Informix
- [ ] Teradata
- [ ] openGauss
- [ ] Kingbase
- [ ] Vastbase
- [ ] OceanBase Oracle mode
- [ ] DM
- [ ] GBase 8s
- [ ] OSCAR
- [ ] SunDB
- [ ] XuguDB
- [ ] YashanDB
- [ ] Altibase
- [ ] InterSystems IRIS
- [ ] NuoDB
- [ ] MonetDB
- [ ] DolphinDB

Also required: custom driver upload and adding a JDBC database by configuration.

Drivers: vendor JARs are never committed to this repo. Download on demand, or the user uploads them.

## App-wide

- [ ] Command bar and editable keyboard shortcuts
- [ ] Light, dark and follow-OS themes; accent colour; fonts
- [ ] Network proxy settings
- [ ] Watermark option
- [ ] Languages: English first, others later
- [ ] Update check

## Not verified

Derived from a read-through of interface labels and API routes on 2026-12-01, not from running a reference app. Expect gaps in small behaviours.
