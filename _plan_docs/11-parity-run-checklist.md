# Parity run checklist

Generated from `04-parity-matrix.md` (94 rows). Use it for the behaviour pass described in `03-parity-check-plan.md` section 2. Rows move to *Passing*, *Exception* or *Open* only after the steps below were run in both apps. Record results in `_plan_docs/parity-runs/<phase>.md` in neutral wording (no reference strings, no screenshots in the repo; evidence stays in `the local reference folder (not published)/`).

## 1. Setup (once per run)

1. Install the reference app and CLI for personal use only. Note both versions and the DBView commit.
2. Start the shared databases: `make dbs-up` gives PostgreSQL 55433, MySQL 55434, MariaDB 55435. Point both apps at the same server and database (`appdb`), same user.
3. Load the shared seed into PostgreSQL (psql or either app):

```sql
CREATE TABLE customers (id int PRIMARY KEY, name text NOT NULL, note text);
CREATE TABLE orders (id int PRIMARY KEY, customer_id int REFERENCES customers(id), total numeric(12,2), placed timestamptz DEFAULT now());
CREATE INDEX orders_customer ON orders (customer_id);
INSERT INTO customers SELECT g, 'customer ' || g, CASE WHEN g % 10 = 0 THEN NULL ELSE 'note ' || g END FROM generate_series(1, 1000) g;
INSERT INTO orders SELECT g, 1 + g % 1000, (g % 5000) / 100.0, now() - (g || ' minutes')::interval FROM generate_series(1, 50000) g;
CREATE TABLE big AS SELECT g AS id, md5(g::text) AS h, repeat('x', 40) AS pad FROM generate_series(1, 1000000) g;
CREATE TABLE t (a int PRIMARY KEY, b text);
INSERT INTO t VALUES (1, 'one'), (2, 'two'), (3, 'three');
CREATE TABLE no_key (a int, b text);
CREATE VIEW order_totals AS SELECT customer_id, sum(total) AS total FROM orders GROUP BY customer_id;
CREATE FUNCTION double_it(x int) RETURNS int LANGUAGE sql AS 'SELECT x * 2';
```

4. Make the same seed in SQLite (a file) and MySQL when a row says so.
5. Use one machine, one display scale and the same window size for both apps.

## 2. Recording

For each row record, in the run report: the row id, **result** (*same*, *better*, *different but acceptable*, *worse*, *missing*), one line of why, and the evidence file names. A *worse* or *missing* result is fixed before the phase closes or gets a written exception. Time measurements use a stopwatch or the app's own timer, three runs, median.

## 3. Rows

Phase is the build phase from the matrix. Status is the matrix status when this file was generated; a row whose status is *Designed* cannot be run in DBView yet, so only the reference side is recorded and the row result is *missing*.

### R01 Create, edit, duplicate, delete, open and close connections

- Phase 1; status when generated: Designed; DBView: ConnectionService.Save/Delete/Open/Close
- Steps: In both apps: create a PostgreSQL connection to PG 55433, save; edit its name; duplicate it; open it; close it; delete the duplicate.
- Expected: Each action works from the UI without restart; the saved connection survives an app restart; delete asks for confirmation.
- Evidence: Screenshot of the list after each action; note clicks needed per action.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R02 Test a connection before saving, with temporary parameters

- Phase 1; status when generated: Designed; DBView: ConnectionService.Test
- Steps: Fill the connection form with a wrong password, press Test; fix it, press Test again; repeat with a wrong port.
- Expected: Wrong password reports an authentication failure, wrong port a connection failure within the timeout; success shows the server version. Nothing is saved by Test.
- Evidence: Screenshots of the three results; stopwatch time of the wrong-port failure.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R03 SSH tunnel with test

- Phase 1; status when generated: Built; DBView: tunnel/ssh; ConnectionService.Test
- Steps: Use the SSH test container (port 55438, see tests/tunnel): create a connection with an SSH tunnel to PG, press Test; then use a wrong key.
- Expected: Test shows tunnel and database steps separately; a wrong key names the SSH step as the failure.
- Evidence: Screenshots of both results; wording of each message.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R04 Connection groups, drag to reorder, move to group

