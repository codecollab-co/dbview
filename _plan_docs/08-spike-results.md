# Spike results

Spikes answer one question each before we build on the answer. Date: 2026-12-02. Machine: Apple silicon Mac, Go 1.27.4, Docker 27.5.

## Spike A: Wails shell (done, one check open)

| Question | Result |
|---|---|
| Does Wails v3.1.0 build and start a window with our React app? | Yes. Window opened, page and script served, no errors in the log. |
| Typed Go-to-TypeScript bindings? | Yes. `wails3 generate bindings` produced `SystemInfo` and `Heartbeat` types and the event name constant; a Vitest test guards the event name. |
| Bound call and event reach the screen? | **Confirmed by log (2026-12-02, app-api agent), not by eye.** A probe page loaded in the real window (1280x800) called `GetAppInfo`, got a contract error body as the rejection's `cause` (code and requestId), ran a query, received `query.rows` and rising `system.heartbeat` events with typed payloads, and reported its own text back; the app logged all of it (`DBVIEW_SELFTEST=1`, see `_design_docs/09-e2e-adapter-contract.md` section 7). Single instance and clean shutdown also logged. The real UI cannot be checked yet: its production bundle never starts the Wails runtime until `selectApi()` wires `createWailsTransport` (the app warns about this after 8 s). Layout, colours and feel still need a person. |
| Side finding | A Go module cannot embed files outside itself, so `make app` copies `frontend/dist` into `backend/cmd/dbview-app/web`. |

## Spike C: Postgres streaming with pgx (done)

Setup: Postgres 18 in Docker on loopback, a 1,000,000-row table with 9 columns (bigint above 2^53, numeric, timestamptz, jsonb, bytea, NULLs). Code: `backend/spikes/pgstream` (build tag `spike`).

