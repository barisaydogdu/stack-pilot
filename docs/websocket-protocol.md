# Local event protocol v1

Use the same origin as StackPilot and upgrade `GET /api/v1/events`. The loopback server and Vite proxy validate Host. The server requires one allowed browser Origin (its own HTTP origin or localhost or 127.0.0.1 on port 5173). The WebSocket handler rejects query strings. Native clients can supply the normal Authorization bearer header. Browser clients offer the public subprotocol and a second value carrying the local token.

```ts
const socket = new WebSocket("/api/v1/events", [
  "stackpilot.v1",
  "bearer." + sessionStorage.getItem("stackpilot-token"),
])
```

Only the public protocol is echoed. Keep request headers, browser traces and the token private. Authentication happens before upgrade. Managed WebSocket endpoints, gRPC endpoints and message brokers have no role here.

## Scope

Expect a single `connection.ready` envelope. New connections receive no publications until subscribed. Send one UTF-8 text object per message, up to 16 KiB. For example, use actual persisted IDs in place of placeholders.

```json
{"type":"subscribe","request_id":"1","workspace_id":"WORKSPACE","service_ids":["FIRST","SECOND"],"events":["service.log","service.status.changed"]}
```

- Supply one workspace or explicit `"global":true`. Omit service_ids for all services in scope. Supply one to 128 distinct IDs for a subset. The backend checks the workspace and each service against SQLite.
- Each valid subscribe atomically replaces the visible scope from the client's perspective at the `subscribed` acknowledgement. Discard data during switching and ignore acknowledgements for superseded request IDs. Fetch retained history after acknowledgement. Send `{"type":"unsubscribe","request_id":"2"}` to go idle. The response is `unsubscribed`.
- Use a string request_id up to 128 bytes. The acknowledgement includes it in data. Invalid JSON, unknown fields, unsupported actions, missing records and invalid event names produce an `error` envelope with data.code, data.message and request_id when available. Invalid requests leave the existing scope intact. Oversized or binary input and sustained command flooding may close the connection.
- Omit events for all publication types. Phase 4 names are `service.log`, `service.configuration.changed`, `service.status.changed`, `operation.started`, `operation.progress`, `operation.completed`, `operation.failed` and `logs.dropped`. Log subscriptions include loss notifications. Lifecycle actions always use authenticated HTTP.

## Delivery

Frames contain a single control object or an ordered array of up to 64 publications. The common envelope has the following fields.

| Field | Meaning |
| --- | --- |
| version, instance_id | Integer 1 and random backend lifetime identity |
| sequence | Monotonically increasing publication position across all workspaces and event kinds in this instance |
| timestamp | UTC RFC 3339 ingestion time |
| type, data | Event name and payload |
| workspace_id, service_id, execution_id | Stable IDs when applicable. A launch attempt has its own execution identity. |

Control frames report the current sequence watermark and can repeat it. Only deduplicate publications. Sparse sequence numbers are expected for filtered clients. Order by backend sequence, never by application clocks.

- Status data carries the process snapshot and previous_state. Status revision is monotonic within a backend lifetime. Use the runtime API for full diagnostics and restart requirements.
- Operations carry operation_id, action at admission, state during progress and result on completion. Individual process transitions include launch failures and independent exits.
- Log data carries stream, level, message and service_name. Optional fields include original, structured, source_timestamp, request_id, trace_id, correlation_id, dropped and truncated. For structured entries decode original or, when absent, message as JSON to inspect all sanitized fields.
- `logs.dropped` reports count and reason. Read history on slow_consumer. Ingestion loss is irreversible. `resync.required` asks the client to refresh authoritative state and history.
- Protocol pings run every 15 seconds. Read continuously so the library can process pongs. The server gives a pong and each data write five seconds. Successful pings also produce a heartbeat control envelope for browser applications.

See [recovery](realtime-events.md) and [log retrieval](log-management.md).

## Phase 5 events

The same subscription accepts these additional names. Scope by workspace for complete operation visibility.

| Event | Data |
| --- | --- |
| dependency.changed, health.configuration.changed | Committed mutation method and service identity in the envelope. Refresh the workspace graph. |
| health.changed | endpoint_id and result with state, checked_at, duration_ms and an optional sanitized error |
| orchestration.started | operation_id |
| orchestration.step.changed | operation_id, state and message, with service_id in the envelope |
| orchestration.progress, orchestration.completed, orchestration.failed, orchestration.cancelled | operation_id, state, done and successful |

The native operation events are still emitted for each lifecycle call. Orchestration IDs refer to the enclosing plan. Unknown event types on an unfiltered subscription can be ignored. Recover snapshots with GET /api/v1/workspaces/{id}/operations and /health after acknowledgement or a gap.

## Phase 6 events

`service.status.changed` also reports containers, with `execution_mode` set to `docker` and an approved `container` object. These names are additional.

| Event | Data |
| --- | --- |
| docker.availability.changed | state and message, sent to workspaces with registered containers |
| docker.container.updated | container_id and ports |
| docker.container.renamed | container_id, from and to |
| docker.container.missing | container_id and name |
| docker.health.changed | container_id, health and previous |

## Phase 7 events

Events carry identities and key names. They never carry a variable value.

| Event | Data |
| --- | --- |
| environment.updated | Changed scope and keys. Refresh the environment, services and runtime |
| service.restart.required | service_id in the envelope, changed_keys and whether the command or mode changed |
| profile.created, profile.updated, profile.deleted, profile.selected | profile_id |
| profile.applied, profile.application.failed | profile_id and operation_id |

Transitions also emit the orchestration events above.

## Phase 8 events

| Event | Data |
| --- | --- |
| remote.environment.updated | An environment was created, edited or removed. Refresh environments and connections |
| remote.endpoint.updated | service_id in the envelope. Refresh environments, connections and restart state |
| health.changed | Also sent when the availability of a remote endpoint changes |

Events carry no credential and no response content.

## Phase 9 events

Host-wide events have no workspace_id. A workspace subscription receives them only when it names their type.

| Event | Data |
| --- | --- |
| monitoring.host.updated | Host values. Host-wide |
| monitoring.workspace.updated | Totals, service usage and active warnings of one workspace |
| monitoring.threshold.triggered | One warning with rule, level, value and threshold |
| monitoring.threshold.resolved | id, rule, subject and reason |
| ports.changed | Port summary. Host-wide. Refresh ports over HTTP |
| port.conflict.detected, port.conflict.resolved | The conflict, or its id, port and service name |
| git.status.changed, git.branch.changed, git.conflicts.changed | repository_id only. Refresh Git over HTTP |

Samples replace an older undelivered sample of the same kind and are skipped when a queue is nearly full. They never cause resync.required. Samples are not built while nobody subscribes. Paths, commit messages and source code are never published.
