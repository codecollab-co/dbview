# CLI behaviour pass (rows C01 to C16)

Date: 2026-12-02. Agent `parity-cli`. Both CLIs were run against the same databases: PostgreSQL 18.7 (`parity_cli`: a table of 25 column types with NULL and edge values, a 10 000-row table, a 1 000 000-row table, a view, a second schema) and MySQL 8.0 (`parity_cli`, 2 small tables). DBView is the local build of this tree. Raw captures (stdout, stderr, exit code, one file each) are kept outside the repo in `the local reference folder (not published)/parity-evidence/cli/`.

Results: **same** (S), **better** (B), **different but acceptable** (D), **worse** (W), **missing** (M). A result in the form `W → fixed` was worse before this pass and has a golden test now.

## 1. How the reference side was run

| Item | What was done |
|---|---|
| The CLI | Release binary 0.2.1 (macOS arm64) from the project's own installer script, into a throwaway prefix. The script fetched the release manifest from the project's GitHub releases, then the tarball from the project CDN, and refused to continue unless the tarball's SHA-256 matched the manifest (`fd392a2fbc021ff107812fc1ee96a284ec0e6c1295fc95f13e15ecfc90564bde`; the extracted binary is `f99e450c62511531358ff0e3903b3e0acb835f6736c21ccb335c6eb3901ed776`). Run with `HOME`, `the reference app_CLI_BIN_DIR`, no PATH edit, no completions install. No shell profile, PATH or real home config was touched. |
| The installer on macOS | The script stops with "non-canonical host" under a UTF-8 locale (`en_IN.UTF-8`): in the system `sh` the pattern `*[A-Z]*` also matches lower-case letters. It works with `LC_ALL=C`. Our own `scripts/install-cli.sh` has no character ranges. |
| The runtime | The CLI starts the project's desktop app as its runtime, and that path is fixed to the system applications folder, so installing the app was not done (it is outside a throwaway prefix). Instead the reference server image 5.3.0 ran in Docker in the same mode the CLI uses (`runtime.mode=cli`, bearer token, loopback only, own data volume, encryption key file outside the home folder), published on `127.0.0.1:10825` through a small socat sidecar (the mode binds the container's loopback only). A stand-in local process plus a state file made the CLI accept it as its runtime. No credentials, no AI keys, no account. |
| Rig limits | The server reports itself as edition `pro`, not `community`, in this mode, so every reference command ran with `--edition pro`. The reference runtime was never started by the CLI itself (needs the desktop app). `mcp enable/tools/call`, `start/stop/restart`, `install`, `update` need the desktop app and were not run beyond their error and dry-run shapes. SQLite was run on our side only (the reference server runs in a container and has no folder shared with the host). |

## 2. Scenarios

### C01, C12 status and version

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-01 | `version`, `-v`, `--version`, `--json` | S | same forms; ours adds the contract number |
| CLI-02 | `status` and `status --json` | D | the reference prints one block per edition (app installed, runtime, MCP); ours one block (version, data folder, skills, runtime state). Ours has no app state until the launcher exists (C02) |

### C03 runtime

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-03 | `runtime status` while running | D | reference: pid, url, health; ours: pid, version, contract, socket, MCP flag |
| CLI-04 | `runtime start` twice, `stop` twice | S | idempotent on both sides, exit 0 |
| CLI-05 | `runtime stop` | S | both shut the runtime down and report `stopped`; the reference waited 10.7 s for the stand-in process |
| CLI-06 | a command with and without a runtime | S | ours runs the same command attached or with `--headless` and returns the same data |

### C04 list, show, test

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-07 | list connections | S | W → fixed: ours had no `--page-no/--page-size`. Now `meta.page {no,size,total,hasNext}`, data stays an array (the reference puts `pageNo/pageSize/total` around an `items` array) |
| CLI-08 | show one connection | B | ours adds mode, TLS, whether a password is saved; the reference hides user and URL |
| CLI-09 | show or test an unknown id | B | ours NOT_FOUND, exit 5, names the command to list; the reference exit 1 and a generic "system error, no message" |
| CLI-10 | test with wrong password, wrong user, unknown database, closed port, unknown host, unreachable address (10 s) | B | ours: AUTH_FAILED (exit 3), CONN_FAILED, TIMEOUT (exit 6), each with a hint and step list. The reference exit 1 for all; for a closed port its message is only "connection failed" |
| CLI-11 | test with temporary parameters, PostgreSQL and MySQL | S | both connect; ours shows the server version and steps |
| CLI-12 | test with no arguments | S | both exit 2 / usage error with a hint |

