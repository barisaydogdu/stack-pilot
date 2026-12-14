# StackPilot roadmap

Each checkbox is a phase acceptance gate. Future items describe planned behavior.

- [x] **1. Foundation and workspaces** — Linux setup, dev start/stop, automatic SQLite migrations, persistent workspace CRUD, duplication, explicit open, pin, search and sort work through the Go API. Both views, details, settings, themes, collapsible sidebar, real connectivity, file safety, tests, lint, production builds and docs are covered in [progress](PROGRESS.md). No service implementation.
- [ ] **2. Service configuration** — Pick a directory, detect a project and persist service CRUD. Round-trip all [categories and protocols](PROJECT_SPEC.md) independently of execution mode. Verify one service with several named endpoints and a worker with none. Keep client libraries out of the service inventory.
- [ ] **3. Native processes** — Start, stop and restart a native service, track children and groups, shut down gracefully. One lifecycle covers all endpoints. Track process ownership and runtime separately from health.
- [ ] **4. Live status and logs** — Stream real status and centralized stdout and stderr via WebSocket. Verify separate streams for concurrent services and reconnection.
- [ ] **5. Dependencies and readiness** — Persist typed relationships including endpoint, protocol, connection settings, environment mappings, startup condition, requirement and timeout. Resolve recursively, deduplicate shared targets, topologically order blocking edges and start independent branches in parallel. Test mutual communication, blocking cycles, required timeouts and optional degradation. Verify configurable protocol and process checks in the [probe matrix](docs/architecture.md).
- [ ] **6. Infrastructure** — Manage Docker Engine and Compose lifecycles, observe Docker health and verify the [infrastructure catalog](PROJECT_SPEC.md) across native and container modes. StackPilot itself still runs without Docker.
- [ ] **7. External and debug modes** — Detect and wait on configured endpoints started in GoLand, VS Code, IntelliJ or terminals, including external infrastructure. Display external ownership, monitor readiness, resume dependents and never stop external processes. Launch Go through Delve and verify IDE attachment.
- [ ] **8. Environments and portability** — Resolve connection mappings into development profiles, manage variables and round-trip portable YAML including endpoint and dependency configuration.
- [ ] **9. Architecture view** — Navigate an interactive React Flow graph distinguishing communication, startup gates, endpoint selection and optional links.
- [ ] **10. Monitoring** — Inspect CPU, memory, uptime, processes, port usage and Git repository information against real local state.
- [ ] **11. Hybrid development** — Run a workspace combining local services, remote endpoints and HTTP mocks with correct readiness and ownership.
- [ ] **12. Distribution** — Verify CLI behavior, an executable with embedded frontend, opt-in demo microservices, CI, documentation and release artifacts on target Linux distributions.
