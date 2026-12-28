# Native process management

## Open a project terminal

From **Overview**, open the service’s **⋯** menu and choose **Open Terminal**. The action appears for accessible project directories, including stopped services. It opens a terminal on the Linux desktop running the backend. The service command and service environment are left alone. Closing StackPilot does not close the terminal.

The authenticated `POST /api/v1/services/{id}/terminal` request takes no body. The backend rechecks the saved directory and asks `xdg-terminal-exec` to open it. If that launcher is absent, StackPilot looks for Ptyxis, GNOME Terminal, Console, Konsole, Xfce Terminal, x-terminal-emulator or xterm on PATH. A desktop session is required.

## Start a project

Run `make dev` in a terminal where the tools you need are already on PATH. Open [StackPilot](http://127.0.0.1:5173/workspaces) and use the local token from the [installation guide](installation.md#6-open-it-in-your-browser). Choose a workspace, click **Add Service**, choose **Local Project** and select the directory containing the project files. Enter the startup command, verify the preview and save. Select **Start** and review the directory and command before choosing **Trust and Start**.

| Command | Directory | Executable | Ordered arguments |
| --- | --- | --- | --- |
| `make run dev` | Directory with a Makefile supporting both goals | `make` | `["run", "dev"]` |
| `go run ./cmd/api` | Go module root | `go` | `["run", "./cmd/api"]` |
| `npm run dev` | Project with an installed dev script | `npm` | `["run", "dev"]` |
| `./start.sh` | Directory with an executable script and valid interpreter | `./start.sh` | `[]` |

For example, a Go project with a main package at its root can support the exact two-goal invocation with the following Makefile. Recipe lines start with tabs.

```make
.PHONY: run dev
run:
	@test "$(MAKECMDGOALS)" = "run dev"
	go run .
dev:
	@:
```

Check the PID, uptime and diagnostics in **Service Details**. Verify your application independently, for example by requesting its actual local URL. **Running** means Linux launched the command and StackPilot has not observed its exit. Compilation, startup and listening can still fail. A service can expose multiple endpoints or none. StackPilot makes no readiness inference from ports or process existence.

Click **Restart** to replace the process group and **Stop** to terminate it. A restart of an idle service starts it once. Use checkboxes for selected operations or clear the selection for workspace operations. Direct actions remain independent. Configured stacks use the [dependency planner](orchestration.md) for Start All, Start Selected and ordered stops. Start skips running instances. Restart starts enabled Local services, including idle ones. Stop includes disabled managed services. Expand **Service results** for individual outcomes.

## Trust and environment

Treat every command, script and project as code running with your full user permissions. Use a trusted local machine and browser. StackPilot refuses native launches as root. Keep the local bearer token private. Only enter it in the StackPilot tab after starting your own backend and Vite. The token is kept in session storage for that origin and tab. Close the tab before reusing the development origin for other applications. To rotate the token, stop StackPilot, remove the private api-token file and restart. Previously approved commands remain approved.

Migration 003 makes existing, new and copied configurations untrusted. A review applies to the saved service version. A SQLite trigger revokes approval when the executable, ordered arguments, working directory or mode changes. Editing a name or disabling a service preserves the approval. A saved edit leaves the active process alone. **Restart required** compares its launch snapshot to the latest command. Review the changes before replacing it. Approval does not verify file contents, changes in PATH, repository updates or transitive scripts. Review projects again after changes outside StackPilot.

The backend reopens the configured directory through the permitted roots and rejects changed canonical paths. A directory descriptor pins the child working directory through chdir. Bare programs are resolved on the PATH of the [service environment](environment-management.md), which starts from the backend PATH. Paths such as `./gradlew` resolve from the service directory. The command receives its resolved environment with the project's PWD. Shell startup files are never sourced. Use an absolute program path or launch StackPilot from a prepared terminal if a desktop launcher lacks a version manager's PATH. Makefiles and project scripts can load their own files and can change the project just as they can in a terminal.

## Ownership and concurrency

The application wires one in-memory `internal/process.Manager` into service and workspace operations. Only an explicit authenticated action against a saved enabled Local record can start a command. Each ID has a reservation channel and one current run. Concurrent callers wait on the reservation or their request cancellation. A duplicate start observes the existing instance. Before launching, the service reloads configuration under the reservation. Mode changes and deletes check reservations and ownership inside their write transaction. A later reservation sees the committed change on reload. Stop and Remove and Stop All and Delete perform a separate stop followed by another guarded deletion.

The registry mutex covers short ownership and state changes. Database work, launch, output copying, termination and waiting happen outside it. A channel bounds concurrent starts across callers. Each bulk request uses a fixed worker pool, by default up to four. A separate semaphore bounds concurrent group signals during shutdown. A wait group joins accepted operations and monitors. Runtime responses are snapshots. Each execution owns distinct pipes and completion channels. Replacement waits for the old monitor to publish its result and close its done channel. No earlier callback can change the new generation.

A request context covers admission, lookups and prelaunch cancellation. The manager uses `exec.Command` with a literal argument slice, never a request-bound command or an implicit shell. Once a restart commits to stopping, its replacement gets a fresh bounded context for admission. Completing an HTTP request, refreshing a tab or restarting the frontend leaves accepted processes alive.

| State | Meaning |
| --- | --- |
| stopped | No current managed run, initially or after a requested stop |
| starting | A launch is in progress |
| running | The leader started and has not yet been observed exiting |
| stopping | Termination or descendant cleanup is in progress |
| restarting | The previous run is being cleaned up or a replacement is being prepared |
| failed | Launch failed, a signal ended the command unexpectedly or the exit code was nonzero |
| exited | Natural zero exit |
| unknown | External availability is unobserved or cleanup cannot be verified |

An unavailable backend produces an unavailable UI state. Lifecycle states carry no health meaning. The leader's exit code and signal are mutually exclusive. A requested stop may include a signal or forced-termination warning. A failed launch has no new PID or exit code. Retry is always explicit.

## Linux cleanup

Each command starts with `Setsid`, creating a separate session and process group whose ID is the leader PID. Other sessions cannot join it. The backend enables the Linux child subreaper flag before accepting work. Orphaned descendants of ordinary foreground commands become its children. It never searches for an owner by executable, PID file or listening socket.

One goroutine observes the leader with `waitid(WNOWAIT)` so its identity stays reserved until the monitor calls `Cmd.Wait` exactly once. Only the monitor signals and reaps its group. It validates group membership while the leader exists and rejects zero, negative, reserved and backend group IDs. After leader exit it checks for adopted children with group-scoped nonblocking waits. A short reap lock protects against another monitor reaping a replacement leader during the identity check. A live or unreaped group child keeps the group ID reserved. A replacement leader or ECHILD ends signaling. No unscoped wait can steal another command's exit code.

Stop sends SIGTERM to the group. A surviving group receives SIGKILL after `STACKPILOT_STOP_TIMEOUT` (default 5s). A leader that finishes first also triggers cleanup of remaining group members. Stop waits up to the grace interval plus two seconds for cleanup. If ownership or cleanup cannot be confirmed, a replacement is blocked. The backend retains the run while it can still observe completion. Processes stuck in uninterruptible kernel I/O may outlive these deadlines.

The existing readers send stdout and stderr to separate bounded [log collectors](log-management.md). Each reader frames complete lines, flushes its partial line at EOF and joins its ingestion worker. After group exit each reader has 200 ms to reach EOF before forced descriptor closure. The worker limits draining of queued backlog. Neither an inherited descriptor nor a slow browser owns Wait. Detail snapshots reconstruct the latest 16 KiB per stream from sanitized retained records for that execution and the sanitized partial line. Eviction can shorten these tails. Earlier launches stay available via the log API while retained.

## Shutdown and limits

SIGINT and SIGTERM close admission, drain HTTP and request group shutdown through existing monitors. Cleanup uses a fresh deadline of the grace interval plus five seconds before database closure. The development script allows Vite to exit independently. Restart it with `make frontend` using the same port configuration.

Use foreground commands whose descendants stay in their managed group. Programs creating separate sessions or groups, daemons, services delegated to another supervisor and interactive terminals are outside this contract. Escaped descendants may survive and are never targeted by name or port. SIGKILL of StackPilot or an abnormal crash may leave processes behind. A fresh backend has no ownership of them and never restores PIDs from disk. Check those processes manually before relaunching. Persistent daemon management remains future work.

The backend closes WebSocket admission before stopping managed groups. Output and final statuses can still publish during cleanup. [Delivery shutdown](realtime-events.md) joins clients separately from normal HTTP requests. Phase 5 gates requested launches on separately observed readiness.


## Phase 5 lifecycle coordination

Planned actions and direct controls share the same reservation, command reload, approval and process-group code. A changed saved version cannot replace a reviewed command during reservation. STACKPILOT_HEALTH_ variables are reserved for backend probes and excluded from child environments. A successful endpoint probe has no effect on PID ownership.

Use Start Only to deliberately bypass startup gates. Use Restart with Dependency Checks to revalidate prerequisites before replacing a process. The operation layer can request stop through the service manager. Only the existing process monitors signal Linux groups. Conflicting stops during an active plan return 409. The older synchronous HTTP batch routes remain available for independent lifecycle work. See [claims and cancellation](orchestration.md).

## Phase 7 environment

Each launch receives a new environment list resolved by the [environment manager](environment-management.md). It replaces plain inheritance of the backend environment. The list is sorted and has no duplicate keys. PWD is the service directory. All `STACKPILOT_` variables are withheld.

Bare program names are looked up on the PATH of the resolved environment. Resolution finishes before a process is created, so a missing required variable never leaves a partial launch. The run keeps in-memory fingerprints of its values to explain **Restart required**.

## Phase 9 measurement

The manager records the kernel start time of each group leader at launch and offers a read-only list of live groups. [Monitoring](resource-monitoring.md) compares PID, session and start time before it attributes a process, so a reused PID is never measured as the service. Monitoring cannot signal processes.
