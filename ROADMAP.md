# StackPilot roadmap

Each checkbox is a phase acceptance gate. Future items describe planned behavior.

- [x] **1. Foundation and workspaces** — Linux setup, dev start/stop, automatic SQLite migrations, persistent workspace CRUD, duplication, explicit open, pin, search and sort work through the Go API. Both views, details, settings, themes, collapsible sidebar, real connectivity, file safety, tests, lint, production builds and docs are covered in [progress](PROGRESS.md). No service implementation.
- [x] **2. Service configuration** — Browse permitted directories, detect projects and persist Local and External service configurations. Support independent categories, project types, commands, ordered file references and zero or more named endpoints. Verify dashboard counts, search, editing, copying, removal, migration, restart persistence and file safety. See [test results](PROGRESS.md).
- [x] **3. Native processes** — Start, stop and restart an explicitly selected local service with its saved executable, ordered arguments and working directory. Recheck directories and ownership. Track process groups, children and exits, implement graceful shutdown and handle launch failures. One process lifecycle covers all endpoints. Verify external processes remain untouched. Keep runtime separate from enabled state and health. Confirm trust, bulk operations, diagnostics and workspace polling against the [acceptance results](PROGRESS.md).
- [x] **4. Live status and logs** — Stream authenticated runtime events and actual process output. Bound retention and delivery, inspect workspace and global logs, correlate IDs, filter and export retained data. Verify concurrent services, reconnect, fallback, slow subscribers and cleanup in [progress](PROGRESS.md).
- [x] **5. Dependencies and readiness** — Persist typed links and endpoint checks, detect blocking cycles, resolve multi-root plans, start independent trusted branches, check external infrastructure, monitor health and protect shared processes. Verify cancellation, retry, partial startup and ordered stops in [progress](PROGRESS.md).
- [x] **6. Existing Docker containers** — Discover and register existing local containers, control explicitly managed ones, combine them with native services in one plan, protect shared and pre-existing containers, and integrate ports, Docker health, events and logs. StackPilot still runs without Docker. Verified with a fake engine behind the real SDK. The opt-in test against a real engine has not been run. See [progress](PROGRESS.md) and [Docker integration](docs/docker-integration.md).
- [x] **7. Environments and development profiles** — Manage workspace, service and profile variables, ordered environment files, interpolation and secret references with one documented precedence. Create profiles that select root services, override configuration and switch with an impact preview. Restart only affected services. Round-trip portable YAML without secrets or command approval.
- [x] **8. Hybrid local and remote execution** — Combine local services with approved remote endpoints of named environments. Resolve service endpoint references inside the existing environment resolver, check remote availability, exclude local dependencies behind remote services and restart only affected consumers. Verified with local fixtures that stand in for remote applications. See [progress](PROGRESS.md) and [hybrid development](docs/hybrid-development.md).
- [x] **9. Full resource, port and Git monitoring** — Measure host, native service and container resources with bounded history and warnings, compare local ports with endpoints before a start, and inspect Git repositories read-only against real local state.
- [x] **10. Interactive architecture graph** — Navigate an interactive graph distinguishing communication, startup gates, endpoint selection and optional links. Suggest connections that variables imply, preview profiles and export SVG or Mermaid. See [progress](PROGRESS.md) and [architecture graph](docs/architecture-graph.md).
- [ ] **11. Workspace scanner, lifecycle commands and startup reports** — Scan workspaces for projects, run explicit lifecycle commands and report startup results.
- [ ] **12. CLI, Linux distribution and open-source release** — Verify CLI behavior, an executable with embedded frontend, Linux packages, CI, documentation and an open-source release.

## Removed from the active roadmap

The roadmap was revised at the start of Phase 7. These items are not planned.

- Dedicated GoLand integration
- Delve debugger management
- HTTP mock server
- Docker image, volume and network management
- Full Docker Compose administration

The External execution mode stays. A developer can still launch a service from an IDE or terminal and let StackPilot observe its endpoints. Working features are not removed because their area lost priority.
