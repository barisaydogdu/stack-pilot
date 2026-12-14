# StackPilot development

Read [the specification](PROJECT_SPEC.md), [roadmap](ROADMAP.md), [progress](PROGRESS.md), [architecture](docs/architecture.md), [decisions](docs/decisions.md) and [testing guide](docs/testing.md) before changing code. Preserve existing functionality and local user changes. Implement only the requested phase. Do not scaffold later features, fabricate data or add inactive controls. At each phase boundary update progress, tests, decisions and acceptance checkboxes.

StackPilot manages local development workspaces on Linux, primarily Ubuntu and Fedora. Keep it usable offline after setup, without root, accounts, containers or an external database. Respect XDG paths. Never modify source trees when managing workspace metadata.

Use an explicitly wired Go modular monolith with net/http, Chi, slog, context-aware database/sql and modernc SQLite. Add numbered SQL migrations instead of editing released ones. Keep domain validation authoritative on the server. Use strict TypeScript, React, Vite, Tailwind, shadcn/ui, Lucide, React Router, Query, React Hook Form and Zod. Keep feature code together. Use English for code, UI and docs.

Use RTK for supported commands as directed by `@/home/baris/.codex/RTK.md`, for example `rtk git status` and `rtk rg`. Use original commands when unsupported. Run `make setup`, `make dev` or individual `make backend` and `make frontend`. Format with gofmt and npm run format in web. Run `make test`, `go test -race ./...`, `make lint` and `make build`. Use temporary XDG directories for integration tests and run browser checks for UI changes. Record actual results and limitations. Keep dependency lock files in Git.

## Git workflow

Starting with Phase 3, create a separate branch from the latest `origin/development` for each requested phase or feature. Use English commit messages. After verification, push the working branch and open a pull request targeting `development`. Leave merging to the user. Do not push directly to `main` or `development`.