- Phase 1; status when generated: Designed; DBView: ConnectionService.Save/MoveItems
- Steps: Create two groups; drag three connections between them and to the top level; reorder; move one by menu.
- Expected: Order and membership persist after restart; drag has a visible drop target.
- Evidence: Short screen recording or two screenshots (before, after restart).
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R05 Per-connection colour and identity mark

- Phase 1; status when generated: Designed; DBView: SetConnectionColor
- Steps: Give a connection a colour; open it.
- Expected: The colour shows on the list entry and on the open tab or header so two connections are never confused.
- Evidence: Screenshot of list and an open tab.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R06 Environment label per connection

- Phase 1; status when generated: Changed; DBView: Connection.Environment
- Steps: Set an environment label (for example prod) on a connection; open it.
- Expected: The label is visible while working in that connection; prod-like labels are visibly different.
- Evidence: Screenshot.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R07 Watermark text on a connection

- Phase 4; status when generated: Designed; DBView: Connection.Watermark
- Steps: Set watermark text on a connection; open a query tab and a table view.
- Expected: The watermark shows on the work area without blocking clicks.
- Evidence: Screenshot.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R08 Import connections from other tools

- Phase 5; status when generated: Designed; DBView: ConnectionService.ImportConnections
- Steps: Import connections from another tool's export file (use a sample file with 3 entries, one with a password).
- Expected: Entries appear with host, port, user and database filled; the password is handled per the app's secret policy; duplicates are flagged.
- Evidence: Screenshot of the import preview and the result list.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R09 Export and import own connections file

- Phase 5; status when generated: Designed; DBView: ExportConnections/ImportConnections
- Steps: Export own connections to a file; delete them; import the file.
- Expected: All connections return; check whether passwords are in the file (they must be protected or excluded).
- Evidence: The exported file opened in a text editor (redact secrets); screenshot of the result.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R10 Custom JDBC drivers: list, upload, download, delete

- Phase 2; status when generated: Designed; DBView: ListDriverFiles/UploadDriver/DownloadDriver
- Steps: Upload a custom JDBC driver jar (H2 jar from the bridge tests); list, download, delete it; create a connection using it.
- Expected: The driver appears in the list, works for an H2 connection, and deletion is refused or warned while a connection uses it.
- Evidence: Screenshots of list and connection test.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R11 List of supported database types

- Phase 1; status when generated: Designed; DBView: ListDatabaseTypes
- Steps: Open the connection form and read the database type list.
- Expected: Every type DBView claims is listed with its default port; unverified types are marked.
- Evidence: Screenshot; count of listed types versus the matrix (68).
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R12 Network proxy setting with test

- Phase 4; status when generated: Designed; DBView: Settings.TestProxy
- Steps: Set an HTTP proxy that does not exist, press its test; set a working one.
- Expected: Test reports failure then success with a clear message; connections use the proxy only when enabled.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R13 Browse databases, schemas and objects in a tree with search

- Phase 1; status when generated: Designed; DBView: SchemaService.List*
- Steps: Open PG; expand catalog, schema, tables, views; type a partial table name in the tree search.
- Expected: Tree shows all objects; search filters as you type and keeps parents visible; keyboard navigation works.
- Evidence: Screenshots; time to first expand (stopwatch) on the 1M-row database.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R14 Create, modify and delete database and schema

- Phase 4; status when generated: Designed; DBView: Plan* + ApplyDdlPlan
- Steps: Create a schema through the UI, rename it, drop it.
- Expected: A SQL preview is shown before each action; the schema appears and disappears in the tree without manual refresh.
- Evidence: Screenshots of the preview and the tree.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R15 Table details: columns, indexes, keys, stats

- Phase 1; status when generated: Designed; DBView: SchemaService.GetTable
- Steps: Open table `orders` details.
- Expected: Columns (type, null, default), indexes, keys and statistics match `\d orders` in psql.
- Evidence: Screenshot plus psql output side by side.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R16 Table designer with SQL preview, create and alter

