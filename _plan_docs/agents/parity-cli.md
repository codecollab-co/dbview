# Status: parity-cli

## Done
- Side-by-side run of `dbview` and the reference CLI (0.2.1) on PostgreSQL 18.7 and MySQL 8.0 (own database `parity_cli`: 25 column types, 10k-row table, 1M-row table, view, second schema). 78 scenarios: 26 same (5 of them fixed in this pass), 26 better, 18 different but acceptable, 1 worse (open), 2 missing, 2 not run, 3 out of scope. Report: `_plan_docs/parity-runs/cli.md`; raw captures in `the local reference folder (not published)/parity-evidence/cli/` (git-ignored).
- Reference side: installer script (checksum-verified tarball, 0.2.1) into a throwaway prefix; its runtime was the reference server image 5.3.0 in Docker in the CLI's own `cli` runtime mode, loopback only, with a stand-in process (details and limits in the report, section 1).
- Fixes (all in `backend/internal/cli/`, goldens and tests in `backend/tests/cli/`): `--page-no/--page-size` on `connections list` and `meta tables` (`meta.page`); `completions` takes the shell from `$SHELL`; wrong-argument-count errors name the usage line; Examples in help for `sql query`, `meta *`, `connections list/create/test/delete`, `completions`. New: `internal/cli/paging.go`, `tests/cli/paging_test.go` (4 tests, 4 goldens). Skill docs and `_design_docs/08` updated; embedded skill regenerated.
- Checks: `go test -race ./tests/cli` and with `TZ=Asia/Tokyo` pass (53 test functions); PostgreSQL scenario and attached-mode tests pass against 55433; `go vet` and `golangci-lint --build-tags desktop` on `internal/cli` and `tests/cli`: 0 issues.
- Matrix: C03, C04, C05, C07, C09, C10, C11, C16 Passing; C12 Exception; C01, C06, C08 Open; C02 stays Designed; counts line rewritten (94 rows: Designed 60, Built 8, Changed 6, Not planned 2, Out of scope 6, Passing 8, Exception 1, Open 3).
- Cleanup: reference containers, sidecar, data volume, throwaway install, stand-in process, test databases (`parity_cli` in PostgreSQL and MySQL) and my test connections (keychain entries) removed.

## Open
- C06: `meta table` has no index list, foreign keys, auto-increment flag or table comment (reference has them). Needs the driver metadata contract.
- C08: `mcp call --dry-run` and `mcp restart` missing (runtime-mcp's files); the MCP flow against the reference was not run (needs its desktop app).
- C01 / C02: no app state in `status` until the launcher exists.
- C12: `completions --install` not built on purpose (exception).
- JSON is indented (reference: one line). Decision for the orchestrator: compact output saves agents about 40 % of characters, but 103 goldens and the skill docs assume indented.
- Not run: the reference desktop app (`start/stop/restart`, `mcp enable/tools/call`, `runtime start` by the CLI itself), SQLite on the reference side, the reference API-version mismatch.
- Minor: statement entries keep `verdict: needs-approval` after `--allow-write --yes` ran them (`executed: true`).

## Files touched outside my ownership
- `_plan_docs/04-parity-matrix.md` (C rows and counts line), `_plan_docs/10-cli-parity-run.md` (update note, paging and completions rows), `~/.claude-failures/dbview.md` (5 lines; the file is now 43 lines and wants a merge).
- `backend/internal/cli/root.go` and `envelope.go` (shared, small anchored edits: `Result.Page`, `Meta.Page`, usage suffix).

## Needs from other agents
- driver owners: table metadata with indexes, keys, auto-increment and table comment (CLI-30).
- runtime-mcp: `mcp call --dry-run`, `mcp restart`.
- orchestrator: the reference server image `the reference app:5.3.0` is still pulled (shared with other agents' containers); nothing else of mine remains.
