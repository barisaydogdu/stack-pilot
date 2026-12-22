# StackPilot

A Linux-first local workspace manager for developers. See the [specification](PROJECT_SPEC.md), [roadmap](ROADMAP.md), [progress](PROGRESS.md) and [architecture](docs/architecture.md).

StackPilot stores workspaces and service configurations locally. Phase 2 adds Linux directory browsing, static project discovery, structured commands, endpoints and environment file references. Saving a service leaves projects untouched. Phase 3 adds explicit native process control for trusted Local services. See [process management](docs/process-management.md).

## Run locally

New to StackPilot? Follow the [step-by-step installation guide](docs/installation.md).

Use Go 1.26.3 or newer, Node.js 24 with npm, Bash and GNU Make. Setup downloads dependencies. Normal operation requires no external services or elevated privileges.

```sh
make setup
make dev
```

Open [Workspaces](http://127.0.0.1:5173/workspaces). Unlock the tab with the local API token. Read it in another terminal with the same XDG configuration.

```sh
cat "${XDG_CONFIG_HOME:-$HOME/.config}/stackpilot/api-token"
```

Keep this token private. It grants access to saved projects and command execution as your user. Close the tab before running another app on the same origin. The [backend health endpoint](http://127.0.0.1:9473/api/v1/health) reports connectivity, OS and version. Press Ctrl+C to stop both processes. Use Ctrl+K to focus search, Escape to close a dialog and the arrow keys to navigate workspace name links in list view.

| Command | Purpose |
| --- | --- |
| `make backend` | Build and run just the HTTP API |
| `make frontend` | Run Vite with the local API proxy |
| `make build` | Produce `bin/stackpilot` and `web/dist/` separately |
| `make test` | Run Go and frontend tests |
| `make lint` | Run go vet, ESLint and strict TypeScript checks |
| `make e2e` | Run [browser tests](docs/testing.md) with isolated storage |
| `make clean` | Remove local build and browser test outputs |

## Storage and configuration

The backend creates its directories, opens SQLite and runs migrations automatically. Defaults are `~/.config/stackpilot/`, `~/.cache/stackpilot/` and `~/.local/share/stackpilot/stackpilot.db`. Override the parent directories with absolute `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and `XDG_DATA_HOME` paths outside the repository. Theme, sidebar and view choices live in the browser per origin.

If 9473 is occupied, run `STACKPILOT_PORT=9480 make dev`. Use the same value in both terminals if running the servers separately. Vite requires port 5173. For startup errors check terminal logs, XDG write permissions and port availability. Keep a backup before investigating database failures.

## Register a project

1. Open a workspace, click **Add Service**, select **Local Project** and browse to the project directory. Double-click a directory to enter it or select it and click **Select Directory**. An absolute path also works.
2. Check the detected metadata. Click **Next** and choose the name, category, project type and command. You can edit all suggestions. For a monorepo, select the relevant subdirectory or register multiple services with different commands in the same directory.
3. For Go, choose a discovered entry point such as `go run ./cmd/api` or enter your exact command. For `make run dev`, verify the preview shows `make` with arguments `["run","dev"]`. Advanced mode edits each argument separately. Quoted paths stay together. Use an existing executable script for shell pipelines or expansion.
4. For a frontend, choose a detected script such as `npm run dev`. Check the detected package manager and framework. No packages are installed by discovery.
5. Add named endpoints as needed. A Go backend can have HTTP on 8080 and gRPC on 50051. A frontend may use HTTP on 5173. Workers can omit endpoints. Check your actual port choices separately. StackPilot compares saved mappings only.
6. Select environment filenames explicitly or enter project-relative paths. Their order is saved. StackPilot reads them at each launch and never changes them. Review and click **Save Service**.

For a project launched by an IDE or a terminal, select **External Service**. The directory and command are optional. StackPilot never adopts or signals External services. **Disable** prevents starting or restarting a Local service. It leaves an existing process available to stop explicitly. External services support explicitly configured endpoint checks.

The browser starts at the workspace root if permitted and available, otherwise at home. By default the backend allows the current home directory. Add existing absolute project roots outside home with a colon-separated list and restart the backend.

```sh
STACKPILOT_PROJECT_ROOTS="/mnt/work:/srv/team projects" make dev
```

Workspace records do not expand this allowlist. See [directory and discovery limits](docs/architecture.md). Removing a service or workspace affects only StackPilot's SQLite records. Duplication copies configuration with new identifiers and keeps the same project paths.

## Run a service

Open the workspace, click **Start** beside an enabled Local service, check the exact command and directory, then choose **Trust and Start**. For example, use `make run dev` in a directory whose Makefile supports both goals. See the [working Makefile and launch examples](docs/process-management.md). StackPilot inherits the backend PATH. Start from your prepared terminal if you use a version manager.

A green Running badge tracks the command process. Verify the application separately. Open **Service Details** for PID, uptime, group, exit information and recent diagnostics. **Restart** waits for group cleanup before launching the latest approved configuration. **Stop** sends SIGTERM and escalates to SIGKILL if needed. Select rows to act on a subset. Start All and Start Selected use dependency ordering for configured stacks. Independent startup remains available from the startup options menu.

Browser refresh and closure leave services alive. Stop the backend normally to clean up its groups. Detached programs and backend crashes can leave processes behind. StackPilot never reattaches old PIDs. Keep commands in the foreground.

| Setting | Default | Valid values |
| --- | --- | --- |
| `STACKPILOT_STOP_TIMEOUT` | `5s` | Positive Go duration up to `1m` |
| `STACKPILOT_PARALLEL_STARTS` | `4` | Integer from 1 to 32 |

## Start a stack

Open a target service and configure **Health Checks** for the endpoints its consumers need. On the consumer, open **Dependencies**, add the targets and choose Required, Optional or Informational. Choose Running for a managed worker or Ready for a checked endpoint. Only Local targets can opt into auto-start.

Select **Start with Dependencies** or **Preview Startup Plan** from the service menu. Review commands before granting approval. Inspect live progress, cancel pending work or retry unsuccessful roots. Use **Stop with Unused Dependencies** to preserve manual and shared processes. A stopped managed process and a failed endpoint check have separate indicators.

Follow the [multi-service walkthrough](docs/orchestration.md) for shared PostgreSQL, RabbitMQ, Valkey and an IDE-launched service. See [relationship rules](docs/dependency-engine.md) and [health check configuration and credentials](docs/health-checks.md). Additional private IP targets require explicit STACKPILOT_PROBE_IPS configuration.

## Use existing Docker containers

Docker is optional. Choose **Add Service → Docker Container** to register containers that already exist on your local engine, such as PostgreSQL, RabbitMQ or Valkey. New registrations are **Monitor Only**. Select **Managed** to allow start, stop and restart. Automatic startup and automatic shutdown are separate choices, and shutdown is off by default. Native services can then depend on containers in the same startup plan, and container logs appear in the same viewer.

StackPilot never creates or deletes containers, starts Docker or changes permissions. Check **Settings → Docker Integration** for the connection. Set `STACKPILOT_DOCKER_SOCKET` to an absolute Unix socket path if discovery picks the wrong one. See [Docker integration](docs/docker-integration.md).

## Manage environments and profiles

Open **Environment** in a workspace to set shared variables, service overrides and secrets. StackPilot resolves one private environment per launch and shows where each value comes from. Secrets go to the system keyring, stay in memory for the session or refer to a host variable. They are never saved in SQLite. A service that runs with older values is marked **Restart required** and is never restarted on its own. See [environment management](docs/environment-management.md).

Open **Profiles** to describe ways of working, such as Full Stack or Backend Development. Choose the root services, and dependencies follow. Selecting a profile changes nothing. **Preview** shows what would start, stop, restart or stay before you apply it. See [development profiles](docs/development-profiles.md).

## Mix local and remote services

Open **Remote Environments** to describe deployed copies of your services, such as Development and Staging. Review and approve each destination. Then set services to **Remote** in a profile. Consumers receive the matching address through variables such as `INVENTORY_API_URL=${services.inventory-api.url}`, and only affected ones restart. StackPilot checks remote services but never controls them. Start with [hybrid development](docs/hybrid-development.md), then see [remote environments](docs/remote-environments.md) and [endpoint resolution](docs/service-endpoint-resolution.md).

## Share a configuration

Export a workspace as `stackpilot.yaml` to share it. Exports contain no secret values. Imports create a new workspace, run nothing and need the usual command review. See [workspace configuration](docs/workspace-configuration.md).

| Setting | Default | Valid values |
| --- | --- | --- |
| `STACKPILOT_SECRET_STORE` | `keyring` | `keyring` or `session` to never use the system keyring |

## Monitor services

The workspace dashboard streams live runtime state and a resizable log dock. Open a service menu and choose **View Logs**. Use the selector for several services or split the view to compare two searches. Click a request ID to correlate matching entries. Open **Logs** inside a workspace or **Global Logs** in the sidebar for a larger viewer. Inspect a row for structured JSON and sanitized text. Export the current filters as text, JSON or JSON Lines.

History survives reloads and service restarts in memory until eviction, metadata removal or backend shutdown. Default limits are 5,000 entries and 5 MiB per service, 100 MiB overall and 64 KiB per line. Masking is best effort. Check private data before sharing. See [log settings, filters and exports](docs/log-management.md), [reconnection and backpressure](docs/realtime-events.md) and the [WebSocket protocol](docs/websocket-protocol.md).

## Monitor resources, ports and Git

Open **Monitoring**, **Ports** or **Git** in the sidebar for all workspaces, or the tabs of one workspace.

- [Resources](docs/resource-monitoring.md) show CPU, memory, disk and container network use with up to one hour of history. Child processes count for their service.
- [Ports](docs/port-monitoring.md) show who uses a port and warn about conflicts in the startup preview. StackPilot can suggest a free port.
- [Git](docs/git-monitoring.md) shows branches, changes, commits, stashes and diffs. StackPilot only reads repositories and never fetches.

Intervals and warning limits are in **Settings**. Monitoring needs no elevated permissions and never stops a service.

## Code map

- `internal/process` owns Linux process groups. `internal/logstream` frames, sanitizes and retains output. `internal/events` orders publications and manages subscriber queues.
- `internal/environment`, `internal/secrets`, `internal/profile` and `internal/portable` resolve launch environments, keep secret values, store profiles and convert YAML.
- `internal/endpoint` formats service addresses and classifies network destinations. `internal/service` stores remote environments and resolves effective endpoints.
- `internal/docker` owns the optional Docker connection, container state, events and log readers.
- `internal/procfs`, `internal/monitoring`, `internal/ports` and `internal/git` read local resources, sockets and repositories.
- `cmd/stackpilot` handles signals and starts `internal/app`.
- `internal/config`, `internal/database` and `migrations` manage local storage.
- `internal/server`, `internal/httpapi`, `internal/workspace` and `internal/service` implement the [API](docs/architecture.md). The filesystem, discovery and command packages handle local configuration input.
- `web/src` contains the React shell, pages, components, styles and workspace and service features. `web/e2e` exercises the actual backend.
- [Decisions](docs/decisions.md) and [testing](docs/testing.md) provide implementation context.
