# Architecture

## Phase 1

The Go executable delegates startup and shutdown to internal/app. Configuration resolves XDG directories and the loopback port. The database package opens SQLite and applies embedded numbered SQL migrations transactionally. The server composes Chi middleware and routes. The workspace handler decodes HTTP input and maps domain errors, the service validates changes and implements operations, and the repository uses parameterized database/sql calls with request contexts.

A browser on Vite sends same-origin /api requests through its loopback proxy. React Router selects the page. TanStack Query caches the typed client's responses. Mutations invalidate workspace data. React Hook Form and Zod provide immediate feedback. Browser storage holds appearance preferences and a tab-scoped local token. The backend owns service runtime.

SQLite stores applied versions in schema_migrations and workspace records in workspaces. The text primary key is the future foreign key target. Names have a unique case-insensitive key. Description, root_directory, icon and color are strings. is_pinned is constrained to 0 or 1. created_at, updated_at and nullable last_opened_at use UTC. Opening is an explicit POST. Deletion touches only the row.

## Storage and requests

The migration runner sorts zero-padded SQL filenames and records each applied filename inside the same transaction. SQLite uses one connection with foreign keys, a five-second busy timeout and immediate write transactions. Partial updates read and change the current record in one transaction. Fixed-width UTC timestamps sort chronologically. A unique Unicode case-folded name_key prevents collisions even during concurrent creation. Indexes cover default and creation ordering.

Chi middleware accepts configured loopback hosts and local browser origins, adds a request ID, logs structured status and timing, recovers panics and limits JSON bodies to 32 KiB. The HTTP server allows five seconds for headers, ten for reads, 180 for writes, including synchronous bulk operations, and sixty for idle connections. SIGINT and SIGTERM start coordinated HTTP and process shutdown before database closure.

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

## Phase 2 service configuration

The workspace dashboard loads the service collection with TanStack Query. Search, filters, sort order, grouping, columns and layout operate on those records. A successful mutation invalidates service and workspace queries, including the sidebar. The wizard keeps draft edits separate from detection data and uses the backend parser for Simple mode. Advanced mode supplies argv directly. React renders metadata as text. The backend validates the merged configuration on every update.

`002_services.sql` adds `services`, `service_endpoints` and `service_environment_files`. The old migration stays unchanged. Workspace deletion cascades through these foreign keys. Case-folded name keys are unique per workspace for services and per service for endpoints. Child positions preserve order. A partial index enforces at most one primary endpoint. The repository reads ordered child arrays in one query. Workspace responses include `service_count` via an indexed count in the workspace query.

Creates, updates and copies are transactional. PATCH merges supplied fields, replaces nested arrays atomically and accepts empty arrays to clear them. Existing endpoint IDs must belong to the same service. Unchanged reference paths keep their IDs. Copies receive new IDs throughout, with empty open history on the copied workspace. Working directories can be shared. A missing directory triggers a computed warning and remains editable.

### Service routes

All paths below share the Phase 1 `/api/v1` prefix, JSON errors, 32 KiB body limit, request IDs and loopback restrictions.

| Method and path | Contract |
| --- | --- |
| GET /workspaces/{id}/services | 200 array of configurations, including disabled services |
| POST /workspaces/{id}/services | 201 configuration with generated IDs |
| GET /services/{id} | 200 saved service with current directory and reference checks |
| PATCH /services/{id} | 200 merged service, including enable and disable |
| DELETE /services/{id} | 204 configuration removal only |
| POST /services/{id}/duplicate | 201 independent copy with a unique name |
| POST /filesystem/directories | Send `path` and `show_hidden`. An empty path selects home. Returns directories and permitted navigation. |
| POST /projects/detect | Send an absolute `path` to receive editable suggestions and warnings. |
| POST /projects/references | Send `path` and relative `environment_files` to receive a file existence map. |
| POST /commands/parse | Send `command` to receive `executable` and ordered `arguments`. No execution. |

Example create payload for a directory under an allowed root:

```json
{
  "name": "Main API",
  "category": "backend",
  "project_type": "go",
  "execution_mode": "local",
  "working_directory": "/home/user/projects/main-api",
  "executable": "make",
  "arguments": ["run", "dev"],
  "environment_files": [".env.dev"],
  "endpoints": [
    {"name":"API","protocol":"http","host":"127.0.0.1","port":8080,"is_primary":true},
    {"name":"RPC","protocol":"grpc","host":"127.0.0.1","port":50051}
  ],
  "tags": ["core"],
  "enabled": true
}
```