| Question | Result | Decision |
|---|---|---|
| Stream 1M rows with flat memory? | 1.99 s total, about 500k rows/s, peak heap **4.4 MiB**. First row after 266 ms (includes the server's ORDER BY sort). | Pull-based streaming is confirmed. |
| What if we materialise everything? | Peak heap **1,193 MiB** for the same rows. | Never hold a whole result; cap buffers as designed. |
| Cancel in the middle? | With pgx's cancel-request handler the query stopped 115 ms after cancel (about 3.8k rows were already buffered) and the same connection ran the next query in 1 ms. | Use `CancelRequestContextWatcherHandler` for every pgx connection. |
| Same with pgx default handler? | Stops immediately but **kills the connection**; the next query fails. | Do not use the default; the session would die on every cancel. |
| Slow consumer? | Heap stayed at about 1.1 MiB during a 3 s pause; the TCP window applies backpressure. | A UI that stops pulling costs no client memory. |
| Exact types? | `bigint` above 2^53 arrives as int64 (exact), `numeric` as `pgtype.Numeric` (exact decimal text). | Send both to the UI as strings, as designed. |

Findings that change the driver code:
1. `rows.Values()` returns int32, float64, arrays and json as plain Go values. The pgx adapter must map every type to a typed cell (int, float, decimal, text, bool, time, bytes, json, array). The spike's first mapping sent int32 `id` through the text fallback, which proves the mapping table must be explicit and tested.
2. JSON should be read as raw text, not decoded into maps, so key order and number precision survive.
3. This measures one connection to a local server. Real network latency lowers the rate; the contract suite runs the same check against each driver family.
4. The paused query still holds server resources (locks, snapshot). Long pauses should end the cursor; add an idle limit in the session design.

Not yet covered: server-side cursor paging mode, `COPY` for large imports, TLS, and SSH-tunnelled connections.

## Spike B: grid and editor (done; one check open)

Run by `frontend/tests/e2e/spike-b.spec.ts` (Chromium through Playwright, fake in-memory core, production-like bundle; numbers from `frontend/test-results/spike-b*.json`, 2026-12-02). Page: `/?spike=grid` in non-production builds.

**Decision: our own canvas grid** (`frontend/src/features/grid/`), not Glide Data Grid or a DOM grid. Reason: the reference behaviour needs only a few features (resize, selection, cell edit, keyboard), a canvas draws the visible cells only, and we avoid a dependency that would need a fork for the theme tokens and the accessibility layer. A hidden `role="grid"` element carries the focused cell and a live region; a "view as table" button gives a real table for the first 100 rows. **Monaco 0.58 stays** for the console: lazy dynamic import with curated contributions only, its own completion engine fed from the metadata cache.

| Check | Budget (doc 08 section 6) | Measured | Verdict |
|---|---|---|---|
| 1,000,000 rows, scroll to the end, 802 frames | 60 fps | draw p50 1.6 ms, p95 2.5 ms, max 16.9 ms, 0 frames over 16 ms | Pass |
| Heap with 1M rows | none set | 6.0 MB before, 37.4 MB after (cache holds at most 40 pages of 500 rows) | Pass |
| Scroll height | browsers cap element height | scroll range capped at 8,000,000 px and scaled to the row count | Done |
| Real core, 1M-row stream (`generate_series`), scroll to the end 80 times | no long task over 100 ms | 0 long tasks | Pass |
| First paint (DOMContentLoaded, empty shell) | under 300 ms | 36 to 38 ms | Pass |
| Initial JS | under 350 KB gzipped | 124 KB gzipped (404 KB transferred in dev-like e2e mode) | Pass |
| Monaco first use (open a console, editor ready) | none set | 417 to 432 ms cold, about 40 ms for a second editor; import and create 180 to 202 ms | Under any sane limit |
| Monaco size | lazy chunk | 3.4 MB (879 KB gzipped) plus a 341 KB worker, loaded only when a console opens; idle prefetch after first paint | Within the lazy rule |
| Heap, editor created | none set | 4.6 MB to 17.6 MB | Pass |

Not over budget anywhere. Open: typing latency in the editor was not measured (completion runs on the main thread from a cached snapshot; doc 08 says a worker, which was not built); the Wails window was not looked at by eye.

**Re-measured after the results, editing and editor work (ui-work, 2026-12-02, headless Chromium, `frontend/tests/e2e/work-perf.spec.ts`)**

| Check | Result |
|---|---|
| 1,000,000 rows, scroll to the end, 802 frames | draw p50 1.8 ms, p95 2.8 ms, max 17.2 ms, 0 frames over 16 ms; heap 5.9 MB before, 37.6 MB after. Same as the first run. |
| Typing a 107-key statement with JOIN completion on (keydown to painted text) | p50 16.6 ms (one frame), p95 31.8 ms, max 34.5 ms. The completion function itself costs 0.04 ms a call on 400 tables, so it stays on the main thread. |

## Spike D: Java bridge (done)

Setup: OpenJDK 25.0.5.1 (Homebrew, by path), sidecar compiled for Java 17 (`backend/bridge`, 18 KB jar, no dependencies), H2 2.5.252 running inside it, Go client in `backend/driver/jdbc`. Numbers from `DBVIEW_BRIDGE_MEASURE=1 go test -run TestMeasure -v ./tests/jdbc` (five runs for start time; the rest are one typical run).

| Question | Result | Decision |
|---|---|---|
| Does it answer `hello` and run a query on H2 over framed JSON-RPC? | Yes, from Python (spike script) and from the Go driver. | A07 stands. |
| Start time? | Process start to `hello`: **45 ms** (five runs, 44 to 46 ms) with the chosen flags. The first start after a fresh jar was 140 to 400 ms (cold file cache). Loading the H2 jar and opening a connection: 125 to 155 ms more. | Starting on first connect is invisible next to a database login. No warm pool needed. |
| Memory? | Resident **40 MB** after `hello`, 65 to 70 MB with H2 open, **93 to 103 MB** after streaming 1M rows (heap capped at 512 MB). | Well inside the idle budget when the bridge is stopped; 10-minute idle stop stays. |
| Round-trip latency? | Ping **29 us** p50, 81 to 98 us p99. `SELECT 1` execute, read, close: **62 us** p50, 180 to 370 us p99. | Protocol overhead is not a concern; frame size matters more than call count. |
| Streaming? | 1,000,000 rows of 3 columns: first batch after 7 ms, total 1.0 to 1.1 s (**about 1M rows/s**) through the Go decoder; 500-row batches. | Batch of 500 rows or 1 MB stays. |
| JVM flags? | Default: 39 to 40 ms start, 1.1M rows/s, 410 to 470 MB resident after the stream. SerialGC: 37 to 38 ms, 1.1M rows/s, **315 MB**. SerialGC plus C1 only: 36 ms, 730k rows/s, 298 MB. Class-data archive: 42 ms (no gain). | `-XX:+UseSerialGC -XX:-UsePerfData -XX:+ExitOnOutOfMemoryError -Xmx512m`. C1-only rejected. |
| Cancel? | `Statement.cancel` works on H2 (running scan), HSQLDB (running join) and is the mechanism for SQL Server. A cancel pending on H2 after a close hit the next statement of the session, so cancel-before-close is a per-type option (`CancelOnClose`, on for SQL Server only). | Per-type flag. |
| Process exit? | A sidecar whose stdin closes exits by itself in under 5 s; a killed sidecar fails calls in flight with `CONN_FAILED` and the next connect starts a new one; a stopped (unresponsive) sidecar is killed 5 s after a cancel. All three are tests. | Parent death needs no watchdog. |

Findings that change the design (all recorded in `_architecture_docs/04`):
1. Jackson and a Maven project are not needed; a 100-line JSON reader and `javac` give an 18 KB jar. The build needs only a JDK.
2. The caller chooses statement and connection handles, otherwise a timeout cannot cancel a statement whose `execute` has not returned.
3. Embedded engines differ: H2 materialises results unless `LAZY_QUERY_EXECUTION` is set; HSQLDB always builds the whole result before the first row (an endless generator cannot be used as a "huge" result there) and queues readers behind an open writer unless `TRANSACTION CONTROL MVCC` is on; HSQLDB cannot read `UNNEST` in a read-only session.
4. `Connection.setReadOnly` is a hint on H2, SQL Server and Oracle. The Go driver therefore checks read-only sessions with the Guard as a second layer for those types.
5. JDBC has its own transaction state, so `BEGIN`, `START TRANSACTION`, `COMMIT`, `END` and `ROLLBACK` as statements are run through `setAutoCommit`, `commit` and `rollback`.
6. Oracle returns names in upper case, has no integer type (every number is `NUMBER`), treats `''` as `NULL` and rejects a trailing `;`. The contract suite assumes lower-case names and `'' <> NULL`; see the status file.

Real servers (SQL Server 2022, Oracle Free 23ai): see `_plan_docs/agents/bridge.md` for what ran.