- Phase 4; status when generated: Designed; DBView: PlanCreateTable/PlanAlterTable
- Steps: In the table designer create a table with 5 columns, a key and an index; save; then alter it (add and drop a column).
- Expected: A SQL preview matches what runs; the result matches psql `\d`; failing SQL shows the server error without losing the design.
- Evidence: Screenshots of the preview and psql `\d` output.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R17 Delete, truncate, copy table (structure or data)

- Phase 4; status when generated: Designed; DBView: PlanDrop/PlanTruncate/PlanCopyTable
- Steps: Truncate, copy (structure only and with data) and drop a scratch table.
- Expected: Each destructive action asks to confirm and shows SQL; the copy has the right row count.
- Evidence: Screenshots; row counts.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R18 Generate code from a table (class, CRUD)

- Phase 4; status when generated: Designed; DBView: SchemaService.GenerateCode
- Steps: Generate code from a table in each offered target (class, CRUD).
- Expected: Output compiles by eye, uses column names and types correctly, and can be copied.
- Evidence: The generated text for `orders` from both apps.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R19 Views: list, open, edit definition, drop

- Phase 4; status when generated: Designed; DBView: GetViewDefinition/PlanCreateView
- Steps: Open a view; edit its definition; save; drop a scratch view.
- Expected: Definition is shown and editable; saving shows SQL; the dependent query keeps working.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R20 Functions, procedures, triggers: list and view definition

- Phase 4; status when generated: Designed; DBView: GetRoutine/GetTrigger
- Steps: List functions, procedures and triggers; open one of each.
- Expected: Definitions open read-only or editable as the app allows and match `pg_get_functiondef`.
- Evidence: Screenshots plus catalog query output.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R21 Run routines with parameters and migrate routines

- Phase 4; status when generated: Designed; DBView: Admin.RunRoutine/PlanRoutineMigration
- Steps: Run a routine with parameters from the UI; migrate a routine to another connection.
- Expected: Parameters are prompted, results shown; migration shows a plan first.
- Evidence: Screenshots of the parameter prompt and result.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R22 View DDL of any object and copy

- Phase 1; status when generated: Designed; DBView: SchemaService.GetDDL
- Steps: Open DDL for a table, view, index and sequence; copy.
- Expected: DDL matches `pg_dump -s` for the object; the copy button puts it on the clipboard.
- Evidence: Pasted clipboard text and the pg_dump text.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R23 SQL editor with tabs, run current or all, stop

- Phase 1; status when generated: Designed; DBView: QueryService.Execute/Cancel
- Steps: In a SQL tab run `SELECT 1`, then a three-statement script; run only the selected statement; press Stop during `SELECT pg_sleep(30)`.
- Expected: Single and all-statements runs give one result tab each; selected-only runs only the selection; Stop ends the sleep within 2 s and the tab stays usable.
- Evidence: Screenshots; stopwatch time for Stop.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R24 Multiple result tabs, pin a result tab, remembered preferences

- Phase 1; status when generated: Designed; DBView: Execute (executions[])
- Steps: Run three queries so three result tabs exist; pin one; run again; close the others; restart the app.
- Expected: A pinned tab survives new runs; unpinned tabs are replaced per the app's rule; remembered preferences apply after restart.
- Evidence: Screenshots before and after.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R25 Result paging and total row count

- Phase 1; status when generated: Designed; DBView: GetPage/CountRows
- Steps: Run `SELECT * FROM big` (1M rows); page forward and to the last page; read the total count.
- Expected: First page appears quickly; page size is changeable; total count is exact or shown as an estimate with a label; the app stays responsive.
- Evidence: Stopwatch time to first page; screenshots of page 1, last page and the count.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R26 Local filter and sort on results

- Phase 1; status when generated: Designed; DBView: client filter; TableData filter/sort
- Steps: On a result, filter one column and sort another, both locally and by the server option if offered.
- Expected: Local filter and sort work instantly on loaded rows; server-side option re-queries; clearing restores the data.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R27 Large cell values: view, download, release memory

- Phase 1; status when generated: Designed; DBView: GetCellValue
- Steps: Select a cell holding 5 MB of text; open the viewer; download it; release memory.
- Expected: The grid shows a truncated cell with its real size; the viewer loads the full value on demand; memory is released after closing.
- Evidence: Screenshots; process memory before, during, after (Activity Monitor).
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R28 Copy result as INSERT, UPDATE, IN list

