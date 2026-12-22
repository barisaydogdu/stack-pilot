# Hybrid local and remote development

Run the service you are changing on this computer and use deployed copies of the rest. StackPilot resolves the addresses, checks the remote services before a consumer starts and restarts only the consumers whose values changed. It never controls a remote service.

## Execution modes

| Mode | Who runs it | StackPilot can | Address comes from |
| --- | --- | --- | --- |
| Local | StackPilot, as a native process | Start, stop, restart, read logs | The service's saved endpoints |
| Docker | An existing local container | The same, if the container is Managed | The current published ports |
| External | You, for example from an IDE | Check it | The service's saved endpoints |
| Remote | Somebody else, on another machine | Check it | The selected [remote environment](remote-environments.md) |

Each service has a saved mode. A [development profile](development-profiles.md) can override it. Exactly one mode is effective at a time, and all addresses, checks and plans follow it.

A remote service has no Start, Stop, Restart or Logs action. The API refuses these requests with 409. Its row shows availability instead of a process state.

## Example

Shop has Storefront, Order API, Inventory API and Stock Cache. Storefront needs Order API, Order API needs Inventory API, and Inventory API needs Stock Cache. You work on Order API.

```yaml
version: 1
workspace:
  name: Shop
services:
  storefront:
    name: Storefront
    category: frontend
    project_type: react
    mode: local
    directory: ./storefront
    executable: npm
    arguments: [run, dev]
    environment:
      VITE_ORDER_API_URL: ${services.order-api.url}
    dependencies:
      - service: order-api
        endpoint: HTTP
        condition: ready
  order-api:
    name: Order API
    category: backend
    project_type: go
    mode: local
    directory: ./order-api
    executable: go
    arguments: [run, ./cmd/api]
    environment:
      INVENTORY_API_URL: ${services.inventory-api.url}
      INVENTORY_GRPC_ADDR: ${services.inventory-api.endpoints.grpc.address}
    endpoints:
      - name: HTTP
        protocol: http
        host: 127.0.0.1
        port: 8080
        health:
          type: http
          path: /health
    dependencies:
      - service: inventory-api
        endpoint: HTTP
        condition: ready
  inventory-api:
    name: Inventory API
    category: backend
    project_type: go
    mode: local
    directory: ./inventory-api
    executable: go
    arguments: [run, ./cmd/api]
    endpoints:
      - name: HTTP
        protocol: http
        host: 127.0.0.1
        port: 8081
        health:
          type: http
          path: /health
      - name: gRPC
        protocol: grpc
        host: 127.0.0.1
        port: 50051
    dependencies:
      - service: stock-cache
        endpoint: Cache
        condition: ready
  stock-cache:
    name: Stock Cache
    category: cache
    mode: external
    endpoints:
      - name: Cache
        protocol: redis
        host: 127.0.0.1
        port: 6379
        health:
          type: tcp
remote_environments:
  staging:
    name: Staging
    default: true
    services:
      inventory-api:
        endpoints:
          - name: HTTP
            protocol: https
            host: inventory.staging.example.com
            path: /api
            primary: true
            health:
              type: http
              path: /health
          - name: gRPC
            protocol: grpc_tls
            host: inventory-rpc.staging.example.com
            port: 443
profiles:
  full-local:
    name: Full Local
    roots: [storefront]
  order-development:
    name: Order Development
    remote_environment: staging
    roots: [storefront]
    services:
      inventory-api:
        mode: remote
```

| Variable of Order API | Full Local | Order Development |
| --- | --- | --- |
| INVENTORY_API_URL | `http://127.0.0.1:8081` | `https://inventory.staging.example.com/api` |
| INVENTORY_GRPC_ADDR | `127.0.0.1:50051` | `inventory-rpc.staging.example.com:443` |

Your application must read these variables. StackPilot does not edit source code or environment files, and it does not route traffic. A gRPC client also has to enable TLS itself, because an address does not say so.

## Work with it

1. Create the environments on **Remote Environments** and add an endpoint for each deployed service. Review and approve every destination.
2. Open a consumer, select **Connections** and choose **Add mapping**. This stores an ordinary variable with a [service reference](service-endpoint-resolution.md).
3. Create a profile, select its **Remote environment** and set the mode of each service. **Set mode of listed services** changes all filtered rows. The editor marks services without a usable endpoint.
4. Select the profile and choose **Preview**. Check what starts, restarts and stops, which remote services are used and which variables change. Then apply it.

To switch one service, use the mode selector in its table row. Nothing changes until you review the impact and save. **Save only** stores the choice. **Save and preview** opens the transition.

## Remote dependency boundaries

A remote service brings its own dependencies. StackPilot does not follow links behind it, so Stock Cache is not needed in Order Development. It appears under **Excluded local dependencies** unless something else needs it.

- A required remote service must pass its check before the consumer starts. If it fails, only that branch is blocked. Independent services start.
- An optional remote service that fails produces a warning.
- A Running condition on a service that is remote is upgraded to its availability check, because a remote process cannot be observed.
- An endpoint without a check does not block. It is shown as **Unchecked**, never as available.
- A missing, disabled or unapproved endpoint blocks the consumer with the reason.

StackPilot never starts a local copy instead, never tries another environment and never falls back to the local address.

## What a switch does

Applying a profile that moves Inventory API to Staging runs in this order.

1. Check the remote endpoints.
2. Restart Order API, whose variables changed.
3. Stop the local Inventory API, after its consumers have switched.
4. Stop local services that nothing needs any more.

In the other direction the local dependencies start and become ready before the consumer restarts. Storefront keeps running in both cases because its own values are the same. Shared, manually started and unmanaged resources follow the usual [protection rules](development-profiles.md#what-stays-running).

If a remote check fails, the affected consumer is not restarted and keeps its running configuration. The local copy it uses is not stopped. If nothing could switch, the previous profile stays applied. Otherwise the profile is shown as partly applied, and a retry continues.

A remote outage while you work marks consumers as degraded. It stops and restarts nothing.

## Frontends

Vite, Next.js and similar tools read variables when the development server or build starts, so a change needs a restart. StackPilot marks it.

- Only prefixed names reach browser code, such as `VITE_`, `NEXT_PUBLIC_`, `REACT_APP_` or `NUXT_PUBLIC_`. Suggestions follow the project type.
- Everything in such a variable is visible to every browser user. StackPilot warns about it and refuses to save a secret there.
- The remote API decides whether `http://127.0.0.1:5173` is an allowed origin. StackPilot cannot change CORS rules. If the browser blocks requests, use the development proxy of your framework or ask the API's owner to allow the origin. An availability check does not run in a browser and does not test CORS.

## VPN and private networks

StackPilot uses the network of this computer. Connect your VPN first if a host is only reachable through it. It does not open tunnels or change DNS, `/etc/hosts` or proxy settings. A host that resolves to a private address needs **Private networks** as network access.

## Limits

- Containers do not receive variables from StackPilot. A container can be the target of a reference, not its consumer.
- If a profile changes a Docker service to Remote or External, the container keeps running. Stop it yourself if you do not need it.
- The saved mode of a running service can change only after it stops. A container registration changes mode only through a profile. Use a profile for frequent switches.
- A dynamically published container port can change on restart. Running consumers are then marked for a restart.
- A profile without a remote environment does not use the default one. Only the base workspace does.
- Not supported: remote commands, logs, files or deployments, SSH, Kubernetes, tunnels, traffic interception, a reverse proxy and mock servers.
