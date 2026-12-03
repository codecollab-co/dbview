# App extras behaviour pass: AI, settings, menu inventory, features beyond phase 1

Date: 2026-12-02. Agent `parity-app-extras`. Report only: no source file was changed. Evidence (screenshots, scripts, the fake model server) is in `the local reference folder (not published)/parity-evidence/app-extras/` (`ref/` for the reference app, `dbv/` for DBView).

Results use: **same** (S), **better** (B), **different but acceptable** (D), **worse** (W), **missing** (M).

## 1. How both sides were run

| Item | What was done |
|---|---|
| Reference app | Community edition 5.3.0 from the official Docker image, bound to 127.0.0.1 (host port 10826), own volume, own encryption key file under the session scratch folder. Driven with Playwright (persistent browser profile, because the reference keeps its AI model list in the browser). |
| Reference rig quirk | The server rejects any API call whose `Origin` is not `127.0.0.1:10825` or `:8888` (403). Port 10825 was held by another session, so a small loopback proxy (`pxy.mjs`, port 18827) rewrites the Origin. The image has no PostgreSQL driver; the "Download Driver" button fetched it once. |
| DBView | `dbview-e2e` adapter built with `-tags e2e` on port 55449, own data folder, the built frontend served as `serve.sh` does. Real core, real PostgreSQL. |
| Data | PostgreSQL 127.0.0.1:55433, own database `parity_ai`: 8 related tables (customers, products, categories, orders, order_items, payments, shipments, reviews), plus a view, a function, a procedure, a trigger and an unrelated table `scratch_extra` (9 tables in all). Container `the owner's own Postgres container (port 55432)` was not touched. |
| AI model | A fake OpenAI-compatible server on 127.0.0.1:18999 that logs every request body and can stream text, reasoning and tool calls. No real key, no prompt left the machine. Both apps point at it. |
| Not run | The reference desktop-only settings pages (Terminal, MCP Service, CLI Integration, Network Proxy). The Docker image is the web build, which hides them (`isDesktop` gate in the client source). They are in section 3 from the source, marked "source only". |

## 2. AI

### 2.1 Provider and model setup

| ID | Scenario | Reference | DBView | Result |
|---|---|---|---|---|
| AI-01 | Add a model with own URL and key | Chat page, "Custom Models" dialog: Name, Provider (OpenAI by default; Project ID and Location fields are for Gemini), Model, API Key, Base URL, Temperature, Max Tokens, Enabled, Default. Saved into the browser's local storage, key in plain text. | "AI providers" dialog: Name, Kind (OpenAI-compatible, Anthropic or Gemini), Base URL, Default model, write-only API key with "Remove the stored key". The key is stored by the core and never shown again. | D. Ours has no temperature, max tokens, enabled or default switch; per-connection context limits are on the design list. Key handling is better (B). |
| AI-02 | Test connection | "Test connection" button, result line in the dialog. | "Test connection" button, then the model list is shown ("Models: fake-model, fake-model-2"). | S |
| AI-03 | Edit, delete a model | Model list on the left, edit in place, delete. | Provider list on the left, Save, Delete. | S |
| AI-04 | Choose the model for a chat | Dropdown in the input bar. | Two dropdowns at the top of the panel (provider, model field). | S |
| AI-05 | Where the key travels | The key is read from the browser and sent with every chat request to the reference server. | The key stays in the core; the browser sends only the provider id. | B |

### 2.2 Chat and intents

