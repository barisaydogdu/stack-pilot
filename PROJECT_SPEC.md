# StackPilot product specification

Developers switching between local microservice projects often start frontends, APIs, workers and infrastructure across many terminals. StackPilot will let a developer choose a workspace, select an application and bring up its required dependencies with observable readiness. Linux (Ubuntu and Fedora first) is the target. The tool runs locally without an account, subscription, cloud, separate backend deployment or infrastructure prerequisites.

## Implemented in Phase 1

The local application shell manages real workspace metadata through a loopback API and SQLite. A workspace has a stable ID, trimmed case-insensitive unique name (1–80 characters), optional description (up to 500), optional existing root directory, icon, color, pin flag, UTC creation and modification times, and nullable last-opened time. Create, read, edit, delete, duplicate, pin, explicitly open, search and sort. Default order prioritizes pinned, recently opened, then newly created records. Copies have independent IDs and names. No operation copies, edits or deletes source files.

The English UI has grid and table views, pinned and recent navigation, details, workspace settings, global settings, live API status and persistent local appearance preferences. See [progress](PROGRESS.md) for verification and [roadmap](ROADMAP.md) for delivery status.

## Planned product, phases 2–12

- A workspace groups configurable services. Select local directories and detect projects. Categories include Frontend, REST API, gRPC Server, WebSocket Server, Background Worker, Message Consumer, Scheduler, Database, Cache, Message Broker, Object Storage, API Gateway, Reverse Proxy and Custom Process. Category is independent of execution mode and wire protocols.
- A service can expose zero or more named endpoints. Each has its own protocol, address, port, configuration and optional health check. Support HTTP, HTTPS, gRPC, WebSocket, Secure WebSocket, AMQP, AMQPS, TCP, UDP, PostgreSQL, Redis / RESP, Kafka and Custom. A single Go process can serve HTTP, gRPC and WebSocket together.
- Model gRPC clients, RabbitMQ publishers, Redis clients, PostgreSQL clients and WebSocket clients as connection configurations on relationships. Only a standalone executable merits its own managed service. Servers can run independently.
- A relationship specifies source service, target service, target endpoint, protocol, required or optional status, startup condition, connection configuration, environment variable mapping and readiness timeout. Separate communication from startup gates. Recursively resolve and share dependencies, reject cycles among blocking edges, start independent branches concurrently and wait for required conditions. Optional failures may degrade health or produce warnings while allowing startup.
- Start, stop and restart owned native process groups with graceful shutdown and child tracking. Stream status and stdout/stderr over WebSocket to centralized logs. Keep runtime and health independent. See [architecture](docs/architecture.md) for the probe matrix.
- Manage PostgreSQL, MySQL, MongoDB, Redis, Valkey, RabbitMQ, Kafka, MinIO, Nginx and custom infrastructure via native processes, Docker Engine containers, Docker Compose services or externally managed dependencies.
- In external mode observe availability and readiness of configured endpoints launched from GoLand, VS Code, IntelliJ or a terminal. Show ownership and resume waiting dependents when ready. Never terminate external processes. In debug mode launch Go through Delve for IDE attachment.
- Manage environment variables and development profiles, import and export portable YAML, visualize relationships with React Flow, inspect CPU, memory, uptime, ports, process and Git information. Mix local, remote and HTTP mock services.
- Provide a CLI for workspace and service operations with the same validation and lifecycle rules, a distributable executable with embedded assets, a demo microservice workspace, CI and release documentation. No demo data in normal user storage.
