# Surface matrix

Because the app and the CLI are built together, every feature says where it appears. **CLI** = `dbview` command. **MCP** = tool for external AI agents (read-oriented by design). **UI** = app screen. `—` means deliberately absent; the reason is in the last column.

Rule: when a core method is added, a row is added here in the same change. A blank cell is a bug.

| Area | Core method (API doc) | CLI | MCP | UI | Reason for any gap |
|---|---|---|---|---|---|
| Connections | List, Get | `connections list`, `get` | `list_connections`, `get_connection` | Explorer | |
| | Save, Delete | `connections create`, `update`, `delete` | — | Connection dialog | agent could point the app at any host with stored credentials |
| | Test | `connections test` | — | Test steps list | tests may reach arbitrary hosts |
| | Open, Close | implicit per command; `runtime` keeps open | — | Explorer | |
| | Groups, move, colour | `connections update --color` (`--group` not built: a connection has no group yet) | — | Explorer drag | |
| | Import, export | `connections import`, `export` (no passwords) | — | dialogs | |
| | Tunnel and cloud options, tunnel secret | `connections create/update --option k=v`, `--tunnel-password-stdin`; steps in `connections test` | — | Connection dialog | same as Save |
| | Driver files | `drivers list`, `upload`, `download` | — | Connection dialog | |
| Metadata | Catalogs, schemas, objects | `meta databases`, `schemas`, `tables` | `list_databases`, `list_schemas`, `list_tables` | Explorer | |
| | Table detail, DDL | `meta table`, `meta ddl` | `describe_table`, `get_ddl` | Table views | |
| | Search objects | `meta search` | — | Palette, Explorer | |
| Query | Execute, fetch page, cancel | `sql query` (paging flags), Ctrl-C | `run_query` | Console | |
| | Explain | `sql explain` | `explain_query` | Plan tab | |
| | Count rows | `sql count` | — | Result toolbar | |
| | Format, split | `sql format` | — | Editor | |
| | History, saved queries | `history list`, `queries list`, `get`, `save`, `delete` | — | History, Explorer | private to the user |
| | Transactions | `sql query --manual` with `commit` / `rollback` in a runtime session | — | Toolbar | multi-step state needs a runtime |
| Edit data | Stage, preview, commit | `data apply --file changes.json [--dry-run]` | — | Grid edit bar | grid editing is interactive; CLI takes a change file |
| | Copy as | `data copy-as` | — | Grid menu | |
| Schema changes | Plan, apply | `ddl plan`, `ddl apply --yes` | — | Plan dialog | destructive |
| Transfer | Import, export, run file | `transfer import`, `export`, `run-file` | — | Wizards | |
| | Tasks | `tasks list`, `get`, `cancel`, `resume`, `log` | — | Task centre | |
| Admin | Accounts, grants, transactions | `admin accounts`, `grants`, `transactions` | — | Users folder | |
| Compare, ER | Diff, ER model | `diff compare`, `diff plan` | — | Compare screen, ER tab | ER layout is visual only (UI) |
| Dashboards | Charts, dashboards | `charts run` | — | Dashboards | drawing is UI; CLI can run a chart's query |
| AI | Providers, presets | `ai providers list`, `test` | — | Settings | keys write-only |
| | Chat, intents, agent | `ai ask --intent ... [--agent]` | — | Panel, Ask workspace | streaming UI is the main surface |
| | Pending approvals | `approvals list`, `approve`, `reject` | — | Approval cards | approving over MCP would defeat the approval |
| MCP and skill | Status, enable, token, config | `mcp status`, `enable`, `disable`, `tools`, `config`, `call`, `policy`, `serve` | n/a | Settings | |
| | Skill install | `skill install`, `update`, `uninstall`, `status` | n/a | Settings | |
| Terminal | Open, write, resize | — | — | Terminal panel | interactive; the user's shell already exists |
| Settings | Get, update | `settings get`, `set`, `unset` (keys `query.limit`, `query.pageSize`, `query.timeout`) | — | Settings | |
| Lifecycle | App and runtime | `app start/stop/restart/status`, `runtime start/stop/status` | n/a | n/a | |
| Housekeeping | Version, status, logs, completions | `version`, `status`, `logs`, `completions` | `describe_capabilities` | About | |

## How this changes the work

- Each phase delivers **core method, CLI command, MCP tool (where listed) and UI screen** for its features, in that order. The CLI command is the first integration test.
- A feature is not "done" until its row here is ticked on every surface that has a command.
- CLI JSON output uses the envelope in `_design_docs/08-cli-and-agent-skill-design.md`; MCP tool outputs reuse the same data objects.
- New CLI groups beyond the reference CLI (`ddl`, `transfer`, `tasks`, `data`, `admin`, `diff`, `ai`) are thin wrappers over core calls and exist mainly to make the core testable and scriptable.
