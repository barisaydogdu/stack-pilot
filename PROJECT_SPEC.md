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

Runtime snapshots include ownership, PID, group, uptime, timestamps, exit details, errors and restart requirements. The dashboard polls the current workspace every two seconds while visible. A detail drawer displays bounded stdout and stderr. Running commands survive browser closure. The backend normally shuts down their groups with a configurable grace period. Deletion and mode changes cannot discard active ownership. See [process management](docs/process-management.md) for lifecycle and trust limits.

## Planned product, phases 4–12

- One owned Go process can serve HTTP, gRPC and WebSocket together. Each endpoint can later have its own connection settings and health check strategy.
- Model gRPC clients, RabbitMQ publishers, Redis clients, PostgreSQL clients and WebSocket clients as connection configurations on relationships. Only a standalone executable merits its own managed service. Servers can run independently.
- A relationship specifies source service, target service, target endpoint, protocol, required or optional status, startup condition, connection configuration, environment variable mapping and readiness timeout. Separate communication from startup gates. Recursively resolve and share dependencies, reject cycles among blocking edges, start independent branches concurrently and wait for required conditions. Optional failures may degrade health or produce warnings while allowing startup.
- Stream status and stdout/stderr over WebSocket to centralized logs. Keep runtime and health independent. See [architecture](docs/architecture.md) for the probe matrix.
- Manage PostgreSQL, MySQL, MongoDB, Redis, Valkey, RabbitMQ, Kafka, MinIO, Nginx and custom infrastructure via native processes, Docker Engine containers, Docker Compose services or externally managed dependencies.
- In external mode observe availability and readiness of configured endpoints launched from GoLand, VS Code, IntelliJ or a terminal. Show ownership and resume waiting dependents when ready. Never terminate external processes. In debug mode launch Go through Delve for IDE attachment.
- Manage environment variables and development profiles, import and export portable YAML, visualize relationships with React Flow, inspect CPU, memory, uptime, ports, process and Git information. Mix local, remote and HTTP mock services.
- Provide a CLI for workspace and service operations with the same validation and lifecycle rules, a distributable executable with embedded assets, a demo microservice workspace, CI and release documentation. No demo data in normal user storage.
