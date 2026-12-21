# StackPilot roadmap

Each checkbox is a phase acceptance gate. Future items describe planned behavior.

- [x] **1. Foundation and workspaces** — Linux setup, dev start/stop, automatic SQLite migrations, persistent workspace CRUD, duplication, explicit open, pin, search and sort work through the Go API. Both views, details, settings, themes, collapsible sidebar, real connectivity, file safety, tests, lint, production builds and docs are covered in [progress](PROGRESS.md). No service implementation.
- [x] **2. Service configuration** — Browse permitted directories, detect projects and persist Local and External service configurations. Support independent categories, project types, commands, ordered file references and zero or more named endpoints. Verify dashboard counts, search, editing, copying, removal, migration, restart persistence and file safety. See [test results](PROGRESS.md).
- [x] **3. Native processes** — Start, stop and restart an explicitly selected local service with its saved executable, ordered arguments and working directory. Recheck directories and ownership. Track process groups, children and exits, implement graceful shutdown and handle launch failures. One process lifecycle covers all endpoints. Verify external processes remain untouched. Keep runtime separate from enabled state and health. Confirm trust, bulk operations, diagnostics and workspace polling against the [acceptance results](PROGRESS.md).
- [x] **4. Live status and logs** — Stream authenticated runtime events and actual process output. Bound retention and delivery, inspect workspace and global logs, correlate IDs, filter and export retained data. Verify concurrent services, reconnect, fallback, slow subscribers and cleanup in [progress](PROGRESS.md).
- [x] **5. Dependencies and readiness** — Persist typed links and endpoint checks, detect blocking cycles, resolve multi-root plans, start independent trusted branches, check external infrastructure, monitor health and protect shared processes. Verify cancellation, retry, partial startup and ordered stops in [progress](PROGRESS.md). Connection-to-environment mappings belong to Phase 8.
- [x] **6. Existing Docker containers** — Discover and register existing local containers, control explicitly managed ones, combine them with native services in one plan, protect shared and pre-existing containers, and integrate ports, Docker health, events and logs. StackPilot still runs without Docker. Verified with a fake engine behind the real SDK. The opt-in test against a real engine has not been run. See [progress](PROGRESS.md) and [Docker integration](docs/docker-integration.md).
- [ ] **7. External and debug modes** — Build IDE workflows on the external ownership and endpoint observation delivered in Phase 5. Launch Go through Delve and verify IDE attachment.
- [ ] **8. Environments and portability** — Resolve connection mappings into development profiles, manage variables and round-trip portable YAML including endpoint and dependency configuration.
- [ ] **9. Architecture view** — Navigate an interactive React Flow graph distinguishing communication, startup gates, endpoint selection and optional links.
- [ ] **10. Monitoring** — Inspect CPU, memory, uptime, processes, port usage and Git repository information against real local state.
- [ ] **11. Hybrid development** — Run a workspace combining local services, remote endpoints and HTTP mocks with correct readiness and ownership.
- [ ] **12. Distribution** — Verify CLI behavior, an executable with embedded frontend, opt-in demo microservices, CI, documentation and release artifacts on target Linux distributions.

## Optional future enhancements

Not implemented and not assigned to a phase.

- Docker Compose project lifecycle
- Docker image management
- Container creation and templates
