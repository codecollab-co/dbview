# Status: cli2 (round 2)

## Done
1. `mcp call --dry-run` (tool lookup, `missingArguments`, nothing sent) and `mcp restart` (new `mcp.Host.Restart`, runtime handler `mcp.restart`; starts the runtime when none runs; CONFLICT when MCP is off). Tests: `tests/runtime/cli_mcp_restart_test.go`.
2. `app start|stop|restart|status` (`internal/cli/appctl*.go`): `dbview-app` next to `dbview` or `DBVIEW_APP`; state file `<home>/app/app.json`; ready = the app logs `msg=started`; SIGTERM then `--force`; NOT_FOUND with hint when missing; `dbview status` has an `app` block. Tested with fake app scripts (`tests/cli/app_test.go`: lifecycle, stubborn app, crash, never ready, Ctrl-C). Unix only for the test; Windows builds, best effort.
3. `completions --install [--yes] | --print-path` (never edits a profile; asks `[y/N]`; `--json` without `--yes` is NEEDS_APPROVAL). `drivers list|upload|download|delete` over new `driver/jdbc/driverfiles.go` (`Specs`, `Drivers`, `UploadDriver`, `DeleteDriver`); upload and delete need `--yes`. Tests: `completions_install_test.go`, `drivers_test.go` (download tested with a fake HTTP transport: 404, wrong checksum, already installed).
4. JSON layout: one rule `indentJSON` in `envelope.go` (compact when stdout is not a terminal or `--compact`; indented on a terminal or `--pretty`; both flags is exit 2). Goldens regenerated: the diff of my change is whitespace only; other keys in the diff come from other agents (connection `position`, column `table/schema/sourceName`, table detail, ddl). PG goldens regenerated against appdb 55433.
5. Statement entries: `core/query/service.go` (4-line Edit, `StatementResult.Approved`): after `--allow-write --yes` the entry is `verdict: allow`, `approved: true`, `executed: true`, reason kept. Test in `tests/query/service_test.go`, golden `sql_write_approved_json`.
6. Column source table: the core already sends `table`, `schema`, `sourceName` (query-features); the CLI JSON carries them. Nothing to wire.
7. Skill 0.2.0 (`skill/dbview/`, bundle regenerated with `go generate ./internal/cli`): covers meta, ddl, data, txn/`--manual`, ai, mcp, runtime, approvals, app, drivers, completions, commands, with safe-use rules.
8. Sweep: new `dbview commands` (tree as JSON), `examples.go` (central Examples table), `tests/cli/sweep_test.go` (help and examples for every command, shared flag names, one envelope and a matching exit code 0 to 6 for every command, unknown flag is exit 2, completion offers every command and flag, no test password in any golden or help, JSON layout rule), `scripts/cli-smoke.sh` (142 steps on SQLite and PG 55433, 0 failed; leaves no keychain entry).
9. Orchestrator request: `cli.Services.History` added and wired in `cmd/dbview/main.go`; `ddl apply` now records history (`ddlService` in `root.go`; test `ddl_history_test.go`, golden `ddl_apply_history_human`). `DBVIEW_TEST_PG` was set explicitly on every run; env.sh was not used.
- Verified: `go vet`, `golangci-lint --build-tags desktop` (0 issues on internal/cli, tests/cli, tests/runtime, mcp, cmd/dbview), `go test -race ./tests/cli` (also TZ=Asia/Tokyo, with PG), tests/runtime, tests/mcp, tests/query pass.
- Matrix: R10, C01, C02, C08, C12 set to Built; counts line recomputed. Design doc 08 and `13-user-test-guide.md` updated.

## Open
- `transfer` and `tasks` CLI files did not exist when I finished: the skill, `examples.go` and the smoke script do not mention them. The sweep tests pick them up automatically (they fail if a command has no Example); add them to `skill/dbview/references/commands.md` and SKILL.md, then `go generate ./internal/cli`. `data apply` and `ddl` mutations are not run by the smoke script (help check only).
- `scripts/cli-smoke.sh` skips `runtime`, `mcp enable` (keychain) unless `SMOKE_AGENT=1`.
- `app` knows only apps started by `dbview app start`; the real app has no control socket yet (readiness is the `started` log line). Not run against the real `dbview-app` binary.
- `drivers upload --dry-run` does not validate the jar; PowerShell script and Windows paths not run.
- `sql`/`meta` take the connection as an argument (not `--connection`); only `history`, `queries`, `ai` use the flag. Left as designed.
- `tests/cli/connections_test.go` bad-kind case changed from `trigger` to `bogus` (meta now accepts trigger).

## Files touched outside my ownership
`core/query/service.go` (Approved), `mcp/server.go` (Host.Restart), `tests/runtime/cli_test.go` (`"running":true`), `tests/query/service_test.go`, `cmd/dbview/main.go`, `internal/cli/ddl.go` (one helper call), `driver/jdbc/driverfiles.go` (new), matrix, design doc 08, user test guide.

## Needs from other agents
- transfer: register `transfer` and `tasks` through `registerGroup`, give each command an Example, avoid `--db`, `--conn`, `--dryrun`.

## Follow-up: transfer, tasks, --group, --mode, --cap
- Skill (SKILL.md transfer flow and table rows, references/commands.md, safety.md, CHANGELOG 0.2.0) now covers `transfer export|preview|import|run-file`, `tasks list|get|log|cancel|resume`, `sql count --mode --cap`, `connections list|update --group`; bundle regenerated.
- scripts/cli-smoke.sh: export, preview, dry-run, approval refusal and real import round trip with row-count compare on SQLite and on PG (schema r2_cli2_smoke), run-file, tasks list/get/log/unknown id, count modes, `--group`. 174 steps, 0 failed. Only `tasks resume` is not exercised.
- examples.go needed no change: the transfer and tasks authors supplied Examples. `diff` and `charts` not added (not built yet).
