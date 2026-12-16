# Project progress

Phase 3 is complete as of 2026-12-16. StackPilot 0.3.0 runs locally on Linux. Phase 4 has not started.

## Delivered

- Go modular monolith, XDG configuration, local Chi API, structured logging, request limits, graceful shutdown and embedded transactional SQLite migrations.
- Workspace creation, retrieval, partial editing, deletion, duplication, pinning, explicit open history, search and sorting. Deletion and duplication operate on metadata only.
- English React shell with local fonts, dark, light and system themes, persistent sidebar and grid/list choices, live connection state, pinned and recent links, workspace details, settings, accessible dialogs, validation and notifications.
- Setup, development, build, test, lint, browser testing and cleanup targets. No demo records.
- Phase 2 adds Local and External configuration, ordered commands, named endpoints, environment file path references, tags, browser URLs and enablement. Migration 002 retains existing workspace records. Copies include independent service and child records.
- Directory browsing uses permitted roots and static project inspection. The four-step wizard preserves manual edits. A searchable service table, grid, grouping, filters, column toggles and details drawer display real configurations. The workspace list and dashboard show counts.

- Phase 3 adds authenticated and explicitly approved native execution, per-service reservations, Linux process groups and child reaping. The UI polls runtime, shows bounded diagnostics and supports individual, selected and workspace actions. See [process management](docs/process-management.md).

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

Project detection is bounded and heuristic. Discovery never executes Make or package metadata. Environment references are paths only. A configured endpoint is not a port availability report. The workspace root field still supports manual entry, while service working directories also have a browser. Docker, Compose, Debug, Remote and Mock execution modes are planned. Fedora, other browsers and OS-level theme changes on a second desktop remain unverified. See [decisions](docs/decisions.md) and [architecture](docs/architecture.md).

Linux foreground commands are supported. Escaped groups, hard backend crashes, kernel tasks stuck in I/O and arbitrary secrets in application output remain limitations. No guarantee is made for other distributions, browsers, detached daemons or unusual process supervisors. A running command has no readiness guarantee.

The next milestone is [Phase 4](ROADMAP.md), live status and logs. Dependency gates remain in Phase 5.
