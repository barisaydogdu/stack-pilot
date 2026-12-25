# Service dependencies

In **Service Details → Dependencies → Dependents**, each row shows a prerequisite ← consumer pair. Choose **Edit** and **Save changes** to update that link, or **Remove** and **Confirm removal** to delete it. For indirect dependents, check the two names and endpoint before confirming. These actions save immediately and keep both services. **Save dependencies** applies to the separate outgoing list.

A link points **from the consumer to the prerequisite**. For example, Web → API means API starts first and Web stops first. The service details drawer shows both directions. The overview visits each reachable service once and lists its links. Repeated destinations can be shared. Only the enabled required subset defines ordering.

| Relationship | Starts a local target | Gates the source | May form cycles |
| --- | --- | --- | --- |
| Required | With auto-start | Yes | No |
| Optional | With explicit auto-start | No | Yes |
| Informational | Never | Never | Yes |
| Disabled | Never | Never | Yes |

Use **Running** to wait for a managed process or container. You can select an endpoint to record which address the consumer uses. For example, select Payment gRPC on a Running link to Payment API. The consumer can start before that port accepts connections. The selection does not change the consumer’s configuration. Docker’s own health requirement still applies when enabled.

Use **Ready** to wait for an enabled [check](health-checks.md) on the selected endpoint. Switching between Running and Ready keeps the endpoint. A profile that overrides Running with Ready uses the selected endpoint, falling back to a checked endpoint only when none was selected. The same service can provide HTTP and gRPC. Add the service twice with different endpoints to wait for both. Every edge has its own deadline, even when probes are shared. A process gate can open while another consumer still waits on a socket.

Auto-start grants permission to attempt a trusted local launch. A check-only relationship waits for its target without expanding that target's stack. Another explicit root or auto-start link can still request the same local service. Register IDE or independently managed processes as External. These only support Ready for startup relationships. A communication link has no effective startup condition.

## Persistence and validation

Migration 004 adds service_dependencies and health_checks. Composite foreign keys bind both ends to the workspace and the endpoint to its owner. A unique index treats an omitted endpoint as a single process slot. Health settings are typed in Go and stored as JSON with separate immutable owner and endpoint identifiers. No checks are inferred during upgrade.

SQLite immediate transactions serialize edits. The handler reads the workspace's ordered services, endpoints, links and checks within one transaction, validates the proposed replacement graph, and commits or rolls back all changes. Validation also runs on edits to disabled links and when enabling gates. An Add Service draft can send dependencies as part of the same transaction. Use the same validation boundary for any future import.

Removing a referenced service returns 409 with the consuming service names. Remove each link deliberately, including disabled links. Endpoint references are deferred to commit so that rewriting an ordered endpoint list with the same IDs is safe. Drop a referenced endpoint only after removing the links and check. Disable or change Ready links before deleting a required check. Workspace duplication remaps the entire graph using the unique service name key and endpoint position within the copy transaction. ID-based relationships survive later renames. Copies need fresh command approval.

## Algorithm

The immutable Go graph has forward and reverse adjacency lists and indexes for services and endpoint owners. DFS follows required edges and appends on return. This postorder puts prerequisites first. An active vertex stores its position in the current path. An edge to that vertex reports the complete suffix plus its first vertex again, including names and IDs. Change a communication-only edge to informational or disable one gate before retrying. The server never deletes a cycle automatically.

Construction, multi-source closure and ordering take O(V + E) time and space with indexed lookups. Reversing postorder provides the basis for shutdown. The scheduler still checks each predecessor and does not use levels as barriers. Planning partitions optional work after mandatory candidates. Traversal order is stable within a snapshot. Independent process launch and network completion order can vary.

## HTTP under /api/v1

Use the same bearer token, host and origin rules as [service registration](architecture.md). JSON bodies have a 32 KiB limit.

| Method | Path | Use |
| --- | --- | --- |
| GET, POST, PUT | /services/{id}/dependencies | List, add one, replace with an array. Preserve existing relationship IDs on update. An empty array removes all outgoing links. |
| PATCH, DELETE | /dependencies/{id} | Edit supplied fields or remove a link |
| GET | /services/{id}/dependents | Incoming relationships |
| GET | /workspaces/{id}/dependencies | Workspace edges |
| GET | /workspaces/{id}/graph | Ordered service IDs, dependencies, checks keyed by endpoint and revision |
| POST | /workspaces/{id}/dependencies/validate | Check cycles, references, enabled readiness and disabled required targets |

Example POST for a manually started database, substituting actual IDs from the workspace.

```json
{
  "target_service_id": "DATABASE_ID",
  "target_endpoint_id": "POSTGRES_ENDPOINT_ID",
  "relationship_type": "required",
  "startup_condition": "ready",
  "auto_start": false,
  "startup_timeout_ms": 30000,
  "enabled": true
}
```

Use an empty target_endpoint_id for Running. The timeout range is 100–600000 ms. A blocking cycle returns HTTP 422 with error.code circular_dependency, error.cycle, error.service_ids and guidance in error.message. See [orchestration](orchestration.md) for execution, historical claims and practical configurations.

## Containers

A container can be the target of any relationship. Running requires a running container and, when Docker Health Check is selected, a healthy one. Ready requires the endpoint check. `auto_start` on the edge takes effect only if the container is Managed with Automatic startup on. Otherwise the consumer waits for someone to start the container, up to the startup timeout. A missing container fails immediately.

## Remote services

A remote service can be the target of any relationship. Saved links do not change with the mode. While a service is remote, its own outgoing links are not followed, so local services behind it are not started for it. Required links wait for an availability check, also when their condition is Running. The endpoint is matched by key, and the primary endpoint is used if a link names none. See [remote boundaries](hybrid-development.md#remote-dependency-boundaries).
