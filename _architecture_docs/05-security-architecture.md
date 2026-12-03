# Security architecture

DBView holds database credentials and runs SQL written by a person or an AI. The design assumes mistakes and hostile input, not only good use.

## 1. Assets and threats

| Asset | Threat | Main defence |
|---|---|---|
| Database data | AI or script runs destructive SQL | read-only layers, approval for writes, environment labels |
| Credentials | read from disk, logs, prompts, screenshots | OS keychain, redaction, never in prompts |
| The machine | malicious JDBC driver, imported file, MCP client | explicit install, parsing with limits, token and policy |
| AI keys | leak through logs or exported settings | keychain, excluded from exports |
| App data file | copied by another process | file mode 0600, secrets not stored in it |

## 2. Secrets

- Stored in the OS keychain under service `dbview`, one item per secret id. The app database keeps only the secret id.
- If no keychain exists (headless Linux), fall back to a file encrypted with AES-256-GCM using a random key in `~/.config/dbview/key`, mode 0600, with a clear warning. Losing the key loses the secrets.
- Secrets are read just before use, held in memory only while a connection needs them, and zeroed where Go allows.
- Exports of connections never contain secrets unless the user ticks a box that says so.

## 3. The query guard (read-only and write control)

Every statement from every caller (UI, MCP, CLI, AI agent) goes through one function, `Guard.Check(ctx, caller, connection, statement)`.

1. **Split** the text into statements with the dialect tokenizer (handles quotes, comments, dollar quotes, delimiters).
2. **Classify** each: `read`, `write`, `ddl`, `admin`, `unknown`. Rules are conservative: `WITH` is `read` only if no data-changing keyword follows; `EXPLAIN ANALYZE` counts as what it explains; anything unrecognised is `unknown`.
3. **Decide** from the connection mode and caller policy:

| Connection mode | read | write | ddl / admin | unknown |
|---|---|---|---|---|
| `read-only` (default for prod) | allow | block | block | block |
| `ask` | allow | needs approval | needs approval | needs approval |
| `full` | allow | allow | allow | allow |

4. **Second layer**: for `read-only` and for any agent caller, the session is also put in a read-only transaction or session mode where the database supports it (`Capabilities.ReadOnlySession`). An agent gets a read-only session on every connection mode; only a statement a person approved opens a writable one (`query.Service.Run` passes `conn.ReadOnly()`). Metadata reads (`schema.Service`) are always read-only. A file-based connection (SQLite) refuses a `database` override, so an agent cannot open another file.
5. **Third layer**: the UI tells the user the safest option is a database account with no write rights, and the connection form offers a "test as read-only" check that tries a harmless write in a rolled-back transaction.

Agents (MCP and AI chat) can never be more permissive than the connection mode, and have their own per-connection policy (`none`, `read`, `write-with-approval`). Multiple statements in one agent call are refused.

The guard is pure code with a large table-driven test list, including injection-style inputs (comments hiding keywords, stacked statements, unicode quotes).

## 4. Approvals

Writes that need approval become a **pending action** (`core/approval`, tables `approval` and `approval_audit`) with the exact SQL, connection, caller and expiry (5 minutes). A person approves or rejects it with `dbview approvals approve <id> --yes` (the command prints the SQL first) or in the UI; editing the SQL means a new request. The prompt, the list and the UI card show the database and schema, and write control characters, ANSI sequences and bidi overrides as `\xNN` or `\u{NNNN}` (`approval.Escape`, `lib/visibleText.ts`) so the text a person reads cannot redraw itself.

- An agent that gets `NEEDS_APPROVAL` also gets an `approvalId`. It polls by calling `run_query` again with the same SQL and the id. The call runs only when the approval is approved, not expired, not used, and the connection, database, schema and SQL text are exactly those that were approved. Using it moves it to `used` in one atomic update, so it works once even under concurrent calls.
- There is no MCP tool, parameter or endpoint that approves, rejects or lists approvals. The tool input schemas are closed (`additionalProperties: false`), so `approved: true` is an unknown field and is refused.
- A write is only asked for when the Guard says `needs-approval`. A `read` agent policy or a `read-only` connection blocks it without creating a request.
- Every step (requested, approved, rejected, expired, used, refused) is an audit entry with time and actor; the run itself is in the history with caller `mcp`.
- An agent with a shell can still run `dbview approvals approve ... --yes` itself. The approval is a control against mistakes and prompt injection through tools, not against an agent that is already allowed to run commands as the user (see residual risks).

## 5. AI privacy

| Data | Sent to AI | Default |
|---|---|---|
| Table and column names, types, keys | yes, only for tables relevant to the question | on |
| Comments and descriptions | yes | off |
| Sample rows | only if switched on for that connection, with a row limit | off |
| Query results from the agent's own calls | yes, truncated | on for agent mode only |
| Passwords, keys, hosts, usernames | never | n/a |
| Local file paths | never, unless the user attaches the file | n/a |

