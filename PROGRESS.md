# Project progress

Phase 10 is implemented as of 2027-01-02. StackPilot 0.10.0 runs locally on Linux. Docker behavior, including statistics, is verified with a fake engine only, because no Docker Engine was available. The system keyring integration was not exercised against a real keyring. Remote services are verified with local fixtures only. Phase 11, the workspace scanner with lifecycle commands and startup reports, remains planned.

## Delivered

- Go modular monolith, XDG configuration, local Chi API, structured logging, request limits, graceful shutdown and embedded transactional SQLite migrations.
- Workspace creation, retrieval, partial editing, deletion, duplication, pinning, explicit open history, search and sorting. Deletion and duplication operate on metadata only.
- English React shell with local fonts, dark, light and system themes, persistent sidebar and grid/list choices, live connection state, pinned and recent links, workspace details, settings, accessible dialogs, validation and notifications.
- Setup, development, build, test, lint, browser testing and cleanup targets. No demo records.
- Phase 2 adds Local and External configuration, ordered commands, named endpoints, environment file path references, tags, browser URLs and enablement. Migration 002 retains existing workspace records. Copies include independent service and child records.
- Directory browsing uses permitted roots and static project inspection. The four-step wizard preserves manual edits. A searchable service table, grid, grouping, filters, column toggles and details drawer display real configurations. The workspace list and dashboard show counts.

- Phase 3 adds authenticated and explicitly approved native execution, per-service reservations, Linux process groups and child reaping. The UI polls runtime, shows bounded diagnostics and supports individual, selected and workspace actions. See [process management](docs/process-management.md).

- Phase 4 adds authenticated [real-time events](docs/realtime-events.md) and [centralized logs](docs/log-management.md). This supersedes Phase 3 polling and raw diagnostic buffers. No migration or logging infrastructure is required.

- Phase 5 adds the [dependency engine](docs/dependency-engine.md), [health checks](docs/health-checks.md) and [orchestration](docs/orchestration.md) above the existing native manager.

- Phase 6 adds optional [Docker integration](docs/docker-integration.md) for containers that already exist. Migration 005 stores registrations.

- Phase 7 adds [environment management](docs/environment-management.md), [development profiles](docs/development-profiles.md) and [portable configuration](docs/workspace-configuration.md). Migration 006 stores variables, secret references and profiles. The [roadmap](ROADMAP.md) was revised.

- Phase 8 adds [hybrid development](docs/hybrid-development.md) with [remote environments](docs/remote-environments.md) and [endpoint references](docs/service-endpoint-resolution.md). Migration 007 stores environments, endpoints and reference keys.

- Phase 9 adds [resource](docs/resource-monitoring.md), [port](docs/port-monitoring.md) and [Git](docs/git-monitoring.md) monitoring. Migration 008 stores the settings. Measurements stay in memory.

- Phase 10 adds the [architecture graph](docs/architecture-graph.md) with connections found in settings, profile previews and exports. No migration is required.

## Phase 10 acceptance

- [x] Previous application functionality is preserved.
- [x] Services and saved links of a workspace are displayed as an interactive graph.
- [x] Required, optional, informational and disabled links are distinguishable.
- [x] Arrows name the selected endpoint.
- [x] Connections from service references and matching addresses are suggested.
- [x] Suggestions never influence startup and are saved only on request.
- [x] Variable values never reach the browser through the graph.
- [x] Ambiguous addresses are not assigned.
- [x] Profiles can be previewed without a false live status.
- [x] Live container ports are displayed, verified with the fake engine.
- [x] The graph can be used with the keyboard.
- [x] SVG and Mermaid exports work.
- [x] Backend, race, frontend and browser tests pass.
- [x] Production build succeeds.
- [x] Phase 11 has not been implemented prematurely.

## Phase 10 verification

Starting commit 518270d on origin/development, Linux amd64, Go 1.27.5, Node.js 24.22.0 and installed Chrome.

| Check | Result |
| --- | --- |
| go test ./... and go vet ./... | Passed. |
| go test -race -count=1 ./... | All packages passed with no race reported, using the installed gcc. |
| Vitest, ESLint, TypeScript | 83 tests passed. Lint and strict types are clean. |
| make build | Passed. Vite still warns that a chunk exceeds 500 kB. The graph is a separate chunk of 301 kB. |
| Chrome | All 18 scenarios passed in one run. |

