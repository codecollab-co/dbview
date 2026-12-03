# Tunnel and cloud access architecture

Two different jobs, kept separate:

| Job | Port | Example |
|---|---|---|
| **Network path** to a database that is not directly reachable | `Tunnel` | SSH bastion, AWS Session Manager, Azure Bastion, Google IAP, OCI Bastion |
| **Credentials** that are short-lived tokens, not passwords | `CredentialProvider` | RDS IAM token, Azure Entra token, Cloud SQL IAM login |

A connection can use neither, one, or both.

## 1. Interfaces (as built)

`backend/tunnel/` is an adapter package. The core cannot import it (depguard), so `core/conn` declares the port it needs and `tunnel.Access` implements it.

```go
// package tunnel
func Open(ctx, spec Spec, opts ...Option) (Tunnel, error)   // Spec: SSHSpec, AWSSSMSpec, AzureBastionSpec, GCPIAPSpec, GCPCloudSQLSpec, OCIBastionSpec
type Tunnel interface { LocalAddr() string; Health() Health; Close() error }   // LocalAddr is 127.0.0.1:<random port>
func Token(ctx, spec CredentialSpec, opts ...Option) (domain.Secret, error)     // AWSRDSIAMSpec, AzureEntraSpec
type Runner interface { LookPath; Run; Start }              // the command-runner port; tests use fake scripts

// package core/conn
type CloudAccess interface { OpenTunnel(...); Token(...) }  // set with Service.WithCloudAccess
```

The driver connects to the local address. The real host name goes to the driver in `Options["tls.serverName"]` so a driver can still check the certificate (the drivers do not read it yet).

### Connection settings

Everything lives in `Connection.Options` (no model change). Keys: `tunnel.kind` (`ssh`, `aws-ssm`, `azure-bastion`, `gcp-iap`, `gcp-cloudsql`, `oci-bastion`), then `tunnel.<provider>.<setting>` (for example `tunnel.ssh.host`, `tunnel.aws.instance`, `tunnel.aws.profile`, `tunnel.aws.region`), and `credential.kind` (`password`, `aws-rds-iam`, `azure-entra`) with `credential.*`. `tunnel.ParseSettings` is the one place that lists them and rejects bad values with INVALID_ARGUMENT naming the field. The SSH password or key passphrase is a secret stored under `connection/<id>/tunnel` (`Service.SetTunnelSecret`); only the profile name and key file path are stored otherwise. DBView never reads cloud secret keys.

## 2. Providers

| Kind | Mechanism | Needs on the machine |
|---|---|---|
| `ssh` | built-in Go client: key, password or agent; jump hosts; keepalive; known-hosts check | nothing |
| `aws-ssm` | runs `aws ssm start-session` with the port-forwarding document to a target instance | `aws` CLI and its Session Manager plugin, logged in |
| `aws-rds-iam` (credential) | `aws rds generate-db-auth-token`, refreshed before expiry | `aws` CLI or SDK credentials |
| `azure-bastion` | runs `az network bastion tunnel` | `az` CLI, logged in, Bastion SKU that allows native client |
| `azure-entra` (credential) | `az account get-access-token` for the database resource | `az` CLI |
| `gcp-cloudsql` | runs `cloud-sql-proxy --address 127.0.0.1 --port N [--private-ip] [--auto-iam-authn] INSTANCE` | `cloud-sql-proxy`, application default credentials |
| `gcp-iap` | runs `gcloud compute start-iap-tunnel` | `gcloud`, logged in, IAP permission |
| `oci-bastion` | `oci bastion session create-port-forwarding`, wait for ACTIVE, then an in-process SSH forward to `host.bastion.<region>.oci.oraclecloud.com` (user = session OCID); the session is deleted on close | `oci` CLI, configured profile, an SSH key pair |

### Verified against vendor docs (2026-12-02)

Each provider keeps its flags in one file (`tunnel/aws.go`, `azure.go`, `gcp.go`, `oci.go`, `token.go`).

| Provider | Source read | What it confirmed or changed |
|---|---|---|
| AWS SSM | https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-sessions-start.html | Forwarding to a host other than the instance uses document `AWS-StartPortForwardingSessionToRemoteHost` with parameters `host`, `portNumber`, `localPortNumber`; needs SSM Agent 3.1.1374.0 or later on the instance and the Session Manager plugin locally. |
| AWS RDS IAM | https://docs.aws.amazon.com/cli/latest/reference/rds/generate-db-auth-token.html | `--hostname`, `--port`, `--username` required; `--region`, `--profile` are global options. The token is valid 15 minutes and only matters while connecting. |
| Azure Bastion | https://learn.microsoft.com/en-us/cli/azure/network/bastion?view=azure-cli-latest | `az network bastion tunnel` is in the `bastion` extension (installs on first use). Required `--port` (local) and `--resource-port`; target by `--target-resource-id` or `--target-ip-address`; the host needs native client tunnelling (`az network bastion update --enable-tunneling`). |
| Azure Entra | https://learn.microsoft.com/en-us/cli/azure/account?view=azure-cli-latest#az-account-get-access-token | `--resource-type oss-rdbms` is the documented type for PostgreSQL and MySQL; `--query accessToken -o tsv` prints just the token. Token lives 5 to 60 minutes. |
| Google IAP | https://docs.cloud.google.com/iap/docs/using-tcp-forwarding | `gcloud compute start-iap-tunnel INSTANCE PORT --local-host-port=localhost:N --zone=Z` prints `Listening on port [N].` **It reaches a port on the VM itself, not another host**: the database must run on that VM, or the VM must be an SSH jump host (not built). Needs role IAP-secured Tunnel User and a firewall rule for 35.235.240.0/20. |
| Cloud SQL | https://github.com/GoogleCloudPlatform/cloud-sql-proxy (README) and https://docs.cloud.google.com/sql/docs/postgres/sql-proxy | Flags `--port`, `--address`, `--private-ip`, `--auto-iam-authn`; instance name is `project:region:instance`. **Changed**: the Auth Proxy binary replaces the in-process Go connector, because the connector adds a large dependency and cannot be tested without Google; it fits the same supervisor as the other CLIs. |
| OCI Bastion | https://docs.oracle.com/en-us/iaas/tools/oci-cli/latest/oci_cli_docs/cmdref/bastion/session/create-port-forwarding.html and https://docs.oracle.com/en-us/iaas/Content/Bastion/Tasks/connectingtosessions.htm | `--bastion-id` required; `--ssh-public-key-file`, `--target-private-ip`, `--target-port`, `--session-ttl` optional. The forward is `ssh -N -L local:ip:port -p 22 <sessionOCID>@host.bastion.<region>.oci.oraclecloud.com`; DBView does the SSH part in process. The target subnet must allow the bastion's IP. |

