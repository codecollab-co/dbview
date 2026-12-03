# Reviewer report (independent security review)

Scope: guard (all 6 dialects), driver read-only fences, secrets, runtime/MCP/approvals, e2e adapter, Wails surface, tunnels, SQL quoting, AI, frontend.
Method: read the code, then ran throwaway harnesses (scratchpad, not in the repo) that call `guard.Check` and the real drivers against the Docker databases (PG 55433, MySQL 55434, MariaDB 55435, SQL Server 55436, Oracle 55437). Test objects I created (tables rv_*, an OUTFILE file) were removed. `the owner's own Postgres container (port 55432)` (55432) not touched. One side effect: I ran `SET GLOBAL max_connections=300` on the MySQL and MariaDB test containers by mistake and set it back to 151.

"Confirmed" means I ran the exact input against the real server through the real driver and saw the effect. "Reading" means code reading only.

## Findings

### F1. CRITICAL, confirmed. A number token swallows the keyword after it (guard tokenizer)
`backend/core/guard/tokenizer.go:~200` (the `c >= '0' && c <= '9'` case reads digits, `.`, letters, `_`, `$` as one number token).
- SQL Server (no session-level read-only, so the guard is the only fence): `SELECT 1DELETE FROM t` is classified read; also `SELECT 1.DELETE FROM t`, `SELECT 1e1DELETE FROM t`. Ran through `driver/jdbc` with `ReadOnly=true`, agent policy `read`: guard `allow`, the jdbc second-layer re-check (same guard) `allow`, table went from 3 rows to 0. Same hole hides `EXEC(...)`, `INSERT`, `DROP`, `xp_cmdshell` calls that have no `.`/`(` neighbour, so `SELECT 1EXEC('...')` is dynamic SQL on a read-only connection.
- MySQL and MariaDB: `SELECT 1.INTO OUTFILE '/var/lib/mysql-files/x.txt'` and `SELECT 1e1INTO ...` are `read`. The server parses `1.` then `INTO`. On a read-only MySQL connection (session `TRANSACTION READ ONLY` does not fence OUTFILE) the file was written on the server. Needs the FILE privilege and a writable `secure_file_priv`; root in the test container has both. `1.FOR UPDATE` and `1.LOCK IN SHARE MODE` also pass as read.
- PostgreSQL 15 and later reject `1.into` ("trailing junk"), so PG 18 is not affected; PG 14 and older (EOL) would be. SQLite and Oracle reject or ignore it.
Fix: end a number at the first letter, `_` or `$` and lex the rest as a word (a conservative extra word only causes a false "unknown", never a bypass). Add `1DELETE`, `1.INTO`, `1e1EXEC` to the table tests for every dialect, and to the fuzzers as a mutation (digit immediately followed by keyword).

### F2. HIGH, confirmed. `--` comment ends at CR on PostgreSQL and SQL Server, the guard ends it only at LF
`tokenizer.go` line-comment branch (`strings.IndexByte(sql[i:], '\n')`).
- PG: `SELECT * --<CR>INTO rv_t2<LF>FROM rv_t` is `read` for the guard; PG creates the table. `WITH x AS (SELECT 1) --<CR>DELETE FROM rv_t<LF> WHERE true` deleted 2 rows through `driver/pg` with agent policy `read` on an `ask` connection. On a `read-only` PG connection the session fence stopped it (`cannot execute DELETE in a read-only transaction`).
- SQL Server: `SELECT 1 --x<CR>DELETE FROM rv_t<LF>SELECT 2` through the jdbc driver on a read-only connection deleted all rows.
- Not affected (checked on the server): MySQL, MariaDB (`#` and `-- ` end at LF only), Oracle (comment stayed a comment), SQLite (reading of its tokenizer, LF only).
- Note the sent text is the token range, so a comment at the very end is cut off; only a comment with a real token after it in a later line works, which is what the examples use.
Fix: for dialects `postgres` and `mssql` end `--` at `\r` or `\n`. Add CR cases to the tables and fuzz mutations (`\r`, `\f`, `\v`, NEL, U+2028 as line breaks).

