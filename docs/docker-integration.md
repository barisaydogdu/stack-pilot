# Docker integration

StackPilot registers containers that already exist on a local Docker Engine and combines them with native services. Docker is optional. Without it, workspaces, Local projects, External services, logs and orchestration work as before.

## Requirements and connection

You need a local Docker Engine (or rootless Docker) whose Unix socket your user can already open. StackPilot never installs or starts Docker, runs sudo, edits daemon configuration or changes socket permissions and groups.

One shared client serves the whole backend. It uses the official [Moby Go client](https://pkg.go.dev/github.com/moby/moby/client) and negotiates the API version. Sockets are tried in this order.

1. `STACKPILOT_DOCKER_SOCKET`, an absolute path or `unix://` address. Setting it disables all other candidates.
2. `DOCKER_HOST`, only when it is a `unix://` address. Remote `tcp://` and `ssh://` hosts are ignored.
3. `/var/run/docker.sock`
4. `$XDG_RUNTIME_DIR/docker.sock` for rootless Docker
5. `~/.docker/run/docker.sock` and `~/.docker/desktop/docker.sock`

```sh
STACKPILOT_DOCKER_SOCKET="$XDG_RUNTIME_DIR/docker.sock" make dev
```

**Settings → Docker Integration** shows the state and offers **Retry Connection**.

| State | Meaning |
| --- | --- |
| available | Connected, with engine and API versions |
| unavailable | No candidate socket exists |
| daemon_unreachable | A socket exists but the engine does not answer |
| permission_denied | Your user cannot open the socket. Fix access outside StackPilot |
| configuration_error | The configured path is not an absolute path to a usable Unix socket |
| unknown | Not checked yet |

Access to a Docker socket is equivalent to administrative access to that engine. Grant it deliberately.

## Discover and register

Open a workspace, choose **Add Service → Docker Container**, then select one or more containers. Search by name, image, short ID or Compose project and filter by state or registration. Discovery is read-only and lists up to 500 containers. Name, category and endpoints are suggestions from the image and its published ports. Edit them before saving. Registration starts, stops or changes nothing.

Example for an existing PostgreSQL, RabbitMQ and Valkey container:

1. Select the three containers and click **Next**.
2. Keep **Monitor Only** for infrastructure you control yourself. For PostgreSQL choose **Managed**, then **Automatic startup** if dependents may start it.
3. Leave **Automatic shutdown** off unless StackPilot should also stop the runs that it started.
4. Pick a readiness strategy. Docker Health Check needs a `HEALTHCHECK` in the image or container. Otherwise choose a TCP connection or Container Running.
5. Review and register. On each consumer open **Dependencies** and add the containers.
6. For an authenticated check, open **Health Checks** on the service and select PostgreSQL, RabbitMQ or Redis / Valkey. See [credentials](health-checks.md).

The same container can be registered once per workspace and in several workspaces.

## Identity

A registration is bound to the engine ID and the full 64-character container ID. Every lifecycle call inspects that ID on that engine first. Names are display metadata. A rename is followed automatically. A new container with the old name is a different container and is never controlled.

One run of a container has an execution identity made of its ID and exact start time. It stays the same when StackPilot restarts and changes whenever anyone restarts the container.

## Permissions

| Setting | Effect |
| --- | --- |
| Monitor Only (default) | Observe this container without controlling its lifecycle. |
| Managed | Allow StackPilot to start, stop and restart this container. |
| Automatic startup | A dependent's startup plan may start the container. |
| Automatic shutdown (default off) | Stop this container when it is no longer required, only if StackPilot started it and ownership remains verified. |
| Stop timeout | 1–120 seconds, or 0 for the container's own value |

Startup and shutdown permissions are independent. The backend enforces all of them. Returning to Monitor Only clears both. A duplicated workspace keeps its registrations as Monitor Only.

Start, stop and restart act on the existing container in place and are idempotent. Paused containers are left alone. Stop and restart always show their impact first. Stopping never deletes a container, image, volume or network.

## Shared ownership and shutdown

All workspaces and services that register one container share one reservation, so concurrent requests cannot start or stop it twice. An automatic stop happens only when every condition holds.

- The container is Managed with Automatic shutdown on.
- StackPilot started this exact run through a dependency plan or Start All. Manual starts are excluded.
- No running service needs it in any workspace, and no active operation uses it.
- Every other workspace that registers it also allows automatic shutdown.
- Its current state and execution are verified again immediately before the stop.

Any doubt preserves the container. The shutdown preview lists preserved containers with the reason. **Stop All** treats containers as dependencies under this policy. Stopping one container explicitly remains possible after reviewing the affected services. Closing the browser or stopping the backend never stops a container. Ownership is held in memory, so runs started before a backend restart are treated as started elsewhere.

## Ports and readiness

StackPilot reads the live host bindings. An endpoint can follow a container port such as `5432/tcp`, so its address stays correct when Docker assigns a new host port. A wildcard binding is dialed on loopback. Container ports without a published host port cannot be probed.

Docker health and StackPilot health checks are separate results. A Running dependency waits for the container to run and, with **Docker Health Check** selected, to be healthy. A Ready dependency uses the endpoint check instead. A failing check never stops a container.

## Logs

Logs of running containers with **Collect logs** on enter the same [bounded store and viewer](log-management.md) as native output. StackPilot requests up to 500 recent lines, then follows. After a reconnect it resumes behind the last line it read. Docker timestamps are kept as `source_timestamp`. Containers with a TTY have one `combined` stream. A logging driver that cannot be read shows a message in Service Details. Redaction is best effort.

## Events and recovery

One Docker event stream serves every registered container. Events trigger a fresh inspection, so state always comes from the engine. A full reconciliation runs on connection and every two minutes. After a lost connection StackPilot retries with increasing delays of up to 30 seconds. Meanwhile containers show **Docker unavailable**, never Stopped.

A removed container shows **Missing**. Use **Reconnect** in Service Details to choose an existing container. Matching names and images are marked as potential replacements. After you confirm, dependencies, endpoints and checks remain and management returns to Monitor Only.

## HTTP under /api/v1

| Method and path | Purpose |
| --- | --- |
| GET /docker/status | Connection state, versions and counts |
| POST /docker/reconnect | Retry the connection now |
| GET /docker/containers | Discovered containers with their registrations |
| GET /docker/containers/{container} | One container by full ID |
| POST /workspaces/{id}/docker-services | Register a container |
| PATCH /services/{id}/docker | Change management, automation, timeout, logs or native health |
| POST /services/{id}/docker/rebind | Use another container. Requires `confirm: true` |

Runtime, lifecycle, plan, health and log routes are the existing service routes. [WebSocket events](websocket-protocol.md) carry changes.

```json
{"container_id":"FULL_64_CHARACTER_ID","name":"PostgreSQL","management_mode":"managed","auto_start":true,"auto_stop":false,"collect_logs":true,"native_health":true}
```

## Security

Responses contain an approved subset: ID, name, image, state, health, ports, restart count and the Compose project and service labels. Environment values, other labels, mounts, host configuration and raw inspection data are never returned, logged or stored. SQLite stores identity, display name, image reference and your choices. Raw daemon errors are replaced with fixed messages. There is no Docker API proxy, exec, create, delete, pull or prune.

## Limitations

- Local Unix sockets only. No remote engines, Docker contexts, Podman support claims or Compose lifecycle.
- Containers must exist already. StackPilot does not create them or manage images, volumes and networks.
- A container restarted by its restart policy counts as a new run and is no longer eligible for automatic shutdown.
- Log lines written while Docker is unreachable are limited to what Docker still returns on reconnect.
- Restart All skips containers. Select a managed container explicitly to restart it.
- See [progress](../PROGRESS.md) for what was tested against a fake engine only.

## Phase 9 statistics

[Monitoring](resource-monitoring.md) requests one statistics record per running registered container and interval on the shared connection. At most four requests run at a time. No stream stays open and nothing about the container changes. A container that several services use is requested once. While Docker is unreachable, values are unavailable and other services stay measured.