| ID | Scenario | Reference | DBView | Result |
|---|---|---|---|---|
| AI-10 | Text to SQL in chat, streamed | Full-page chat and a right panel. Streamed. Answer shows a code block with "Pin to Console" and a copy button, and "It was not run." | Side panel. Streamed. Code block with "Copy" and "Open in new console", plus "It was not run." and a "What was sent" link. | S |
| AI-11 | Mode of the assistant | One mode: the agent may call tools, including `execute_sql`. | "Chat: proposes SQL, never runs it" or "Agent: reads, and asks before writing" (approval card for writes). | B (safer by design) |
| AI-12 | What is sent to the model | One system prompt of about 8.6 KB plus 6 tool definitions (`execute_sql`, `list_all_datasources`, `list_all_databases`, `list_all_schemas`, `list_all_tables`, `get_tables_schema`); the schema is not inline, the model fetches it. Request goes to `/v1/v1/chat/completions` when the Base URL already ends in `/v1` (double prefix). | One request of about 2 KB for the 9 tables: a 0.9 KB system prompt and the schema in the user turn, no tools in Chat mode. "What was sent" shows the exact payload. | B for size, privacy and inspectability. The reference double `/v1/v1` is a quirk of the reference. |
| AI-13 | Reasoning rows | "Show reasoning" fold above the answer, then "Thinking done." The reasoning text was rendered in three paragraphs in my run (two muted, one bold italic) although the model sent it once per turn. | "Reasoning" `details` fold, text once, "Thinking done." | S (ours is cleaner) |
| AI-14 | Tool rows | Tool call ran (`list_all_tables` returned the 9 tables); no visible tool row in the answer, only the reasoning fold. | Row `list_tables done`, expandable. Agent mode calls the core's own tools. | B |
| AI-15 | Explain the current SQL | The toolbar "Explain" is the execution plan, not AI. The AI action is the toolbar bolt button "SQL Optimize". Both stayed disabled until the editor had typed text. | Toolbar buttons "Explain with AI", "Optimise with AI", "Fix with AI" (each disabled until the editor has text or an error), plus "Format" and "Explain" (plan, "not available yet"). Each sends the editor SQL as `editor_sql` data with its own task text (checked in the request body). Explain, Optimise and Fix all sent and answered. | B. Intents are explicit and separate; the reference has none for convert or rewrite in the toolbar. |
| AI-16 | Optimise from the editor | After typing text the button enabled, but my run produced an empty error banner and no model request. Not confirmed working in the Docker web build. | Works: sends the SQL, answer has the improved query ("Optimise this query and say what you changed"). | Reference not confirmed; ours works. |
| AI-17 | Fix an error | Result log shows the error with an "AI Diagnose" link. Clicking it did not send a request in my run (no request in the model log). | "Fix with AI" sends the SQL plus the database error. Note: on a read-only connection a mistyped keyword is blocked by the guard as `READONLY_BLOCKED` before the database sees it, so the "error" that is sent is the guard message, not the database syntax error. | D. See gap G7. |
| AI-18 | Rewrite, convert dialect | No dedicated UI found. | "Rewrite SQL" in the intent dropdown (format, convert dialect, simplify). | B |
| AI-19 | Pin or open the answer's SQL | "Pin to Console" puts the SQL into the active editor (verified: editor went from empty to the 10-row query). | "Open in new console" opens a new console with the SQL. It never replaces the user's text. | D. R58 "accept or reject in the editor" is not built (G6). |
| AI-20 | Chat history | Full-page sidebar "Recent Chats" with time; magnifier search filters ("latest" kept one chat, "zzzz" gives "No matching chats found"); right-click gives only "Delete" with a confirm; the source has Rename but the 5.3.0 image UI does not expose it (double click did nothing). | Clock button lists chats; "Search chats" field; a trash button per chat. Rename exists in the API (`AIService.RenameChat`) but has no UI. | D. Search and delete same; rename missing on both UIs. |
| AI-21 | Table picker | Type `@` in the input: a list of tables; I picked all 9 in one message and no limit message appeared (nine `@name` mentions stayed in the text). The source and the matrix say 8; it is not enforced in the Docker UI. | No picker in the UI. The core enforces "Pick at most 8 tables" (`MaxSelectedTables`), and the API takes a `tables` list, but nothing in the panel sets it. The core picks tables by relevance and foreign keys on its own. | M for the picker (G5); the 8-table limit was not testable in our UI. |
| AI-22 | Attach a file | "+" then "Files": a CSV was parsed by the server (`/chat/attachment/parse/upload`), shown as a chip, and added to the prompt as "Uploaded Files ... Attachment 1 ... [CSV] region,sales ...". | No attachment control. R56 is Designed only. | M (G9) |
| AI-23 | Empty states | Chat page: "Hello, Ready to ask your data?" and hint "Ask Database anything(⌘ + K), @ to mention table". Panel: "Ready to ask your data?". | Panel: "Ask about your data. Say what you need, or use Explain, Optimise and Fix on a query in the editor." | S |
| AI-24 | Streaming cancel | Send button toggles; not exercised. | A Stop path exists (`AIService.CancelGeneration`); not exercised in the UI. | Not tested |

