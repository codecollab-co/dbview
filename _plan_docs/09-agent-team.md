# Agent team charter

Nine agents work in parallel on one tree with no git, so file ownership is strict. Every agent reads this file first. The orchestrator (the main session) integrates, runs the full `make check`, and owns commits.

## The CLI lives in this repository

the reference app keeps its CLI in a separate Rust repository that drives the installed desktop app. DBView keeps the CLI inside this repo: `backend/cmd/dbview` is a second adapter over the same core as the app (`backend/cmd/dbview-app`). One module, one version, one release. Headless mode loads the core in-process; attached mode talks to the app or the runtime over the control socket (`_design_docs/08-cli-and-agent-skill-design.md`). The agent skill (`skill/`) ships in the same repo, as the reference CLI does.

## Goal

DBView does everything the reference app and the reference CLI do (`_plan_docs/04-parity-matrix.md`, rows R01 to R78 and C01 to C16), with its own colours and its own code. Reference clones in `the local reference folder (not published)/` are read-only: read for behaviour, write our own code, copy nothing. Docs say "the reference app" and "the reference CLI"; the README credit line is the only place the product names appear.

## Rules for every agent

1. Read first: this file, `~/.claude-failures/dbview.md`, `_plan_docs/01-build-plan.md`, `00-feature-list.md`, `07-surface-matrix.md`, and the design and architecture docs for your area. Load the `typescript-best-practices` skill before any TypeScript.
2. Own only the paths listed for you below. For a file nobody owns (`Makefile`, `go.mod`, `internal/app/app.go`, a shared doc), use the Edit tool for a small, unique-anchor change and never Write over it. Re-read a shared file right before editing it. `go.mod` changes go through `go get <module>@<version>`; if `go.mod` changed under you, re-run.
3. Others are editing at the same time, so the tree may not compile outside your area. Verify only your packages (`cd backend && go vet ./your/... && go test -race ./your/...`, `golangci-lint run --build-tags desktop ./your/...`, `pnpm` for frontend). A failure in someone else's package is not yours: note it in your status file and move on. Do not run `make check`; the orchestrator does.
4. Code standards: hexagonal rules hold (`core` imports no drivers or UI; depguard enforces it). Errors use `errs` codes. No `any` in TypeScript. Existing conventions win. Tests first for new rules. Every feature needs empty, loading and error states and a keyboard path in the UI.
5. Test databases run in Docker on your port only (below). Never touch the user's `the owner's own Postgres container (port 55432)` container on port 55432. Never call a real cloud API, and never use credentials you find. The user's AWS account is theirs to run against later.
6. Do not commit, push, create GitHub resources, install global tools without need, or write the daily log. Keep personal details (names, emails) out of every file.
7. Record failures that will repeat as one line in `~/.claude-failures/dbview.md` (format in the global instructions).
8. Update the docs you own and the rows you ship: feature-list ticks only when the contract suite or end-to-end test has passed on a real server; parity rows move to *Built* (never *Passing*; only a side-by-side behaviour run does that). Keep docs short and plain.
9. Finish with a status file `_plan_docs/agents/<your-name>.md`: **Done** (with test counts), **Open**, **Files touched outside your ownership**, **Needs from other agents**. Your final reply to the orchestrator is the same content in under 25 lines.

## Ownership

| # | Agent | Owns (create or edit) |
|---|---|---|
| 1 | `mariadb` | `backend/driver/mariadb/`, `backend/core/guard/classify_mariadb.go`, `backend/tests/mariadb/`, `backend/tests/guard/mariadb_test.go`, MariaDB parts of `_architecture_docs/03` |
| 2 | `bridge` | `backend/driver/jdbc/`, `backend/bridge/` (Java), `backend/core/guard/classify_tsql.go`, `classify_oracle.go`, `backend/tests/jdbc/`, `_architecture_docs/04`, `_plan_docs/08-spike-results.md` (Spike D) |
| 3 | `cli` | `backend/internal/cli/` except `runtime*.go`, `mcp*.go`, `ai*.go`; `backend/tests/cli/`; `skill/`; `scripts/install-*`; `_design_docs/08` |
| 4 | `runtime-mcp` | `backend/runtime/`, `backend/mcp/`, `backend/core/approval/`, `backend/internal/cli/runtime*.go`, `mcp*.go`, `backend/store/runtime.go`, `backend/tests/runtime/`, `backend/tests/mcp/`, `_architecture_docs/05` |
| 5 | `ai` | `backend/ai/`, `backend/internal/cli/ai*.go`, `backend/store/ai.go`, `backend/tests/ai/`, `_architecture_docs/06` |
| 6 | `tunnels` | `backend/tunnel/`, `backend/core/conn/tunnel*.go` (plus a minimal hook in `service.go`), `backend/tests/tunnel/`, `testdata/tunnel/`, `_architecture_docs/07` |
| 7 | `app-api` | `backend/cmd/dbview-app/`, `backend/cmd/dbview-e2e/`, `backend/internal/app/`, `backend/store/workspace.go`, `backend/tests/app/`, `frontend/src/bindings/` (generated), `_design_docs/03`, `_design_docs/09-e2e-adapter-contract.md` |
| 8 | `testing` | `backend/driver/contract/`, new `backend/tests/guard/fuzz_*_test.go`, `backend/tests/stress/`, `scripts/bench/`, `Makefile` test targets, `.github/workflows/`, `_plan_docs/02`, `03`, `11-parity-run-checklist.md` |
| 9 | `ui-e2e` | all of `frontend/` except `src/bindings/`; `_design_docs/04`, `05`, `06`; `_architecture_docs/08`; end-to-end tests in `frontend/tests/e2e/` |

## Shared limits

| Resource | Allocation |
|---|---|
| Docker ports | mariadb 55435, bridge 55436 to 55437, tunnels 55438, testing 55441 to 55445, ui-e2e 55446 and the e2e adapter on 55447; existing: PG 55433, MySQL 55434 |
| Store migrations | `0100`+ runtime-mcp, `0150`+ ai, `0200`+ tunnels, `0250`+ app-api; `0001` and `0002` exist |
| Dialect values | `DialectMariaDB` (mariadb), `DialectMSSQL` and `DialectOracle` (bridge); the dispatch switch in `core/guard/classify.go` and `domain/dialect.go` is shared: Edit one case at a time |
| Registrations | one line each in `internal/app/app.go` for a new driver; the app-api agent owns the rest of that file |

## Integration (orchestrator)

After the agents finish: read every status file, run `make check` and the Docker suites, fix cross-package breaks, recount the parity matrix, register new drivers, and offer the commits in logical chunks. A second round starts the parity behaviour pass and the real AWS run once credentials exist.

---

# Round 2: close the parity gaps and make everything testable (2026-12-02, evening)

Round 1 is done and gated (23 Go packages green on five live databases, lint clean, 73 frontend tests). Reports: `_plan_docs/agents/*.md`, `_plan_docs/parity-runs/{cli,app-core,app-extras}.md`, review in `_plan_docs/agents/reviewer.md`. The rules above still hold. Changes for round 2:

- **Three waves.** Wave 1 (backend, demo kit): agents below. Wave 2 (UI, ER, compare, dashboards). Wave 3 (parity re-run on both reference products, then an independent audit). The orchestrator starts each wave.
- **Bindings.** Wave 1 agents do NOT run `make bindings` (it wipes `frontend/src/bindings`). Add methods to the service structs in `backend/internal/app/api/`, test them through the e2e adapter (`backend/tests/app`), and document them in `_design_docs/09-e2e-adapter-contract.md` (add-only). The orchestrator regenerates bindings once between waves. New services: one registration line in `internal/app/api` `Map()`; the "every method is called" test needs a call for each new method.
- **Databases for features.** PostgreSQL, MySQL, MariaDB and SQLite must work for every new feature and pass tests on the live containers (PG 55433, MySQL 55434, MariaDB 55435, SQLite temp files). SQL Server and Oracle (55436, 55437) are best effort through the bridge: if a feature does not work there, return `NOT_SUPPORTED` with a hint, never a wrong result. Use your own database name per agent (`r2_<agent>`) and drop it at the end. Never touch `the owner's own Postgres container (port 55432)` (55432).
- **Safety.** Every statement a feature runs goes through the Guard with the right caller; writes need the connection mode to allow them. Read-only stays read-only. No secrets in logs, errors, history or output.
- **Migrations:** `0300`+ query-features, `0350`+ data-edit, `0400`+ transfer; ddl and meta need none.
- **Quality bar for "done":** unit test, a real-database test, an adapter test, a CLI golden test (for features with a CLI surface in `07-surface-matrix.md`), docs and matrix rows updated honestly. No fake results: unsupported means a clear error.
- **Evidence for the user:** each agent adds to `_plan_docs/13-user-test-guide.md` (create it if absent; add only your own section with Edit): what to click or run, what to expect, and known limits, so the user can test by hand.

| Agent | Owns |
|---|---|
| `meta` | `backend/core/schema/`, `core/domain` table-detail types, `backend/driver/*/meta*.go`, `backend/driver/contract/` metadata checks, `internal/app/api/schema*.go`, `internal/cli/meta*.go`, their tests |
| `query-features` | `backend/core/query/`, `core/conn/` (groups, duplicate, test request), `internal/app/api/{query,connection,settings}*.go`, `store/{groups,history,settings}*.go`, `core/guard` messages only, their tests |
| `data-edit` | new `backend/core/dataedit/`, `core/txn/`, `internal/app/api/dataedit*.go`, `internal/cli/{data,txn}*.go`, `store/dataedit.go`, tests |
| `transfer` | new `backend/core/{transfer,task}/`, `internal/app/api/{transfer,task}*.go`, `internal/cli/{transfer,tasks}*.go`, `store/task.go`, tests |
| `ddl` | new `backend/core/ddl/`, `internal/app/api/ddl*.go`, `internal/cli/ddl*.go`, tests |
| `cli2` | all other `backend/internal/cli/` files (including `mcp*.go`, `runtime*.go`, `approvals.go`, `ai*.go`), `backend/tests/cli/`, `skill/` |
| `demo` | `scripts/demo/`, Makefile `demo-*`/`run` targets, `_plan_docs/13-user-test-guide.md` skeleton |

---

# Round 2, wave 2: the screens, ER, compare, dashboards, packaging (2026-12-02, night)

Wave 1 is done and integrated (backend builds, vet clean, lint 0 issues). Bindings were regenerated: 13 services, 111 methods, 22 events in `frontend/src/bindings/` (do not run `make bindings`; do not edit that folder). The contract for every method is `_design_docs/09-e2e-adapter-contract.md`; each wave-1 status file is in `_plan_docs/agents/r2-*.md`; user-facing test notes go into `_plan_docs/13-user-test-guide.md` (your own section only).

- **UI rules:** load the `typescript-best-practices` skill; own colours and code (nothing copied from the reference products; their running behaviour is described in `_plan_docs/parity-runs/*.md`); keyboard path, empty/loading/error states, axe-clean in light and dark; no stripe borders on cards; works in WKWebView (macOS desktop web view: no `requestIdleCallback`, check any newer web API before use).
- **Folders:** `ui-nav` owns `frontend/src/features/{explorer,connections,settings,history,palette}`, `frontend/src/app/shell` and the rail. `ui-work` owns `features/{editor,results,grid,ai}`. `ui-data` owns new `features/{designer,transfer,tasks}`. `er-compare` owns new `features/{er,compare}` plus backend `core/diff`, `core/er`. `dashboards` owns new `features/dashboards` plus backend `core/dashboard`, `store/dashboard.go`, migrations `0450`+. `package` owns `build/`, `scripts/package*`, Makefile `package*` targets, `README.md` install section. Shared small files (`frontend/src/app/registry.ts` for rail/route/command registrations, `api/types.ts` re-exports): Edit one line at a time, re-read before editing, never Write over them. Backend service additions follow the wave-1 rule (no `make bindings`; the orchestrator regenerates between waves; backend agents in this wave: `er-compare`, `dashboards`).
- **Ports and data:** e2e adapter output names `backend/bin/dbview-e2e-<agent>`, ports `ui-nav` 55461, `ui-work` 55462, `ui-data` 55463, `er-compare` 55464, `dashboards` 55465, `package` 55466. Databases: the test PG on 55433 or `dbview-ui-pg` on 55446, with your own database `w2_<agent>` (drop at the end); the demo seeds (`make demo-up`, database `demo`) are read-only for you: do not modify them. Never touch `the owner's own Postgres container (port 55432)` (55432).
- **Quality bar:** each feature has a vitest test, a Playwright test against the real adapter and a real database (not only the fake core), screenshots checked by eye in both themes, and a plain-words entry in the test guide. Never fake a result: an unsupported action shows the backend's clear NOT_SUPPORTED message.

**Standing rule (user, 2026-12-02): no windows over the user's work.** All browser tests headless; the desktop app only hidden or in the background (`open -g -j`, hidden self-test window) and closed right after the check. Never `--headed`, `page.pause`, `open <url>`, live-screen `screencapture` or window activation.
