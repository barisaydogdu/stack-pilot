# Architecture graph

Open a workspace and choose **Architecture** to see its services and how they are connected. The page reads configuration only. It starts nothing and changes nothing until you save a link.

## Read the graph

Services stand in tiers from left to right: frontend, gateway, other services, then data and infrastructure. The tier follows the category of a service. An arrow points to the service that is used and shows the protocol and port. Two services have one arrow, even when several links connect them.

| Arrow | Meaning |
| --- | --- |
| Required dependency | Startup waits for the target |
| Optional dependency | Startup continues when the target fails |
| Informational link | Documents communication and has no effect on startup |
| Disabled dependency | Saved, but not used in the shown configuration |
| Found in settings | A variable implies the connection. Nothing is saved |

Select a service to highlight everything it uses and everything that uses it, directly or through other services. **Affected if it stops** follows required dependencies only. Select an arrow for its links, conditions and variable names. Tab and Enter work as well as the mouse.

You can drag services. Positions last until the layout changes, you choose **Reset layout** or leave the page.

## Connections found in settings

StackPilot reads the effective [environment](environment-management.md) of each service, including environment files. A variable implies a connection when its winning value contains one of these.

- A [service reference](service-endpoint-resolution.md) such as `${services.order-api.url}`.
- The host and port of another service's endpoint, in a URL, a `host:port` list or a `host=… port=…` string. `localhost`, `127.0.0.1`, `::1` and wildcard addresses count as the same host.
- A pair such as `DB_HOST` and `DB_PORT`.

These connections are suggestions. Startup plans ignore them. **Save as informational link** stores one as a dependency without any effect on startup. Change its type in the service details if startup should wait for it.

Workspace and profile variables reach every local service, whether it uses them or not. Connections that only such variables imply are hidden until you select **Shared variables**.

The response names variables and never contains their values. Resolving a value can read a secret from its storage, as on the Environment page.

## Profiles and status

The graph shows the applied configuration with live process, health and remote states. Choose another profile to see its modes, endpoints and exclusions. It has no status, because it is not what runs now.

Saved links of a service in Remote mode are left out, as in a startup plan.

## Export

**Export** saves the visible graph as SVG with your positions, or as Mermaid text for a README. Exports contain service names, types, protocols and ports. Check them before you publish them.

## Limits

- The graph shows services, not the packages or classes inside them.
- Source code is not analyzed. An address that is fixed in code stays invisible.
- An address that belongs to several services is not assigned to any of them.
- Hosts are compared by name. StackPilot does not resolve DNS names.
- Environment files are not watched. Use **Refresh** after an edit.

## HTTP resource

`GET /api/v1/workspaces/{id}/architecture` returns `services`, `dependencies` and `connections`. `profile` accepts a profile ID or `base`. Without it the applied profile is used.
