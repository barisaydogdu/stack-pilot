# Planning and running a stack

## Configure a workspace

1. Register Web, Main API, Billing API, Chat API and an admin tool as separate Local services. Supply each real working directory, executable and ordered arguments. Leave unrelated tools outside the dependency closure.
2. Add a named HTTP endpoint to each API. In **Health Checks**, configure its actual ready path and expected success codes. Use **Test Connection** against running instances. A worker without a network endpoint can instead satisfy a Running link.
3. Register PostgreSQL as External on its actual loopback port. Select PostgreSQL, set the database and username, and supply the name of a backend credential variable. Both Main API and Billing API select this same service and endpoint under **Dependencies**. Set Required and Ready. For a trusted foreground local database choose Local and opt into auto-start. Two consumers then share one native execution.
4. A manually managed RabbitMQ can use External on 127.0.0.1 port 5672 with an AMQP check and its own virtual host, username and password reference. For manually managed Valkey use the Redis check on its actual address, commonly port 6379. Attach either to the APIs that need it. An existing container can expose these ports. StackPilot does not manipulate the container.
5. For an API run from GoLand, register its listening endpoint as External. Give Chat API a Ready link to it. Start the API in the IDE while the operation waits. No debugger attachment or process adoption occurs.
6. Add a Local logger to Main API as Optional with auto-start for best effort. Choose Informational for a callback without a startup requirement. Save the relationships. The workspace startup options menu can validate the graph.
7. Link Web to each of its APIs. **Preview Startup Plan** shows which checks and commands are needed. Review untrusted commands and click **Trust and Start**. Only use the skip-preview preference for trusted configurations. Inspect progress or individual logs while the dashboard remains usable. **Start Only** leaves the rest of the stack alone.

Start All selects enabled Local roots. Start Selected combines the checked rows into one graph. Independent actions remain available. A workspace with no checks or startup edges can use the original direct controls. **Restart with Dependency Checks** starts missing eligible dependencies, replaces the requested process only after its gates open, and tests its enabled endpoints. Ordinary Restart retains the direct lifecycle contract.

## API

Use authenticated requests under /api/v1. POST /workspaces/{id}/plans for a side-effect-free preview. Supported action values are start, restart, stop, stop_unused, stop_dependents and stop_all. Omit service_ids on start for Start All. Example request follows.

```json
{"action":"start","service_ids":["WEB_ID","SECOND_ROOT_ID"]}
```

POST /workspaces/{id}/operations with the same inputs and the returned revision. The server recomputes each plan even when no preview is requested. A SHA-256 digest binds the workspace service versions, checks and edges. Stop and restart also bind runtime identity and claims. HTTP 409 indicates a stale preview, missing command approval or conflicting reservation. Review each requested command through POST /services/{id}/trust with its exact updated_at. Approval leaves the configuration revision intact. The native manager reloads and checks the saved version after admission.

HTTP 202 returns the operation including operation_id. GET /operations/{id} reads one operation. GET /workspaces/{id}/operations lists newest first. POST /operations/{id}/cancel accepts an empty body or `{"stop_new":true}`. POST /operations/{id}/retry accepts an empty body or `{"failed_only":true}`. Retry creates a new operation with fresh validation. Failed-only selects unfinished or unsuccessful roots and rechecks their closures. Running processes are reused. A new start attempt may need a fresh readiness sample.

## Scheduling

Each operation owns a coordinator goroutine, a context tied to backend lifetime, a bounded completion channel and a private mutable step list. Immutable snapshots go to bounded history. A maximum of 32 concurrent operation reservations limits coordinators. The native manager globally bounds launch work with STACKPILOT_PARALLEL_STARTS (default 4). An operation also limits concurrent lifecycle calls to that number. Network probes have a separate eight-slot budget.

The coordinator scans pending steps after completions, status or configuration events, fresh health samples and deadline expiry. It waits on channels and the nearest timer between changes. A service starts as soon as its own required edges are satisfied and capacity is available. Launch workers return after the native call. Neither sleeping external targets nor slow HTTP responses consume them. Multiple endpoints on one process use separate gates. Dependent paths can progress independently. Graph traversal is linear, while repeated scans and snapshot publication during execution can cost more for large stacks.

