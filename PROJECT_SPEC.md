# StackPilot product specification

Developers switching between local microservice projects often start frontends, APIs, workers and infrastructure across many terminals. StackPilot will let a developer choose a workspace, select an application and bring up its required dependencies with observable readiness. Linux (Ubuntu and Fedora first) is the target. The tool runs locally without an account, subscription, cloud, separate backend deployment or infrastructure prerequisites.

## Implemented in Phase 1

The local application shell manages real workspace metadata through a loopback API and SQLite. A workspace has a stable ID, trimmed case-insensitive unique name (1–80 characters), optional description (up to 500), optional existing root directory, icon, color, pin flag, UTC creation and modification times, and nullable last-opened time. Create, read, edit, delete, duplicate, pin, explicitly open, search and sort. Default order prioritizes pinned, recently opened, then newly created records. Copies have independent IDs and names. No operation copies, edits or deletes source files.

The English UI has grid and table views, pinned and recent navigation, details, workspace settings, global settings, live API status and persistent local appearance preferences. See [progress](PROGRESS.md) for verification and [roadmap](ROADMAP.md) for delivery status.

## Implemented in Phase 2

Each service belongs to one workspace. Its name is trimmed, unique within that workspace using Unicode case folding and limited to 80 characters. Configuration includes a description (up to 500 characters), category, project type, execution mode, working directory, executable, ordered arguments, ordered environment file references, endpoints, browser URL, tags, enabled flag and UTC timestamps. Multiple services may share a repository. Workspace counts include disabled services.

- Categories are Frontend, Backend, Worker, Consumer, Scheduler, Database, Cache, Message Broker, Gateway, Infrastructure and Custom. Backend covers REST, gRPC and WebSocket servers. Infrastructure covers object storage and reverse proxies. Category, project type, execution mode and protocols can be chosen independently.
- Local requires an accessible working directory and executable at registration. External supports an optional directory and command. Registration never executes a command. Removing a directory leaves the record editable.
- Each named endpoint has a host, port (1–65535), optional path and protocol. At most one is primary. Supported protocols are HTTP, HTTPS, gRPC, gRPC TLS, WebSocket, Secure WebSocket, TCP, UDP, AMQP, AMQPS, PostgreSQL, Redis / RESP, Kafka and Custom. Different protocols may share a port.
- Go, Node.js, React, Vue, Next.js, Nuxt, Python, Java, .NET, Rust, Docker, Docker Compose and shell scripts are recognized using local markers. Custom remains available. Makefile and package scripts provide optional suggestions. Users can configure commands in simple or advanced mode, reorder arguments and opt in to environment file references.
- The dashboard supports search, sorting, category grouping, configuration filters, selectable columns, table and grid views, details, clipboard actions, editing, duplication, enablement and confirmed removal. Configuration status is independent of runtime.

## Implemented in Phase 3

Only explicitly approved Local commands may run. One saved service has one native process group, independent of endpoints, category and readiness. The authenticated API and UI support start, stop and restart of one service, selected services or a workspace. Bulk operations have bounded concurrency and independent results. Stop includes disabled managed processes. External processes are never adopted.

Runtime snapshots include ownership, PID, group, uptime, timestamps, exit details, errors and restart requirements. The original Phase 3 dashboard used visible workspace polling. A detail drawer displays bounded stdout and stderr. Running commands survive browser closure. The backend normally shuts down their groups with a configurable grace period. Deletion and mode changes cannot discard active ownership. See [process management](docs/process-management.md) for lifecycle and trust limits.

## Implemented in Phase 4

One authenticated loopback WebSocket per unlocked tab carries process transitions, operations and actual stdout, stderr and system events. Runtime snapshots support initial synchronization, refresh, reconnect and fallback. The dashboard log dock, workspace Logs page and Global Logs share bounded, virtualized viewing with service tabs, split panes, execution history, combined filters, Go regex search, pause, local clearing and export. Matching application IDs enable log correlation.

Retain sanitized output in memory within configurable count and byte limits. Report drops, recover retained output by cursor and signal history gaps. Scope access to existing local records and discard history when they are removed. Keep managed commands independent of browser lifetime and keep execution behind protected HTTP actions. See [log management](docs/log-management.md).

## Implemented in Phase 5

Persist [typed dependency relationships](docs/dependency-engine.md) and [health checks](docs/health-checks.md). Resolve multi-root plans, reject blocking cycles, review trusted commands and start independent native branches within bounded parallelism. Wait on managed runtime or fresh endpoint evidence. Support optional warnings, communication-only links, manual External targets, continuous health, cancellation, retry and shared dependency cleanup. The dashboard keeps operation progress, dependency health, logs and process status separate. See the [operation contract](docs/orchestration.md).

## Implemented in Phase 6

Register existing containers of an optional local Docker Engine as services. Bind each registration to the engine and full container ID. Observe state, Docker health, published ports and logs. Keep Monitor Only as the default and require separate permission for lifecycle, automatic startup and automatic shutdown. Combine containers and native services in one plan. Preserve containers that are shared, manually started or not verifiably started by StackPilot. Report an unreachable engine and a missing container as distinct states. See [Docker integration](docs/docker-integration.md).

## Implemented in Phase 7

Resolve one [environment](docs/environment-management.md) per native launch from the allowed system environment, workspace variables, ordered environment files, service variables, profile variables, profile service overrides and runtime overrides. Explain the winning source, detect missing and circular values and keep secrets outside SQLite. [Development profiles](docs/development-profiles.md) select root services, override participation, mode, startup condition and variables, and switch through an impact preview that restarts only affected services. [Portable YAML](docs/workspace-configuration.md) recreates a workspace without secrets, approvals or container permissions.

## Implemented in Phase 8

A fourth execution mode, Remote, uses a service that runs elsewhere. [Remote environments](docs/remote-environments.md) hold several approved endpoints per service. Variables refer to services through [endpoint references](docs/service-endpoint-resolution.md) that follow the effective mode. [Profiles](docs/hybrid-development.md) select an environment and mix modes. Plans check required remote services, leave out local dependencies behind them and restart only consumers whose values changed. StackPilot sends no lifecycle command to a remote service, contacts only approved destinations and never falls back to another address.

## Implemented in Phase 9

Measure host, native process group and container [resources](docs/resource-monitoring.md) with bounded in-memory history and configurable warnings. Attribute child processes to the service that started them and never adopt External or Remote ones. Compare [local ports](docs/port-monitoring.md) with configured endpoints, warn before a start and suggest free ports for review. Show the state, history and diffs of [Git repositories](docs/git-monitoring.md) without changing them or contacting a remote. Monitoring never stops a service, edits source files or needs elevated permissions.

## Implemented in Phase 10

Show the services of a workspace as an interactive [architecture graph](docs/architecture-graph.md). Distinguish required, optional, informational and disabled links. Suggest connections that service references and matching addresses in variables imply, without values and without influence on startup. Preview profiles and export SVG or Mermaid. Source code is not analyzed.

## Planned product, phases 11–12

- Phase 11 adds a workspace scanner, explicit lifecycle commands and startup reports.
- Phase 12 provides a CLI with the same validation and lifecycle rules, a distributable executable with embedded assets, Linux packages, CI and release documentation. No demo data in normal user storage.

## Outside the roadmap

Dedicated GoLand integration, Delve management, an HTTP mock server, Docker image, volume and network management and full Docker Compose administration are not planned. The External mode remains the supported way to run a service from an IDE or terminal.
