# StackPilot

StackPilot is a local control panel for developers who work on projects made of many services. Register your frontends, APIs, workers and existing containers once, then start the whole stack in dependency order and follow it in one browser tab.

It runs on your Linux computer, stores its data locally and needs no account or cloud service.

![A StackPilot workspace with service status, dependencies and live logs](docs/images/dashboard.png)

## Features

- **Services:** detect Go, Node.js, Python, Java, .NET, Rust and other projects, then start, stop and restart them with reviewed commands.
- **Dependencies:** start services in order and wait for HTTP, TCP, gRPC, WebSocket, PostgreSQL, Redis, Valkey or RabbitMQ health checks.
- **Docker:** observe existing containers and optionally start and stop them with your other services.
- **Environments and profiles:** manage variables and secrets, and switch between setups such as Full Stack and Backend Development.
- **Hybrid development:** run some services locally and use deployed copies of the others.
- **Logs:** stream, search, compare and export the output of all services.
- **Monitoring:** see CPU, memory, port conflicts and the Git state of each project.

## Status

StackPilot 0.9.0 is under active development and is not packaged yet. It runs from its source folder.

- Ubuntu and Fedora are the target systems. Windows and macOS are not supported.
- Docker support is tested with a simulated engine, not yet with a real one. The system keyring integration has not been tested with a real keyring.
- An architecture graph, a workspace scanner, a CLI and Linux packages are [planned](ROADMAP.md).

## Quick start

You need Git, GNU Make, Bash, Go 1.26.3 or newer and Node.js 24 with npm. The [installation guide](docs/installation.md) explains how to install them, step by step.

```sh
git clone https://github.com/barisaydogdu/stack-pilot.git
cd stack-pilot
make setup
make dev
```

Open <http://127.0.0.1:5173/workspaces>. To unlock it, print your local token in a second terminal and paste it into the page.

```sh
cat "${XDG_CONFIG_HOME:-$HOME/.config}/stackpilot/api-token"
```

Next, [register a project](docs/user-guide.md#register-a-project). Press Ctrl+C in the first terminal to stop StackPilot and the services it started.

## Security

StackPilot runs commands as your user, so treat the token like a password. The API listens on 127.0.0.1 only, and a service command runs only after you approve it. Do not run StackPilot as root or expose its ports to a network. Masking of secrets in logs is best effort, so check logs before sharing them.

## Documentation

| Topic | Guides |
| --- | --- |
| Start here | [Installation](docs/installation.md), [user guide](docs/user-guide.md) |
| Running services | [Processes](docs/process-management.md), [dependencies](docs/dependency-engine.md), [health checks](docs/health-checks.md), [starting a stack](docs/orchestration.md), [Docker](docs/docker-integration.md) |
| Configuration | [Environments and secrets](docs/environment-management.md), [profiles](docs/development-profiles.md), [sharing a workspace](docs/workspace-configuration.md) |
| Remote services | [Hybrid development](docs/hybrid-development.md), [remote environments](docs/remote-environments.md), [endpoint references](docs/service-endpoint-resolution.md) |
| Observing | [Logs](docs/log-management.md), [resources](docs/resource-monitoring.md), [ports](docs/port-monitoring.md), [Git](docs/git-monitoring.md) |
| Internals | [Architecture](docs/architecture.md), [decisions](docs/decisions.md), [real-time events](docs/realtime-events.md), [WebSocket protocol](docs/websocket-protocol.md) |
| Project | [Specification](PROJECT_SPEC.md), [roadmap](ROADMAP.md), [progress and test results](PROGRESS.md) |

## Development

The backend is written in Go with SQLite. The web interface uses React, TypeScript and Vite.

| Command | Purpose |
| --- | --- |
| `make setup` | Download Go and npm dependencies |
| `make dev` | Build and run the API and the web interface |
| `make backend` | Build and run just the HTTP API |
| `make frontend` | Run Vite with the local API proxy |
| `make build` | Produce `bin/stackpilot` and `web/dist/` separately |
| `make test` | Run Go and frontend tests |
| `make lint` | Run go vet, ESLint and strict TypeScript checks |
| `make e2e` | Run browser tests with isolated storage |
| `make clean` | Remove local build and browser test outputs |

To contribute, branch from `development`, run `make test` and `make lint`, and open a pull request against `development`. See [testing](docs/testing.md) for the full checks and the [code map](docs/architecture.md#code-map) for the source layout.

## License

No license has been chosen yet. Until a license file is added, the source is available to read, but no permission to reuse or redistribute it is granted.
