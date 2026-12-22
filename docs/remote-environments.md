# Remote environments

A remote environment is a named set of deployed endpoints in one workspace, such as Development or Staging. Each service can have several endpoints in each environment. Names, hosts and ports are examples. Use your own.

## Create an environment

Open **Remote Environments** in a workspace and choose **New environment**. One environment can be the default, which the base workspace uses. A [profile](development-profiles.md) always names its own environment.

The table shows services as rows and environments as columns. Select a cell to add, edit, test or remove the endpoints of that service. Filters show available, unavailable, missing and unchecked services. Duplicating an environment copies its endpoints and their approvals, because the destinations are the same. A copied workspace starts without approvals. An environment that a profile uses cannot be deleted.

A workspace holds up to 20 environments and 1,000 remote endpoints.

## Register a remote-only service

Choose **Add Service → Remote Service**. It needs a name, a category and at least one endpoint. It has no project directory and no command. **Save and Test Connection** stores the service first and then contacts only the endpoints you approved.

## Endpoint settings

| Field | Meaning |
| --- | --- |
| Name and key | The key identifies the endpoint in references. Use the key of the matching local endpoint, so one reference works in every mode |
| Protocol, host, port | The host is a name or an IP literal, without a scheme, port, path or credentials. The default port follows the protocol |
| Base path | For HTTP, HTTPS, WS and WSS |
| TLS | Fixed by most protocols. Optional for TCP, PostgreSQL, Redis and Valkey |
| Primary | The endpoint that short references use |
| Network access | The widest network that the host may resolve to |
| Availability strategy | How to check it, or no check |

| Protocol | Default port | Checks |
| --- | ---: | --- |
| http, https | 80, 443 | HTTP, TCP |
| ws, wss | 80, 443 | WebSocket, HTTP, TCP |
| grpc, grpc_tls | none, 443 | gRPC health, TCP |
| postgresql | 5432 | PostgreSQL login and SELECT 1, TCP |
| redis, valkey | 6379 | PING, TCP |
| amqp, amqps | 5672, 5671 | AMQP connection and channel, TCP |
| tcp | none | TCP |

Kafka and UDP endpoints can be registered locally but not remotely. Use TCP for a Kafka port if a connection test is enough.

## Approval and network restrictions

StackPilot contacts a remote host only after you confirm **I reviewed this destination**. Changing the host, port, protocol, TLS or network access withdraws the approval. Imported endpoints and those of a copied workspace always start without it. Requests accept only a saved endpoint ID, never an address.

| Network access | Allows |
| --- | --- |
| Public | Public addresses only |
| Private networks | Also RFC 1918, unique local and carrier-grade addresses, for a company network or VPN |
| This computer | Also loopback, for local tests |

Metadata services, link-local, multicast, unspecified and reserved addresses are always blocked, including their IPv4-mapped and NAT64 forms. StackPilot's own API port is blocked too. The address is checked again at the moment of each connection, so a changed DNS answer cannot redirect a check. Redirects are never followed. System proxy settings are not used.

## TLS

Certificates and host names are always verified, with TLS 1.2 or newer. There is no option to skip verification. For a private development CA, paste its public certificate in PEM form into the environment. It is added to the system roots for checks of this environment only. Private keys are rejected. Your applications need their own trust configuration.

## Credentials

A health check can use a bearer token, a header, basic authentication or a database password. It refers to a [workspace secret](environment-management.md#secrets). The endpoint stores only that reference. Values never appear in responses, events, logs, exports or diagnostics.

These credentials belong to the check. An application receives credentials only through its own variables, for example `INVENTORY_TOKEN=${secret.INVENTORY_TOKEN}`. Prefer an endpoint that needs no credential for checks.

## Availability

| State | Meaning |
| --- | --- |
| Available | The latest check succeeded |
| Degraded | A check failed, but the failure threshold is not reached |
| Unavailable | The connection or the expected status failed |
| Authentication required | 401 or 403, or a rejected login |
| TLS error | The certificate or handshake was not accepted |
| DNS resolution failed | The host name is unknown on this network |
| Timed out | No answer within the timeout |
| Review required | The endpoint is not approved |
| Unchecked | No check is configured or none has run |

**Test Connection** shows the DNS and TLS result, HTTP status, duration, time and a suggested next step. It does not show response bodies, headers or resolved addresses. A successful TCP check proves only that a connection opened.

Checks repeat every 30 seconds by default and at most every 10 seconds. They run while a local service that uses the endpoint is running or an operation waits for it. Otherwise the last result stays visible with its time. Observations are kept in memory and are lost when StackPilot stops.

## API

| Method and path below /api/v1 | Purpose |
| --- | --- |
| GET, POST /workspaces/{id}/remote-environments | List with endpoints and availability, or create |
| GET, PATCH, DELETE /remote-environments/{id} | Read, edit or delete |
| POST /remote-environments/{id}/duplicate | Copy with its endpoints |
| GET, POST /services/{id}/remote-endpoints | List or add |
| PATCH, DELETE /remote-endpoints/{id} | Edit or remove |
| POST /remote-endpoints/{id}/test | One check of an approved endpoint. A failed connection still returns 200 with its state |

`remote.environment.updated` and `remote.endpoint.updated` announce configuration changes. `health.changed` carries availability. See [events](websocket-protocol.md).
