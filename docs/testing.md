# Testing

From the project root, run the following after installing the [prerequisites](installation.md).

```sh
make setup
make test
go test -race ./...
make lint
make build
make e2e
```

Use Node.js 24. On Node.js 26 its built-in `localStorage` breaks the frontend unit tests. If you must use it, run `NODE_OPTIONS=--no-experimental-webstorage make test`.

- Go tests exercise XDG defaults, overrides and permissions, SQLite initialization, idempotent migration and rollback, real API requests through Chi, validation, conflict handling, query ordering, explicit opens, duplicate naming, deletion safety, cancellation, restart persistence, concurrent edits and panic recovery. All databases and source fixtures use temporary directories. The Linux race detector requires cgo and a C compiler. Normal builds use pure Go SQLite.
- Vitest and React Testing Library mount the application in a memory router with an isolated query cache and stubbed API methods. Coverage includes list and empty states, form submission and validation, partial edits, confirmation, view selection, search, connection failures and preferences. Run `npm --prefix web test` separately for UI changes.
- Playwright uses installed Google Chrome on Linux when available. Otherwise install Chromium with `cd web && npx playwright install chromium` and return to the project root. Stop any existing dev server first. The test server uses 127.0.0.1 ports 5173 and 19473 and temporary XDG directories. It creates a temporary project, checks the full workspace lifecycle and file preservation, exercises keyboard navigation and reload persistence, and simulates a dropped API connection before restoring it. To capture screenshots set `STACKPILOT_SCREENSHOTS` to an existing absolute temporary directory.
- Layout checks use 1366×768, 1440×900, 1920×1080, 1024×768 and 768×1024. Inspect the empty view, form, long names and paths, detail, grid, table and light settings for clipping and keyboard focus.

For a manual smoke test, launch `make dev`, create a workspace, stop with Ctrl+C, restart using the same XDG paths and verify the record persists. Change the OS theme in System mode. Test with Ubuntu and Fedora separately. See [progress](../PROGRESS.md) for executed checks.

## Phase 2 coverage

- `go test ./internal/database ./internal/server` exercises an actual Phase 1 schema upgrade, nested service CRUD, explicit reference checks, duplicate names, shared directories, multi-protocol endpoints, isolation, cascades and missing directories. A test-only SQLite trigger forces a late child insert failure during create, update and workspace copy. The original rows must survive unchanged.
- `go test ./internal/command ./internal/discovery ./internal/filesystem` covers literal argv, malformed syntax, framework and package metadata, bounded Go entry points, monorepo selection, malformed and oversized files, UTF-8 paths, permission errors and symlinks. The permission-denial assertion needs a non-root account. A Makefile with an observable side effect verifies static inspection.
- `web/src/features/services/Dashboard.test.tsx` exercises the browser dialog, detected values, late responses, manual configuration, conflict messages, argument order, multiple endpoints, file opt-in, search, edits, copies, deletion and backend failures.
- Playwright starts Vite once. Each test launches a fresh Go process with isolated HOME and XDG paths. The service flow creates Vue and Go fixtures, saves four services, checks `make run dev`, HTTP and gRPC endpoints and an environment reference, reloads, restarts Go on the same database and verifies persistence. It tests independent copies, source preservation, missing directories and workspace counts. A second flow checks External registration without a command, unsupported shell syntax, enablement, filters, columns and keyboard access. Service screenshots cover 1366×768, 1440×900 and 1920×1080.

## Phase 3 coverage