Optional fields include `description` and `browser_url`. Responses include `directory_missing`, `environment_references` with ID, path and existence, and UTC timestamps. Protocol keys are `http`, `https`, `grpc`, `grpc_tls`, `ws`, `wss`, `tcp`, `udp`, `amqp`, `amqps`, `postgresql`, `redis`, `kafka` and `custom`. Local and External are the only writable modes. Docker and Compose project markers do not select an execution mode.

### Directory and discovery limits

- `internal/filesystem` permits home and colon-separated absolute `STACKPILOT_PROJECT_ROOTS`. Roots are resolved at startup. Unavailable additional volumes are skipped until restart. The browser lists a single level and returns only directories. It checks paths before and after symlink resolution, excludes system paths and sensitive components such as `.ssh` and `.aws`, and opens canonical components without following replacement symlinks. Linux file descriptors and `os.Root` constrain project access. A workspace path alone does not grant access.
- `internal/discovery` considers up to 2,048 root entries. Go detection reads the module name, parses package clauses and checks up to 48 entries under `cmd` and 64 entries per candidate directory. Migration-named entry points are excluded from standard recommendations. Select monorepo subprojects directly. No recursive dependency scan occurs. Metadata reads are limited to 256 KiB each and 4 MiB in total. Symlinks, hard-linked metadata and non-regular files are skipped.
- Make inspection prefers GNUmakefile, then Makefile. It extracts up to 128 simple literal targets and prioritizes development names. Includes, generated rules, variable expansion, conditional semantics and recipes are not evaluated. A suggestion is not a guarantee that a command will work. Targets remain independent.
- Node discovery uses packageManager or npm, pnpm, Yarn and Bun lockfiles, script names and dependency keys. It recognizes Next.js, Nuxt, React and Vue. Other markers include requirements.txt, pyproject.toml, Maven and Gradle files, .csproj, .sln, Cargo.toml, Dockerfile, Compose files and shell scripts. Only explicit port hints such as development flags and EXPOSE are suggested.
- Discovery lists common environment filenames without opening them. Relative file references may include subdirectories such as `config/.env`. Existence is computed independently. Discovery never reads their values. A launch reads the files that a service references, see [environment management](environment-management.md).
- `internal/command` tokenizes literal single-line commands, preserving quotes' grouping, escapes, empty arguments and order. Unsupported shell operators, redirections, substitutions and expansions fail validation. Simple commands are never wrapped in a shell. Parsing performs no executable lookup or launch.

## Phase 3 native lifecycle

The application constructs one [process manager](process-management.md). The service layer converts saved records into launch snapshots and coordinates actions. Workspace and service deletes check the same registry inside write transactions. Migration 003 adds a default-off trusted flag and an invalidation trigger. No runtime PID, output or state is persisted.

HTTP data routes except GET /health require `Authorization: Bearer <token>` with the private XDG config token. The proxy checks its incoming host before rewriting Host. The backend checks Host and Origin, uses constant-time token comparison and serves no permissive CORS headers. The browser explicitly attaches the header. There are no ambient authentication cookies. Use the same /api/v1 prefix as above.

| Method and path | Contract |
| --- | --- |
| POST /services/{id}/trust | Send the saved `updated_at` in a JSON object after review. Returns 204 or a conflict on a stale version. |
| POST /services/{id}/start | Empty body. Returns the current runtime snapshot, including for an already running instance. |
| POST /services/{id}/stop | Empty body. Waits for group cleanup, safe when already stopped. |
| POST /services/{id}/restart | Empty body. Waits for cleanup and reloads configuration. Starts an idle service once. |
| GET /services/{id}/runtime | Snapshot with recent diagnostics |
| GET /workspaces/{id}/runtime | Snapshot array. Optional `?details=serviceID` includes diagnostics for the open drawer only. |
| POST /workspaces/{id}/start, /stop or /restart | Empty body. Returns per-service outcomes for the workspace. |
| POST /workspaces/{id}/services/actions | Send `{"action":"start","service_ids":["id1","id2"]}`. Start, stop and restart use lowercase keys. IDs must be distinct and belong to the workspace. |

Lifecycle successes use 200 with synchronous results. Bulk entries contain `service_id`, `result` and an optional message. A started result confirms launch. A later exit can change the next snapshot. Invalid selections and launch errors use 422, missing records 404, state or trust conflicts 409 and shutdown 503. An independent failure in a valid batch appears in its result array. Lifecycle endpoints never accept command fields.