### C05 create, update, delete

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-13 | create with host, port and database | B | the reference server refuses the request ("url cannot be combined with host, port, or database"): the CLI builds a URL and also sends the parts. Ours works |
| CLI-14 | create from a URL | S | both work (the reference needs a JDBC URL, ours a `postgres://` style URL) |
| CLI-15 | create a second connection with the same name | D | the reference allows duplicate aliases; ours refuses with CONFLICT |
| CLI-16 | create without a password | D | the reference requires `--password`; ours stores none and says so |
| CLI-17 | create with an unknown type | B | ours INVALID_ARGUMENT with the list command; the reference a generic server error |
| CLI-18 | update alias, update with no change | S | both succeed |
| CLI-19 | update an id that does not exist | B | the reference answers success with an invented record; ours NOT_FOUND |
| CLI-20 | change to a writing mode | B | ours needs `--yes`; the reference has no modes |
| CLI-21 | delete without `--yes`, with `--yes`, twice | S | both refuse without `--yes`; ours exit 4 `NEEDS_APPROVAL`, the reference exit 1; a second delete: ours NOT_FOUND, the reference a generic error |
| CLI-22 | `--dry-run` on create, update, delete | B | none on the reference's `db` commands |
| CLI-23 | `--environment-id`, `--space-id`, `--storage-type`, `--service-*` | D | the reference app's own fields; ours has mode, environment label, colour, TLS, tunnel options |

### C06 metadata

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-24 | databases | S | same list; the reference adds six always-empty fields |
| CLI-25 | schemas | B | ours says which are system schemas (the reference returns `null`); MySQL: ours lists the database as a schema, the reference an empty list |
| CLI-26 | tables, paging (`--page-no 2 --page-size 2`, page past the end, page size 0) | S | W → fixed: ours had no paging flags. Now `meta.page`; page size 0 means everything, a bad size or `--page-no` without `--page-size` is INVALID_ARGUMENT (the reference quietly resets to 1 and 100) |
| CLI-27 | tables without a schema | D | the reference mixes every schema including system ones; ours lists the default schema, or every non-system schema with `--search` |
| CLI-28 | views and sequences | B | `--kind view` or `--kind sequence`, `--search`; the reference lists tables only |
| CLI-29 | table detail: columns, types, defaults, comments, primary key | D | same facts; ours has full type text (`numeric(8,2)`) and omits fields the reference sends as noise (`dataType`, `schemaName`, ...) |
| CLI-30 | table detail: indexes, foreign keys, auto-increment flag, table comment, column size | **W** | the reference lists indexes (name, unique, method, foreign) and flags auto-increment; ours has no index or key list and no table comment. Needs driver metadata (not an area of this agent). **Open** |
| CLI-31 | table detail of a missing table | B | ours NOT_FOUND exit 5; the reference prints success with `null` |