### F3. HIGH, confirmed. "Second layer" read-only session is not applied to agents on `ask`/`full` connections (the doc says it is)
`core/conn/service.go:224` sets `ReadOnly: c.Mode == domain.ModeReadOnly` only. `_architecture_docs/05` section 3 step 4 says "for read-only and for any agent caller". `query.Service.Run` calls `conns.Open(ctx, c, db, schema)` with no caller, so MCP and AI agents with policy `read` on an `ask` or `full` connection get a writable session, and the guard is the only fence. F2 on PG then deletes rows with no approval (shown above). Policy `read` is supposed to mean "cannot write".
Fix: add `ReadOnly bool` (or the caller) to `Open`, and pass `ReadOnly: c.Mode == ReadOnly || caller.isAgent && policy != write-with-approval`. For an approved write (`req.Approved`) open a writable session.

### F4. HIGH, confirmed. MCP/CLI `database` argument lets an agent open any SQLite file the user can read
`conn.Service.Open` replaces `c.Database` (the file path for SQLite) with the `database` argument; `driver/sqlite` `Open` then stats and opens that path. Ran `mcp serve --stdio` with a read-only SQLite connection to `/tmp/a.db`, policy `read`: `run_query {"database":"/tmp/other.db","sql":"select * from t"}` returned the rows of the other file; `list_tables` also works. Any browser cookie store, chat database or password-manager DB the user can read is reachable by an agent. Error text also confirms file existence. For `ask`/`full` SQLite connections the other file is opened read-write. Violates the "file paths only from user picks" rule.
Fix: for `FileBased` types ignore or reject a non-empty `database` override (reject in `conn.Service.Open` and in the MCP tools); keep the explorer's catalog switch for server databases only.

### F5. MEDIUM, confirmed. `SET NAMES gbk` is a "read" and desynchronises the guard's string scanning from MySQL/MariaDB
`classify_mysql.go` `classifyMySQLSet` allows `SET NAMES <anything>`, `SET CHARACTER SET <anything>`. After `SET NAMES gbk` the server reads `0xBF 0x5C` as one character, so `\'` no longer escapes. Ran as CLI caller on a read-only MySQL connection (guard checks statements, one session runs both): `SET NAMES gbk; SELECT '<0xBF>\' INTO OUTFILE '/var/lib/mysql-files/gbk.txt' -- '` -> guard `read read`, file written. Agents cannot (one statement per call, new session per call), so this is for CLI and UI callers, but it defeats the read-only promise for them and for an agent that has a shell.
Fix: allow only `utf8`, `utf8mb3`, `utf8mb4`, `latin1`, `ascii`, `binary` in `SET NAMES`/`CHARACTER SET`/`CHARSET`; everything else admin.

### F6. MEDIUM, reading. Approval is not bound to database and schema
`core/approval/approval.go` `Consume` compares only connection id and SQL; `Approval.Database` and `Schema` are stored but ignored, and the UI card (`ApprovalCard.tsx`) does not show them. An agent approved for `DELETE FROM t` (while the user thought of schema `scratch`) can call `run_query` with the same SQL and a different `database` or `schema` and the approval is accepted. Fix: add database and schema to the `Consume` comparison and show them on the card and in the CLI prompt.

### F7. MEDIUM, reading. The approve prompt prints agent-controlled SQL raw (terminal and bidi spoofing)
`internal/cli/approvals.go` builds the confirmation message with `p.SQL` unescaped; `oneLine` (used in `approvals list`) escapes only `\r \n \t`, and cuts at 60 characters. ANSI escapes (cursor up, erase line) in a SQL comment can overwrite the lines the person reads; bidi overrides do the same in the UI `<pre>`. The exact approved text is still what runs, so what the person reads can differ from what they approve. Fix: render control characters (0x00-0x1F except newline and tab, 0x7F, U+202A-202E, U+2066-2069, U+200B-200F) as visible `\xNN`/`\u{...}` in CLI and UI; mark such statements in the card.

