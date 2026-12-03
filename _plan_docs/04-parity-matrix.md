# Parity matrix

Feature-level comparison with the reference app's local edition. Reference evidence is kept outside the repo; rows use neutral wording. Method: `03-parity-check-plan.md`.

Design doc references: `01` backend design, `04` frontend design, `05` security (arch), `06` AI (arch), `08` CLI; "arch" = `_architecture_docs`, otherwise `_design_docs`.

**Status values**: *Designed* (covered in the design, not yet built), *Built* (implemented and tested in DBView; the behaviour pass against the reference is still to do), *Changed* (deliberately different), *Out of scope*, *Not planned*. After a behaviour pass a row becomes *Passing*, *Exception* or *Open*.

**Counts (2026-12-03, final audit recount):** 94 rows (78 app rows R01 to R78 and 16 CLI rows C01 to C16). Built: 48, Designed: 16, Changed: 5, Not planned: 2, Out of scope: 6, Passing: 14 (R02, R06, R23, R24, R51, C03, C04, C05, C06, C07, C09, C10, C11, C16), Exception: 1 (R11), Open: 2 (R50, R53). A row is Passing only when both sides were run side by side (`parity-runs/*.md`, evidence in `the local reference folder (not published)/parity-evidence/`). Before this recount the header said Designed 26, Built 37, Passing 15, which did not match the table (it held Designed 20, Built 43); R05 was Passing without a reference-side run and is now Built. The Passing rows were run on 2026-12-02 and NOT re-run after the wave 3 fixes. Status words in other rows may still say Designed for work that has since been built (candidates: R18, R21, R32, R40, R54, R62): they were not re-checked. Open items: R50 and R53 (AI chat and quick actions: gaps found by the 2026-12-02 run, not re-run after the fixes); R57 and R58 are Built after the fixes but were Open in that run and have no second pass; R11 (6 types against about 40) is an accepted Exception; R10 is partial as written in its row.