A snapshot contains `service_id`, `state`, `ownership`, `pid`, `process_group_id`, `started_at`, `exited_at`, `uptime_seconds`, `last_exit_code`, `last_exit_signal`, `last_error`, `stop_requested`, `forced` and `restart_required`. Unavailable measurements are null. Detail responses may include `stdout` and `stderr`. TanStack Query loads initial state and reconciles WebSocket updates. Visible workspace polling is a fallback. Selecting a drawer changes the details parameter. Abort signals cancel superseded reads. Mutations invalidate runtime and configuration queries.

## Phase 4 live events and logs

The composition root builds one `internal/events.Hub` and an `internal/logstream.Store` with limits from XDG-aware application configuration. The native manager binds an execution identity to each launch. The existing pipe readers feed the store. Committed service changes and process transitions publish through the same hub. Chi serves the WebSocket upgrade and log snapshots. No schema migration or external broker is needed.

| Authenticated GET under /api/v1 | Contract |
| --- | --- |
| /events | [WebSocket v1](websocket-protocol.md) with explicit scope replacement and heartbeat |
| /workspaces/{id}/logs | Workspace history and filtered export |
| /services/{id}/logs | Retained launches of one service |
| /logs | Explicit global scope with optional workspace filter |

See [queue ownership and shutdown](realtime-events.md) and [retention, cursors and privacy](log-management.md). Runtime responses add instance_id, revision and execution_id when assigned. The React shell owns the connection. The workspace dock and dedicated pages share virtualized log components and keep log batches out of the application query cache.

## Runtime boundaries

| Concept | Responsibility | Phase |
| --- | --- | --- |
| Service category | Describes the role, independent of deployment | 2 |
| Execution mode | Chooses native, existing container or external lifecycle | 2, 3, 6 |
| Communication protocol | Describes traffic at a connection or endpoint | 2 |
| Network endpoint | Named address, port, protocol, settings and optional probe | 2, 5 |
| Dependency relationship | Directs connections and optionally gates startup | 5 |
| Health check strategy | Configures how readiness is observed per endpoint or service | 5, 6 |
| Runtime state | Tracks process lifecycle and ownership | 3, 4 |
| Health state | Reports readiness, failure or degradation independently of runtime | 5 |

For example, Main API can run as one native Go process with HTTP API at localhost:8080, gRPC at localhost:50051, WebSocket at localhost:8090 and HTTP Metrics at localhost:9090. A running process may have an unavailable gRPC endpoint. A worker can have no listening socket.

## Phase 5 orchestration

The composition root attaches an orchestrator to the authenticated Chi router and wires explicit lifecycle admission and atomic link persistence into the existing service manager. The manager still delegates native lifecycle calls to the sole process registry. The application stops orchestration and monitoring before native shutdown. Migration 004 stores relationships and per-endpoint checks. Plans, execution claims, samples and operations live in memory.

- [Dependency engine](dependency-engine.md) covers graph direction, validation, copies, HTTP resources and DFS postorder.
- [Orchestration](orchestration.md) covers scheduling, command review, per-execution claims, partial startup, reverse shutdown and operation routes.
- [Probe matrix](health-checks.md) covers process gates, HTTP, TCP, gRPC, WebSocket, PostgreSQL, Redis, Valkey and RabbitMQ. A worker can use Running without a health check.
- [Real-time events](realtime-events.md) covers cache invalidation and reconnect. The dashboard uses the existing log dock and service drawer.

The [architecture graph](architecture-graph.md) shows these links. `internal/service/connections.go` derives further ones from effective environments. They reach only the graph, never the planner.

## Phase 6 containers

`internal/docker` is a second runtime beside `internal/process`. It holds the only Docker client, one event reader and one log reader per collected container. It caches a snapshot per physical container and publishes through the existing event hub and log store. Both runtimes return the same status type, so the API, health engine, planner and viewer have one model.

- The service manager selects the runtime by execution mode. It stores registrations from migration 005 and enforces permissions. The docker package never reads SQLite. It receives targets through a small store interface.
- The orchestrator reserves resources instead of services. A native service is its own resource. Services that register one container share a resource across workspaces.
- Inspections carry a ticket. An older response cannot replace a newer state. A committed lifecycle call finishes and is observed even if the browser disconnects.
- Shutdown closes the event and log readers after native processes stop. It issues no container lifecycle call.
- The app starts normally when no engine exists. Connection attempts run in the background with bounded backoff.