### F8. MEDIUM, confirmed. Password follows a changed host (retargeting a saved password)
`connections update <name> --host evil` (no re-entry needed; only a mode change needs `--yes`), `ConnectionService.TestConnection` with `id` plus a new host (`internal/app/api/connection.go`: `c.SecretRef = stored.SecretRef`), `Import --on-conflict replace` ("its password stays"), `SaveConnection` with the secret absent. Any caller that can call these (an agent with a shell, a script in the webview, a shared connection file) can send the stored password to a host it chooses: pg/mysql servers can ask for clear-text or crackable challenges. Fix: clear or require re-entry of the secret when host, port, user, database type or tunnel settings change; require `--yes` on the CLI; for replace-on-import drop the stored secret when host or user differ.

### F9. MEDIUM, confirmed. MCP error bodies leak host:port (and key file paths)
`mcp/tools.go` `toolError` copies `Detail`. Ran `run_query` on a connection whose server is down: `{"error":{"code":"CONN_FAILED","detail":"127.0.0.1:1",...}}`, while `get_connection` hides host and port on purpose. `tunnel/ssh.go` `loadKey` puts the local key path in `Detail` too. Fix: strip `Detail` for MCP and AI tool errors unless the code is a validation code (field names).

### F10. MEDIUM, reading. JDBC `Options` override TLS properties and accept arbitrary driver properties
`driver/jdbc/spec.go` `build`: `for k, v := range cfg.Options { t.props[k] = v }` runs after the TLS props, and `Connection.Validate` and `Import` do not filter options. A connection (or an imported file) with `trustServerCertificate=true` silently turns `verify-full` off on SQL Server, `oracle.net.ssl_server_dn_match=false` on Oracle; other mssql/ojdbc properties load files or classes (`socketFactoryClass`, keystore/wallet paths). Fix: allow-list option keys per spec; apply TLS props last.

### F11. LOW-MEDIUM, confirmed. Functions with side effects that are missing from the lists run as "read" even on read-only connections
PG: `pg_stat_reset()`, `pg_notify()`, `pg_advisory_lock()` ran in a `read-only` session; `pg_backup_start()` hung until timeout (starts a backup); not listed: `pg_backup_*`, `pg_start_backup`, `pg_stat_reset*`, `pg_notify`, `pg_advisory_*`, `lowrite/loread`, `brin_summarize_*`, `gin_clean_pending_list`. Oracle: `HTTPURITYPE(...).getclob()`, `DBURITYPE`, `XDBURITYPE` pass (only `DBMS_`/`UTL_` are blocked); the server attempted the call. SQL Server: `ADD SIGNATURE`, `ENABLE/DISABLE TRIGGER`, `CHECKPOINT`, `USE`, `SET IDENTITY_INSERT`, Service Broker `RECEIVE`/`SEND` are not in `tsqlScan` (they are only checked as the first word). Fix: add them to the deny lists; consider a PG allow-list for functions in read-only agent contexts.

### F12. LOW, reading. Session reused after a mode change
`ConnectionService.SaveConnection` does not close open console/metadata sessions. A console session opened in `ask` (writable) stays writable after the connection becomes `read-only`; only the guard (now current mode) fences it. Same for a changed host or password. Fix: close all sessions of the connection on save when mode, host, port, user, database or secret changes.

### F13. LOW, reading. Documented controls not implemented
- No Content-Security-Policy anywhere (`frontend/index.html`, asset handler in `cmd/dbview-app/selftest.go`). `_architecture_docs/05` section 8 says one is set. No `dangerouslySetInnerHTML`, no raw HTML, no links in the frontend, so the XSS surface found is empty today, but there is no second layer.
- `store.Open` creates the folder 0700 but the SQLite file and `-wal` get the process umask (0644 typical); the doc says 0600. The folder mode only protects when the folder was created by DBView.
- `SystemService.UIReady` writes the first 2000 characters of the page text to the log.
- `mcp/ddl.go` `quoteIdent` quotes MariaDB with double quotes (`DialectMySQL` only gets backticks), so `get_ddl` on MariaDB returns SQL MariaDB rejects. `ai/tools.go` `sample_rows` uses `LIMIT`, which SQL Server and Oracle reject.

