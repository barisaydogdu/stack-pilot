# Testing

From the project root, run the following after installing the [prerequisites](../README.md).

```sh
make setup
make test
go test -race ./...
make lint
make build
make e2e
```

- Go tests exercise XDG defaults, overrides and permissions, SQLite initialization, idempotent migration and rollback, real API requests through Chi, validation, conflict handling, query ordering, explicit opens, duplicate naming, deletion safety, cancellation, restart persistence, concurrent edits and panic recovery. All databases and source fixtures use temporary directories. The Linux race detector requires cgo and a C compiler. Normal builds use pure Go SQLite.
- Vitest and React Testing Library mount the application in a memory router with an isolated query cache and stubbed API methods. Coverage includes list and empty states, form submission and validation, partial edits, confirmation, view selection, search, connection failures and preferences. Run `npm --prefix web test` separately for UI changes.
- Playwright uses installed Google Chrome on Linux when available. Otherwise install Chromium with `cd web && npx playwright install chromium` and return to the project root. Stop any existing dev server first. The test server uses 127.0.0.1 ports 5173 and 19473 and temporary XDG directories. It creates a temporary project, checks the full workspace lifecycle and file preservation, exercises keyboard navigation and reload persistence, and simulates a dropped API connection before restoring it. To capture screenshots set `STACKPILOT_SCREENSHOTS` to an existing absolute temporary directory.
- Layout checks use 1366×768, 1440×900, 1920×1080, 1024×768 and 768×1024. Inspect the empty view, form, long names and paths, detail, grid, table and light settings for clipping and keyboard focus.

For a manual smoke test, launch `make dev`, create a workspace, stop with Ctrl+C, restart using the same XDG paths and verify the record persists. Change the OS theme in System mode. Test with Ubuntu and Fedora separately. See [progress](../PROGRESS.md) for executed checks.

## Phase 2 coverage

- `go test ./internal/database ./internal/server` exercises an actual Phase 1 schema upgrade, nested service CRUD, explicit reference checks, duplicate names, shared directories, multi-protocol endpoints, isolation, cascades and missing directories. A test-only SQLite trigger forces a late child insert failure during create, update and workspace copy. The original rows must survive unchanged.
- `go test ./internal/command ./internal/discovery ./internal/filesystem` covers literal argv, malformed syntax, framework and package metadata, bounded Go entry points, monorepo selection, malformed and oversized files, UTF-8 paths, permission errors and symlinks. The permission-denial assertion needs a non-root account. A Makefile with an observable side effect verifies static inspection.
- `web/src/features/services/Dashboard.test.tsx` exercises the browser dialog, detected values, late responses, manual configuration, conflict messages, argument order, multiple endpoints, file opt-in, search, edits, copies, deletion and backend failures.
- Playwright starts Vite once. Each test launches a fresh Go process with isolated HOME and XDG paths. The service flow creates Vue and Go fixtures, saves four services, checks `make run dev`, HTTP and gRPC endpoints and an environment reference, reloads, restarts Go on the same database and verifies persistence. It tests independent copies, source preservation, missing directories and workspace counts. A second flow checks External registration without a command, unsupported shell syntax, enablement, filters, columns and keyboard access. Service screenshots cover 1366×768, 1440×900 and 1920×1080.

## Phase 3 coverage

- Run `go test -count=3 ./internal/process ./internal/server` for repeated Linux checks. The test binary doubles as a foreground fixture with readiness markers, early exit, child creation, ignored signals and multi-megabyte writes without newlines. Tests check group isolation, descendant reaping, unrelated process survival, 20-way contention, restart cleanup, output bounds, cancellation and bounded starts. Use a non-root account with procfs. The full race run needs a working C compiler.
- API tests use a private test credential, temporary databases and foreground sleep commands. Check stale approval rejection, invalid selections, partial failures, deletion conflicts, disabled stops, command edits, mode restrictions and fresh snapshots. Migration tests load Phase 2 records without granting trust.
- Dashboard tests cover approval, action submission, invalidation, duplicate prevention, runtime status, errors, retry, selection, external and disabled behavior, PID and uptime, stale connections and details.
- `make e2e` requires Go, Make, Node and npm on PATH. The browser fixture isolates HOME and XDG directories. Its two temporary services use random loopback ports. The Makefile checks both goals before launching a Go HTTP server. A separate npm script runs a Node HTTP server. The test verifies independent requests, leader and child replacement, refresh, tab closure, bulk actions, port release, backend SIGTERM, approval persistence, stop-before-delete workflows and source contents. A separate scenario rejects a stale bearer token and unlocks with the temporary file. Screenshots use the three service viewports above.
- For a manual Ctrl+C check, export temporary absolute XDG paths and a temporary allowed project root before running `make dev`. Unlock using the token created there. Start a disposable foreground command such as `sleep 60`. Check its PID, interrupt the development session, then verify the PID is gone. Never exercise existing developer services as test fixtures.