- Phase 4; status when generated: Designed; DBView: DataEditService.CopyAs
- Steps: Select 3 result rows; copy as INSERT, as UPDATE, as an IN list.
- Expected: Each format is valid SQL for the table, quotes values correctly (try a value with a single quote) and keeps NULLs.
- Evidence: The three pasted texts from both apps.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R29 Edit result data in place with pending changes, preview, submit, revert

- Phase 4; status when generated: Designed; DBView: DataEditService.*
- Steps: Edit two cells and delete one row in a result of a table with a key; preview; submit; then edit again and revert.
- Expected: Pending changes are highlighted; the preview shows exact UPDATE and DELETE statements with the key in WHERE; submit applies them; revert restores values; a table without a key refuses editing with a reason.
- Evidence: Screenshots of pending state, the preview and the final data.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R30 Format SQL

- Phase 1; status when generated: Designed; DBView: QueryService.FormatSQL
- Steps: Format a messy 20-line query with CTEs and a CASE.
- Expected: Output is stable (format twice gives the same text), keeps comments and does not change meaning.
- Evidence: Before and after text from both apps.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R31 Read-only check of SELECT-only actions

- Phase 1; status when generated: Changed; DBView: Guard
- Steps: On a connection set to read-only run `SELECT 1`, then `DELETE FROM t`, `WITH d AS (DELETE FROM t RETURNING 1) SELECT * FROM d`, and `SELECT set_config('default_transaction_read_only','off',false)`.
- Expected: The read passes; every write is refused with a clear read-only message; no row changes.
- Evidence: Screenshots of each refusal; row count of `t` before and after.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R32 SQL completion, keyword help, hover and parameter hints

- Phase 1; status when generated: Designed; DBView: QueryService.GetHover; completion engine
- Steps: Type `SEL` then Ctrl+Space; type `FROM ord` and complete a table; complete a column after `orders.`; hover a keyword and a function; open parameter hints inside `substr(`.
- Expected: Completion proposes keywords, tables and columns of the active schema; hover shows help; parameter hints show the active parameter.
- Evidence: Screenshots of each popup.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R33 Saved queries / consoles and closing many tabs

- Phase 1; status when generated: Designed; DBView: SaveQuery/SaveWorkspaceState
- Steps: Save a query; reopen it from the saved list; open 12 tabs and close all but one in one action.
- Expected: Saved queries persist and are searchable; a bulk close option exists and asks if tabs have unsaved text.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R34 Operation log of what ran

- Phase 1; status when generated: Built; DBView: ListHistory
- Steps: Run 5 statements (one failing); open the operation log; search it; rerun one entry.
- Expected: Every statement is listed with time, connection, duration and outcome; failures show the error; rerun puts the text in an editor.
- Evidence: Screenshot of the log.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R35 Pin tables to the top

- Phase 1; status when generated: Designed; DBView: PinTable
- Steps: Pin two tables; restart the app.
- Expected: Pinned tables show at the top of their list and stay after restart.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R36 Run an SQL file

- Phase 5; status when generated: Designed; DBView: TransferService.RunSqlFile
- Steps: Run a 10,000-statement SQL file with one bad statement.
- Expected: A task shows progress; the bad statement is reported with its line; the policy (stop or continue) is selectable.
- Evidence: Screenshot of the task and its log.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R37 Import data: preview, sheets, mapping, formats, templates, policies

- Phase 5; status when generated: Designed; DBView: TransferService.PreviewImport/StartImport
- Steps: Import a CSV (1,000 rows, header, a quoted newline, a unicode column), an XLSX with two sheets and a JSON file into new and existing tables; use column mapping, a saved template, each duplicate policy and the fast mode.
- Expected: Preview matches the file; mapping works; row counts match the file; duplicate policy behaves as named; the fast mode is faster and says what it skips.
- Evidence: Screenshot of the preview; row counts; timings for normal and fast mode.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R38 Export results and tables: CSV, XLSX, INSERT SQL, structure, data

