# Architecture decisions

## Phase 1

- Use a modular monolith with explicit construction. A single Go backend and pure Go SQLite keep Linux setup small and allow later asset embedding. Versioned migrations ship inside the backend. Vite builds the frontend separately until Phase 12.
- Keep the API on loopback, validate browser origins and hosts, and proxy through Vite to avoid permissive CORS. Honor XDG overrides so tests can isolate state.
- Store workspace metadata only. Never recurse into a project for copy or deletion. Explicit open prevents reads and background refetches from changing recency.
- Use TanStack Query for remote data and local preferences for appearance. The health route describes the StackPilot backend only.

## Phase 2

- Store ordered argument and tag arrays as JSON and use child rows for named endpoints and environment references. This preserves empty arrays and gives future endpoint dependencies stable IDs. Workspace duplication and nested writes are atomic. Duplication never touches the selected directory.
- Treat commands as literal executable and argument values. Parse a restricted quoting grammar and reject unsupported syntax. Static Makefile inspection never invokes Make, including dry-run or database-printing modes, since parsing a Makefile can itself have side effects. Never combine targets by inference.
- Restrict browsing and discovery to independently configured roots. Resolve symlinks and check containment before opening directories. Bound metadata scans and treat results as text. The UI layers manual choices over suggestions to protect edits from late responses.
- Keep environment file references opt-in and relative. Presence is checked on demand. File contents, variable resolution, production selection and injection have no place in Phase 2. A Makefile or script may already handle its own environment.
- Compare configured protocol, case-insensitive host, port and path for possible overlaps. Duplicate mappings warn without blocking. Only a later runtime inspector can observe actual port use.

## Phase 3

- Treat saved executable settings as code. Require a private bearer token for data access, a version-bound review for first execution and reapproval after execution edits. New copies get no approval. The application never sources shell startup files or loads referenced environment files.
- Use one manager per backend, in-memory ownership and a reservation per service. SQLite transactions protect deletion checks. A reservation always reloads after admission. Runtime never relies on saved PIDs. Accept the cost of an explicit new launch after a backend restart.
- Use a Linux session per run and subreaper adoption to handle wrapper commands. Keep one Wait owner and separate pipes. Timeout escalation addresses ignored SIGTERM. Keep escaped descendants outside the contract. See the [ownership design](process-management.md).
- Use independent synchronous operations and bounded workers. A stopped restart starts once. Disabled services stay stoppable. A worker can run without endpoints. Browser cancellation has no authority over an accepted process.
- Poll one workspace at a time and fetch diagnostic tails only for the open drawer. Retain 16 KiB per stream, with best-effort redaction and plain-text rendering. Streaming, dependency ordering and probes remain future work.

## Phase 4

- Use coder/websocket for loopback upgrades with explicit Host, Origin and token checks. Authenticate browser handshakes through a non-negotiated protocol offer. Keep execution and trust changes on existing HTTP routes.
- Use a total publication sequence per random backend instance and separate runtime revisions. Join old monitors before replacement. Subscription acknowledgement plus HTTP replay handles the history handoff and reconnect.
- Favor pipe drainage over guaranteed live delivery. Bound each producer, subscriber and viewer. Reserve capacity for transitions. Signal overflows explicitly. Keep a shared dual-index FIFO in memory and store one sanitized representation of structured fields. This trades permanent history for bounded local storage without per-line database writes.
- Use Go regular expressions and server match offsets. Use TanStack Virtual for measured rows. Reuse existing React styling and controls. A global view requires explicit navigation. Only a disconnected workspace polls for runtime.
- Keep request correlation grounded in application fields. Future dependency and readiness events can use the hub without coupling process ownership to browser presence.

## Constraints for later phases