### 2.3 AI verdict

DBView's chat works end to end against the same database and fake model, with a smaller and inspectable request, a no-run chat mode, an approval path for writes, and a key that never reaches the browser. It is missing four things a daily user of the reference would reach for: the `@` table picker, file attachments, chat rename, and putting an answer into the current editor. The reference's own "Optimize" and "AI Diagnose" did not fire in the web build, so those two were not confirmed there.

## 3. Settings

### 3.1 Pages

| Reference page (web build) | Content | DBView | Result |
|---|---|---|---|
| Basic | Theme: Light, Dark, Dark Dimmed, FollowOS. Language (English; source lists English, Chinese, Japanese, Korean, Spanish). Custom Font name and size (13px list). Theme Color: 11 accent swatches. | One small dialog "Settings": Theme (light, dark, follow the system), Editor font size (13), Rows per page (200), Row limit for table previews (1000). | D. No accent colour, no font name, no language, no Dark Dimmed. (R66 stays Open.) |
| Editor Settings | Editor Theme (vs-dark), Font Family (Monaco), Custom Font, Font Size 14 px, Line Height 1.6, Show Line Numbers, Show Minimap, Word Wrap, Code Folding, Line Highlight (LINE), Keyword Case (Upper/Lower), All Qualified Completion, Error Continue, Show Table DDL (Hover or Cmd+Click), Completion Accept Key (Enter/Tab), Sticky Scroll (1 to 45), with a live preview. | Editor font size only. | M for the rest (R68 Open). |
| Shortcut | "Reset All"; groups Global, Workspace (text-file workspace), SQL Editor, Result set. Every row is rebindable with a Default status and a Reset button. 42 rows (see 4.6). | Page built in wave 2 (ui-nav): 42 rows, rebind, conflicts, reset. | Fixed (R67). |
| About Us | Version, links. | None in the dialog. | M, low value. |
| Terminal, MCP Service, CLI Integration (SQLX), Network Proxy (desktop only, source only) | Terminal placement and shell, MCP server config, CLI install, proxy. | None in the UI. MCP and the CLI exist as backend and command line (R61 built, R62), terminal is R63. | M in the UI, designed. Not run. |

### 3.2 Checked settings behaviour

| ID | Scenario | Result |
|---|---|---|
| SET-01 | Reference theme switch and accent colour apply live to the whole shell. | S for theme in DBView (light, dark, system); accent M. |
| SET-02 | DBView "Rows per page" and "Row limit" take effect on the next table open. | Not in the reference (its page size is set in the result toolbar: 1000 default). D |
| SET-03 | Persistence across restart. | Reference: kept in the browser. DBView: kept in the app store. Both survived a reload. S |

## 4. Menu-by-menu inventory of the reference

Verdicts: same, better, different but acceptable, worse, missing, or "out of scope (reason)". Evidence file names are in `ref/` and `dbv/`.

### 4.1 Shell