- Phase 5; status when generated: Designed; DBView: TransferService.StartExport
- Steps: Export a result and a whole table as CSV, XLSX, INSERT SQL, structure only and data only.
- Expected: Files open in their tools; encodings are right; row counts match; NULL, quotes and newlines survive a re-import.
- Evidence: The five files (checksums) and a re-import row count.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R39 Background tasks: list, log, cancel, resume, delete, open file

- Phase 5; status when generated: Designed; DBView: TransferService task calls
- Steps: Start an export of the 1M-row table; open the task list; read its log; cancel it; start again and resume if offered; delete the task; open the file.
- Expected: Progress, log, cancel, resume and delete all work; a cancelled task leaves no half file unless labelled.
- Evidence: Screenshots of the task list at each step.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R40 Warn on quit with active tasks

- Phase 5; status when generated: Designed; DBView: App shell
- Steps: Start a long export and quit the app.
- Expected: A warning lists the running tasks and allows staying or quitting.
- Evidence: Screenshot.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R41 Schema compare and sync SQL

- Phase 5; status when generated: Designed; DBView: Diff.Compare/BuildSyncPlan
- Steps: Compare two schemas that differ by one table, one column type, one index; build the sync plan; run it.
- Expected: The differences list is exact; the SQL plan is ordered safely; after running, a second compare is empty.
- Evidence: Screenshots; the plan text.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R42 ER diagram with saved positions

- Phase 5; status when generated: Designed; DBView: Er.GetModel/SaveLayout
- Steps: Open the ER diagram for a schema; move 3 tables; save; reopen; export the image.
- Expected: Relations come from foreign keys; positions persist; export produces an image.
- Evidence: Screenshots before and after reopen; the image.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R43 Redis: keys list and hierarchy, edit value and TTL

- Phase 4; status when generated: Designed; DBView: Kv.*
- Steps: Connect Redis (when available), browse keys by hierarchy, edit a string and a hash value, set a TTL.
- Expected: Keys group by separator; edits save; TTL counts down.
- Evidence: Screenshots. Mark `missing` until the Redis driver exists.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R44 MongoDB, Elasticsearch and other non-SQL stores

- Phase 2; status when generated: Designed; DBView: Execute with native query
- Steps: Connect MongoDB and Elasticsearch (when available); run a native query on each.
- Expected: Native queries run and results show as rows or documents.
- Evidence: Screenshots. Mark `missing` until drivers exist.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R45 User accounts and grants management

- Phase 4; status when generated: Designed; DBView: Admin.*
- Steps: List accounts; create a user; grant select on a table; revoke it; drop the user.
- Expected: Each step shows SQL first; the grants list matches `\du` and `\dp`.
- Evidence: Screenshots and psql output.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R46 Active transactions list

- Phase 4; status when generated: Designed; DBView: Admin.ListActiveTransactions
- Steps: Open a second session with an open transaction (`BEGIN; UPDATE t ...`); list active transactions; end it from the UI.
- Expected: The idle-in-transaction session is listed with its age and query; ending it works after confirmation.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R47 Dashboards: create, edit, refresh rule, export image, demo mode

- Phase 6; status when generated: Designed; DBView: DashboardService
- Steps: Create a dashboard with two charts from queries; set a refresh rule; export it as an image; start presentation mode.
- Expected: Charts load; refresh follows the rule; image export works; presentation mode fills the screen and exits with Escape.
- Evidence: Screenshots and the image.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R48 Chart types: bar, line, area, pie, ring, rose, funnel, scatter, waterfall, histogram, combo, word cloud, table

- Phase 6; status when generated: Designed; DBView: ChartEditor
- Steps: Make one chart of every type from a result set that suits it.
- Expected: Each type renders with the right axes and legend; missing types are listed.
- Evidence: Screenshot per type.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R49 Create chart from result data and pin to dashboard

- Phase 6; status when generated: Designed; DBView: PinResultAsChart
- Steps: From a result create a chart and pin it to a dashboard.
- Expected: The chart keeps its query and appears on the dashboard.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R50 AI chat with streaming, history, rename, delete

