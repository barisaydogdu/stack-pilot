# Project progress

Phase 2 is complete as of 2026-12-14. StackPilot 0.2.0 runs locally. Phase 3 has not started.

## Delivered

- Go modular monolith, XDG configuration, local Chi API, structured logging, request limits, graceful shutdown and embedded transactional SQLite migrations.
- Workspace creation, retrieval, partial editing, deletion, duplication, pinning, explicit open history, search and sorting. Deletion and duplication operate on metadata only.
- English React shell with local fonts, dark, light and system themes, persistent sidebar and grid/list choices, live connection state, pinned and recent links, workspace details, settings, accessible dialogs, validation and notifications.
- Setup, development, build, test, lint, browser testing and cleanup targets. No demo records or service runtime.
- Phase 2 adds Local and External configuration, ordered commands, named endpoints, environment file path references, tags, browser URLs and enablement. Migration 002 retains existing workspace records. Copies include independent service and child records.
- Directory browsing uses permitted roots and static project inspection. The four-step wizard preserves manual edits. A searchable service table, grid, grouping, filters, column toggles and details drawer display real configurations. The workspace list and dashboard show counts.

## Verification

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

Project detection is bounded and heuristic. Make and package metadata are never executed. Environment references are paths only. A configured endpoint is not a port availability report. The workspace root field still supports manual entry, while service working directories also have a browser. Docker, Compose, Debug, Remote and Mock execution modes are planned. Fedora, other browsers and OS-level theme changes on a second desktop remain unverified. See [decisions](docs/decisions.md) and [architecture](docs/architecture.md).

Next milestone: [Phase 3](ROADMAP.md). Implement native process ownership, groups, child tracking, start, stop, restart and graceful shutdown only when requested. Keep External services outside the ownership boundary. Streaming and dependency gates remain in Phases 4 and 5.