| Reference element | DBView counterpart | Result |
|---|---|---|
| Left rail: Chat, Workspace, Dashboard, Settings (gear), logo, collapse button (hamburger toggles sidebar labels) | Left icon rail: explorer, tabs/console, AI, settings; no separate Chat page or Dashboard | D. Dashboard M (G10); a full-page chat M |
| Tree toolbar: plus (menu: New group, New connection with type search, Import connections), refresh, kebab | Explorer "+" opens New connection; filter box | D. Groups and import M (R04, R08) |
| Top search box "Search" over the tree | "Filter..." box, ⌘⇧O | S |
| Right strip: Info, Runtime logs (execution history), Saved consoles, AI toggle, Export progress (tasks) | AI toggle (⌘⇧A) and status bar; history is the console's "History" tab | D. Tasks strip M (G4); saved consoles M |
| Bottom bar | Status bar: connection, environment, read-only, row count and time | B |
| New-connection type list: 23 types in the web build including MySQL, Oracle, PostgreSql, SQLServer, MariaDB, ClickHouse, DM, OSCAR, Presto, DB2, OceanBase, SQLite, H2, Hive, Kingbase, MongoDB, Redis, Snowflake, TiDB, Elasticsearch, Doris, StarRocks | Type picker in the connection dialog (R11 Exception: fewer types) | See app-core |
| Welcome overlay "the reference app AI ... Try New AI Chat ... Don't show again" | "Nothing open. Open a table from the explorer or start a console." | D |

### 4.2 Tree context menus (the reference as run against PostgreSQL)