A "what was sent" panel shows the exact prompt for each AI message. Local models (Ollama and similar) are marked as staying on the machine.

## 6. MCP and CLI

- The MCP HTTP endpoint (`/mcp`, streamable HTTP) listens on `127.0.0.1` only (a saved port, so client configs stay valid) or on an owner-only Unix socket (`mcp serve --socket`); it is off by default and is served by the runtime. `mcp serve --stdio` is started by the client itself and needs no token.
- Bearer token (32 random bytes) made by `mcp enable`, shown once there, stored in the keychain (`mcp/<hash of the data folder>`), reset with `mcp enable --reset-token`. `mcp config` prints it again inside an http client config and warns; the stdio form and the Codex http form hold no token. The SDK's localhost check rejects requests with a foreign `Host` header (DNS rebinding).
- Tool calls are rate limited (60 per 10 seconds), SQL is limited to 5 MB, a result to 1,000 rows and 256 KB, a call to 30 s by default (2 min at most). Arguments are decoded strictly: unknown fields are refused.
- Each tool call is checked by the Guard with caller `mcp` and the connection's agent policy. The policy lives in `connection.agent_policy` and starts as `none`, so no connection is visible to agents until the user runs `dbview mcp policy <connection> read` (or `write-with-approval`). `get_connection` never returns host, port, user or file path, and tool errors carry `detail` only when it names a wrong argument (`field: ...`), so a failed call does not reveal host:port or a key path.
- `explain_query` puts `EXPLAIN` (`EXPLAIN QUERY PLAN` for SQLite) in front of the statement and sends the whole text through the Guard; `ANALYZE` is refused. `get_ddl` is rebuilt from the column list and primary key until the schema service has a native DDL reader, and says so.

### The control socket (attached CLI mode)

- `runtime start` runs `dbview runtime start --foreground` detached; the runtime listens on `<data folder>/runtime/control.sock`. The folder is mode 0700 and the socket 0600; a socket left by a dead runtime is replaced, a live one or a file that is not a socket is never touched.
- Every start makes a new random token and stores it in the keychain (`runtime/<hash of the socket path>`); it is deleted on stop. Every request carries `Authorization: Bearer`; comparison is constant time.
- The client checks the socket before it sends the token: it must be a socket owned by the current user and closed to group and others. Otherwise the CLI refuses and the token never leaves the process. It also refuses a runtime with another contract version.
- A socket request always runs as caller `cli`, whatever the client claims. The socket is for the CLI only; MCP is a separate endpoint.
- Not covered: Windows has no owner or mode check (the data folder is in the user's profile), and the socket path may not exceed 100 characters.

## 7. Untrusted input

| Input | Handling |
|---|---|
| Imported connection files (other tools) | parsed with size and depth limits, never executed, secrets shown as "needs re-entry" unless decryptable by design |
| Import data files (CSV, spreadsheet, JSON) | streamed, size limit warning, formulas not evaluated |
| AI output | text only; SQL goes into the editor as a proposal, never auto-run |
| Database content | rendered as text; HTML in cells is never rendered as HTML |
| JDBC driver JARs | explicit install, hash shown |
| File paths from tools | only paths the user picked in a dialog, or inside the app folder |

## 8. Application hardening

- The webview loads only bundled assets; Content-Security-Policy (`app.ContentSecurityPolicy`, sent as a header by the asset handler and as a `<meta>` tag by the production build) forbids remote scripts, `eval` and inline scripts. Inline styles are allowed for the editor and React.
- The app database and its `-wal` and `-shm` files are created and kept at mode 0600.
- A saved password is never sent to a different target: changing host, port, user or database needs the password typed again (`conn.CheckSecretTarget`; covers save, test with an id and import with replace). Saving a changed mode, target or password closes the connection's open sessions.
- JDBC driver options are an allow-list per type (`DatabaseType.OptionKeys`); TLS and certificate properties cannot be set from a connection, and TLS properties are applied last.
- No remote content in the UI; AI answers are rendered by a Markdown renderer with raw HTML disabled.
- Navigation outside the app is blocked; links open in the system browser after a click.
- Bindings expose only the typed service methods; no generic "run any Go function".
- Dependencies are pinned with lock files and checked with `govulncheck` and `npm audit` in CI.
- Releases (if ever made) would be built from tagged source; no auto-update in v1.

## 9. Logging and diagnostics

Redaction as in `02-backend-architecture.md` section 7. The diagnostics bundle (for bug reports) excludes the app database, secrets, SQL text and result data.

## 10. Residual risks

- The guard cannot prove every vendor-specific statement is read-only; the database account remains the real boundary.
- A malicious JDBC driver runs with your user rights.
- Anyone with access to your logged-in desktop session can use the app.
- A process running as you can read the keychain tokens and the control socket, so it can use the CLI and approve its own writes. The tokens protect against other users and against remote or browser origins, not against your own account.
