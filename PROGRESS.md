# Project progress

Phase 1 is complete as of 2026-12-14. Phase 2 has not started.

## Delivered

- Go modular monolith, XDG configuration, local Chi API, structured logging, request limits, graceful shutdown and embedded transactional SQLite migrations.
- Workspace creation, retrieval, partial editing, deletion, duplication, pinning, explicit open history, search and sorting. Deletion and duplication operate on metadata only.
- English React shell with local fonts, dark, light and system themes, persistent sidebar and grid/list choices, live connection state, pinned and recent links, workspace details, settings, accessible dialogs, validation and notifications.
- Setup, development, build, test, lint, browser testing and cleanup targets. No demo records or service runtime.

## Verification

Tested on Ubuntu 26.04.1 LTS, Linux amd64, Go 1.26.3, Node.js 24.22.0 and npm 11.19.1.

| Check | Result |
| --- | --- |
| make setup and make dev | Passed. Both servers started and shut down on Ctrl+C. |
| go test ./... and go test -race ./... | 8 tests passed in each run. The race run used a temporary GCC 15 toolchain. |
| Vitest and React Testing Library | 11 tests passed. |
| make lint | go vet, ESLint and strict TypeScript passed. |
| make build | Backend executable and frontend assets built. Rollup discarded two misplaced annotations in Zod comments. |
| make e2e | 2 Playwright tests passed in Chrome using real Go and SQLite. Verified long names and paths at all five [target viewports](docs/testing.md), source preservation and recovery from simulated API loss. |
| Process smoke checks | Confirmed data survived a process restart. Invalid and occupied ports, an unwritable storage path and a corrupt database produced startup errors. |

## Boundaries and next steps

The root directory is entered manually. The application serves the API from Go and the UI through Vite during development. No directory picker, services, process orchestration, Docker, streaming, dependency resolution or mock servers exist yet. Fedora, other browsers and OS-level theme changes on a second desktop remain unverified. See [decisions](docs/decisions.md) and [architecture](docs/architecture.md).

The next authorized milestone will be [Phase 2](ROADMAP.md), directory selection, project detection and service configuration. Preserve independent categories, execution modes and named endpoints. Keep process lifecycle in Phase 3 and startup gates in Phase 5.