Not confirmed from a doc and therefore to check in the first real run (`_plan_docs/12-aws-real-run.md` for AWS): the "ready" lines of `az` (`Tunnel is ready`) and `cloud-sql-proxy` (`ready for new connections`), the plugin's `Waiting for connections` line, and the JSON keys of `oci bastion session get` (`data.id`, `data."lifecycle-state"`). If a ready line is wrong the open times out after 30 s with the tunnel log in the error detail; fix it in the one provider file.

## 3. Process supervision (CLI-based providers)

1. Pick a free local port (bind to port 0, read it, release).
2. Start the CLI as a child in its own process group, with a minimal environment (profile and region variables only).
3. Wait for the "ready" signal: a known output line, or the local port accepting a TCP connection, whichever the provider defines. Timeout 30 s.
4. Health-check every 15 s with a TCP dial. On loss, mark `degraded`, restart up to 3 times with backoff, then `failed`.
5. On `Close` or app exit, terminate the whole process group, then kill after 3 s.
6. Output of the child goes to a ring buffer (200 lines) shown in a "tunnel log" panel, with secrets masked (`Health().Log`).

As built: ready is the provider's output line, not a TCP probe (a probe would open a session on the far side); the restart keeps the same local port; health is a TCP dial every 15 s and process exit; the SSH tunnel uses the same restart policy with `keepalive@openssh.com` every 15 s. Timings are in `tunnel.Timing`.

## 4. Pre-flight checks

Before starting, each provider runs checks and returns one clear message per problem:

| Check | Message example |
|---|---|
| CLI installed | "AWS CLI not found. Install it, then try again." |
| Logged in | "Not signed in to Azure. Run `az login`." |
| Plugin present | "Session Manager plugin is missing." |
| Permission | "Your account cannot start a session on i-0abc..." |
| Target reachable | "Local port is open but the database did not answer." |

`Service.Test` shows the stages one by one: `get database token` (when used), `resolve CLI`, `authenticate`, `open tunnel`, `reach target` (SSH: `authenticate`, `open tunnel`, `reach target`; OCI adds `create session`, `wait for session`, `connect to bastion`), then `connect`, `ping`, `server version`. `reach target` for SSH means the SSH server could open a connection to the database host; for the CLI providers it means the local port accepts connections.

Errors are TUNNEL_FAILED (AUTH_FAILED for tokens and SSH logins) with a hint: missing CLI or plugin, expired SSO (`aws sso login --profile X`), not signed in, wrong region, instance not connected, permission denied, Bastion without native client, IAP denied, port already in use. The patterns are one table in `tunnel/errors.go`.

**Host keys.** SSH checks `known_hosts` (DBView's own file, `<home>/known_hosts`). A server not in the file is refused with `NextAction: trust_host_key` and its SHA256 fingerprint in the detail, unless the adapter passes a trust callback (`tunnel.Access.Trust`), which the UI uses to ask the user; accepting appends the key. A server whose key differs from the recorded one is refused every time, with no way to accept from DBView: the hint names the file and the line to remove.


## 5. Profiles

The form lists profiles found by the CLIs (not built: the backend has no profile listing yet) (AWS profiles, Azure subscriptions, gcloud configurations, OCI profiles) so you pick instead of type. DBView stores the profile name only; it never reads or stores cloud secret keys.

## 6. State and events

Built: `Tunnel.Health()` returns `up`, `degraded`, `failed` or `closed` with a message, the restart count and the log. Not built: `tunnel.state` events and the tree dot (the runtime or app layer polls `Health()` or wraps it); a dropped tunnel makes driver calls fail with a connection error rather than `TUNNEL_FAILED` today. Closing a session closes its tunnel (`conn` wraps the session; the Pager capability is kept).

## 7. Testing

- SSH: `tests/tunnel/ssh_test.go` builds `testdata/tunnel/sshd` (Alpine OpenSSH), runs it on port 55438 forwarding to the test PostgreSQL (55433) through `host.docker.internal`, and covers key and password login, passphrase, first-use trust, changed host key, wrong login, unreachable target and reconnect after `docker restart`. Run with `make test-tunnel` (needs `make pg-up`).
- CLI providers: fake scripts in `testdata/tunnel/bin` (aws, az, gcloud, oci, cloud-sql-proxy, session-manager-plugin) behind `ExecRunner{PATH, HOME}`, with behaviours (expired, not signed in, exits early, never ready, dies once) set by files in the temp HOME. They need `python3` for the listener. No test calls a real cloud or reads a real credential.
- `core/conn` integration: `tests/tunnel/conn_test.go`.
- Real cloud runs are manual: `_plan_docs/12-aws-real-run.md`.