| Node | Reference items | DBView items | Result |
|---|---|---|---|
| Connection | Close connection; Query console; Create database; Run SQL file; Editor source; Copy Data Source; Copy name; Copy MCP config; Move to; Refresh; Remove data source | Open; New console; Refresh; Edit connection...; Copy name; Delete connection... | D. Create database, Run SQL file, Move to, MCP config copy M |
| Database | Query console; Create schema; Run SQL file; Copy name; Refresh; Delete database | none (the tree shows the connected database's schemas only) | M (R14) |
| Schema | Query console; Run SQL file; Export as SQL file; Structure synchronization; Copy MCP config; Copy name; Refresh; Delete schema | New console here; Refresh | D. Export, sync, delete M |
| tables folder | Query console; View all table; ER Model; Create Table; Copy name; Refresh | none shown on the Tables folder | M (R16, R42) |
| views folder | Query console; View all view; Copy name; Refresh | none | M |
| functions, procedures, triggers, consoles folders | Query console; Copy name; Refresh | folders do not exist in the tree | M (R20) |
| Table | Open Table; Edit Table; Query console; Pin; Copy name; View DDL; Copy table; Export as SQL file; Import data; Export data (submenu: Export structure, Export data, Export structure and data); Generate Test Data; Truncate table; Delete Table | Open data; New console with SELECT; Show columns; Copy name | D. Edit table, DDL, copy, export, import, test data, truncate, delete M (Phase 4 and 5) |
| View | Open view; Edit view; Query console; Copy name | Open data, New console with SELECT, Copy name | D. Edit view M (R19) |
| Function, procedure, trigger | Query console; Copy name; View (definition) | not in the tree | M (R20, R21) |

### 4.3 Tabs

| Reference | DBView | Result |
|---|---|---|
| Tab right-click: Rename, Pin, Close, Close others, Close tabs to the left, Close tabs to the right, Close all, Duplicate tab, Copy reference, Split right, Split and move right, Split down, Split and move down | Tab menu built in wave 2 (ui-nav): Rename, Pin, Duplicate, Close, Close others, Close to the right, Close all. Reopen closed tab (⌘⇧T), new console (⌘T) | Fixed except split. Split panes out of scope for now (design has none) |
| "+" and a tab-list dropdown at the end of the strip | "+", "Close all" (x) and "⌘K search" | D |

### 4.4 SQL editor and console

| Reference | DBView | Result |
|---|---|---|
| Console selectors: data source, database, schema (three dropdowns) | One connection dropdown ("Pick a connection...") | D |
| Toolbar: Run (⌘R), execute current statement (⌘Enter), execute all, save, save to local file, format (wand), AI optimise (bolt), editor settings (gear) | Run, Run all, Streamed/Paged mode, Explain with AI, Optimise with AI, Fix with AI, Format ("not available yet"), Explain ("not available yet"), Transaction ("not available yet") | D. Save and save-to-file M; Format, plan and transaction are built-in placeholders (R75) |
| Editor right-click: Copy, Paste, Cut, Save, Save as File, Paste as IN Values, Case Convert (⌘⇧U), Format SQL (⌘L), Execute Single SQL (⌘Enter), Execute SQL (⌘R), Settings (⌘⇧,) | Editor's stock menu: Change All Occurrences, Cut, Copy, Paste | M for the SQL-specific entries |
| Gutter run triangle per statement | None seen (Run runs the statement at the cursor) | D |
| Output panel: running log with timestamps, `N rows returned . 377 ms (execute 8 ms . fetch 369 ms)`, errors in red with "AI Diagnose"; right-click: Copy output, Clear output, Follow latest entry | "Messages" and "History" tabs under the editor; row count and time in the status bar; error card with Details and "Copy details" | D |
| Empty state of the editor | `Run a statement to see results here.` | S |

### 4.5 Result grid

| Reference | DBView | Result |
|---|---|---|
| Result tab titled with the statement | Grid below the editor; for a table: `public.orders 200 rows per page` | D |
| Toolbar: first, previous, page number, next, last; page size (1000); Total (`1000+`); Refresh (⌘R); Add Row; Delete Row; Revert; Preview Pending Changes (eye); Submit (⌘S); Create Chart; Show Comment | Refresh, Previous page, Next page, `Page 1 . 200 rows`, Edit, View as table | D. No first/last, no page size control (set in Settings). Edit shows "Editing results is not available in this version of the core yet." Add, delete, revert, preview, submit M (R29). Chart M (R49) |
| WHERE and ORDER BY bars above the grid | none | M |
| Search result data (⌘F) with up and down arrows | none | M |
| Column header: filter icon and sort arrows per column | Header only | M |
| Cell right-click: Copy, Copy column name, Paste | Double click opens a cell viewer with Copy and Close | D. Copy as INSERT, UPDATE, IN list M (R28) |
| Footer: `Result: sqlResult.success`, time consumed, row count, and Average, Count, Sum of the selected column | Row count and time in the status bar | M for aggregates |
| Export menu (top right of the grid): results as xlsx, CSV, INSERT SQL; the same for the current page | none | M (R38) |
| "View as table" | "View as table" shows the first 100 rows as plain text | B (extra) |

### 4.6 Keyboard shortcuts

Reference, from the Shortcut page (42 rows). DBView has 14 fixed commands in the palette.

| Group | Reference rows | DBView |
|---|---|---|
| Global | Open Setting ⌘,; Zoom In ⌘=; Zoom Out ⌘-; Zoom Reset ⌘0; Switch to Workspace ⌘1; Switch to Dashboard ⌘2; Switch to Stream ⌘3; Close Current Console ⌘W; New Console ⌘T; Arouse AI Assistant ⌘K; New AI Chat ⌘L | Open settings ⌘,; Close tab ⌘W; New console ⌘T; Reopen closed tab ⌘⇧T; Command palette ⌘K; Show or hide the explorer ⌘B; AI assistant ⌘⇧A. Zoom and view switching M. Note the reference uses ⌘K for AI and ⌘L for new chat; ours uses ⌘K for the palette. D |
| Workspace | Search Datasource Tree ⌘F; Open Folder ⌘O; Add Folder ⌘⇧O; Open Text File Enter; Rename F2; Delete Backspace; Remove Folder from Text File Workspace ⌘⇧Backspace; New SQL File ⌘N; New Folder ⌘⇧N; Refresh Text Files ⌘R; Collapse Folders ⌘⇧C; Reveal in Finder ⌘⌥R; Open in Terminal ⌘⌥T; Copy Path ⌘⌥C; Copy Relative Path ⌘⌥⇧C | Search the explorer ⌘⇧O. The text-file workspace is R65, M |
| SQL Editor | Copy, Paste, Cut; SQL Case Convert ⌘⇧U; Format SQL ⌘L; Save SQL ⌘S; Save SQL to Local ⌘⇧S; Execute Current SQL ⌘Enter; Execute All SQL ⌘R; Show Parameter Hints ⌘P; Open SQL Editor Settings ⌘⇧, | Run statement ⌘Enter; Run all ⌘⇧Enter; Stop ⌘. Format, save, case convert M. D |
| Result set | Search Result Set ⌘F; Submit Result Changes ⌘S; Refresh Result Set ⌘R; Table Copy, Paste, Select All | none | M |

## 5. Features beyond phase 1

One line each. "Reference" is what the community edition 5.3.0 showed. "DBView" is the state of the repository today: *built* (works in the app), *backend only*, *designed* (design doc and matrix row, no code), or *not planned*. Nothing below was found in `backend/` or `frontend/src/features`, so none is built.

| Feature | Reference | DBView |
|---|---|---|
| Table designer | Yes. "Edit Table" and "Create Table": tabs Basic (name, comment), Column (name, type, size, nullable, key, comment, drag to reorder, add column), Index, "Table Copilot" (AI), Save. Verified on `orders`. | Designed (R16, Phase 4, `PlanCreateTable`, `PlanAlterTable`, SQL preview). Not built. |
| Data editing in the grid | Yes: Add Row, Delete Row, Revert, Preview Pending Changes, Submit. | Designed (R29, Phase 4). The UI has an "Edit" button that says it is not available. |
| Import data | Yes: dialog with target table, file type (CSV), upload area, Start. The source also has a wizard with templates and policies. | Designed (R37, Phase 5). Not built. |
| Export data | Yes: from the table menu (file type, export location, Start) and from the grid (xlsx, CSV, INSERT SQL, whole result or current page); "Export as SQL file". | Designed (R38, Phase 5). Not built. |
| Tasks | Yes: right strip "Export progress" and "Show all". | Designed (R39, R40, Phase 5). Not built. |
| Schema compare | Yes: schema menu "Structure synchronization". | Designed (R41, Phase 5, `Diff.Compare`, `BuildSyncPlan`). Not built. |
| ER diagram | Yes: tables folder menu "ER Model" opened a tab `parity_ai-er` with all 9 tables, keys, foreign-key links, "Reset layout", zoom, lock, image download, "Help". | Designed (R42, Phase 5, saved positions). Not built. |
| Dashboards | Yes: left rail Dashboard, "New Dashboard" dialog (name, description, refresh rule), charts from results. The source lists 13 chart types. | Designed (R47 to R49, Phase 6). Not built. |
| Accounts and grants | Source has management UI strings; not opened in the web build. Not confirmed in the running app. | Designed (R45, Phase 4). Not built. |
| Active transactions | Source only (`workspace.ops.*`: transaction id, state, age, isolation, rows locked, blocker; MySQL oriented). Not opened in the running app. | Designed (R46, Phase 4). Not built. |
| Transaction mode (manual commit) | Editor toolbar has a transaction control in the source; not exercised. | Designed (R75, Phase 1). The toolbar button shows "not available yet". |
| Redis view | Yes: Redis is in the new-connection list and the client has a Redis data view (key list and edit sessions). Not connected in this run (no Redis server). | Designed (R43, Phase 4, `Kv.*`). Not built. |
| MongoDB, Elasticsearch | Listed as connection types. Not connected. | Designed (R44, Phase 2). Not built. |
| Dashboard and chart AI | Not run. | Backend `make_chart` built (R55), no UI. |
| Generate Test Data, Truncate, Delete table, Copy table, View DDL | Table menu items (see 4.2). | Designed (R17, Phase 4). Not built. |
| Text-file workspace, terminal | Source and shortcuts only in the web build. | Designed (R63, R65). Not built. |

## 6. Gaps that matter most for a daily user, ranked

1. **G1 Table data editing and a result toolbar** (R29): a daily user edits a cell, a row, or exports a result within the first hour. DBView shows a read-only grid and a banner. Also no page-size control, no WHERE or ORDER BY bar, no result search, no aggregates.
2. **G2 Export and import** (R37, R38): no CSV or INSERT export of a result and no import. This blocks the most common hand-off tasks.
3. **G3 SQL-editor basics**: no Format, no Save or save-to-file, no execution plan, no transaction control (placeholders say "not available yet"); no editor right-click entries (Format, Case Convert, Paste as IN values, Execute single). Writing SQL daily needs Format.
4. **G4 Tasks, saved consoles, tab menu** (R39, G8): tab menu and saved queries fixed in wave 2 (ui-nav); the task list is ui-data's.
5. **G5 AI `@` table picker**: the core already supports up to 8 pinned tables, but the panel offers no way to pick them. Cheap to add and visible in every chat.
6. **G6 Accept the AI answer in the current editor** (R58): "Open in new console" only. The reference "Pin to Console" fills the active editor.
7. **G7 Read-only guard hides syntax errors**: a mistyped keyword on a read-only connection returns `READONLY_BLOCKED`, "unrecognised statement", so "Fix with AI" is told about the guard and not the real error. Consider sending such text to the database's parser, or showing a "could not parse" message.
8. **G8 Tree objects**: fixed in wave 2 (ui-nav): databases level, folders for functions, procedures, triggers, sequences, types, object menus (View DDL, Properties, design and destructive entries through the DDL registry). ER model is ui-data's.
9. **G9 AI attachments and chat rename**: nice to have; rename has an API already.
10. **G10 Settings depth**: editor option set (R68) and rebindable shortcuts (R67) fixed in wave 2 (ui-nav); accent colour, font name and language are still missing (R66).
11. Dashboards and charts (R47 to R49), schema compare, ER, accounts: Phase 5 or 6 by plan.

Where DBView is ahead: AI request size and inspectability, no-run Chat mode and approvals, key kept out of the browser, explicit Explain, Optimise, Fix and Rewrite buttons that work, reasoning shown once, the "What was sent" view, the environment and read-only badges, and the `View as table` plain-text view.

## 7. Limits of this pass

- Reference AI "Optimize" and "AI Diagnose" did not produce a model request in the Docker web build; whether they work in the desktop build was not checked.
- Reference chat rename: the source defines it, the 5.3.0 image UI does not show it. Not run.
- Desktop-only settings pages, Redis, MongoDB, accounts, active transactions, dashboards beyond the "New Dashboard" dialog, import with a real file, export to disk, schema compare dialog contents, and the Table Copilot were not run end to end (listed from the UI, the menus or the source). Marked in section 5.
- The 8-table limit was not reached in either UI (reference shows no limit; DBView has no picker).
- DBView Stop (cancel generation) and approvals for AI writes were not driven in this pass; the e2e suite covers them (`agents/ui-e2e.md`).
- The reference runs the web build, and its model keys live in the browser; the rig changes nothing in that.

## 8. Matrix rows updated

R50 Open (rename, no UI on either side; the table picker and attachments are separate rows), R51 Passing, R53 Open (the intents work on DBView; the reference's own Optimize was not confirmed and convert has no UI), R57 Open (no picker, no full-page workspace), R58 Open (no accept into the editor). R66, R67, R68 were already Open from `app-core.md` and stay so.
