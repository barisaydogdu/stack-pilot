# Resource monitoring

StackPilot measures the computer, its own native services and registered Docker containers. Everything is read-only and local. Measurements live in memory and disappear when StackPilot stops. No additional program, privilege or kernel module is needed.

## What is measured

| Mode | Source | Result |
| --- | --- | --- |
| Local | `/proc` files of the process group that StackPilot started | Measured |
| Docker | One statistics request per container on the existing Docker connection | Measured |
| External | None. StackPilot did not start the process and does not guess which one it is | Unavailable, with a reason |
| Remote | None. The service runs on another computer | Not measured |

Zero always means a measured zero. A value that Linux or Docker does not offer is shown as **N/A**.

## Formulas

- **Service CPU** is the CPU time that all processes of a service used between two samples, divided by the elapsed monotonic time. 100% is one fully used logical CPU, so 250% means two and a half. **Share of host** divides that by the number of logical CPUs. The first sample has no earlier value and is pending.
- **Host CPU** comes from `/proc/stat` and is a percentage of all logical CPUs. Idle and I/O wait time are not used time. Guest time is not counted twice.
- **Memory** of a native service is the sum of resident sets. Pages that several processes share are counted once per process, so the sum can be higher than the real cost. The **proportional** estimate divides shared pages between their users. It is more expensive to read, so it is refreshed with every fifth sample.
- **Container memory** is usage minus inactive file cache, the same value as `docker stats`.
- **Used host memory** is total minus available memory. Reclaimable cache is not used memory.
- **Disk I/O** of a native service is what its processes caused on storage (`read_bytes`, `write_bytes`). Reads from the page cache and files on `tmpfs` do not count.
- **Rates** are counter differences divided by the elapsed time. A counter that moved backwards starts again without a negative or huge value.

## Child processes

Every native service starts as the leader of its own session. A process belongs to the service if it is in that session or descends from a member, also when it created its own session. Start times protect against reused process IDs. One process never belongs to two services. A single scan of `/proc` serves all services.

CPU time of a child that starts and exits between two samples is missing from the result. Such short work is visible in the host value.

## Network

Linux offers no traffic counter per process without extra privileges. Native services therefore show N/A. Containers have their own network counters, except with host networking. The host value adds physical interfaces. If none exists, active interfaces are used and the basis is reported as `active`. Loopback is never included.

## Workspace totals

Totals add the running services of a workspace. Two services that use one container count it once. Running services without a measurement are reported next to the total instead of being treated as zero.

## History

| Property | Value |
| --- | --- |
| Recent samples | Up to 300 per series, for the last five minutes |
| Older samples | 10-second buckets with minimum, average and maximum |
| Retention | 60 minutes by default, 5 to 60 |
| Memory limit | 16 MiB by default for all series. The least recently updated series is dropped first |
| Points per response | At most 180 per series |

A pause in the measurement stays a gap in the chart. A restart starts a new line and is marked. Averages are weighted by samples, and peaks survive the reduction to buckets.

## Warnings

Six rules exist: service CPU, service memory, workspace memory, available host memory, available disk space and sustained memory growth. A value must stay beyond its limit for the whole duration. The warning ends after the value stayed beyond the recovery limit for the same time. An equal warning is not repeated during the pause time. Missing measurements neither raise nor end a warning. A restart clears the record of a service.

**Sustained memory growth** compares the lowest values of the first and last quarter of the window. A saw-tooth pattern from garbage collection does not trigger it. It is an observation, not proof of a leak.

Warnings never stop, restart or change a service.

## Settings

Open **Settings**, then **Monitoring**. Intervals, retention, limits and rules are stored in SQLite. Measurements are not. Turning collection off clears current values and stops all sampling loops. Ports and Git can still be refreshed by hand.

| Interval | Default |
| --- | --- |
| Local processes and host | 2 s |
| Docker | 3 s, at most four requests at a time with a 5 s limit |
| Ports | 5 s |
| Git | 10 s while a page shows it, otherwise 60 s |

## API

All paths start with `/api/v1`.

| Method and path | Purpose |
| --- | --- |
| GET `/monitoring/host` | Host values |
| GET `/monitoring/overview` | Host, all workspaces, services and warnings |
| GET `/monitoring/history?range=` | Host and workspace history. Ranges are 1m, 5m, 15m, 30m and 1h |
| GET `/workspaces/{id}/metrics` | One workspace |
| GET `/workspaces/{id}/metrics/history?range=&service=` | Workspace history, with selected services |
| GET `/services/{id}/metrics`, `/services/{id}/metrics/history` | One service |
| GET `/services/{id}/processes` | Process tree without arguments |
| GET, PATCH `/monitoring/settings` | Settings and defaults |

Events are listed in the [event protocol](websocket-protocol.md#phase-9-events).

## Performance

Measured on 2026-12-22 with an Intel Core i7-9750H (12 logical CPUs), 31 GiB memory, Ubuntu 26.04, Linux 7.0 and about 450 processes on the computer. Each service was a real `sleep` process in its own Git repository. One WebSocket client was subscribed to everything. CPU is a 15-second average with default intervals.

| Services | StackPilot CPU, of one core | Git commands CPU, of one core | StackPilot memory | WebSocket |
| --- | --- | --- | --- | --- |
| 5 | 1.1% | 0.2% | 35 MiB | 3.3 KiB/s |
| 10 | 1.5% | 0.5% | 40 MiB | 5.2 KiB/s |
| 25 | 1.3% | 1.2% | 48 MiB | 11.1 KiB/s |
| 50 | 2.1% | 3.2% | 64 MiB | 20.8 KiB/s |

One run of the native loop took 8 to 20 ms, of the port loop 3 to 8 ms and of the Git loop 6 to 52 ms. The overview request took 7 to 9 ms. These are single runs on a computer in normal use, so small differences between rows are noise.

Benchmarks on the same computer: one scan of all processes takes 6.0 ms, adding a history sample 115 ns without allocation and one chart query over an hour 68 µs. A full series needs about 107 kB by calculation, so 50 services stay below 6 MiB. The history was not filled for an hour in a real run. Repositories in this test were tiny. Large ones take longer and are read less often.

## Contracts for the architecture graph

Phase 10 can reuse these identities without new collectors:

- `service_id` and `workspace_id` in every usage record, `resource_id` for a shared container.
- `measurement`, `cpu_percent`, `memory_bytes` and `high_usage` in GET `/workspaces/{id}/metrics` and in `monitoring.workspace.updated`.
- `endpoint_id`, `status` and `conflict_ids` in GET `/workspaces/{id}/ports`.
- `repository_id`, `state`, `branch` and `services` in GET `/workspaces/{id}/git`.

## Limitations

- Linux only. Processes of other users keep some files private.
- StackPilot sees its own PID and network namespaces.
- Container values need Docker. Phase 9 verified them with a fake engine only.
- A chart cannot show time before StackPilot started.
