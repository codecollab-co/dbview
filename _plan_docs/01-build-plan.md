# Build plan

Order of work, with what "done" means for each step. No calendar dates: effort is relative (S = a few days, M = about a week, L = several weeks) and will be re-estimated after Phase 0.

**App and CLI are built together.** Every phase delivers the core method, its CLI command, its MCP tool (where `07-surface-matrix.md` lists one) and its UI screen, in that order. The CLI is the first integration test of each feature. Reference clones live in `the local reference folder (not published)/` (git-ignored).

Work order for the project as a whole (your sequence):
1. High-level design: done (`_architecture_docs/01-hld.md`).
2. Backend design, low-level design, API: written (`_design_docs/01` to `03`, `07`, `08`).
3. Frontend design and low-level design: written (`_design_docs/04` to `06`).
4. Backend code, frontend code, integration (phases below).
5. Testing and the feature-by-feature parity check run alongside every phase.
6. UI replicated in layout with our own colours: done by phase as each screen is built.

## Phase 0: ground work (M)

| Step | Output |
|---|---|
| Install toolchain | Go, Wails CLI, pnpm, golangci-lint, JDK 25 LTS (see `05-environment-setup-plan.md`) |
| Repo skeleton | folders from the HLD, `go.mod`, `frontend/` with Vite, lint and CI scripts, `README` with the credit line |
| CLI skeleton | `dbview version`, `status`, JSON envelope, exit codes, golden tests, built from the same module as the app |
| Spike A: shell | Wails window with one bound Go method, one event, generated TypeScript types in `frontend/src/bindings` |
| Spike B: grid | the chosen grid with 1,000,000 fake rows, column resize, selection, cell edit, keyboard, theme tokens. Decide: keep or fall back. |
| Spike C: database path | Go reads PostgreSQL with `pgx`: stream 1M rows, cancel mid-stream, memory stays flat |
| Spike D: bridge | tiny Java sidecar answers `hello` and runs one query on H2 over framed JSON-RPC |
| Decision record | update `09-architecture-decisions.md` with spike outcomes (A02, A07, A21) |

**Exit**: all four spikes pass or the decision record names the fallback; `go test ./...`, `pnpm typecheck` and lint run green in CI script.

## Phase 1: connect, browse, query (L)

| Step | Output |
|---|---|
| Core skeleton | errs, events, ids, Registry, store with migrations 0001 to 0002, secret store |
| Guard v1 | tokenizer and classifier for PostgreSQL and MySQL, table-driven tests |
| Drivers | PostgreSQL (`pgx`), MySQL (`go-sql-driver`), MariaDB, SQLite; contract suite passes on each |
| ConnectionService | CRUD, groups, test with steps, open, sessions, SSH tunnel |
| SchemaService read side | catalogs, schemas, objects, table detail, DDL |
| QueryService | execute (streamed and paged), cancel, count, explain, history, saved queries, workspace state, transactions |
| UI shell | rail, explorer, tabs, status bar, command palette, theme tokens, settings basics |
| UI features | connection dialog, explorer tree, console with completion, result grid, cell viewer, history |
| Read-only mode and environment marking | end to end |
| CLI commands | `connections`, `meta`, `sql query` with paging, `history`; these double as the integration tests |
| Benchmark script | numbers recorded in README |

**Exit**: connect to PostgreSQL and MySQL (Docker), browse, run queries, scroll 1M rows smoothly, cancel works, read-only blocks writes, restart restores tabs. Phase 1 parity run recorded.

## Phase 2: bridge, terminal, MCP, CLI (L)

| Step | Output |
|---|---|
| JDBC bridge | protocol, Java sidecar, Go driver, driver file manager, Java check and runtime download, H2 and HSQLDB tests |
| First bridge databases | pick two with an available server (for example Db2 or Hive if containers run) |
| Terminal | PTY service, xterm.js panel in side, bottom and main tab |
| MCP server | tools in `03-backend-api.md` section 4, token, policy, approvals plumbing |
| CLI completion | `runtime`, `app`, `mcp`, `skill`, `logs`, `completions` from `08-cli-and-agent-skill-design.md`; runtime socket and attached mode |

**Exit**: a Claude Code session in the built-in terminal lists tables and runs a read query through the MCP server; the CLI scenario passes in both modes; a bridge database works end to end.

## Phase 3: AI (L)

Providers (Anthropic SDK, OpenAI-compatible, Gemini), context builder, intents, chat storage and search, side panel chat, inline AI, Ask workspace, agent loop with approval cards, presets, "what was sent" panel, eval set.

**Exit**: text-to-SQL, explain, optimise and fix work against a sample database with at least one hosted model and one local model; agent mode can answer a multi-step question and is stopped by the guard on a write.

## Phase 4: edit and manage (L)

Each item below also gets its CLI command from the surface matrix. Data editing with preview and commit; table designer and plans; object actions (create, drop, rename, copy, truncate); views, routines, triggers; accounts and grants; active transactions; Redis key view; code generation.

## Phase 5: move and compare (L)

Import wizard and templates; export; run SQL file; task centre with resume; schema compare and sync; ER diagrams; connection import from other tools; text-file workspace.

## Phase 6: dashboards (M)

Charts, dashboards, presentation mode, AI chart generation, image export.

## Phase 7: clouds (M to L)

AWS Session Manager and RDS IAM; Azure Bastion and Entra tokens; Google Cloud SQL connector and IAP; OCI Bastion. Each provider is verified against its vendor docs first, then built, then tested with a fake CLI and, where an account exists, a real run.

## Phase 8: database breadth (L, runs in parallel after Phase 2)

Add database types in batches by family and by container availability; tick each box in the feature list only when its contract suite has passed on a real server.

## Per-phase routine

1. Write or update the tests first for the new rules.
2. Build backend, then UI, then connect them.
3. Run the contract and end-to-end tests.
4. Run the parity run for the phase (`03-parity-check-plan.md`) and update `04-parity-matrix.md`.
5. Update the decision record and the feature list.
6. Tag the phase.

## Definition of done for a feature

- It is in the feature list and the API doc.
- Unit and integration tests pass; for UI, a component test and, for flows, an end-to-end test.
- Keyboard path and empty, loading and error states exist.
- Guard and read-only behaviour verified.
- The parity row is updated with the result of the side-by-side check.
