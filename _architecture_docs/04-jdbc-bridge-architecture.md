# JDBC bridge architecture

Reaches the 25 database types that have no good Go driver, and carries SQL Server and Oracle until native drivers exist. Everything else works without Java. Spike D measured the design below on 2026-12-02 (numbers in `_plan_docs/08-spike-results.md`); where the measurements or the build disagreed with the first draft, the change is marked **changed** with its reason.

## 1. Shape

```
Go core ──stdio (framed JSON-RPC)──► Bridge (Java 17+, one JVM)
                                         ├─ driver loader (one class loader per driver id)
                                         ├─ connection table
                                         └─ statement table (cursors)
```

- One bridge process serves every bridge database. It starts on the first connect to one and stops after 10 minutes with no open session (`Config.IdleTimeout`).
- The Go side (`backend/driver/jdbc`) is a normal `driver.Driver`; the rest of the app cannot tell the difference. A database type is a `Spec` (data): id, port, URL template, properties, TLS properties, error codes, paging template. Adding a type means adding a `Spec`, not code.
- **changed**: no Maven project and no Jackson. The sidecar is three Java files compiled with plain `javac` (`backend/bridge/build.sh`, `--release 17`) into an 18 KB jar with no dependencies, and a 100-line JSON reader. A dependency-free jar starts in 45 ms and can be built on any machine that has a JDK.

## 2. Protocol

Transport: stdin and stdout of the child. Frame = 4-byte big-endian length + UTF-8 JSON, at most 64 MB. Logs go to stderr only; the sidecar also points `System.out` at stderr so a driver that prints cannot corrupt the stream.

Messages are JSON-RPC style: `{id, method, params}` → `{id, result}` or `{id, error:{kind, message, sqlState, vendorCode, class}}`. Requests run concurrently on the sidecar, so a `stmt.cancel` is handled while an `execute` is still running. `kind` is `sql`, `cancelled`, `closed`, `driver`, `bad_request` or `internal`.

**changed**: the caller chooses the handles (`conn`, `stmt`). A cancel or close can then name a statement or connection whose `execute` or `open` has not answered yet (the sidecar registers the handle before it dispatches the work).

| Method | Purpose |
|---|---|
| `hello` | protocol version, Java version and VM, build, max heap |
| `drivers.load` | register the jar files of a driver id; returns the JDBC driver classes found |
| `conn.open` | URL, properties, user, password, read-only, schema; returns product, version, catalog, default schema |
| `conn.close`, `conn.ping` | |
| `conn.tx` | `begin` (autocommit off), `commit`, `rollback` (autocommit back on) |
| `stmt.execute` | sql, fetch size, first batch size; returns columns and the first batch, or an update count |
| `stmt.fetch` | next batch from a cursor |
| `stmt.cancel`, `stmt.close` | close can cancel first (`cancel: true`) |
| `meta.catalogs`, `.schemas`, `.tables`, `.columns`, `.keys`, `.indexes` | `DatabaseMetaData` result sets as text rows; the Go side reads columns by name, ignoring case |
| `shutdown` | clean exit |

`meta.routines` is not built yet. Batches end at the requested row count or about 1 MB of JSON. A mismatch in the `hello` protocol number refuses the process with a clear error.

Cells: the sidecar types each value by `java.sql.Types` and sends it as the JSON value that keeps it exact: integers as numbers, decimals as strings (a whole number that fits is an integer, because Oracle has no integer type), doubles as numbers (`NaN` and the infinities as strings), `REAL` read as a float32 so `0.1` stays `0.1`, booleans, dates and times as the driver's text, bytes as base64, everything else as text. A text over 64 K characters or bytes over 64 KB is cut and sent as `{v, n}` with the real length; the Go side turns that into `Truncated` and `Size` of `domain.Cell`.

## 3. Lifecycle and failure handling