### C07 SQL

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-32 | `select` JSON shape | D | ours one envelope with `statements[]` (typed values, `hasMore`, `page`); the reference sends every value as a string, a synthetic first column named `sqlResult.rowNumber : no message.` (an untranslated key) and `hasNextPage` |
| CLI-33 | `--page-no`, `--page-size`, last page, page past the end | S | same rows, same next-page flag. Ours also reports `firstRow` |
| CLI-34 | page size above the limit, page size 0 or negative, page number 0 | D | the reference clamps silently (1000 rows, page 1); ours refuses over 10 000 and below 1, with INVALID_ARGUMENT |
| CLI-35 | several statements in one call | B | the reference returns only the first result set unless `--result-set-id` is given; ours returns every statement |
| CLI-36 | `--result-set` N, a number that does not exist, 0 | S | N returns that result in both; a missing one: ours says how many statements there are, the reference a generic error; 0 is "all" in ours |
| CLI-37 | paging with several statements | D | ours refuses (paging needs one SELECT); the reference pages the chosen result set |
| CLI-38 | `--no-row-number` | S | ours has no row-number column in JSON; table and CSV honour the flag |
| CLI-39 | output without `--json` | B | the reference prints the same JSON; ours a table, `--format csv` or `--format json` |
| CLI-40 | SQL syntax error, missing table, missing column | B | ours keeps the database message and maps it (SYNTAX_ERROR, NOT_FOUND); the reference: "system error, no message" for all |
| CLI-41 | empty or comment-only SQL | S | both refuse (exit 2 ours, 1 the reference) |
| CLI-42 | comment first (`--sql '-- x\nselect 2'`) | B | the reference's argument parser takes the text for a flag and exits 2 |
| CLI-43 | 25 column types, NULLs, `infinity` dates, `NaN`, bytea, interval, 29-digit numeric, bigint max | B | ours keeps types (numbers as numbers, big numbers as strings, `infinity` as text, bytea as `\xdeadbeef`); the reference garbles `infinity` dates (`8994-08-16`) and bytea |
| CLI-44 | `select *` on the 1 000 000-row table | D | the reference returns 100 rows; ours 1000 (setting `query.limit`) and says `hasMore` |
| CLI-45 | a 3 MB cell | D | the reference replaces it with `[text] 2.86 MB`; ours keeps the first 64 KiB and counts `truncatedCells` |
| CLI-46 | trailing `;`, `;` inside strings and `$$` quotes, `explain`, `show`, `with` | S | same rows |
| CLI-47 | unknown connection id, unknown database, unknown schema | B | ours NOT_FOUND / CONN_FAILED with a message (an unknown schema is an error in ours; the reference ignores it) |
| CLI-48 | MySQL: types, tables | S | same rows; blob shown as hex in ours, garbled in the reference |

### C10 JSON, errors, exit codes

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-49 | success envelope | D | ours `{ok, data, meta{requestId, durationMs}}`, indented; the reference `{ok, data{command, edition, ...}}` on one line. Indented JSON costs agents about 40 % more characters (see Open) |
| CLI-50 | error envelope | D | ours on stdout with `code, message, detail, hint, retryable` and `nextAction`/`risk` when relevant; the reference on stderr with `next_action` (a command to run) and `risk{level, action}` always. Ours can carry `data` (statements that ran before the failure) |
| CLI-51 | exit codes | B | ours 0 to 6 by cause; the reference 0, 1 for every failure, 2 for argument errors |
| CLI-52 | unknown command, unknown flag, missing arguments | S | exit 2 on both. W → fixed: ours said only "accepts 1 arg(s), received 0"; it now adds `usage: dbview sql query <connection> [flags]` |
| CLI-53 | errors without `--json` | S | text on stderr with code and hint |

### C11 safety, dry run, timeout

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-54 | `CREATE TABLE`, `INSERT`, `DELETE` on a default connection | B | the reference ran all three at once; ours refuses on a read-only connection (READONLY_BLOCKED, exit 4) |
| CLI-55 | the same on `ask` and `full` connections | B | ours needs `--allow-write --yes`; without `--yes` NEEDS_APPROVAL |
| CLI-56 | `sql query --dry-run` | B | none in the reference; ours classifies every statement and runs nothing |
| CLI-57 | `--timeout 2s` on `pg_sleep(30)` | B | ours TIMEOUT, exit 6, after 2.3 s and the server statement is gone; the reference has no timeout flag |
| CLI-58 | Ctrl-C during `pg_sleep(40)` | B | ours cancels on the server, exit 6; the reference process dies by the signal (exit -2, no output) and the statement kept running on the server |

### C08 MCP

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-59 | `mcp status`, `config`, `tools`, `call --dry-run` | D | the reference's MCP is the desktop app's endpoint (needs the app and its token); ours is served by the runtime or over stdio. Tool names differ (reference `list_all_datasources`, `execute_sql`, ...; ours `list_connections`, `run_query`, ...) |
| CLI-60 | `mcp call --dry-run`, `mcp restart` | **M** | the reference describes a call without sending it; ours has no `--dry-run` and no `restart` (`disable` then `enable`). These files belong to the runtime-mcp agent. **Open** |
| CLI-61 | `mcp enable`, `tools`, `call` end to end | not run | needs the reference desktop app |