See [Docker integration](docker-integration.md) for behavior and limits.

## Phase 7 environments and profiles

Four packages were added to the monolith. None of them starts a process.

- `internal/environment` holds variable storage, the dotenv parser and the resolver. The resolver is a pure function of ordered layers and a secret lookup. It returns values, masked entries, problems and fingerprints.
- `internal/secrets` stores values in the system keyring or in memory. SQLite holds references only.
- `internal/profile` stores profiles as differences from saved services.
- `internal/portable` converts a workspace to and from [stackpilot.yaml](workspace-configuration.md) through the normal validation.

The service manager resolves the environment while it holds the start reservation and passes a complete private list to the process manager. A failure returns before a process exists. The orchestrator overlays the profile on the saved graph, builds a transition from the ordinary startup plan and runs it with the existing scheduler. There is no second lifecycle or dependency engine.

Migration 006 adds `environment_variables`, `secret_references`, `profiles`, `profile_services` and `workspace_settings`, plus a required flag on file references. Values, fingerprints and runtime overrides are never stored. The applied profile is stored, its processes are not.

See [environment management](environment-management.md) and [development profiles](development-profiles.md).

## Phase 8 hybrid environments

- `internal/endpoint` is pure. It parses references, formats addresses by protocol and classifies destination networks.
- `internal/service` stores remote environments and endpoints. Its overlay turns a saved configuration, the applied profile and the selected environment into effective services. This is the only place where a mode changes an address. The resolver, planner, health manager and Connections view all read the result.
- `internal/environment` accepts service references through a lookup, next to secrets. It still performs no input or output.
- `internal/health` checks remote endpoints with the existing scheduler and probes. A dialer verifies each resolved address against the approval before connecting.
- `internal/orchestrator` treats a remote service as a checked target without outgoing startup links. A local process whose service becomes remote is retired after its consumers have restarted.

Migration 007 adds `remote_environments`, `remote_endpoints`, a remote environment per profile and stable keys for services and endpoints. Existing services receive keys derived from their names. Availability is never stored.

Routes are listed in [remote environments](remote-environments.md#api) and [endpoint resolution](service-endpoint-resolution.md#api).

## Phase 9 monitoring

Four read-only packages were added. They start no service, signal no process and hold no second Docker connection or process registry.

- `internal/procfs` parses the `/proc` files that resource and port monitoring share.
- `internal/monitoring` owns settings, history, thresholds and all sampling loops. Each loop runs its work to completion before it waits, so slow samples never overlap. A shared catalog caches effective services and is refreshed by events.
- `internal/ports` joins sockets, owners, containers and endpoints in one pure assessment. The orchestrator asks it for conflicts while it builds a preview, outside its own lock.
- `internal/git` runs a fixed set of Git commands with a controlled environment.

The process manager exposes the leader PID, its start time and execution identity as an immutable copy. The Docker manager samples statistics on its existing client. Closing the monitor cancels all loops and waits for them before the event hub closes.

Migration 008 adds `monitoring_settings`. Measurements, ports, repository states and diffs are never stored.

See [resources](resource-monitoring.md), [ports](port-monitoring.md) and [Git](git-monitoring.md). The resource guide lists the contracts for the Phase 10 graph.

## Code map

- `internal/process` owns Linux process groups. `internal/logstream` frames, sanitizes and retains output. `internal/events` orders publications and manages subscriber queues.
- `internal/environment`, `internal/secrets`, `internal/profile` and `internal/portable` resolve launch environments, keep secret values, store profiles and convert YAML.
- `internal/endpoint` formats service addresses and classifies network destinations. `internal/service` stores remote environments and resolves effective endpoints.
- `internal/docker` owns the optional Docker connection, container state, events and log readers.
- `internal/procfs`, `internal/monitoring`, `internal/ports` and `internal/git` read local resources, sockets and repositories.
- `cmd/stackpilot` handles signals and starts `internal/app`.
- `internal/config`, `internal/database` and `migrations` manage local storage.
- `internal/server`, `internal/httpapi`, `internal/workspace` and `internal/service` implement the API. The filesystem, discovery and command packages handle local configuration input.
- `web/src` contains the React shell, pages, components, styles and workspace and service features. `web/e2e` exercises the actual backend.