- Run `go test -count=3 ./internal/process ./internal/server` for repeated Linux checks. The test binary doubles as a foreground fixture with readiness markers, early exit, child creation, ignored signals and multi-megabyte writes without newlines. Tests check group isolation, descendant reaping, unrelated process survival, 20-way contention, restart cleanup, output bounds, cancellation and bounded starts. Use a non-root account with procfs. The full race run needs a working C compiler.
- API tests use a private test credential, temporary databases and foreground sleep commands. Check stale approval rejection, invalid selections, partial failures, deletion conflicts, disabled stops, command edits, mode restrictions and fresh snapshots. Migration tests load Phase 2 records without granting trust.
- Dashboard tests cover approval, action submission, invalidation, duplicate prevention, runtime status, errors, retry, selection, external and disabled behavior, PID and uptime, stale connections and details.
- `make e2e` requires Go, Make, Node and npm on PATH. The browser fixture isolates HOME and XDG directories. Its two temporary services use random loopback ports. The Makefile checks both goals before launching a Go HTTP server. A separate npm script runs a Node HTTP server. The test verifies independent requests, leader and child replacement, refresh, tab closure, bulk actions, port release, backend SIGTERM, approval persistence, stop-before-delete workflows and source contents. A separate scenario rejects a stale bearer token and unlocks with the temporary file. Screenshots use the three service viewports above.
- For a manual Ctrl+C check, export temporary absolute XDG paths and a temporary allowed project root before running `make dev`. Unlock using the token created there. Start a disposable foreground command such as `sleep 60`. Check its PID, interrupt the development session, then verify the PID is gone. Never exercise existing developer services as test fixtures.

## Phase 4 verification

Run the standard commands above, then exercise the hot paths independently.

```sh
go test -count=3 ./internal/events ./internal/logstream ./internal/server ./internal/process
go test -race -count=1 ./...
go test -run '^TestTenProcessesWithUnreadSubscriber$' -v ./internal/process
go test -bench=. -benchmem -run '^$' ./internal/logstream ./internal/events
npm --prefix web run e2e -- logs.spec.ts
```

- Event tests use concurrent publishers and cancellation, scoped filters, unread queues, reserved capacity, loss counts and forced resynchronization. WebSocket tests use a real loopback listener, credentials and Origin checks, two clients, replacement, errors, oversized input, an unresponsive peer and server close.
- Log tests cover split UTF-8, control sequences, progress lines, incomplete lines, JSON and logfmt, nested masking, level handling, truncation, global and local eviction, cursors, execution history, deletion and all export encodings. The Go benchmarks time parsing with retention, append with eviction, four-subscriber distribution with periodic drains, and a snapshot plus regex matches on 5,000 entries.
- Linux process tests exercise ten simultaneous services writing 1,000 lines each plus child output. The test leaves an event subscriber unread while stopping them. A separate foreground loop writes continuously through restart and stop. The timing printed by the ten-process test excludes browser and HTTP costs.
- Vitest checks StrictMode connection ownership, subscription replacement, reconnect, late revisions, bounded retention, acknowledgement replay, duplicate suppression, local pause, resume, clear and gap reporting.
- Playwright builds an isolated Go fixture in the temporary project. Two independently running processes print JSON, shared request IDs, sensitive fields and separate standard streams. A third emits 10,000 lines. Check resizing, collapse, maximize, multiple selection, pinning, search and invalid regex, JSON details, ID correlation, pause, split, cross-tab controls, execution selection, global and workspace scopes, reload, disconnect, recovery, virtualization, jump, export, stop and backend restart. A second test rejects the event channel and watches a real sleep command exit over fallback HTTP. Vite can report a transient connection refusal during deliberate backend restart.
- For visual review set `STACKPILOT_SCREENSHOTS` to an existing temporary directory. Inspect the three logs images and the split view. Test the dock with the table visible, including keyboard resizing. Avoid recording real project output in screenshots or traces.

See [progress](../PROGRESS.md) for executed checks and measurement limits.

## Phase 5 verification

The Dependents browser test creates two gRPC links to one service and an indirect consumer. It checks readiness validation, saving an informational link, cancelling and confirming removal, and persistence after reload.

Run the standard suite, then target concurrency, protocols and planning separately.