| ID | Reference capability | DBView design | API | Phase | Status |
|---|---|---|---|---|---|
| R01 | Create, edit, duplicate, delete, open and close connections | 04 §8; 01 §2 | ConnectionService.Save/Delete/Open/Close | 1 | Built |
| R02 | Test a connection before saving, with temporary parameters | 04 §8; 01 §2 | ConnectionService.Test | 1 | Passing |
| R03 | SSH tunnel with test | 07 arch; 04 §8 | tunnel/ssh; ConnectionService.Test | 1 | Built |
| R04 | Connection groups, drag to reorder, move to group | 04 §3 | ConnectionService.Save/MoveItems | 1 | Built |
| R05 | Per-connection colour and identity mark | 04 §3; 06 §2 | SetConnectionColor | 1 | Built (was Passing: the reference dialog has no colour or identity mark, so only DBView was run; see parity-runs/app-core.md APP-08) |
| R06 | Environment label per connection | 04 §8 | Connection.Environment | 1 | Passing |
| R07 | Watermark text on a connection | 04 §8 | Connection.Watermark | 4 | Built |
| R08 | Import connections from other tools | 04 §8 | ConnectionService.ImportConnections | 5 | Built (CLI only: `connections import`; no screen; no side-by-side run) |
| R09 | Export and import own connections file | 04 §8 | ExportConnections/ImportConnections | 5 | Built (CLI only: `connections export`, no passwords in the file; no screen; no side-by-side run) |
| R10 | Custom JDBC drivers: list, upload, download, delete | 04 §8; 04 arch | ListDriverFiles/UploadDriver/DownloadDriver | 2 | Built (partial, no side-by-side since the fixes: of 39 catalogue entries only SQL Server and Oracle can be downloaded, with a pinned SHA-256, or uploaded as a jar; 4 built in, the rest are compatible, driver_missing or not_supported; reference has a driver picker for about 40) |
| R11 | List of supported database types | 03 arch | ListDatabaseTypes | 1 | Exception |
| R12 | Network proxy setting with test | 04 §13 | Settings.TestProxy | 4 | Built (backend, CLI `proxy test` and settings page; password in the keychain only; tested with a fake proxy, never against a real one; the reference web build shows no proxy UI, so no side-by-side) |
| R13 | Browse databases, schemas and objects in a tree with search | 04 §3 | SchemaService.List* | 1 | Built |
| R14 | Create, modify and delete database and schema | 04 §3,§7 | Plan* + ApplyDdlPlan | 4 | Built |
| R15 | Table details: columns, indexes, keys, stats | 04 §6 | SchemaService.GetTable | 1 | Built |
| R16 | Table designer with SQL preview, create and alter | 04 §6 | PlanCreateTable/PlanAlterTable | 4 | Built |
| R17 | Delete, truncate, copy table (structure or data) | 04 §3 | PlanDrop/PlanTruncate/PlanCopyTable | 4 | Built |
| R18 | Generate code from a table (class, CRUD) | 04 §3 | SchemaService.GenerateCode | 4 | Designed |
| R19 | Views: list, open, edit definition, drop | 04 §6 | GetViewDefinition/PlanCreateView | 4 | Built |
| R20 | Functions, procedures, triggers: list and view definition | 04 §6 | GetRoutine/GetTrigger | 4 | Built |
| R21 | Run routines with parameters and migrate routines | 04 §10 (backend) | Admin.RunRoutine/PlanRoutineMigration | 4 | Designed |
| R22 | View DDL of any object and copy | 04 §6 | SchemaService.GetDDL | 1 | Built |
| R23 | SQL editor with tabs, run current or all, stop | 04 §4 | QueryService.Execute/Cancel | 1 | Passing |
| R24 | Multiple result tabs, pin a result tab, remembered preferences | 04 §5 | Execute (executions[]) | 1 | Passing |
| R25 | Result paging and total row count | 04 §5 | GetPage/CountRows | 1 | Built |
| R26 | Local filter and sort on results | 04 §5 | client filter; TableData filter/sort | 1 | Built |
| R27 | Large cell values: view, download, release memory | 04 §5 | GetCellValue | 1 | Built |
| R28 | Copy result as INSERT, UPDATE, IN list | 04 §5 | DataEditService.CopyAs | 4 | Built |
| R29 | Edit result data in place with pending changes, preview, submit, revert | 04 §5 | DataEditService.* | 4 | Built |
| R30 | Format SQL | 04 §4 | QueryService.FormatSQL | 1 | Built |
| R31 | Read-only check of SELECT-only actions | 05 sec | Guard | 1 | Changed |
| R32 | SQL completion, keyword help, hover and parameter hints | 04 §4; 05 §10 | QueryService.GetHover; completion engine | 1 | Designed |
| R33 | Saved queries / consoles and closing many tabs | 04 §4 | SaveQuery/SaveWorkspaceState | 1 | Built |
| R34 | Operation log of what ran | 04 §5 History | ListHistory | 1 | Built |
| R35 | Pin tables to the top | 04 §3 | PinTable | 1 | Built |
| R36 | Run an SQL file | 04 §11 | TransferService.RunSqlFile | 5 | Built |
| R37 | Import data: preview, sheets, mapping, formats, templates, policies | 04 §11 | TransferService.PreviewImport/StartImport | 5 | Built (import wizard with preview, mapping, policies; reference import could not be finished headless, so no side-by-side) |
| R38 | Export results and tables: CSV, XLSX, INSERT SQL, structure, data | 04 §11 | TransferService.StartExport | 5 | Built |
| R39 | Background tasks: list, log, cancel, resume, delete, open file | 04 §11 | TransferService task calls | 5 | Built |
| R40 | Warn on quit with active tasks | 01 §6 | App shell | 5 | Designed |
| R41 | Schema compare and sync SQL | 04 §6 | DiffService.Compare/Plan/Apply | 5 | Built |
| R42 | ER diagram with saved positions | 04 §6 | ERService.GetModel/SaveDiagram | 5 | Built |
| R43 | Redis: keys list and hierarchy, edit value and TTL | 04 §6 | Kv.* | 4 | Designed |
| R44 | MongoDB, Elasticsearch and other non-SQL stores | 03 arch §8 | Execute with native query | 2 | Designed |
| R45 | User accounts and grants management | 04 §6 | Admin.* | 4 | Designed |
| R46 | Active transactions list | 04 §6 | Admin.ListActiveTransactions | 4 | Designed |
| R47 | Dashboards: create, edit, refresh rule, export image, demo mode | 04 §10 | DashboardService | 6 | Built |
| R48 | Chart types: bar, line, area, pie, ring, rose, funnel, scatter, waterfall, histogram, combo, word cloud, table | 04 §10 | ChartEditor | 6 | Built (bar, line, area, pie, donut, scatter, heatmap, number, table; no rose, funnel, waterfall, histogram, combo, word cloud) |
| R49 | Create chart from result data and pin to dashboard | 04 §5 | PinResultAsChart | 6 | Built (result to chart, then add the chart to a dashboard) |
| R50 | AI chat with streaming, history, rename, delete | 04 §9 | AIService.SendMessage/ListChats | 3 | Open |
| R51 | Add, test, edit, delete AI models (own key and URL) | 04 §9 | AIService.*Provider | 3 | Passing |
| R52 | AI presets (characters) | 04 §9 | AIService.*Preset | 3 | Built (backend) |
| R53 | AI quick actions: text to SQL, explain, optimise, convert, CRUD | 04 §9 | SendMessage(intent) | 3 | Open |
| R54 | AI table creation and column annotation | 04 §6,§9 | create_table, annotate_columns | 3 | Designed |
| R55 | AI dashboard and chart generation | 04 §10 | make_chart, dashboard_review | 3 | Built (backend, CLI) |
| R56 | Ask questions about spreadsheet attachments | 04 §9 | ParseAttachment; ask_spreadsheet | 3 | Designed |
| R57 | Full-page AI workspace with table picker (8 tables), reasoning and tool rows | 04 §9 | Ask workspace | 3 | Built |
| R58 | Accept or reject AI SQL in the editor | 04 §9 | editor proposal | 3 | Built |
| R59 | Rate AI answers | — | — | — | Not planned |
| R60 | Agent runtime with skills, external MCP servers, file and terminal tools | 06 arch §5 | Agent mode | 3 | Designed |
| R61 | MCP server with token and client config copy | 08 §6 | Mcp.* | 2 | Built (backend, CLI) |
| R62 | CLI: datasource CRUD, metadata, SQL paging, MCP, skill | 08 design | cmd/dbview | 2 | Designed |
| R63 | Integrated terminal: placement, shell, theme | 04 §12 | TerminalService | 2 | Designed |
| R64 | Open terminal from a folder | 04 §3 | Terminal.Open(cwd) | 5 | Designed |
| R65 | Text-file workspace of local folders | 04 §3 | ListTextFolders etc. | 5 | Designed |
| R66 | Themes, accent, neutral colours, fonts, font size | 06 | Settings | 1 | Built |
| R67 | Editable keyboard shortcuts | 04 §15 | Settings.SetShortcut | 1 | Built |
| R68 | Editor settings | 04 §13 | Settings | 1 | Built |
| R69 | UI languages: English, Chinese, Japanese, Korean, Spanish | 08 arch §8 | message catalog | later | Changed |
| R70 | Update check and installer | — | — | — | Not planned |
| R71 | Account login, cloud storage, multi-device sync | — | — | — | Out of scope |
| R72 | Hosted AI credits and plugin store purchase | — | — | — | Out of scope |
| R73 | Web and Docker deployment | — | — | — | Out of scope |
| R74 | Encrypted stored passwords and AI keys | 05 arch §2 | SecretStore | 1 | Changed |
| R75 | Transaction control (manual commit) | 01 §3 | SetTransactionMode/Commit/Rollback | 1 | Built |
| R76 | Notifications area | 04 §11 | toasts + Tasks screen | 5 | Changed |
| R77 | Local database execution engine (native runtime for some types) | 03 arch | native drivers | 1 | Changed |
| R78 | 68 database types | 03 arch; feature list | drivers and bridge | 1-8 | Designed |
| C01 | CLI status of app, runtime and MCP | 08 §2 | `status` | 0 | Built |
| C02 | CLI app lifecycle: start, stop, restart | 08 §2 | `app start/stop/restart` | 2 | Built |
| C03 | CLI headless runtime: status, start, stop | 08 §1 | `runtime *` | 2 | Passing |
| C04 | CLI list, show, test datasources | 08 §2 | `connections list/get/test` | 1 | Passing |
| C05 | CLI create, update, delete datasource | 08 §2 | `connections create/update/delete` | 1 | Passing |
| C06 | CLI list databases, schemas, tables, table detail | 08 §2 | `meta *` | 1 | Passing |
| C07 | CLI run SQL with paging, result set choice, no row numbers | 08 §5 | `sql query` | 1 | Passing |
| C08 | CLI MCP: enable, disable, status, tools, config, call | 08 §6 | `mcp *` | 2 | Built |
| C09 | CLI agent skill install, update, uninstall for coding tools | 08 §7 | `skill *` | 2 | Passing |
| C10 | CLI JSON output envelope with error code, hint, next action, retryable, risk | 08 §3 | `--json` | 0 | Passing |
| C11 | CLI dry run and confirm flags | 08 §4 | `--dry-run`, `--yes` | 1 | Passing |
| C12 | CLI logs, version, completions | 08 §8 | `logs`, `version`, `completions` | 0 | Built |
| C13 | CLI install and update of the app and itself | — | — | — | Out of scope |
| C14 | CLI login and logout | — | — | — | Out of scope |
| C15 | CLI edition selection (community, pro, local) | — | — | — | Out of scope |
| C16 | CLI refuses an incompatible runtime version before sending data | 08 §3 | contract version check | 2 | Passing |