### F14. LOW, reading. Other
- `tunnel/*`: connection fields go to `aws`, `az`, `gcloud`, `cloud-sql-proxy` as separate args (no shell), so no command injection; but there is no `--` terminator or check that a value does not start with `-`: `gcp.instance` and `gcp.instanceConnectionName` are positional, so a value like `--impersonate-service-account=x` becomes a flag (needs someone who can edit or import a connection). `tunnel.ssh.knownHosts` from options can point at any path that DBView then appends to.
- `runtime/client.go` checks the socket file owner and mode, not its folder, between `Lstat` and dial (race needs write access to the folder, so practically only if the folder was made loose).
- `mcp.ListenSocket` and `runtime.listenPrivate`: socket exists with umask permissions until `chmod 0600`; the runtime folder check covers the runtime one, `mcp serve --socket` has no folder check.
- AI loop: no limit on the number of tool calls inside one model turn; the token budget is checked after the calls. Sensitive-column masking is by output column name, so `SELECT password AS x` returns the value to the model.
- Approvals: `Request` returns an existing pending approval for the same SQL even when asked by another caller; `Approver.Wait` treats `Used` as approved. No privilege gain found, but the card shows the wrong caller.
- Approval timestamps are compared as strings (`expires_at > ?`); correct while `tsFormat` has fixed width.

## Areas checked and clean
- Guard panics: 3,000,000 random token sequences over all six dialects, no panic.
- Guard classification (read/write/DDL/admin) for PG: `SET`, `RESET`, `BEGIN READ WRITE`, `COPY`, `DO`, `CALL`, `LOCK`, CTE writes, `SELECT INTO`, `FOR UPDATE`, `dblink`/`lo_*`/`pg_read_*`/`set_config` (also quoted, `U&"..."`, schema-qualified, comments between name and paren) behaved as designed. `query_to_xml('delete ...')` is refused by PG itself. PG multi-command text is refused by pgx (extended protocol), so stacked statements cannot reach the server.
- MySQL/MariaDB: `/*! */`, `/*M! */`, `#`, `-- ` rules, `SET STATEMENT`, `ANALYZE`, `INTO OUTFILE/DUMPFILE` (plain form), `LOAD_FILE`, `GET_LOCK` are handled; multi-statement is off in the driver. Session `TRANSACTION READ ONLY` blocks DML/DDL on the real servers (error 1792).
- SQLite: tokenizer and PRAGMA allow-list read OK; `mode=ro` plus `query_only`.
- Runtime socket: folder 0700, socket 0600, bearer compared in constant time over a SHA-256, caller forced to `cli`, token not sent to a socket of another owner. MCP HTTP: loopback only, bearer token, strict argument decoding, no approve tool, approval is single use and atomic (`UPDATE ... WHERE status = ?`), SQL and connection compared exactly (database and schema excepted, F6).
- E2E adapter (`cmd/dbview-e2e`): build tag `e2e`, loopback listener check, Host header check (DNS rebinding), Origin must be a loopback host, not built by any Makefile target other than `e2e-adapter` or by CI. Any page served from another localhost port can still call it (test-only; low).
- Metadata queries use bind parameters or `quote_ident($1)`; JDBC URL parts are matched against allow-list regexes; `search_path` is quoted; paging wraps only statements the guard called `read`.
- Provider errors are scrubbed of API keys (`ai/redact.go`, Gemini key in a header); passwords never appear in `errs` messages (`Secret` marshals as `[redacted]`); `connurl.go` refuses passwords in URLs; AI context uses data blocks and Redact.
- Frontend: no `dangerouslySetInnerHTML`, `innerHTML`, `eval`, `window.open`, links, or `localStorage` except in the dev fake API.

## Top 5 to fix first
1. F1: number token swallows the next keyword (SQL Server write on read-only connection, MySQL OUTFILE).
2. F2: CR ends `--` comments on PG and SQL Server.
3. F3: read-only session for agents on `ask`/`full` connections (and make F1/F2 less deadly everywhere).
4. F4: reject the `database` override for SQLite and other file-based connections.
5. F8 and F6 together: stop the saved password following a changed host, and bind approvals to database and schema (then F7: escape control and bidi characters in what the person approves).
