# Architecture

## Phase 1

The Go executable delegates startup and shutdown to internal/app. Configuration resolves XDG directories and the loopback port. The database package opens SQLite and applies embedded numbered SQL migrations transactionally. The server composes Chi middleware and routes. The workspace handler decodes HTTP input and maps domain errors, the service validates changes and implements operations, and the repository uses parameterized database/sql calls with request contexts.

A browser on Vite sends same-origin /api requests through its loopback proxy. React Router selects the page. TanStack Query caches the typed client's responses. Mutations invalidate workspace data. React Hook Form and Zod provide immediate feedback. Browser storage holds only appearance preferences. No service runtime exists here.

SQLite stores applied versions in schema_migrations and workspace records in workspaces. The text primary key is the future foreign key target. Names have a unique case-insensitive key. Description, root_directory, icon and color are strings. is_pinned is constrained to 0 or 1. created_at, updated_at and nullable last_opened_at use UTC. Opening is an explicit POST. Deletion touches only the row.

## Storage and requests

The migration runner sorts zero-padded SQL filenames and records each applied filename inside the same transaction. SQLite uses one connection with foreign keys, a five-second busy timeout and immediate write transactions. Partial updates read and change the current record in one transaction. Fixed-width UTC timestamps sort chronologically. A unique Unicode case-folded name_key prevents collisions even during concurrent creation. Indexes cover default and creation ordering.

Chi middleware accepts configured loopback hosts and local browser origins, adds a request ID, logs structured status and timing, recovers panics and limits JSON bodies to 32 KiB. The HTTP server allows five seconds for headers, ten for reads, fifteen for writes and sixty for idle connections. SIGINT and SIGTERM start a five-second shutdown window before database closure.

| Method and path under `/api/v1` | Successful response |
| --- | --- |
| GET /health | 200 status, version and OS |
| GET /workspaces | 200 array, optionally filtered by `search` and ordered by `sort` |
| POST /workspaces | 201 created workspace |
| GET /workspaces/{id} | 200 workspace without recency changes |
| PATCH /workspaces/{id} | 200 updated workspace, including pin or unpin via `is_pinned` |
| DELETE /workspaces/{id} | 204 without a body |
| POST /workspaces/{id}/duplicate | 201 independent unpinned copy with no open history |
| POST /workspaces/{id}/open | 200 workspace with updated open time |

Send `application/json` for create and patch. Writable fields are `name`, `description`, `root_directory`, `icon`, `color` and `is_pinned`. An empty string clears an optional text field. Send no body for open and duplicate. Search covers name, description and directory. Sort choices are `recent` (default), `name`, `name_desc`, `created`, `oldest`, `opened` and `pinned`. Errors contain `error.code`, `error.message` and optional `error.fields`. Validation uses 422 and conflicting names use 409.

## Planned boundaries

| Concept | Responsibility | Phase |
| --- | --- | --- |
| Service category | Describes the role, independent of deployment | 2 |
| Execution mode | Chooses native, container, Compose, external or debug lifecycle | 2, 3, 6, 7 |
| Communication protocol | Describes traffic at a connection or endpoint | 2 |
| Network endpoint | Named address, port, protocol, settings and optional probe | 2, 5 |
| Dependency relationship | Directs connections and optionally gates startup | 5 |
| Health check strategy | Configures how readiness is observed per endpoint or service | 5, 6 |
| Runtime state | Tracks process lifecycle and ownership | 3, 4 |
| Health state | Reports readiness, failure or degradation independently of runtime | 5 |

For example, Main API can run as one native Go process with HTTP API at localhost:8080, gRPC at localhost:50051, WebSocket at localhost:8090 and HTTP Metrics at localhost:9090. A running process may have an unavailable gRPC endpoint. A worker can have no listening socket.

## Planned startup and probe matrix

A source selects a target service and endpoint, protocol, connection configuration, environment mapping, requirement, startup condition and readiness timeout. Keep the communication graph separate. Only required links with blocking conditions enter the startup graph, with the prerequisite scheduled before the dependent. If A waits on B and B calls A without a gate, start B first. If both require the other ready, report the cycle. Optional links never block. Surface their failures as warnings or degraded health.

Phase 5 probes include HTTP health endpoints, TCP connectivity, the gRPC Health Checking Protocol, WebSocket handshake, PostgreSQL `SELECT 1`, Redis and Valkey `PING`, RabbitMQ AMQP connection and channel checks, process existence, worker heartbeat and custom checks. Phase 6 adds Docker health status. Configure checks explicitly without assuming HTTP. Phase 7 observes external endpoints, waits for readiness and releases dependents. Only owned processes receive lifecycle commands.