| Event | Behaviour |
|---|---|
| Java missing | `JAVA_MISSING` with the hint "install a JDK or JRE 17 or newer, or set `DBVIEW_JAVA_HOME`" and next action `install_java`. A download of a trimmed runtime into `~/.dbview/runtime` is the planned fix and is not built. |
| Finding Java | In order: `Config.JavaHome`, `DBVIEW_JAVA_HOME`, `~/.dbview/runtime`, `JAVA_HOME`, then a search (macOS `java_home`, Homebrew folders, `PATH`). Each candidate is tried by starting the real sidecar, so a stub such as `/usr/bin/java` on macOS or a Java older than 17 (the jar's class version is 61) simply fails and the next is tried. |
| Driver jar missing | `DRIVER_MISSING` with the download address, or the folder to put the vendor's jar in (`~/.dbview/drivers/<driverId>/*.jar`). |
| Bridge jar missing | `INTERNAL` with the hint to run `backend/bridge/build.sh` or set `DBVIEW_BRIDGE_JAR`. |
| Bridge crashes | Calls in flight fail with `CONN_FAILED`; every session of that process is closed (`SESSION_CLOSED`); the next connect starts a new process. |
| Cancel and timeout | When the caller's context ends, the Go side sends `stmt.cancel`. The call may take `KillGrace` (5 s) to answer; after that the process is killed and the sessions fail as above. The error returned is the context's own (`CANCELLED` or `TIMEOUT`). |
| Parent exits | The sidecar reads stdin; end of file ends the process. A parent killed with `-9` closes the pipe, so the sidecar never outlives it. |
| Memory | `-Xmx512m` (`Config.MaxHeapMB`), `-XX:+ExitOnOutOfMemoryError`, `-XX:+UseSerialGC`. |
| Slow connect | The call is abandoned when its context ends and the connection is closed when the late answer arrives. With no deadline from the caller, opening is bounded to 30 s. |

JVM flags (measured, section 8 of the spike results): `-XX:+UseSerialGC -XX:-UsePerfData -XX:+ExitOnOutOfMemoryError -Xshare:auto -Xmx512m`. **changed**: C1-only compilation (`-XX:TieredStopAtLevel=1`) and a class-data archive were tried and rejected; the first cut streaming throughput by a third (730k against 1.1M rows/s) for 2 ms of start time, the second gained nothing (42 ms against 37 ms).

## 4. Drivers

- Stored in `~/.dbview/drivers/<driverId>/*.jar` (override with `Config.DriversDir` or `DBVIEW_DRIVERS_DIR`).
- A `Spec` can carry a Maven Central source with a pinned SHA-256. `Bridge.InstallDriver` downloads it, refuses a file that does not match, and moves it into place. The pinned hashes were checked against the checksums Maven Central publishes (SHA-1 for all four; SHA-256 where Central has it). Where a vendor requires a login, the user supplies the jar and the UI says there is no published checksum.
- Never committed to the repo.

| Type | Driver | Version pinned |
|---|---|---|
| SQL Server | `com.microsoft.sqlserver:mssql-jdbc` | 13.6.3.jre11 |
| Oracle | `com.oracle.database.jdbc:ojdbc17` | 23.26.4.0.0 |
| H2 (tests) | `com.h2database:h2` | 2.5.252 |
| HSQLDB (tests) | `org.hsqldb:hsqldb` | 2.7.4 |

- Each driver id gets its own class loader, so two drivers with clashing libraries can coexist.

## 5. Security

- The bridge has no network listener. Only its parent can talk to it.
- JDBC drivers are code. The UI warns once when the user installs a driver from outside the list, and shows the file hash.
- The password travels only in `conn.open`; it is never logged, and the Go side removes it from any error text before it is returned.
- URLs are built by the Go side from structured fields. `{host}` and `{database}` in a URL template must match a strict character set, so a field can never add URL parameters; everything else goes in JDBC properties, which are not parsed. User options override the properties (an advanced setting).
- Read-only: `Connection.setReadOnly(true)` is always called, but only some drivers enforce it. A `Spec` says which (`NativeReadOnly`: HSQLDB yes; H2, SQL Server and Oracle no). For the others, the Go driver checks each statement of a read-only session with the Guard rules of the type's dialect and refuses non-reads with `READONLY_BLOCKED`. That is a second layer behind the Guard in the core, not a replacement for a database account without write rights.

## 6. Source layout

```
backend/bridge/              the Java sidecar
backend/bridge/src/dbview/bridge/{Main,Handlers,Json}.java
backend/bridge/build.sh      javac + jar; output in backend/bridge/build/ (git-ignored)
backend/driver/jdbc/         Go side: bridge (process owner), proc (framed client), session, cell, meta, errors, spec, types, drivers
backend/tests/jdbc/          H2 and HSQLDB suites, failure tests, optional real-server suites
```

## 7. Testing

- Contract suite on H2 and HSQLDB, which run inside the sidecar and need no container. H2 needs `LAZY_QUERY_EXECUTION` to stream; HSQLDB builds a whole result before the first row, so its "huge" result is a finite 300,000-row table. HSQLDB folds names to upper case and the suite expects lower case, so its sessions go through a test-only shim (see the status file).
- Failure tests: Java missing, driver missing, bridge jar missing, URL fields checked, password never in an error, unreachable server, bridge killed with a call in flight, process stopped so that a cancel cannot be honoured, idle stop, clean stop, exit on closed stdin.
- Real servers: SQL Server on port 55436, Oracle on 55437 (`DBVIEW_TEST_MSSQL`, `DBVIEW_TEST_ORACLE`). A type's box is ticked only after the contract suite passes on its real server.
- A fake driver and a fake bridge sharing JSON fixtures (the first plan) were not built; the H2 path exercises the protocol end to end and the failure tests cover the process handling.

## 8. Open

- Whether to ship the sidecar as a plain jar next to the app (now) or as a jlink image with its own runtime (about 40 MB); decide when the runtime download is built.
- The runtime download itself, and the driver-install UI.
- PL/SQL blocks: the Guard splits text at semicolons, so an anonymous block arrives in pieces. Blocks are refused (default deny) until the Guard and the driver agree on a block form.
- SQL Server paging: `OFFSET ... FETCH` needs an `ORDER BY` at the end of the statement itself, and a wrapped subquery cannot have one. SQL Server therefore has no `Pager` yet and paged runs answer `NOT_SUPPORTED`.
- Large objects are read whole by the driver before they are cut (`getString`, `getBytes`); a streaming read is needed for multi-gigabyte LOBs.
