# Health checks

Open a service, select **Health Checks**, choose a saved endpoint and add a check. Change the host, protocol, port or endpoint path through **Edit Service**. Save the check, then use **Test Connection** for a real timed sample. The result includes UTC check time, milliseconds and a bounded diagnostic. Test uses the saved configuration. A stopped local endpoint can be tested explicitly without acquiring process ownership.

## What each check proves

| Type | Success | Limits |
| --- | --- | --- |
| tcp | A context-aware TCP connection succeeded | No application handshake or authentication |
| http | GET or HEAD returns a configured status | Default 200. Comma-separated codes and inclusive ranges such as 200-204 are accepted. Redirects are returned as statuses. Bodies are closed without inspection. |
| grpc | grpc.health.v1.Health/Check returned SERVING | Optional grpc_service. A missing service or Unimplemented fails. Choose TCP explicitly if only connectivity matters. |
| websocket | A ws or wss handshake completed | Sends a normal close, no business messages. Independent of the dashboard socket. |
| postgresql | pgx opened a short-lived connection and SELECT 1 returned 1 | Database, username and password_env required. No user SQL. |
| redis | Redis or Valkey responded PONG to RESP PING | Optional AUTH with password_env, optional username and numeric database selection on this connection. No key changes. |
| amqp | RabbitMQ accepted an AMQP connection and channel | Username, password_env and virtual_host (default /). No queues, message delivery or management API. |

An empty check path inherits the endpoint path. Use / to override it. StackPilot never assumes a health route. Secure endpoint protocols enable TLS for protocol checks. Other supported protocols can opt into verified TLS. TCP only opens a socket. For PostgreSQL the TLS switch requires TLS when enabled and uses plaintext transport otherwise. Prefer TLS outside loopback. The timeout covers the whole attempt including authentication, query or handshake. A missing password reference never triggers an automatic fallback to TCP.

## Network and credentials

Only saved endpoints can be probed through authenticated routes. Use a literal IPv4 or IPv6 loopback address, or localhost (pinned to 127.0.0.1). Additional private addresses require an exact comma-separated allowlist, for example `STACKPILOT_PROBE_IPS=192.168.20.15,10.20.0.4`. No DNS names, ranges, URL input, proxies or cross-target redirects. TLS verifies the configured host with system trust. Treat every allowed address as a trusted development machine.

Set a backend environment variable with the prefix STACKPILOT_HEALTH_ and uppercase letters, digits or underscores. Enter its **name** in the form. For Bash, read a password without putting it in command history.

```sh
read -rs STACKPILOT_HEALTH_DATABASE
export STACKPILOT_HEALTH_DATABASE
make dev
```

Reserved variables are removed from the environment passed to managed commands. StackPilot saves only the reference and omits raw protocol replies, credentials and response bodies from diagnostics. The local bearer token grants authority to configure targets and execute approved commands as this Linux user. Protect the local session and use limited development credentials. Avoid putting secrets into command arguments, paths or usernames.

## Timing and state

| JSON field | Default | Range |
| --- | ---: | --- |
| initial_delay_ms | 0 | 0 to less than startup_timeout_ms |
| timeout_ms | 2000 | 50–30000 |
| startup_interval_ms | 1000 | 100–60000, AMQP minimum 1000 |
| startup_timeout_ms | 30000 | 100–600000 |
| interval_ms | 10000 | 1000–3600000, AMQP minimum 5000 |
| failure_threshold | 3 | 1–100 |
| success_threshold | 1 | 1–100 |
| enabled | true | true or false |

An enabled local check follows the running execution. External checks start on demand from an operation and remain monitored in memory until disabled, removed or backend exit. No probe is issued by plan preview. One scheduler owns deadlines and permits at most eight concurrent checks. Concurrent waiters share a slot keyed by endpoint and bound to configuration, address and execution identity. A changed target retires the slot, cancels its probe and discards late samples. Each slot schedules its next check from completion. Startup waiters accelerate monitoring and require a fresh success. Readiness waits use the shorter of the check and edge deadlines.

Samples update check time and duration. Consecutive outcomes drive checking, healthy or unhealthy states. Unknown and disabled remain distinct. Repeated identical results produce no WebSocket traffic. The dashboard derives dependency counts from health and runtime. A later failure can degrade consumers and recovery clears the warning. Monitoring never restarts or stops processes.

## HTTP under /api/v1

GET or POST /services/{id}/health-checks, PATCH or DELETE /health-checks/{id}, POST /health-checks/{id}/test, GET /workspaces/{id}/health. One check per endpoint. A test returns a sample even for failed connectivity. The workspace result is keyed by endpoint ID. Example POST body follows.

```json
{"endpoint_id":"ENDPOINT_ID","type":"http","method":"GET","path":"/ready","expected_status":"200,204","enabled":true}
```

## Containers

Endpoint checks work unchanged for containers. An endpoint with a `container_port` is probed at its current published address. If the port is not published, the check cannot succeed and a plan reports it immediately. Docker's own health check is a separate signal that StackPilot reads and never runs. Select it per service as the Running condition. Service Details shows both.