- Phases 3–5 separate runtime from health. Endpoint-specific and process-specific probes allow readiness to differ from process existence. A required startup condition gates its dependent. Optional failures warn or degrade. Sorting only blocking edges prevents false cycles from two-way communication.
- Phases 6–7 keep ownership explicit for native, Docker, external and debug execution. Infrastructure uses the same model. Readiness cannot confer permission to terminate an IDE, terminal or independently managed process. Delve launch and external observation have different ownership.
- Phases 8–12 preserve protocol and connection choices through environment mappings, portable profiles, graphs, monitoring, hybrid environments and CLI workflows. Reuse the same domain rules across interfaces.

## Phase 5

- Share the dependency form across both directions. Edit and remove incoming links by relationship ID so parallel endpoints and other links on the consumer stay intact. A transitive row always acts on the pair shown.
- Use immutable workspace graphs and immediate SQLite transactions. Full graph validation on write prevents concurrent individually valid edits from committing a blocking cycle. Deferred endpoint foreign keys preserve the existing atomic endpoint replacement model.
- Use source-to-prerequisite DFS postorder with an active path index. Only required edges constrain order. Endpoint-specific gates allow consumers of a shared process to proceed independently.
- Use a coordinator per admitted operation, bounded lifecycle calls, a separate bounded health scheduler and context cancellation. Keep native ownership, runtime states, health and operation steps distinct. Capture execution-specific provenance and protect survivors through graph traversal during cleanup.
- Bind previews to configuration versions and shutdown impact. Preserve command approval and recheck after process reservation. A cancellation normally leaves committed native processes running.
- Use standard gRPC health, pgx for PostgreSQL, amqp091-go for channels and the existing coder/websocket client. A small bounded RESP exchange permits AUTH, SELECT and PING only. Keep PostgreSQL queries fixed to SELECT 1.
- Limit probes to pinned loopback and individually approved private IP addresses. Reserve a backend environment prefix for password references. No credential store, arbitrary probe URLs, shell checks, Docker control or debugger launching.

## Phase 6

- Use `github.com/moby/moby/client`, the maintained module of the official Go SDK. The former `github.com/docker/docker` module ended at v28 and receives no further releases. The SDK handles API negotiation, stream framing and typed errors. Calling the CLI would add parsing and a dependency on installed tools.
- Accept local Unix sockets only. An explicit socket disables fallback so that StackPilot never silently controls a different engine. Ignore remote DOCKER_HOST values.
- Identify a resource by engine ID and full container ID, and a run by its start time. Persist neither ownership nor runtime state. After a backend restart, a running container counts as started elsewhere. This may leave a container running and never stops one by mistake.
- Default to Monitor Only. Keep automatic startup and shutdown separate and enforce them in the backend. Treat every unverified condition as a reason to preserve a container, and show that reason.
- Treat Docker events as hints and inspect for the truth. Events can be lost while disconnected, so reconcile on connection and periodically.
- Reuse the scheduler, health engine, event hub and log store. A container adds a runtime and a shutdown policy without a second orchestration path.
- Return a fixed set of container fields and fixed error messages. Inspection data contains secrets and is discarded immediately.
- Test with a fake engine on a private Unix socket. The real SDK, HTTP framing and reconnect logic are exercised without touching developer containers. A real engine test is opt-in, creates one labelled container and removes only that ID.
- Leave Compose lifecycle, image management and container creation outside the numbered phases.

## Phase 7