### C09 skill

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-62 | install for `claude-code` and `codex`, update, uninstall | S | both write a skill folder (`SKILL.md` and references) under the client's skills folder and report the path |
| CLI-63 | install with no client | D | the reference installs into `./the reference app-cli`; ours asks for `--client` or `--dir` |
| CLI-64 | install twice | D | the reference refuses without `--force`; ours reports `unchanged` and refuses only a changed or foreign folder |
| CLI-65 | `--dry-run` | B | the reference only on `install`; ours on install, update, uninstall |
| CLI-66 | source of the skill files | B | the reference downloads a zip from the CDN each time; ours is embedded and checked against `skill/` by a test |
| CLI-67 | `skill status` | B | none in the reference |
| CLI-68 | unknown client | S | exit 2 on both |

### C12 logs, completions, help

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-69 | completions for bash, zsh, fish | S | script printed on stdout; ours also PowerShell |
| CLI-70 | `completions` with no shell | S | W → fixed: the reference takes the shell from `$SHELL`; ours needed an argument. Ours now does the same |
| CLI-71 | `completions --install` | M | the reference writes a script and a line into the shell profile. Not built on purpose: DBView does not edit profiles. **Exception**: `dbview completions zsh > file` or `source <(...)` |
| CLI-72 | `logs` | D | the reference shows only the install log (error if none); ours the CLI log with one line per command (never arguments, SQL or secrets) |
| CLI-73 | help text | S | W → fixed: the reference's help has an Examples section on its main commands, ours had none. Added to `sql query`, `meta *`, `connections list/create/test/delete`, `completions`; a test fails if one is lost |

### C02, C13 to C16

| ID | Scenario | Result | Why |
|---|---|---|---|
| CLI-74 | `start`, `stop`, `restart` | not run | the reference needs the desktop app (error `app_not_installed`); ours is Designed (C02) |
| CLI-75 | `install`, `uninstall`, `update` (dry run and errors) | out | C13: no self-update and no app installer in DBView; our install scripts verify a SHA-256 |
| CLI-76 | `login`, `logout` | out | C14: the reference answers `not_applicable` in the community edition |
| CLI-77 | `--edition` | out | C15: one product, one edition |
| CLI-78 | a runtime of the wrong kind | S | the reference reads the health and capability answers first and refuses (`runtime_edition_mismatch`) before any data call, and it also stops that runtime process; ours refuses a runtime with another contract number at connect time with NOT_SUPPORTED (`TestIncompatibleRuntimeIsRefusedBeforeAnyCall`) and does not touch the process. The reference's API-version mismatch case could not be set up |

## 3. Tally (78 scenarios)

| Result | Count | Which |
|---|---|---|
| same | 26 | includes 5 that were worse before this pass and are fixed (CLI-07, 26, 52, 70, 73) |
| better | 26 | |
| different but acceptable | 18 | |
| worse, open | 1 | CLI-30 |
| missing | 2 | CLI-60 open (runtime-mcp), CLI-71 exception |
| not run | 2 | CLI-61, CLI-74 (need the reference desktop app) |
| out of scope | 3 | CLI-75 to 77 |

## 4. Fixes made

All in `backend/internal/cli/` with goldens in `backend/tests/cli/`.

1. Paging on listings: `connections list` and `meta tables` take `--page-no` and `--page-size`; data stays an array and `meta.page` carries `{no, size, total, hasNext}` (`paging.go`, `paging_test.go`, goldens `meta_tables_page2_json`, `meta_tables_page3_human`, `meta_tables_beyond_json`, `conn_list_page_json`).
2. `completions` with no argument uses `$SHELL`.
3. A wrong number of arguments now names the usage line.
4. Examples in help for the main commands.
5. Skill docs (`skill/dbview/references/commands.md`, `json-output.md`), the embedded copy and `_design_docs/08` updated.

## 5. Not fixed

| Item | Why |
|---|---|
| CLI-30 index, key, auto-increment and table-comment detail | needs the driver metadata contract (`backend/driver`, `core/schema`), which this agent does not own. Open for the driver owners |
| CLI-60 `mcp call --dry-run`, `mcp restart` | `mcp*.go` belongs to runtime-mcp |
| CLI-71 `completions --install` | decision, see above |
| JSON is indented | 103 goldens and the skill docs assume it; a `--compact` flag or a compact default is a decision for the orchestrator |
| `verdict` stays `needs-approval` in the statement entry after `--allow-write --yes` ran it (`executed: true`); correct but easy to misread | cosmetic, left |
| columns carry no source table name (the reference has `tableName`) | needs driver result metadata |