Browser review found defects that were fixed in this phase: squeezed toolbar buttons, a details panel that left the window and a graph that touched the edges of its canvas. A review before the merge found two more: a restarted container kept its old port in the graph, and saving an arrow with two endpoints stored only one. A temporary scenario with 24 services and 40 links showed no overlapping boxes.

Not verified: a real Docker Engine, a secret in a real keyring and how GitHub renders the Mermaid export.

## Phase 9 acceptance

- [x] Previous application functionality is preserved.
- [x] Actual host resource metrics are displayed.
- [x] Native service CPU usage is measured.
- [x] Native service memory usage is measured.
- [x] Child process metrics are aggregated.
- [x] Process identity changes are handled.
- [x] Docker statistics are supported, verified with the fake engine.
- [x] Shared physical resources are deduplicated.
- [x] Unsupported measurements display N/A.
- [x] Historical charts display actual measurements.
- [x] Metric retention is bounded.
- [x] Threshold warnings work.
- [x] TCP listeners are detected.
- [x] UDP bindings are detected.
- [x] IPv4 and IPv6 are supported.
- [x] Port ownership is displayed where permitted.
- [x] Docker published ports are displayed, verified with the fake engine.
- [x] Port conflicts are reported.
- [x] Alternative port suggestions work.
- [x] Remote endpoints do not create false local conflicts.
- [x] Git repositories are detected.
- [x] Shared repository inspection is deduplicated.
- [x] Current branches are displayed.
- [x] Latest commits are displayed.
- [x] Working tree changes are detected.
- [x] Staged files are detected.
- [x] Untracked files are detected.
- [x] Merge conflicts are detected.
- [x] Ahead and behind counts use local tracking references.
- [x] Stash information is displayed.
- [x] Read-only differences can be inspected.
- [x] Git credentials are sanitized.
- [x] No automatic Git modifications occur.
- [x] Existing WebSocket infrastructure is reused.
- [x] Monitoring does not block process lifecycle operations.
- [x] Backend tests pass.
- [x] Race detector passes for tested scenarios.
- [x] Frontend tests pass.
- [x] Production build succeeds.
- [x] Performance measurements are documented.
- [x] Documentation reflects the updated roadmap.
- [x] Phase 10 has not been implemented prematurely.

## Phase 9 verification

Starting commit 798172e on origin/development, Linux amd64, Go 1.27.5, Git 2.53, Node.js 24 and installed Chrome.