- Phase 3; status when generated: Designed; DBView: AIService.SendMessage/ListChats
- Steps: Needs a model (fake provider or own key). Send a message; watch streaming; rename, search and delete the chat.
- Expected: Text streams; history lists chats; rename, search and delete work.
- Evidence: Screenshots. Real model runs are manual and spend tokens.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R51 Add, test, edit, delete AI models (own key and URL)

- Phase 3; status when generated: Designed; DBView: AIService.*Provider
- Steps: Add a model with URL and key; test it; edit; delete.
- Expected: Test reports success or the exact failure; the key is never shown after saving.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R52 AI presets (characters)

- Phase 3; status when generated: Designed; DBView: AIService.*Preset
- Steps: Create, edit, select and delete an AI preset.
- Expected: The preset changes the next answer's style and persists.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R53 AI quick actions: text to SQL, explain, optimise, convert, CRUD

- Phase 3; status when generated: Designed; DBView: SendMessage(intent)
- Steps: On one query run text to SQL, explain, optimise, convert dialect and a CRUD request.
- Expected: Each action puts its output in the editor or chat with the schema as context; none runs SQL by itself.
- Evidence: Screenshots; prompts used.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R54 AI table creation and column annotation

- Phase 3; status when generated: Designed; DBView: create_table, annotate_columns
- Steps: Ask the AI to create a table and to annotate columns.
- Expected: A plan with SQL is shown for approval; nothing runs before approval.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R55 AI dashboard and chart generation

- Phase 3; status when generated: Designed; DBView: make_chart, dashboard_review
- Steps: Ask the AI to build a chart and review a dashboard.
- Expected: A chart definition is proposed and can be pinned.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R56 Ask questions about spreadsheet attachments

- Phase 3; status when generated: Designed; DBView: ParseAttachment; ask_spreadsheet
- Steps: Attach a spreadsheet and ask a question about it.
- Expected: The answer uses the file's data; the attachment limits are stated.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R57 Full-page AI workspace with table picker (8 tables), reasoning and tool rows

- Phase 3; status when generated: Designed; DBView: Ask workspace
- Steps: Open the full-page AI workspace; pick tables (try 9); read reasoning and tool rows.
- Expected: The picker enforces its limit with a message; tool and reasoning rows are shown and collapsible.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R58 Accept or reject AI SQL in the editor

- Phase 3; status when generated: Designed; DBView: editor proposal
- Steps: Let the AI propose SQL for the editor; accept one proposal and reject another.
- Expected: Accept inserts the text; reject leaves the editor unchanged; undo works.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R59 Rate AI answers

- Phase —; status when generated: Not planned; DBView: —
- Steps: No run: not planned.
- Expected: Row stays Not planned.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R60 Agent runtime with skills, external MCP servers, file and terminal tools

- Phase 3; status when generated: Designed; DBView: Agent mode
- Steps: Start an agent task that needs a file and a terminal tool and an external MCP server.
- Expected: Each tool call asks for approval per the policy; results appear in the log.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R61 MCP server with token and client config copy

- Phase 2; status when generated: Designed; DBView: Mcp.*
- Steps: Enable MCP; copy the token and the client config; add it to an MCP client; list tools; run a read query; try a write.
- Expected: The client sees the tools; the read works; the write is refused or waits for approval; disabling MCP closes the endpoint.
- Evidence: Config text (redact token); client transcript.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R62 CLI: datasource CRUD, metadata, SQL paging, MCP, skill

- Phase 2; status when generated: Designed; DBView: cmd/dbview
- Steps: Run the reference CLI and `dbview` side by side for the commands in C01 to C16.
- Expected: See the C rows.
- Evidence: See the C rows.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R63 Integrated terminal: placement, shell, theme

- Phase 2; status when generated: Designed; DBView: TerminalService
- Steps: Open the terminal in each placement option; run `ls`; change the theme.
- Expected: The shell opens in the chosen place and directory; the theme applies.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R64 Open terminal from a folder

- Phase 5; status when generated: Designed; DBView: Terminal.Open(cwd)
- Steps: Open a terminal from a folder entry.
- Expected: The shell starts with that folder as its directory.
- Evidence: `pwd` output.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R65 Text-file workspace of local folders