```sh
go test -race -count=1 ./...
go test -count=3 ./internal/dependency ./internal/health ./internal/server
go test -run '^$' -bench=. -benchmem ./internal/dependency ./internal/orchestrator
npm --prefix web run e2e -- orchestration.spec.ts
```

The server suite uses isolated SQLite, temporary sleep processes and ephemeral listeners. It checks cycle serialization, stale approvals and plans, distinct gates, monitor recovery, cancellation with concurrent claims, survivor cleanup, external timeouts, partial success and retry. Graph coverage includes 5,000 nodes. Protocol tests use local HTTP, gRPC, WebSocket and RESP fixtures. A slow listener verifies probe admission and stale execution isolation.

Disposable infrastructure tests are opt-in. Set absolute paths to individual server binaries available on the machine. No existing server address or credentials are accepted. PostgreSQL needs initdb beside postgres. RabbitMQ needs Erlang and epmd on PATH. Run as an unprivileged Linux user.

```sh
STACKPILOT_TEST_POSTGRES=/usr/lib/postgresql/18/bin/postgres \
STACKPILOT_TEST_REDIS=/usr/bin/redis-server \
STACKPILOT_TEST_VALKEY=/usr/bin/valkey-server \
STACKPILOT_TEST_RABBITMQ=/path/to/rabbitmq_server/sbin/rabbitmq-server \
go test -count=1 -v -run TestDisposableServers ./internal/health
```

Each enabled test generates private credentials, starts a server on an ephemeral loopback port with temporary storage, checks success and invalid-password rejection, and cleans up the foreground group. Missing binaries are reported as skips. These integration tests need no Docker.

Playwright exercises actual Node foreground commands with randomized local ports, an externally managed HTTP listener, delayed and failed readiness, an optional missing executable, parallel branches, shared cleanup, cancellation, cycle diagnostics, logs, reload, form validation and measured connection results. Set STACKPILOT_SCREENSHOTS to an existing temporary directory to inspect the compact progress panel, health columns and log dock at 1366×768, 1440×900 and 1920×1080. See [results and limits](../PROGRESS.md).

## Phase 6 verification

Standard tests never contact Docker. `internal/docker/dockertest` implements the needed Engine API on a private Unix socket and the real SDK connects to it. It simulates health, ports, TTY and multiplexed logs, unreadable logging drivers, renames, removal, external restarts and daemon outages. Its results do not prove behavior of a real engine.

```sh
go test -race ./internal/docker ./internal/orchestrator
go test -race -run TestDocker ./internal/server
make e2e
npm --prefix web run e2e -- docker.spec.ts
```

`make e2e` builds `bin/fakedocker`, a line-based control program for the same fake engine. Every browser fixture points STACKPILOT_DOCKER_SOCKET at its temporary directory.

The real engine test is opt-in. It needs an image that is already present and offers `sh` and `httpd`. It never pulls. It creates one container named `stackpilot-test-…` with the label `stackpilot.test=true` on a random loopback port, and removes only that container ID.

```sh
docker pull busybox:1.37
STACKPILOT_DOCKER_INTEGRATION=1 go test ./internal/docker -run RealEngine -v
```

Use STACKPILOT_DOCKER_TEST_IMAGE for another image and STACKPILOT_DOCKER_SOCKET for another engine. A missing engine or image is reported as a skip.

## Phase 7 verification

```sh
go test ./internal/environment ./internal/secrets
go test ./internal/server -run 'Environment|Missing|Secrets|Profile|Import|Export|Documented|Excluded'
npm --prefix web test
npm --prefix web run e2e -- profiles.spec.ts
```