- Revise the roadmap. Remove dedicated GoLand, Delve, mock server, Docker image, volume and network management and full Compose administration. Keep External mode, which already covers services launched from an IDE.
- Apply precedence before interpolation. One documented order gives one answer, and a reference always sees the final value. A self reference reads the next lower source, because extending PATH is common.
- Support a small expression syntax without a shell. Command substitution in configuration would turn an imported file into code execution.
- Keep referencing and importing an environment file separate. StackPilot never writes the developer's file.
- Treat an undefined reference in a file as a warning. The application's own loader may define that name.
- Use `github.com/zalando/go-keyring` for the freedesktop Secret Service. It is pure Go over D-Bus. No custom encryption and no plain text fallback. Tests use a memory backend and never open the developer's keyring.
- Report hidden host variables only as a count. Their names can reveal private tools and projects.
- Compare resolved results through keyed in-memory fingerprints. Comparing timestamps would mark every service after a workspace edit.
- Store profiles as differences. Copying services into profiles would create two versions of one service.
- Separate selected from applied. Looking at a profile must not change processes. The applied profile shapes every launch, so a single restart cannot silently return to other values.
- Preserve manually started services and container policies during a transition. Do not roll back. Finished branches stay useful, and a retry handles the rest.
- Use `go.yaml.in/yaml/v3`, the maintained continuation of the YAML module. Reject aliases and unknown fields, and walk the node tree with limits before decoding.
- Preview an import by running it in a transaction and rolling back, so preview and import cannot disagree. Always create a new workspace instead of merging.

## Phase 8

- Add Remote as a separate mode instead of reusing External. External means a process on this computer with a fixed address. Remote depends on an environment, an approval and stricter network rules.
- Change addresses only in the overlay. Separate rules in the resolver, planner and interface could disagree about the effective endpoint.
- Store mappings as ordinary variables. A second mapping table would need its own precedence.
- Give services and endpoints stable keys. Names can change and IDs are not portable.
- Require the profile to name its remote environment. Inheriting a default could move a profile to another environment after an unrelated edit.
- Approve destinations per endpoint and withdraw the approval when the destination changes. Check the resolved address at connection time, because a check of the name alone can be bypassed through DNS.
- Offer no switch to disable certificate verification. A private CA can be added per environment.
- Fail when an endpoint is missing. A silent fallback could send traffic to the wrong system.
- Stop following startup links at a remote service. Its dependencies belong to its own environment.
- Restart consumers before the replaced local process stops, so they do not lose their dependency during a switch.
- Monitor remote endpoints only while something local uses them. Constant checks would burden shared systems without benefit.

## Phase 9

- Read `/proc` directly instead of adding a metrics library. The needed files are few, and one scan can serve every service.
- Attribute processes by session and ancestry. A process name or port cannot prove which service started a process.
- Express service CPU per core and label it. A share of the host alone hides one busy thread on a large computer.
- Keep history in memory with a fixed budget. Continuous writes would wear storage for data that loses its value within an hour.
- Report missing values instead of zero. A zero would claim a measurement.
- Warn about port conflicts instead of blocking. The owner can exit before the start, and socket options can allow both.
- Never offer to stop the owner of a port. It can be unrelated work.
- Use the installed Git instead of a library. It understands worktrees, filters, configuration and large repositories exactly like the developer's own commands.
- Treat repository configuration as untrusted input. Opening a page must not run a program that a cloned repository names.
- Accept identities instead of paths and revisions in Git requests. A list of issued values needs no option or path parsing.
- Use Recharts for history charts. It supports React 19 and stays in the monitoring chunk that loads on demand.
- Let the dashboard table scroll sideways in narrow windows. The new CPU, Memory, Branch and Git Changes columns stand before the static ones, and row actions stay pinned. Column visibility is now kept in the browser.

## Phase 10

- Keep connections found in settings apart from dependencies. A guess must not change what starts or waits.
- Derive them from the winning values of the existing resolver. A second parser would disagree with what a service receives.
- Skip an address that several services share. Choosing one would invent a connection.
- Hide connections that only shared variables imply. Every local service receives those variables, so the graph would connect everything.
- Save a found connection as informational. Making it a startup gate stays a separate decision.
- Use React Flow for the canvas and dagre for the layout. Both are MIT licensed, work offline and load only with this page. Invisible anchors between tiers keep the categories in order.
- Draw the SVG export from the graph data instead of copying the page. The file then needs no application styles or fonts.
- Do not store positions. The layout follows the configuration, and a saved one would become outdated.