Only requested roots and automatic targets launch. Existing running services keep their execution IDs, output and uptime. A failed edge blocks its consumers with a path. A process can remain Running after readiness fails. Optional failures generate warnings and never block required launches. The operation can remain open to collect optional results. Completed step count and successful step count have separate meanings.

## Ownership and cleanup

The engine mutex protects admission, history and claims. It can read short process and health snapshots. Neither manager calls back into the engine under its own lock. Database work, native lifecycle calls, network waits and process cleanup run outside the engine mutex. Each native service reservation still serializes competing starts, so a later caller sees the first managed execution.

Automatic launch provenance and explicitly retained services are keyed by execution identity. Active operations reserve all members, with exclusive reservations for stop and replacement. Conflicting requests receive 409. Cleanup walks the survivor graph, including captured claims of running executions and current links. This protects shared targets, manually retained processes and their prerequisites. Configuration edits take effect on the next plan. In-flight coordinators invalidate pending work when they observe a changed revision. Existing processes keep their captured claims until their execution ends. Editing a link never triggers a stop.

- **Stop Only** previews the impact on active consumers.
- **Stop with Unused Dependencies** removes eligible automatic processes after their consumers. Manual, shared and external services survive.
- **Stop with Dependents** includes active transitive required consumers.
- **Stop All** targets managed workspace processes, including disabled ones. Reverse required edges order stop calls. Unrelated stops can overlap. The native manager owns graceful group termination and escalation.
- **Cancel pending** leaves committed launches alive. **Cancel and stop new services** considers only newly started execution IDs, excludes other claims and invokes native stop in reverse order. A committed restart still follows native cleanup rules. Failure never rolls back unrelated branches.

One backend retains up to 64 operations, including active operations, across reloads. The shared [event stream](realtime-events.md) signals updates. HTTP refresh recovers after missed events. Nothing reattaches to old processes after backend exit. Normal backend termination cancels orchestration before the native manager performs its bounded process-group shutdown. This emergency drain can signal groups concurrently. Use the planned Stop All action for ordered shutdown.

## Containers in a plan

Native services and [containers](docker-integration.md) share one scheduler. For example, starting an API starts its managed PostgreSQL container, waits for Docker health or an endpoint check, then launches the API. A running container is reused. An unavailable engine fails only the branches that need it.

Plans include `preserved`, a list of `service_id`, `name` and `reason` for containers that keep running. A stop step can finish as `preserved` if its container became needed after the preview. Stop All includes only containers eligible for automatic shutdown. A direct stop or restart of a container with active consumers returns 409 until it is submitted as a reviewed plan. **Cancel and stop new services** also stops a container that the operation started, under the same policy.

## Profile transitions

[Development profiles](development-profiles.md) reuse plans, claims and the scheduler. A profile changes the graph before planning: modes, startup conditions and exclusions are overlaid on saved links. Plans can then contain stop, start, restart and hand-off steps, and `transition` groups them for review. The revision covers saved configuration, live executions and environment differences, so a stale preview returns 409.

Stops run first, dependents before their dependencies. A stopped or restarted service that something else needs is protected by the same survivor rules as **Stop with Unused Dependencies**. Failures end the affected branch only. The workspace keeps the state `partial` until a retry succeeds.

A service with a blocking environment problem fails its own step and the consumers that require it.

## Remote services in a plan

A remote step only checks. Its state is satisfied, failed or unchecked, and it is never started, stopped or restarted. **Start All**, **Stop All** and **Restart All** leave remote services out. A plan lists them under **Using remote services** and lists local services that are not needed under **Excluded local dependencies**.

When a profile changes a running service to Remote, its step checks the remote endpoint, lets consumers restart with the new address and then stops the local process. If the check fails, the process and its consumers stay as they are. See [what a switch does](hybrid-development.md#what-a-switch-does).
