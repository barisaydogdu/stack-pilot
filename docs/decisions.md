# Architecture decisions

## Phase 1

- Use a modular monolith with explicit construction. A single Go backend and pure Go SQLite keep Linux setup small and allow later asset embedding. Versioned migrations ship inside the backend. Vite builds the frontend separately until Phase 12.
- Keep the API on loopback, validate browser origins and hosts, and proxy through Vite to avoid permissive CORS. Honor XDG overrides so tests can isolate state.
- Store workspace metadata only. Never recurse into a project for copy or deletion. Explicit open prevents reads and background refetches from changing recency.
- Use TanStack Query for remote data and local preferences for appearance. The health route describes the StackPilot backend only.

## Constraints for later phases

- Phase 2 models a service independently of category, execution mode, protocol and endpoints. One executable may expose many protocols or none. Client libraries belong on configured connections because they have no independent lifecycle.
- Phases 3–5 separate runtime from health. Endpoint-specific and process-specific probes allow readiness to differ from process existence. A required startup condition gates its dependent. Optional failures warn or degrade. Sorting only blocking edges prevents false cycles from two-way communication.
- Phases 6–7 keep ownership explicit for native, Docker, Compose, external and debug execution. Infrastructure uses the same model. Readiness cannot confer permission to terminate an IDE, terminal or independently managed process. Delve launch and external observation have different ownership.
- Phases 8–12 preserve protocol and connection choices through environment mappings, portable profiles, graphs, monitoring, hybrid environments and CLI workflows. Reuse the same domain rules across interfaces.
