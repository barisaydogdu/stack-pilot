# User guide

This guide covers everyday use, from registering a project to monitoring a running stack. Install StackPilot first with the [installation guide](installation.md).

Use Ctrl+K to focus search, Escape to close a dialog and the arrow keys to navigate workspace name links in list view.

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

Workspace records do not expand this allowlist. See [directory and discovery limits](architecture.md). Removing a service or workspace affects only StackPilot's SQLite records. Duplication copies configuration with new identifiers and keeps the same project paths.

## Run a service

Open the workspace, click **Start** beside an enabled Local service, check the exact command and directory, then choose **Trust and Start**. For example, use `make run dev` in a directory whose Makefile supports both goals. See the [working Makefile and launch examples](process-management.md). StackPilot inherits the backend PATH. Start from your prepared terminal if you use a version manager.

A green Running badge tracks the command process. Verify the application separately. Open **Service Details** for PID, uptime, group, exit information and recent diagnostics. **Restart** waits for group cleanup before launching the latest approved configuration. **Stop** sends SIGTERM and escalates to SIGKILL if needed. Select rows to act on a subset. Start All and Start Selected use dependency ordering for configured stacks. Independent startup remains available from the startup options menu.

Browser refresh and closure leave services alive. Stop the backend normally to clean up its groups. Detached programs and backend crashes can leave processes behind. StackPilot never reattaches old PIDs. Keep commands in the foreground.

## Start a stack

Open a target service and configure **Health Checks** for the endpoints its consumers need. On the consumer, open **Dependencies**, add the targets and choose Required, Optional or Informational. Choose Running for a managed worker or Ready for a checked endpoint. Only Local targets can opt into auto-start.

Select **Start with Dependencies** or **Preview Startup Plan** from the service menu. Review commands before granting approval. Inspect live progress, cancel pending work or retry unsuccessful roots. Use **Stop with Unused Dependencies** to preserve manual and shared processes. A stopped managed process and a failed endpoint check have separate indicators.

Follow the [multi-service walkthrough](orchestration.md) for shared PostgreSQL, RabbitMQ, Valkey and an IDE-launched service. See [relationship rules](dependency-engine.md) and [health check configuration and credentials](health-checks.md). Additional private IP targets require explicit STACKPILOT_PROBE_IPS configuration.

## Use existing Docker containers

Docker is optional. Choose **Add Service → Docker Container** to register containers that already exist on your local engine, such as PostgreSQL, RabbitMQ or Valkey. New registrations are **Monitor Only**. Select **Managed** to allow start, stop and restart. Automatic startup and automatic shutdown are separate choices, and shutdown is off by default. Native services can then depend on containers in the same startup plan, and container logs appear in the same viewer.

StackPilot never creates or deletes containers, starts Docker or changes permissions. Check **Settings → Docker Integration** for the connection. Set `STACKPILOT_DOCKER_SOCKET` to an absolute Unix socket path if discovery picks the wrong one. See [Docker integration](docker-integration.md).

## Manage environments and profiles

Open **Environment** in a workspace to set shared variables, service overrides and secrets. StackPilot resolves one private environment per launch and shows where each value comes from. Secrets go to the system keyring, stay in memory for the session or refer to a host variable. They are never saved in SQLite. A service that runs with older values is marked **Restart required** and is never restarted on its own. See [environment management](environment-management.md).

Open **Profiles** to describe ways of working, such as Full Stack or Backend Development. Choose the root services, and dependencies follow. Selecting a profile changes nothing. **Preview** shows what would start, stop, restart or stay before you apply it. See [development profiles](development-profiles.md).

## Mix local and remote services

Open **Remote Environments** to describe deployed copies of your services, such as Development and Staging. Review and approve each destination. Then set services to **Remote** in a profile. Consumers receive the matching address through variables such as `INVENTORY_API_URL=${services.inventory-api.url}`, and only affected ones restart. StackPilot checks remote services but never controls them. Start with [hybrid development](hybrid-development.md), then see [remote environments](remote-environments.md) and [endpoint resolution](service-endpoint-resolution.md).

## Share a configuration

Export a workspace as `stackpilot.yaml` to share it. Exports contain no secret values. Imports create a new workspace, run nothing and need the usual command review. See [workspace configuration](workspace-configuration.md).

## See the architecture

Open **Architecture** inside a workspace for a graph of its services. It shows saved dependencies and connections that variables imply. Select a service to see what it uses and what is affected if it stops. Export the graph as SVG or Mermaid. See [architecture graph](architecture-graph.md).

## Monitor services

The workspace dashboard streams live runtime state and a resizable log dock. Open a service menu and choose **View Logs**. Use the selector for several services or split the view to compare two searches. Click a request ID to correlate matching entries. Open **Logs** inside a workspace or **Global Logs** in the sidebar for a larger viewer. Inspect a row for structured JSON and sanitized text. Export the current filters as text, JSON or JSON Lines.

History survives reloads and service restarts in memory until eviction, metadata removal or backend shutdown. Default limits are 5,000 entries and 5 MiB per service, 100 MiB overall and 64 KiB per line. Masking is best effort. Check private data before sharing. See [log settings, filters and exports](log-management.md), [reconnection and backpressure](realtime-events.md) and the [WebSocket protocol](websocket-protocol.md).

## Monitor resources, ports and Git

Open **Monitoring**, **Ports** or **Git** in the sidebar for all workspaces, or the tabs of one workspace.

- [Resources](resource-monitoring.md) show CPU, memory, disk and container network use with up to one hour of history. Child processes count for their service.
- [Ports](port-monitoring.md) show who uses a port and warn about conflicts in the startup preview. StackPilot can suggest a free port.
- [Git](git-monitoring.md) shows branches, changes, commits, stashes and diffs. StackPilot only reads repositories and never fetches.

Intervals and warning limits are in **Settings**. Monitoring needs no elevated permissions and never stops a service.

## Storage and configuration

The backend creates its directories, opens SQLite and runs migrations automatically. Defaults are `~/.config/stackpilot/`, `~/.cache/stackpilot/` and `~/.local/share/stackpilot/stackpilot.db`. Override the parent directories with absolute `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and `XDG_DATA_HOME` paths outside the repository. Theme, sidebar and view choices live in the browser per origin.

Set these environment variables before starting StackPilot.

| Setting | Default | Valid values |
| --- | --- | --- |
| `STACKPILOT_PORT` | `9473` | API port from 1 to 65535. Use the same value for `make backend` and `make frontend` |
| `STACKPILOT_PROJECT_ROOTS` | Home directory only | Colon-separated list of additional existing absolute paths |
| `STACKPILOT_STOP_TIMEOUT` | `5s` | Positive Go duration up to `1m` |
| `STACKPILOT_PARALLEL_STARTS` | `4` | Integer from 1 to 32 |
| `STACKPILOT_SECRET_STORE` | `keyring` | `keyring` or `session` to never use the system keyring |
| `STACKPILOT_DOCKER_SOCKET` | Discovered | Absolute Unix socket path. See [Docker integration](docker-integration.md) |
| `STACKPILOT_PROBE_IPS` | None | Comma-separated private IPs that [health checks](health-checks.md) may contact |
| `STACKPILOT_LOG_ENTRIES`, `STACKPILOT_LOG_SERVICE_MIB`, `STACKPILOT_LOG_GLOBAL_MIB` | `5000`, `5`, `100` | See [log limits](log-management.md) |

The web interface always uses port 5173. For startup errors check the terminal output, XDG write permissions and port availability. Keep a backup before investigating database failures.