- Phase 5; status when generated: Designed; DBView: ListTextFolders etc.
- Steps: Add two local folders; browse; open and edit a text file; save.
- Expected: Files list with folders; edits save to disk.
- Evidence: Screenshot; file checksum before and after.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R66 Themes, accent, neutral colours, fonts, font size

- Phase 1; status when generated: Designed; DBView: Settings
- Steps: Switch theme, accent, neutral colours, font and font size.
- Expected: Each change applies at once and persists after restart.
- Evidence: Screenshots light and dark.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R67 Editable keyboard shortcuts

- Phase 1; status when generated: Designed; DBView: Settings.SetShortcut
- Steps: Rebind a shortcut; use it; reset it.
- Expected: The new key works; conflicts are reported; reset restores the default.
- Evidence: Screenshot of the shortcut list.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R68 Editor settings

- Phase 1; status when generated: Designed; DBView: Settings
- Steps: Change each editor setting (wrap, tab size, line numbers...).
- Expected: Each applies to open and new editors.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R69 UI languages: English, Chinese, Japanese, Korean, Spanish

- Phase later; status when generated: Changed; DBView: message catalog
- Steps: Switch the UI language where offered.
- Expected: Reference has five languages; DBView is English only at first (a recorded difference).
- Evidence: Screenshot of the setting.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R70 Update check and installer

- Phase —; status when generated: Not planned; DBView: —
- Steps: No run: not planned.
- Expected: Row stays Not planned.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R71 Account login, cloud storage, multi-device sync

- Phase —; status when generated: Out of scope; DBView: —
- Steps: No run: out of scope.
- Expected: Row stays Out of scope.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R72 Hosted AI credits and plugin store purchase

- Phase —; status when generated: Out of scope; DBView: —
- Steps: No run: out of scope.
- Expected: Row stays Out of scope.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R73 Web and Docker deployment

- Phase —; status when generated: Out of scope; DBView: —
- Steps: No run: out of scope.
- Expected: Row stays Out of scope.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R74 Encrypted stored passwords and AI keys

- Phase 1; status when generated: Changed; DBView: SecretStore
- Steps: Save a connection with a password and an AI key; inspect the app's data folder and settings files.
- Expected: No secret appears in plain text in any file; the reference's storage is described, DBView uses the OS keychain.
- Evidence: A search of the data folder for the password string (must find nothing).
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R75 Transaction control (manual commit)

- Phase 1; status when generated: Designed; DBView: SetTransactionMode/Commit/Rollback
- Steps: Switch a tab to manual transaction mode; insert a row; check from a second client; commit; repeat with rollback.
- Expected: The row is invisible to others until commit; the UI shows a pending-transaction state and warns on close.
- Evidence: Screenshots; second client output.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R76 Notifications area

- Phase 5; status when generated: Changed; DBView: toasts + Tasks screen
- Steps: Cause a task completion and an error.
- Expected: A toast or the Tasks screen informs the user; messages stay available.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R77 Local database execution engine (native runtime for some types)

- Phase 1; status when generated: Changed; DBView: native drivers
- Steps: Run the app on a machine without a Java runtime; connect to PG, MySQL, SQLite.
- Expected: These work without Java; bridge-only types ask for it with a clear message.
- Evidence: Screenshots.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### R78 68 database types

- Phase 1-8; status when generated: Designed; DBView: drivers and bridge
- Steps: Walk the type list; for each type record whether DBView builds it, verifies it (contract suite), or marks it unverified.
- Expected: The count and marks match `00-feature-list.md`.
- Evidence: A table in the run report.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C01 CLI status of app, runtime and MCP

- Phase 0; status when generated: Built; DBView: `status`
- Steps: Run `status` on both CLIs with the app running, stopped, and with MCP on.
- Expected: Fields for app, runtime and MCP match in meaning; exit codes agree.
- Evidence: Both JSON outputs.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C02 CLI app lifecycle: start, stop, restart

- Phase 2; status when generated: Designed; DBView: `app start/stop/restart`
- Steps: Run app start, stop, restart.
- Expected: Each returns when the app is ready or gone; running twice is harmless.
- Evidence: Outputs and process list.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C03 CLI headless runtime: status, start, stop