- Resolver tests cover precedence, absent and empty values, defaults, escapes, cycles, limits, sensitivity and concurrent use. Parser tests cover quoting, multi-line values, line endings and malformed lines.
- Server tests start real child processes that record the environment they received. They cover isolation between services, a blocked branch beside an independent one, write-only secrets, file import, transitions with restart, stop and keep, manual services, exclusion conflicts, export stability and a table of untrusted documents. The example in [workspace configuration](workspace-configuration.md) is imported by a test.
- Vitest covers row filters, profile dependency resolution, secret form clearing, inline edits, import defaults and the preview before a profile starts.
- Playwright creates five services, edits variables, builds two profiles in the editor, reads what the processes received, applies the second profile, checks that only affected services change, then exports and imports the workspace.

No test opens the system keyring. The browser fixture sets `STACKPILOT_SECRET_STORE=session` and server tests use memory storage. To check a real keyring by hand, use a disposable workspace, save a secret with **System keyring**, restart StackPilot, choose **Verify** and delete the secret afterwards.

## Phase 8 verification

```sh
go test ./internal/endpoint ./internal/health ./internal/database
go test ./internal/server -run 'Hybrid|Remote|Resolution|ClientExposed|Documented'
npm --prefix web test
npm --prefix web run e2e -- hybrid.spec.ts
```

- Endpoint tests cover formatting by protocol, IPv6, reference parsing and network classes, including mapped metadata addresses.
- Health tests use local HTTP and TLS servers for each availability state, a private CA, blocked destinations, redirects, credentials and recovery.
- Server tests start real child processes. They cover hybrid startup, blocked and optional branches, both switch directions, missing configuration, validation, masking, export and import. The example in [hybrid development](hybrid-development.md) is imported by a test.
- Vitest covers the environment matrix, approval, diagnostics, the mode dialog, mappings, the remote wizard, profile gaps, the hybrid preview and absent lifecycle controls.
- Playwright runs a complete switch with real traffic. Local Node processes call the addresses from their environment. Separate HTTP servers on random loopback ports play Staging and Development and count requests. The test applies both profiles, reads the responses through Storefront and Order API, interrupts and restores a remote fixture, then stops the workspace and confirms that remote and external fixtures still answer.

No test contacts a system outside this computer. Remote fixtures need **This computer** as network access for that reason. When a browser test changes pages, wait for the new page before using the profile bar, because both pages have one.

## Phase 9 verification

```sh
go test ./internal/monitoring ./internal/ports ./internal/git ./internal/events
go test ./internal/server -run 'Monitoring|Port|Git'
go test ./internal/monitoring -bench . -run '^$'
npm --prefix web test
npm --prefix web run e2e -- monitoring.spec.ts
```

- Resource tests use recorded `/proc` files for CPU, children, reused PIDs, counters that move backwards, host values, history and thresholds.
- Port tests open real sockets on random ports and compare them with the assessment. Pure tests cover address overlap and each status.
- Git tests create temporary repositories. They cover renames, unusual names, stashes, worktrees, conflicts, a damaged index, protected files, hostile configuration and a `.git` file that points outside the permitted roots. A checksum of `.git` proves that inspection changes nothing.
- Playwright starts real processes, resolves a controlled port conflict, reads diffs and checks three window sizes. Set `STACKPILOT_SCREENSHOTS` to save dark and light images.

Tests never commit to this repository. Fixtures that need Git use their own identity and ignore the user configuration.

## Phase 10 verification

```sh
go test ./internal/service ./internal/server -run 'Addresses|Architecture'
npm --prefix web test -- architecture
npm --prefix web run e2e -- architecture.spec.ts
```

- Go tests cover address formats, service references, host and port pairs, environment files, shared variables, ambiguous addresses, profiles and live container ports from the fake engine. One test confirms that the response holds no variable value.
- Vitest covers merged arrows, tier order with links that point backwards, cycles, both exports with special characters and saving a found connection.
- Playwright builds a shop with six services. It selects a service and an arrow with the keyboard, saves a link, drags a service, downloads both exports and checks a narrow window. A second scenario saves an arrow with two endpoints and restarts a fake container that receives a new port. Set `STACKPILOT_SCREENSHOTS` to save dark and light images.
