# Troubleshooting

| Symptom | Look at |
|---|---|
| `command not found: dbview` | It is not installed or not on `PATH`. Tell the user. The install script is `scripts/install-cli.sh` (macOS, Linux) or `scripts/install-cli.ps1` (Windows) in the DBView repository. |
| `INVALID_ARGUMENT` right after upgrading | Flags changed between versions; run `dbview <command> --help`. |
| `AUTH_FAILED` | Wrong user or password. The password can be replaced with `connections update <name> --password-stdin`; ask the user for it, never guess. |
| `CONN_FAILED` | Host, port, firewall, TLS. `connections test <name> --json` shows which step failed. For TLS errors check `--tls` (`disable`, `prefer`, `require`, `verify-full`). |
| `SECRET_UNAVAILABLE` | The system keychain is locked, missing (headless Linux without a Secret Service) or refused access. Tell the user; do not store the password somewhere else. |
| `DRIVER_MISSING`, `JAVA_MISSING` | The database type needs a driver or a Java runtime that is not installed. `dbview types` lists what this build supports. |
| `NOT_FOUND` for a table | Check `--schema` and `--database`; use `meta search <name> <text>`. |
| `TIMEOUT` | Add a filter or `LIMIT`, count first (`sql count`), raise `--timeout`. |
| Output is cut | `hasMore: true`: page with `--page-no`. Long cell values are cut at 64 KB. |
| Table output looks wrong in a script | Use `--json`; table output is for people. |
| `app start` says NOT_FOUND | `dbview-app` is not next to `dbview` and `DBVIEW_APP` is not set. Tell the user (`make app` builds it). `app status` shows `installed`. |
| `app start` times out | The app did not log `started` in time; `dbview logs app` and `<data folder>/app/app.out` show why. `app stop --force` ends it. |
| `mcp restart` says CONFLICT | The MCP endpoint is off. The user enables it with `dbview mcp enable`. |
| `NOT_SUPPORTED` for a runtime | `txn` and `--manual` need the runtime: `dbview runtime start` (the user's decision). |
| `DRIVER_MISSING` | `dbview drivers list`; the user can run `drivers download <driver>` (Maven Central, checksum checked) or `drivers upload`. |
| Output is one long line | That is the compact layout for pipes. Parse it as JSON, or add `--pretty` to read it. |
| `skill install` says CONFLICT | A folder DBView did not create is there. Show the path to the user. `--force --yes` moves it aside, it does not delete it. |

Logs: `dbview logs` shows one line per command (time, exit code, command, error code). It never contains arguments or SQL.
The history of statements is `dbview history list`.
