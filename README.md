# StackPilot

A Linux-first local workspace manager for developers. See the [specification](PROJECT_SPEC.md), [roadmap](ROADMAP.md), [progress](PROGRESS.md) and [architecture](docs/architecture.md).

StackPilot stores workspaces and service configurations locally. Phase 2 adds Linux directory browsing, static project discovery, structured commands, endpoints and environment file references. Saving a service leaves projects untouched. Process control starts in Phase 3.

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

## Register a project

1. Open a workspace, click **Add Service**, select **Local Project** and browse to the project directory. Double-click a directory to enter it or select it and click **Select Directory**. An absolute path also works.
2. Check the detected metadata. Click **Next** and choose the name, category, project type and command. You can edit all suggestions. For a monorepo, select the relevant subdirectory or register multiple services with different commands in the same directory.
3. For Go, choose a discovered entry point such as `go run ./cmd/api` or enter your exact command. For `make run dev`, verify the preview shows `make` with arguments `["run","dev"]`. Advanced mode edits each argument separately. Quoted paths stay together. Use an existing executable script for shell pipelines or expansion.
4. For a frontend, choose a detected script such as `npm run dev`. Check the detected package manager and framework. No packages are installed by discovery.
5. Add named endpoints as needed. A Go backend can have HTTP on 8080 and gRPC on 50051. A frontend may use HTTP on 5173. Workers can omit endpoints. Check your actual port choices separately. StackPilot compares saved mappings only.
6. Select environment filenames explicitly or enter project-relative paths. Their order is saved. StackPilot checks existence without reading values. Review and click **Save Service**.

For a project launched by an IDE or a terminal, select **External Service**. The directory and command are optional. Both modes currently store configuration only. **Enable** and **Disable** change a preference. There is no process execution, availability monitoring, Docker integration or environment injection.

The browser starts at the workspace root if permitted and available, otherwise at home. By default the backend allows the current home directory. Add existing absolute project roots outside home with a colon-separated list and restart the backend.

```sh
STACKPILOT_PROJECT_ROOTS="/mnt/work:/srv/team projects" make dev
```

Workspace records do not expand this allowlist. See [directory and discovery limits](docs/architecture.md). Removing a service or workspace affects only StackPilot's SQLite records. Duplication copies configuration with new identifiers and keeps the same project paths.

## Code map

- `cmd/stackpilot` handles signals and starts `internal/app`.
- `internal/config`, `internal/database` and `migrations` manage local storage.
- `internal/server`, `internal/httpapi`, `internal/workspace` and `internal/service` implement the [API](docs/architecture.md). The filesystem, discovery and command packages handle local configuration input.
- `web/src` contains the React shell, pages, components, styles and workspace and service features. `web/e2e` exercises the actual backend.
- [Decisions](docs/decisions.md) and [testing](docs/testing.md) provide implementation context.
