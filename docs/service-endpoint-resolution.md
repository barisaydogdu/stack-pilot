# Service endpoint resolution

A service reference in a variable resolves to the current address of another service. The same text gives a local, container, external or remote address, depending on the [effective mode](hybrid-development.md#execution-modes).

## Copy service addresses

Open **Overview → Service URLs** to see the whole workspace. Copy one line or choose **Copy all** for newline-separated assignments. This only copies text. It leaves environment settings and project files unchanged.

The current service name determines the variable name. For example, `payment-api` with HTTP and gRPC endpoints can produce both lines below.

```dotenv
PAYMENT_API_URL=http://127.0.0.1:3322
PAYMENT_API_ADDR=127.0.0.1:50051
```

The primary endpoint of each kind gets the short name, or the first if none is primary. Additional endpoints include their endpoint key. Numeric suffixes distinguish duplicate variable names. For a non-remote service without a URL endpoint or resolution errors, the Browser URL can supply the scheme, host and port. Unresolved addresses are omitted from the clipboard.

## Syntax

```text
${services.SERVICE_KEY.FIELD}
${services.SERVICE_KEY.endpoints.ENDPOINT_KEY.FIELD}
```

| Field | `https`, `inventory.staging.example.com`, 443, `/api` | `grpc`, `127.0.0.1`, 50051 |
| --- | --- | --- |
| url | `https://inventory.staging.example.com/api` | Error. gRPC has no URL form |
| address | `inventory.staging.example.com:443` | `127.0.0.1:50051` |
| host | `inventory.staging.example.com` | `127.0.0.1` |
| port | `443` | `50051` |
| protocol | `https` | `grpc` |
| path | `/api` | Empty |

- The short form uses the primary endpoint, or the only one. If a service has several endpoints and none is primary, name one.
- URLs exist for HTTP, HTTPS, WS, WSS, PostgreSQL, Redis, Valkey, AMQP and AMQPS. HTTP and WebSocket URLs leave out a default port. IPv6 addresses are bracketed.
- A URL never contains a user or password. Combine values yourself, such as `postgresql://app:${secret.DB_PASSWORD}@${services.database.address}/shop`. The result is treated as secret.
- A listen address such as `0.0.0.0` becomes `127.0.0.1`.

Keys are lowercase and derived from the name when a service or endpoint is created. Renaming keeps the key, so references stay valid. The mapping dialog and the YAML export show the keys. References work wherever [variables](environment-management.md) do: workspace, service, profile and runtime values and environment files, with the same precedence. `$${services.order-api.url}` stays literal.

## Mappings

**Connections → Add mapping** builds a reference with the names your project type expects and shows the resolved value. The result is a normal service variable. You can edit it on the Environment page as well. There is no second mapping store.

The tab also lists the effective endpoints, where each comes from, the consumers of the service and which of them need a restart.

## Resolution

1. Take the saved service and apply the applied profile: mode, remote environment and endpoint overrides.
2. Choose endpoints by mode. Local and External use saved endpoints. Docker uses the current published port. Remote uses the enabled, approved endpoints of the selected environment.
3. Select the endpoint by key, or the primary one.
4. Format the requested field.

Resolution fails instead of guessing. An unknown service or endpoint, a stopped container without a published port, a missing remote endpoint or one without approval blocks the launch of the consumer and names the variable. In an environment file such a reference is a warning and the variable is left out.

Resolution performs no network request. Availability is checked separately.

## When an address changes

StackPilot compares the resolved environment with the one the running process received. Only consumers whose values differ are marked **Restart required**, with the names of the variables. A single edit restarts nothing. Applying a profile restarts the consumers that its preview lists.

A dependency and a reference are independent. A dependency controls order and readiness. A reference supplies an address. Most connections need both.

## API

`GET /api/v1/workspaces/{id}/connections` and `GET /api/v1/services/{id}/connections` return effective endpoints, mappings, consumers, problems and restart state. Add `?profile=ID` to see a profile that is not applied, or `?profile=base` for the base workspace. Values that contain secrets are masked.
