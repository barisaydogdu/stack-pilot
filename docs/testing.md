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