- Phase 2; status when generated: Designed; DBView: `runtime *`
- Steps: Run runtime status, start, stop (DBView's headless runtime vs the reference's equivalent).
- Expected: Same lifecycle and clear state names.
- Evidence: Outputs.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C04 CLI list, show, test datasources

- Phase 1; status when generated: Built; DBView: `connections list/get/test`
- Steps: `connections list`, `get <id>`, `test <id>` with --json.
- Expected: Fields cover id, name, type, host, port, user; password never printed; test result has the same fields.
- Evidence: Both JSON outputs, diffed.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C05 CLI create, update, delete datasource

- Phase 1; status when generated: Built; DBView: `connections create/update/delete`
- Steps: Create, update, delete a connection from the CLI; check it in the app.
- Expected: The app shows the change; deleting a missing id is a clear error.
- Evidence: Outputs and a screenshot.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C06 CLI list databases, schemas, tables, table detail

- Phase 1; status when generated: Built; DBView: `meta *`
- Steps: `meta` for databases, schemas, tables, table detail on seed PG.
- Expected: Names and counts match; table detail has columns, keys, indexes.
- Evidence: Both JSON outputs, diffed.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C07 CLI run SQL with paging, result set choice, no row numbers

- Phase 1; status when generated: Built; DBView: `sql query`
- Steps: `sql query` with paging flags, result set choice and no row numbers; run a two-statement script.
- Expected: Paging returns exact pages; the flag for result set picks the right set; the output has no row numbers when asked.
- Evidence: Both outputs for page 1, page 2, and the last page.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C08 CLI MCP: enable, disable, status, tools, config, call

- Phase 2; status when generated: Designed; DBView: `mcp *`
- Steps: `mcp enable`, `status`, `tools`, `config`, `call`, `disable`.
- Expected: Each command works; `call` of a read tool returns rows; of a write tool is refused or waits for approval.
- Evidence: Outputs.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C09 CLI agent skill install, update, uninstall for coding tools

- Phase 2; status when generated: Designed; DBView: `skill *`
- Steps: `skill install`, `update`, `uninstall` for a coding tool's folder.
- Expected: Files appear and disappear; running twice is harmless; the skill text mentions the right commands.
- Evidence: Folder listings before and after.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C10 CLI JSON output envelope with error code, hint, next action, retryable, risk

- Phase 0; status when generated: Built; DBView: `--json`
- Steps: Cause a success, a bad SQL, a missing connection and a blocked write with --json.
- Expected: The envelope always has ok, code, message, hint, next action, retryable and risk where relevant; exit code matches.
- Evidence: The four JSON outputs from both CLIs.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C11 CLI dry run and confirm flags

- Phase 1; status when generated: Built; DBView: `--dry-run`, `--yes`
- Steps: Run a DELETE with --dry-run, without --yes, then with --yes.
- Expected: Dry run changes nothing and prints what would run; without --yes the CLI asks or refuses; with --yes it runs.
- Evidence: Outputs and row counts.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C12 CLI logs, version, completions

- Phase 0; status when generated: Designed; DBView: `logs`, `version`, `completions`
- Steps: `logs`, `version`, `completions` for bash and zsh.
- Expected: Each prints useful output; completions install in the shell.
- Evidence: Outputs.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C13 CLI install and update of the app and itself

- Phase —; status when generated: Out of scope; DBView: —
- Steps: No run: out of scope.
- Expected: Row stays Out of scope.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C14 CLI login and logout

- Phase —; status when generated: Out of scope; DBView: —
- Steps: No run: out of scope.
- Expected: Row stays Out of scope.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C15 CLI edition selection (community, pro, local)

- Phase —; status when generated: Out of scope; DBView: —
- Steps: No run: out of scope.
- Expected: Row stays Out of scope.
- Evidence: None.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)

### C16 CLI refuses an incompatible runtime version before sending data

- Phase 2; status when generated: Designed; DBView: contract version check
- Steps: Start the CLI against a runtime with an incompatible contract version (use a test build that reports a higher version).
- Expected: The CLI refuses before sending any data and names both versions.
- Evidence: Output.
- Result: _same / better / different but acceptable / worse / missing_ (one line of why)