| Check | Result |
| --- | --- |
| go test ./... and go vet ./... | Passed. |
| go test -race -count=1 ./... | All packages passed with no race reported. A temporary wrapper called the installed cc1, assembler and linker, and detected a deliberate race first. The run used the `netgo` and `osusergo` tags, because the wrapper cannot compile the C parts of those two standard packages. |
| Vitest, ESLint, TypeScript | 72 tests passed. Lint and strict types are clean. |
| make build | Passed. Vite warns that a chunk exceeds 500 kB. The chart library is a separate chunk. |
| Chrome | All 14 scenarios passed in one final run. Earlier runs failed on the clipped-button check described below and while the source was edited during a run. |
| Performance | Measured with 5, 10, 25 and 50 real processes. See [resource monitoring](docs/resource-monitoring.md#performance). |

The monitoring browser scenario starts real Node processes, one with a child. It reads their measurements, resolves a controlled port conflict while the unrelated listener keeps running, detects changed, staged, untracked and conflicting files in temporary repositories, opens diffs and confirms that `.env` content never appears. The existing check for clipped buttons no longer counts column headers of the service table, because fourteen columns scroll sideways at 1366 pixels. It still covers the pinned row actions. Pages were captured at 1366×768, 1440×900 and 1920×1080 in both themes, and a sample of the images was reviewed.

Browser review found defects that were fixed in this phase: overlapping buttons in two toolbars, new dashboard columns that were only reachable by scrolling, a clipped time label and Node processes that were all named MainThread.

Not verified: a real Docker Engine, Linux distributions other than Ubuntu 26.04, a computer without Git outside of tests, a history filled for a full hour and very large repositories. Disk writes in the browser scenario are zero, because its files are on `tmpfs`.

## Phase 8 acceptance

- [x] Existing workspace functionality works.
- [x] Existing native process management works.
- [x] Existing Docker integration remains functional, verified with the fake engine.
- [x] Existing dependency orchestration works.
- [x] Existing centralized logs work.
- [x] Existing environment precedence is preserved.
- [x] Development profiles remain functional.
- [x] Remote environments can be created.
- [x] Remote-only services can be registered.
- [x] Services can have multiple remote endpoints.
- [x] Services support different remote environments.
- [x] Local and Remote switching works.
- [x] Endpoint interpolation works.
- [x] Named endpoint resolution works.
- [x] Environment mappings work.
- [x] Remote availability checks work.
- [x] Failed required remote checks block relevant startup.
- [x] Optional remote failures produce warnings.
- [x] Remote dependencies do not launch locally.
- [x] Unnecessary local dependencies are excluded.
- [x] Shared infrastructure remains protected.
- [x] Selective restart behavior works.
- [x] Profile switching provides impact previews.
- [x] Remote services have no lifecycle control buttons.
- [x] Credentials are excluded from diagnostics.
- [x] Imported endpoints require review.
- [x] YAML import and export support remote configuration.
- [x] Real application connectivity is verified with local fixtures.
- [x] Backend tests pass.
- [x] Race detector passes for tested scenarios.
- [x] Frontend tests pass.
- [x] Production build succeeds.
- [x] Documentation is updated.
- [x] The following phase has not been implemented prematurely.

## Phase 8 verification

Starting commit dc09b84 on origin/development, Linux amd64, Go 1.27.5, Node.js 24 and installed Chrome.

| Check | Result |
| --- | --- |
| Baseline | Go suite, TypeScript and 47 Vitest tests passed before changes. |
| go test ./... and go vet ./... | Passed. |
| go test -race -count=1 ./... | All packages passed with no race reported. No C compiler driver is installed, so a temporary wrapper called the installed cc1, assembler and linker. It detected a deliberate race first. |
| Vitest, ESLint, TypeScript | 61 tests passed. Lint and strict types are clean. |
| make build | Passed. Vite warns that a chunk exceeds 500 kB. |
| Chrome | All 13 scenarios passed, in two runs. The first run had one failure, a test that read table cells by position after the columns were reordered. It passed after the update. |

The hybrid browser scenario starts five local Node processes and four independent HTTP servers. Requests through Storefront and Order API reached the local Inventory API, then the Staging fixture after the switch, and the local one again after switching back. The Development fixture received no application request. Interrupting Staging degraded Order API and stopped nothing. Stop All ended every managed process while remote and external fixtures and the protected container kept running. Screenshots were taken at 1366×768, 1440×900 and 1920×1080 and a selection was reviewed.

Browser testing found three defects, fixed in this phase: overlapping toolbar buttons on the Remote Environments page, a warning that unaffected consumers could lose connectivity when a service moved to Remote, and a readiness count for local dependencies that a remote service does not use.

Not exercised: deployed remote systems, a VPN, public DNS, certificates from a public authority, a real Docker Engine, a real keyring, Fedora and browsers other than Chrome. TLS was tested with a local server and a private CA. Remote PostgreSQL, Redis, Valkey, AMQP and gRPC endpoints were not tested against deployed servers.

Known limits are listed in [hybrid development](docs/hybrid-development.md#limits).

## Phase 7 acceptance

- [x] Workspace, service, profile, profile service and runtime variables resolve in one documented order, with interpolation, defaults, escapes, cycle paths and limits.
- [x] Referenced files are read at launch and never written. Import is a separate reviewed operation.
- [x] A missing required variable or file blocks a launch before a process exists. Independent branches start.
- [x] Each process gets an isolated environment. StackPilot's own environment and `STACKPILOT_` settings stay out.
- [x] Secret values are absent from SQLite, exports, events, errors, operation history and browser storage. Forms are write-only.
- [ ] Persistent secrets against a real system keyring. The adapter is tested with a memory backend only.
- [x] Restart Required follows resolved values, names the changed keys and never restarts by itself.
- [x] Profiles can be created, edited, duplicated, selected, previewed, applied, stopped, restarted and deleted. Selection changes no process.
- [x] A transition starts, restarts and stops only what differs, and keeps manual services, shared dependencies and containers according to policy. Partial failures are reported and can be retried.
- [x] YAML round trips dependencies and profiles without IDs, secrets or approval. Preview saves nothing. Invalid and hostile documents are rejected.
- [x] Existing workspace, process, log, orchestration and Docker suites still pass.

## Phase 7 verification

Starting commit e2bcc1e on origin/development, Linux amd64, Go 1.26.3, Node.js 24 and installed Chrome.

| Check | Result |
| --- | --- |
| Baseline | Go suite and 40 Vitest tests passed before changes. Lint, build and Chrome were not run before changes. |
| go test ./... and go vet ./... | Passed. |
| go test -race ./... | All packages passed with no race reported, using the same temporary compiler wrapper as in Phase 6. |
| Vitest, ESLint, TypeScript | 47 tests passed. Lint and strict types are clean. |
| make build | Passed. Vite warns that a chunk exceeds 500 kB. |
| Chrome | 12 scenarios passed, including the new environment and profile flow with real processes. Screenshots of the new flow were taken at 1366×768, 1440×900 and 1920×1080 and a selection was reviewed. |

Browser testing found one defect, fixed in this phase: the environment page kept its restart notice after a service had restarted.

Not exercised: a real keyring, a real Docker Engine, an external service launched from an IDE, Fedora, browsers other than Chrome and very large workspaces.

Known limits: detection of credentials in plain variables is heuristic, session secrets are lost when StackPilot stops, containers and external services do not receive variables, and referenced files are not watched.

## Phase 6 acceptance

Checked items passed with the real SDK against the fake engine described in [testing](docs/testing.md).

- [x] StackPilot starts and works without Docker. Missing socket, denied access, invalid path, unreachable and unresponsive engines are distinct. Retry Connection and automatic recovery work.
- [x] Discovery lists running and stopped containers with approved fields only, and supports search, filters, multiple selection and registration status. It issues no write request.
- [x] Registrations use the engine and full container ID. Renames are followed. Removed containers become Missing. A replacement needs explicit confirmation and starts as Monitor Only.
- [x] Monitor Only is the default and is enforced by the backend. Automatic startup and shutdown are independent, and shutdown is off by default.
- [x] Start, stop and restart are idempotent and serialized per physical container across workspaces.
- [x] Native services and containers start in one plan. Docker health and endpoint checks can gate consumers. Optional failures warn, and cancellation cleans up only new runs.
- [x] Containers that are pre-existing, manually started, externally restarted, shared or without permission survive automatic shutdown. The preview gives the reason. Backend shutdown preserves all containers.
- [x] Published ports, including ports assigned at start, resolve to the current host address.
- [x] Container logs use the existing viewer, limits and redaction, including TTY output, resume without repetition and unreadable drivers.
- [x] An unreachable engine never appears as Stopped. Reconciliation finds changes that happened while disconnected.
- [x] Removing a service or workspace leaves its containers unchanged.
- [x] Existing workspace, process, log and orchestration suites still pass.
- [ ] Lifecycle, logs, events and ports against a real Docker Engine. The opt-in test is written and was skipped.

## Phase 6 verification

Starting commit 981da3a on origin/development, Linux amd64, Go 1.26.3, Node.js 24.22 and installed Chrome.

| Check | Result |
| --- | --- |
| Baseline | Go suite, 30 Vitest tests, ESLint, TypeScript and go vet passed before changes. |
| go test ./... and go vet ./... | Passed. New coverage includes the Phase 5 upgrade, the Docker runtime and seven Docker server scenarios. |
| go test -race | All packages passed with no race reported. No C compiler driver is installed, so a temporary wrapper called the installed cc1, assembler and linker. It was confirmed to detect a deliberate race first. |
| Vitest, ESLint, TypeScript | 40 tests passed. Lint and strict types are clean. |
| make build | Passed. Vite warns that a chunk exceeds 500 kB. |
| Chrome | 11 scenarios pass, including one Docker flow across two workspaces. The full run had one failure, an existing scenario that looked for the renamed Start Command column. Its file passed after the label update. Reviewed at 1366×768, 1440×900 and 1920×1080. |
| Real Docker Engine | Skipped. Docker is not installed on the test machine. |

Not exercised: a real engine of any version, rootless Docker, Docker Desktop, real images and their health checks, real logging drivers, Fedora, other browsers and long-running load.

## Phase 5 acceptance

- [x] Dependents supports inline editing and confirmed removal of direct and indirect links, including multiple endpoints on one target.
- [x] Workspace management, service configuration, native commands, WebSocket synchronization and the real-time log viewer passed regression coverage.
- [x] Migration 004 upgrades existing trusted services and their endpoints. Workspace duplication remaps links and checks. Referenced service and endpoint deletion returns a conflict.
- [x] Add, edit, disable and remove relationships. Required links gate startup, optional failures warn, and informational links remain outside startup. Blocking cycles return complete names and IDs.
- [x] Recursive multi-root plans order prerequisites, reuse managed processes, bound parallel launches and deduplicate shared work. Existing command review still applies.
- [x] External checks resume waiting consumers without process adoption. HTTP, TCP, gRPC, WebSocket, PostgreSQL, Redis, Valkey and AMQP probes use real network operations.
- [x] Required failures block the affected path while independent branches proceed. Health, readiness, operation progress and runtime are separate.
- [x] Preview, Start Only, Start with Dependencies, selected and workspace actions, checked restart, Stop with Unused Dependencies and Stop with Dependents are available. Shared and manual processes are protected.
- [x] Cancellation, explicit cleanup, retry and failure inspection use the existing event stream, runtime API and log dock. Retained history survives browser refresh.
- [x] Go, race, frontend, Chrome, lint and production builds verified. Benchmark measurements and limits are recorded below. Container and debugger lifecycles remain outside this phase.

## Phase 5 verification

Dependents follow-up — All four orchestration browser scenarios passed with isolated XDG directories. The Vite proxy logged transient connection refusals during the run. Lint, build, Go tests, 72 frontend tests and 168 race-enabled Go tests passed.

Starting commit 9092101 on origin/development, Linux amd64, Go 1.26.3, Node.js 24 and installed Chrome. All service and infrastructure fixtures used disposable storage. See [testing instructions](docs/testing.md).

| Check | Result |
| --- | --- |
| Baseline | Existing Go suite, 28 Vitest cases and eight Chrome scenarios passed with loopback access. |
| make setup and make dev | Installed dependencies. npm warned about the esbuild postinstall script. The isolated development session on port 19478 logged startup and shutdown on SIGINT. The timeout wrapper exited 124. |
| make test, go test -race -count=1 ./... | 30 Vitest tests passed. The uncached Go race run reported 66 passes and no race with a temporarily extracted GCC 15 compiler. Disposable server subtests are opt-in and were run separately. |
| make lint and make build | go vet, ESLint, TypeScript and production builds passed. Rollup removed two misplaced annotations in Zod comments. |
| make e2e | Ten Chrome scenarios passed including two Phase 5 flows. Reviewed 1366×768, 1440×900 and 1920×1080 with the existing log dock. |
| Disposable protocols | PostgreSQL 18, Redis 8, Valkey 9 and RabbitMQ 4 opened authenticated loopback connections and rejected invalid credentials. No system services or Docker were used. |

The browser fixture registered eight services. A delayed shared HTTP target started once. Two APIs waited for it while another waited for the independently started external HTTP listener. The frontend launched after the required APIs. A failed optional logger produced a warning. An unrelated application stayed idle until explicitly requested. The test also observed a required timeout and retry, shared shutdown, rejected cycle, cancellation cleanup, log filtering and reload. The second flow measured HTTP failure and success from the configuration drawer and exercised link editing and Start Only.

### Graph and planning benchmarks

Single run on an Intel Core i7-9750H with 12 logical CPUs. Inputs are built before timing. Resolution and ordering use a chain with a shared final prerequisite. Cycle detection closes that chain. Multi-root traversal starts at half the nodes. Planning uses a fan-in of local roots sharing a single target. These timings exclude SQLite, filesystem inspection, process launch, networking and browser work.

| Workload | Services | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: | ---: |
| Resolve | 10 | 2,887 | 1,208 | 14 |
| Resolve | 100 | 28,719 | 13,208 | 110 |
| Resolve | 1,000 | 230,507 | 172,872 | 1,021 |
| Order | 10 | 2,890 | 1,448 | 13 |
| Order | 100 | 28,863 | 15,624 | 25 |
| Order | 1,000 | 307,216 | 179,129 | 42 |
| Cycle | 10 | 3,216 | 1,976 | 16 |
| Cycle | 100 | 26,576 | 17,464 | 27 |
| Cycle | 1,000 | 231,336 | 195,560 | 44 |
| Multi-root shared | 10 | 2,078 | 1,336 | 12 |
| Multi-root shared | 100 | 27,836 | 13,832 | 38 |
| Multi-root shared | 1,000 | 221,305 | 194,106 | 388 |
| Startup plan | 10 | 20,204 | 21,032 | 53 |
| Startup plan | 100 | 240,607 | 200,984 | 271 |
| Startup plan | 1,000 | 2,085,373 | 2,449,235 | 2,138 |

Operation history is bounded and volatile. A plan can remain open while collecting optional warnings. The graph supports one check per endpoint. Network targets are limited to loopback and explicitly approved private IPs. The protocol integrations used plaintext loopback with private fixture credentials. TLS deployments, private LAN access, real IDE sessions, Fedora, other browser engines and long-running load were not exercised. The external listener models IDE ownership without launching an IDE.

## Phase 4 acceptance

- [x] Workspace CRUD, service configuration, approval and native process lifecycle scenarios still pass. Browser disconnection preserves running services.
- [x] One authenticated WebSocket per tab delivers scoped runtime events. Stable connections remove the two-second poll. Initial, manual, fallback and reconnect reads use the runtime API.
- [x] Actual stdout and stderr remain distinct from system records and severity. Combined, individual and selected services are available in workspace and labeled global views.
- [x] The dock supports resizing, collapse, reopen, maximize, tabs and independent resizable split panes. The dedicated pages reuse the viewer.
- [x] Service, stream, level, execution, date, text, regex and correlation filters combine. Inspect structured fields and match existing application IDs across services.
- [x] Pause and resume, clear, following, jump, virtualization and bounded browser batches work with actual running processes.
- [x] Refresh, reconnect and service restart retain available history. Sequence cursors prevent duplicate replay. Backend restart and unavailable output are reported. Multiple browser tabs synchronize.
- [x] Per-stream, subscriber, service, global and frontend budgets limit growth. Slow subscribers do not gate lifecycle operations. Tests exercise overflow, cancellation and shutdown.
- [x] Sanitization precedes retained storage and delivery. Filtered text, JSON and JSON Lines exports use retained sanitized entries.
- [x] Backend, race, frontend, lint, build and Chrome checks passed. Documentation covers the [protocol](docs/websocket-protocol.md), limits and recovery. No Phase 5 orchestration or probes were added.

## Phase 4 verification

Linux amd64, Intel Core i7-9750H, Go 1.26.3, Node.js 24.22.0 and installed Google Chrome. The starting point was development at `a51aba0`. All application tests used temporary projects and databases.

| Check | Result |
| --- | --- |
| Baseline | make setup, Go tests, 24 Vitest tests and six Chrome scenarios passed before changes. |
| make dev | Temporary XDG directories and port 19474. The server logged startup and shutdown on the timed SIGINT. The development command returned 130. |
| make test and go test -race ./... | Go suite and 28 Vitest tests passed. A separate uncached race run passed with a temporary extracted GCC 15 toolchain. Three consecutive runs of the events, logstream, server and process suites passed. |
| make lint and make build | go vet, ESLint, strict TypeScript and production builds passed. Rollup discarded two misplaced Zod comment annotations. The main JS chunk measured 465.70 kB minified after lazy loading the log viewer. |
| make e2e | Eight Chrome scenarios passed including two real-time flows. Reviewed 1366×768, 1440×900 and 1920×1080. The short-screen layout was compacted to leave service rows visible. |
| Ten active processes | An unread subscriber overflowed. Ten sequential manager stops took 5.923402 ms in one local run after the children wrote their lines. Continuous output during restart and stop was tested separately. |

One local Go benchmark run with 12 logical CPUs reported the following results. These measurements cover the Go hot paths. Browser and network latency were outside the benchmarks.

| Workload | Time per operation | Allocated bytes per operation |
| --- | ---: | ---: |
| Structured parse, redact and retain | 14,866 ns | 3,159 |
| Bounded FIFO append | 457.8 ns | 440 |
| Publish to four subscribers | 484.2 ns | 176 |
| Snapshot and regex match 5,000 entries | 1,420,491 ns | 41,572 |

History is volatile. Overflow before retention cannot be recovered. Redaction is heuristic. Tab scroll offsets may reset. Tests cover a deliberately unread subscriber and an unresponsive socket, without a long-duration RSS study, browser CPU throttling, Fedora or other browser engines. See [testing](docs/testing.md).

## Phase 3 acceptance

- [x] Migration 003 preserves previously configured services and requires command review. New copies are untrusted. Unsupported modes and arbitrary lifecycle payloads are rejected.
- [x] Start, stop and restart run real Local processes with literal argument boundaries and the selected working directory. The Go fixture checks the exact goals in `make run dev`.
- [x] Runtime displays actual PIDs, uptime, exits, signals, startup errors and bounded separate diagnostic streams. Backend connection loss shows unavailable status.
- [x] Browser reload, tab closure and reopening preserve running services. A canceled request cannot terminate a committed run.
- [x] Concurrent starts create one active instance. Controlled races, independent starts and shutdown during restart pass under the race detector.
- [x] Isolated process groups support graceful shutdown, forced escalation, leader exit and child cleanup. Unrelated processes survive. External services have no native controls.
- [x] Selected operations and workspace start, stop and restart report individual results. Disabled services remain stoppable. Active deletion and mode changes are guarded.
- [x] Backend SIGINT and SIGTERM clean up managed groups. Stop-before-delete workflows preserve source files.
- [x] Existing and new tests, lint and production builds pass. Documentation covers the limits. No simulated runtime, streaming or dependency orchestration was added.

## Phase 3 verification

Ubuntu 26.04.1 LTS on amd64 with Go 1.26.3, Node.js 24.22.0 and installed Chrome. All process fixtures used temporary projects.

| Check | Result |
| --- | --- |
| Baseline after make setup | Existing Go suite, 19 UI tests and 4 Chrome scenarios passed. |
| make dev | Started with temporary XDG paths. Created a disposable service through Vite, sent SIGINT to the development session and verified its managed PID disappeared. |
| make test | Go suite and 24 Vitest tests passed. |
| go test -race ./... | Passed with a temporary GCC 15 toolchain, 29 top-level tests including the helper entry point. No race reported. |
| Repeated Linux tests | Three consecutive runs of process, server and database tests passed. |
| make lint and make build | Go vet, ESLint, strict TypeScript and both builds passed. Rollup removed two misplaced annotations in Zod comments. |
| make e2e | Six Chrome scenarios passed. Real Go and npm HTTP fixtures verified restart, PID changes, independent responses, tab closure, process cleanup, released ports, deletion workflows and unchanged source contents. Checked 1366×768, 1440×900 and 1920×1080. |

## Phase 2 verification

Tested on Ubuntu 26.04.1 LTS, Linux amd64, Go 1.26.3, Node.js 24.22.0 and npm 11.19.1.

| Check | Result |
| --- | --- |
| make setup and make dev | Passed. Both servers started and shut down on Ctrl+C. |
| Phase 1 baseline | 8 Go, 11 UI and 2 Chrome tests passed before implementation. |
| go test ./... and go test -race ./... | 18 tests passed in each run, including Phase 1 upgrade and rollback. The race run used a temporary GCC 15 toolchain. |
| Vitest and React Testing Library | 19 tests passed. |
| make lint | go vet, ESLint and strict TypeScript passed. |
| make build | Backend executable and frontend assets built. Rollup discarded two misplaced annotations in Zod comments. |
| make e2e | 4 Playwright tests passed with real Go, Chrome and SQLite. Verified the four-project flow across reload and process restart, External configuration and both original Phase 1 scenarios. Reviewed service UI at the three [target viewports](docs/testing.md). |
| Process smoke checks | Confirmed data survived a process restart. Invalid and occupied ports, an unwritable storage path and a corrupt database produced startup errors. |

## Boundaries and next steps

Project detection is bounded and heuristic. Discovery never executes Make or package metadata. Environment references are paths only. A configured endpoint is not a port availability report. The workspace root field still supports manual entry, while service working directories also have a browser. Debug, Remote and Mock execution modes are planned. Fedora, other browsers and OS-level theme changes on a second desktop remain unverified. See [decisions](docs/decisions.md) and [architecture](docs/architecture.md).

Linux foreground commands are supported. Escaped groups, hard backend crashes, kernel tasks stuck in I/O and arbitrary secrets in application output remain limitations. No guarantee is made for other distributions, browsers, detached daemons or unusual process supervisors. A running command has no readiness guarantee.

The next milestone is Phase 11 in the [roadmap](ROADMAP.md), the workspace scanner with lifecycle commands and startup reports. Compose lifecycle, image management and container creation are optional future enhancements.
