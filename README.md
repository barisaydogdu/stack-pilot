# StackPilot

A Linux-first local workspace manager for developers. See the [specification](PROJECT_SPEC.md), [roadmap](ROADMAP.md), [progress](PROGRESS.md) and [architecture](docs/architecture.md).

Phase 1 supports creating, editing, opening, pinning, duplicating, searching, sorting and deleting workspaces. Workspace removal deletes only metadata. Services and process control are planned for later phases.

## Run locally

Use Go 1.26.3 or newer, Node.js 24 with npm, Bash and GNU Make. Setup downloads dependencies. Normal operation requires no external services or elevated privileges.

```sh
make setup
make dev
```

Open [Workspaces](http://127.0.0.1:5173/workspaces). The [backend health endpoint](http://127.0.0.1:9473/api/v1/health) reports connectivity, OS and version. Press Ctrl+C to stop both processes. Use Ctrl+K to focus search, Escape to close a dialog and the arrow keys to navigate workspace name links in list view.

| Command | Purpose |
| --- | --- |
| `make backend` | Build and run just the HTTP API |
| `make frontend` | Run Vite with the local API proxy |
| `make build` | Produce `bin/stackpilot` and `web/dist/` separately |
| `make test` | Run Go and frontend tests |
| `make lint` | Run go vet, ESLint and strict TypeScript checks |
| `make e2e` | Run [browser tests](docs/testing.md) with isolated storage |
| `make clean` | Remove local build and browser test outputs |

## Storage and configuration

The backend creates its directories, opens SQLite and runs migrations automatically. Defaults are `~/.config/stackpilot/`, `~/.cache/stackpilot/` and `~/.local/share/stackpilot/stackpilot.db`. Override the parent directories with absolute `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and `XDG_DATA_HOME` paths outside the repository. Theme, sidebar and view choices live in the browser per origin.

If 9473 is occupied, run `STACKPILOT_PORT=9480 make dev`. Use the same value in both terminals if running the servers separately. Vite requires port 5173. For startup errors check terminal logs, XDG write permissions and port availability. Keep a backup before investigating database failures.

## Code map

- `cmd/stackpilot` handles signals and starts `internal/app`.
- `internal/config`, `internal/database` and `migrations` manage local storage.
- `internal/server`, `internal/httpapi` and `internal/workspace` implement the [API](docs/architecture.md).
- `web/src` contains the React shell, pages, components, styles and workspace feature. `web/e2e` exercises the actual backend.
- [Decisions](docs/decisions.md) and [testing](docs/testing.md) provide implementation context.
