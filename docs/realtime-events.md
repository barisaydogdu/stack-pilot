# Event delivery and recovery

The application constructs one event hub, one memory store and one native manager. Service configuration writes publish after commit. Registry changes publish immutable status copies under the short registry lock. There is no network I/O, database access or waiting on subscriber consumption under that lock. Each run has an independent execution ID. A replacement waits until the old monitor finishes output and commits its exit, preserving the [single Wait owner](process-management.md).

## Ownership and backpressure

- Each pipe reader frames bytes and makes a nonblocking enqueue to its own worker. Queue limits are 2,048 lines and 1 MiB per stream plus the partial line and in-flight work. The producer closes its queue at EOF and joins the consumer. After a 300 ms drain budget, the worker skips queued backlog, counts the loss and attempts the last line. A record already being parsed can finish. No per-line goroutines run.
- The store appends and publishes under its lock. A history snapshot captures pointers to immutable events and the hub watermark under the same lock. Filtering, JSON encoding, text formatting and writes happen after unlock. Six concurrent history or export requests may hold snapshots, including references to entries since evicted.
- The hub serializes sequence assignment, membership, enqueue and drain. Each subscriber owns a ring of 512 references, budgeted at 2 MiB. Logs reserve 32 positions and 64 KiB for other events. One service can consume at most half the ring and byte budget with log traffic. A full log queue drops new live entries and counts them. Overflow of important events sets a resynchronization flag. A size-one wakeup channel coalesces pending work and stays open. Removal, cancellation and shutdown close only the subscriber's done channel under the same lock.
- One read goroutine accepts subscription messages, with four pending commands at most. The handler is the only application writer. It drains bounded batches, sends loss and refresh controls, and enforces write and heartbeat deadlines. A stalled client cannot wait on another client or a process pipe. The transport may still buffer in-flight bytes.

## Browser handoff

A single owner above the routes dials once per unlocked tab and replaces subscriptions on navigation. Global publication is requested only on Global Logs with all workspaces selected. A shared listener set fans out events to independent views. Each view fetches an initial snapshot and replays after acknowledgement if it arrived later. Only events above the last committed sequence for this instance are appended. An in-flight list is bounded to 1,500 entries or about 4 MiB. Overflow requests replay. Search and date filters use server-matched incremental pages triggered by live events. Other filters can merge matching live entries directly.

The browser batches view changes at 120 ms intervals, or 300 ms during search, and debounces search input for 250 ms. Each pane keeps up to 3,000 rows and approximately 12 MiB of estimated data. TanStack Virtual measures visible rows. Pausing freezes the current view and counts incoming service records without retaining them. Resume advances the cursor through retained pages. The viewer reports unavailable history after eviction or a change of instance.

Status events update only the corresponding TanStack Query runtime cache. Older revisions cannot overwrite newer HTTP snapshots. A coalesced authoritative read reconciles status transitions and command edits. A disconnected tab polls the visible workspace every three seconds and checks history every four seconds. A 40-second silence watchdog, an offline handler and socket closure trigger reconnect. Backoff starts at one second and doubles up to a 16-second base with ±20 percent jitter. Ten seconds open resets it. Acknowledgement restores runtime and log synchronization. No continuous runtime polling runs on a healthy connection.

## Shutdown

Stop admitting upgrades and subscription changes. Drain HTTP while the manager stops groups and joins pipe readers, ingestion workers and monitors. Then close the hub, signal hijacked sockets, join handlers and close SQLite. The application deadline is the process grace period plus five seconds. Final events can be collected during drain. Delivery to a closing browser is best effort. Backend termination discards history.

## Phase 5 progress

The same hub carries committed dependency and check edits, health transitions, and operation snapshots signalled by ID. A coordinator publishes immutable step summaries and bounded progress updates. Multiple tabs share the backend operation. An HTTP disconnect leaves accepted work running. The worker pool wakes readiness waiters for fresh samples locally. Repeated identical successes never create browser traffic.

The dashboard coalesces operation, graph and health invalidations for 100 ms. A subscription acknowledgement, resync control or reconnect refreshes all three over authenticated HTTP. Disconnected tabs use a three-second fallback. The runtime cache still holds native statuses only. A blocked step cannot overwrite a running process badge. Selecting an operation log action uses the existing service filter.

Shutdown cancels operations and monitors before final process cleanup and socket drain. See [protocol](websocket-protocol.md) and [orchestration](orchestration.md).

## Phase 7 configuration

Environment and profile edits publish after commit. The dashboard invalidates only the matching queries of that workspace. A status change also refreshes its environment view, because a new execution changes which values await a restart. Values are never published. Clients read the masked result over authenticated HTTP.

## Phase 9 samples

Resource samples are published once per interval and update the query caches of the browser directly. The hub keeps at most one undelivered sample per kind and workspace, so a slow client receives the newest value instead of a backlog. Port and Git events only invalidate queries. Every monitoring view also rereads over HTTP at a slow interval, which covers missed events and disconnected tabs. Chart history is always read over HTTP, because the backend owns it.
