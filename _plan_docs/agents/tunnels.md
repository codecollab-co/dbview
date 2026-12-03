# Status: tunnels (agent 6)

## Done
- `backend/tunnel/`: `Open(ctx, spec, opts...) -> Tunnel{LocalAddr, Health, Close}` with specs for SSH, AWS SSM, Azure Bastion, GCP IAP, Cloud SQL Auth Proxy, OCI Bastion; `Token` for RDS IAM and Entra; `Runner` port (`ExecRunner` with minimal env); `Access` adapter for `conn.CloudAccess`.
- SSH: password, key file, passphrase, agent, known_hosts with trust-on-first-use callback (`NextAction: trust_host_key`), changed key always refused, keepalive, reconnect (3 tries, doubling delay). Listener on 127.0.0.1, random port.
- CLI supervision: own process group, ready line, 15 s health, restart then `failed`, SIGTERM then SIGKILL after 3 s, masked log ring (200 lines).
- Errors with hints: missing CLI or plugin, expired SSO, not signed in, wrong region, instance not connected, denied, Bastion without native client, IAP denied, port in use (`tunnel/errors.go`).
- `core/conn`: `tunnel.go` (port `CloudAccess`, `WithCloudAccess`, `SetTunnelSecret`, session wrapper that closes the tunnel and keeps `driver.Pager`); Test shows tunnel steps.
- Vendor docs read and recorded with URLs and date 2026-12-02 in `_architecture_docs/07-tunnel-architecture.md`. Two changes from the plan: Cloud SQL uses the Auth Proxy binary, not the in-process connector; IAP reaches a VM port, not another host.
- Tests: `tests/tunnel` has 24 top-level tests (plus 1 skipped), all pass with `-race`: 7 SSH against Docker OpenSSH on 55438 forwarding to PG 55433 (key, password, passphrase, TOFU, changed key, wrong login, unreachable target, reconnect after `docker restart`, port released); 9 fake-CLI tests (several are tables) (all 4 clouds, errors, restart, failed state, tokens, OCI cleanup); 8 `core/conn` integration tests; `TestRealAWS` is skipped. `tests/conn` still passes. golangci-lint: 0 issues on my packages; `GOOS=windows go vet ./tunnel` clean. Run: `make test-tunnel`.
- `_plan_docs/12-aws-real-run.md`: prerequisites, create/cleanup commands, expected output, error checks.
- Feature list: SSH tunnel and the four cloud lines set to `[~]`; parity R03 set to Built.

## Open
- Not confirmed from vendor docs, check in a real run: `az` ready line, `cloud-sql-proxy` ready line, SSM plugin `Waiting for connections`, OCI JSON keys. A wrong line shows as a 30 s timeout with the log in the detail; fix is one regex per provider file.
- Not built: SSH jump hosts, `tunnel.state` events and the tree dot, listing CLI profiles for the form, `Save`-time validation of tunnel options (checked at Open/Test), a tunnel-lost error code on live sessions (calls fail as connection errors), Windows process-group kill (only the helper is killed).
- Fake CLIs need `python3`. Azure, GCP and OCI never ran against a real cloud.
- TLS `verify-full` through a tunnel needs the drivers to read `Options["tls.serverName"]` (the real host name); no driver does yet.

## Files touched outside my ownership
- `backend/core/conn/service.go` (Edit: `cloud` field, `Open` calls `applyAccess`/`attach`, one line in `Test`, `Delete` also removes the tunnel secret).
- `backend/internal/app/app.go` (Edit: import and one `WithCloudAccess` line after `conn.New`, known_hosts at `<home>/known_hosts`).
- `Makefile` (Edit: `test-tunnel` target at the end).
- `backend/go.mod`, `go.sum`: `golang.org/x/crypto v0.59.0` now direct (`go get` also raised x/sys, x/term, x/text a patch level).
- `_plan_docs/00-feature-list.md`, `04-parity-matrix.md` (rows above).
- `~/.claude-failures/dbview.md` (3 lines).

## Needs from other agents
- cli: flags or a `--option key=value` on `connections create/update` for `tunnel.*` and `credential.*` options (keys listed in `_architecture_docs/07`), a way to call `SetTunnelSecret`, and a `Trust` prompt for `tunnel.Access` (the CLI can ask on a TTY). Until then no surface can set a tunnel.
- app-api / ui-e2e: set `tunnel.Access.Trust` to show the fingerprint dialog; call `SetTunnelSecret` after Save; poll or wrap `Health()` for the status dot.
- Driver owners (pg, mysql, mariadb): read `Options["tls.serverName"]` for certificate checks; the core removes `tunnel.*` and `credential.*` keys from the driver's Options.
- No store migration was needed (no `0200`).
