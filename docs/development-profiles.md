# Development profiles

A profile describes one way to run a workspace. It refers to existing services and stores only differences. Deleting a profile never deletes a service.

## Create a profile

Open **Profiles** and choose **New profile**. Pick the services you want to work on as **Root**. Required and automatic dependencies follow from the [dependency graph](dependency-engine.md), and the editor shows them as you choose.

| Participation | Meaning |
| --- | --- |
| Automatic | Takes part only if a root needs it |
| Root | Started by the profile |
| Available | Listed for this profile, started only on request or as a dependency |
| Excluded | Never started by the profile. A root that requires it is a conflict |

Expand a row to override the execution mode, the observed endpoint address, the startup condition or variables of that service. **Profile environment** applies to all its services. See the [precedence](environment-management.md).

- Mode overrides cover Local, Docker, External and Remote. Remote uses the **Remote environment** of the profile and needs an approved endpoint there. See [hybrid development](hybrid-development.md). Docker needs an existing [container registration](docker-integration.md) on the service.
- With External, StackPilot stops managing the service in this profile. Consumers need the Ready condition and a health check, because no managed process exists.
- An endpoint override changes where StackPilot looks. It does not make your application listen there. Set the matching variable too.
- An excluded optional dependency is skipped. An excluded required one must be resolved first.

One profile can be the default. It is preselected while a workspace has no other choice and is never applied by itself. Duplicating a profile copies its overrides and secret references, never secret values.

## Select, preview and apply

The workspace header separates two things.

- **Selected** is what you are looking at. Changing it never touches a process.
- **Applied** is the configuration that launches use, including individual starts from the service table.

**Preview** compares both and lists services to start, stop, restart and keep, external services, conflicts and environment changes with secrets masked. **Apply Profile** runs exactly the plan you reviewed. If anything relevant changed in the meantime, the request returns 409 and you review again.

| Action | Effect |
| --- | --- |
| Start | Starts roots and dependencies. Refuses if a switch would affect running services |
| Apply | Starts, stops and restarts what differs |
| Stop | Stops the services this profile started, if nothing else needs them |
| Restart | Restarts this profile's services in dependency order |

Choose **Base workspace** to apply no profile. That restarts services whose configuration differs and starts nothing new.

## What stays running

- A service is restarted only if its command, mode or resolved environment differs.
- A service you started yourself is kept when a profile does not include it. **Also stop manually started services** changes this for one transition.
- A dependency that another running service needs is kept.
- A container follows its own permissions. Monitor Only containers and containers without automatic shutdown keep running, and the preview gives the reason.
- A switch from Local to External stops the managed process. Start your own afterwards.
- A switch from Local to Remote stops the local process after its consumers have restarted.
- A container keeps running when its service becomes External or Remote.

Example: Full Stack runs Storefront, Order API, Inventory API and Notification Worker. Backend Development has the root Order API with `LOG_LEVEL=warn`. Applying it stops Storefront and Notification Worker, restarts Order API and leaves Inventory API untouched.

## Failures

A transition is an [operation](orchestration.md) with the usual progress, logs, cancel and retry. It does not roll back. Independent branches finish, and the workspace shows the profile as partially applied until a retry or another transition succeeds. Command approval still applies. A profile never approves a command.

The applied profile is stored. After a StackPilot restart nothing starts by itself.

## API

| Method and path below /api/v1 | Purpose |
| --- | --- |
| GET, POST /workspaces/{id}/profiles | List with selection state, or create |
| PUT /workspaces/{id}/profiles/selected | Select without side effects |
| GET, PATCH, DELETE /profiles/{id} | Read, edit or delete. After deleting the applied profile, new launches use the base workspace |
| POST /profiles/{id}/duplicate | Copy |
| POST /profiles/{id}/preview | Body `{"action":"apply","include_manual":false}`. Returns the plan, its revision and the transition |
| POST /profiles/{id}/start, /stop, /restart or /apply | Send the reviewed `revision`. Returns 202 with an operation |
| POST /workspaces/{id}/profiles/base/preview or /apply | Return to the base workspace |

Import and export are described in [workspace configuration](workspace-configuration.md).
