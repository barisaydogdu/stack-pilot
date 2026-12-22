# Environment management

StackPilot resolves one private environment for each native launch. Open **Environment** in a workspace to edit shared values, or the **Environment** tab of a service to see what that service receives and why.

## Precedence

Later sources win. The whole layering happens before any reference is expanded.

| Order | Source | Where to edit it |
| --- | --- | --- |
| 1 | System environment allowed by the workspace policy | The shell that starts StackPilot |
| 2 | Workspace variables | Environment page |
| 3 | Referenced environment files, in saved order | Your own files |
| 4 | Service variables | Environment page or service drawer |
| 5 | Profile variables | [Profile editor](development-profiles.md) |
| 6 | Profile overrides of one service | Profile editor |
| 7 | Runtime overrides | Service drawer. Memory only, lost when StackPilot stops |

For example, a workspace sets `LOG_LEVEL=info` and Order API sets `LOG_LEVEL=debug`. Order API receives `debug`, every other service receives `info`. Choose **Inspect** on a row to see the winning source and the values it replaced.

A variable without a value declares the key and is skipped during resolution. An empty value is a real value. A disabled variable is ignored. Mark a variable **Required** to block the launch while no source provides it.

## References

| Syntax | Result |
| --- | --- |
| `${NAME}` | Final value of another variable |
| `${NAME:-default}` | Default if NAME is undefined or empty |
| `${NAME-default}` | Default only if NAME is undefined |
| `${secret.NAME}` | Value of a workspace secret |
| `${services.KEY.FIELD}` | Address of another service. See [endpoint resolution](service-endpoint-resolution.md) |
| `$${NAME}` | The literal text `${NAME}` |

`$NAME`, command substitution and every other `$` stay literal. No shell is involved. Defaults can contain references. A variable that refers to its own name reads the next lower source, so `PATH=/opt/tools/bin:${PATH}` extends the inherited value.

A cycle is reported with its path, such as `A → B → A`. An undefined reference blocks the launch, except in an environment file, where it is a warning and the key is left out. Values are limited to 64 KiB, nesting to 32 levels and one resolution to 10,000 references. Each scope or file holds up to 1,000 variables.

A value that contains a secret becomes secret itself. The interface and API mask it.

## Environment files

There are two separate operations.

- **Reference** a file in the service wizard. StackPilot reads it at each launch and never writes it. Mark it required to block the launch when it is missing or unreadable. Optional files produce a warning.
- **Import** a file on the Environment page. You review every key and choose plain, secret or skip. Values that look like credentials default to secret storage and are not sent back to the browser. The file and the saved variables are independent afterwards.

Files are read through the same permitted roots as [project directories](architecture.md), up to 256 KiB of UTF-8 text. Supported syntax covers comments, `export`, quotes, multi-line quoted values and Windows line endings. Single quotes keep a value literal. The last duplicate wins and is reported. Messages name the file, line and key and never quote content.

## Secrets

SQLite stores a reference with a name and a storage type. It never stores the value.

| Storage | Behavior |
| --- | --- |
| System keyring | Persistent. Uses the freedesktop Secret Service, for example GNOME Keyring or KWallet |
| Session only | Kept in backend memory. Set it again after each StackPilot restart |
| Host variable | Reads the named variable from StackPilot's own environment |

If the keyring is missing or locked, StackPilot says so and offers the other two. It never falls back to plain text. Set `STACKPILOT_SECRET_STORE=session` to keep StackPilot away from the keyring.

The API accepts secret values and never returns them. There is no endpoint that lists values. Forms clear the input after submission. Values are also masked in captured output, as a best effort. Deleting a secret that is still referenced fails and names the variables.

Detection of credentials in plain variables is a heuristic. StackPilot asks you to store the value as a secret or to confirm that it is harmless. An unusual key name can pass unnoticed.

A started process can read its own environment, and so can other programs running as your user. Keep using limited development credentials.

## Inherited system variables

Each workspace has a policy.

- **All, without StackPilot settings** passes the host environment, minus `STACKPILOT_*`. This is the default and matches earlier versions.
- **Minimal** passes a fixed list that development tools need, such as PATH, HOME, locale, XDG, proxy and toolchain variables.

The interface names the variables of that fixed list. All others appear only as a count, because their names and values may be private. StackPilot never changes its own environment. Each process gets a new list.

## Restart Required

A running process keeps the environment it was started with. When its resolved values, command or mode differ from the current configuration, it is marked **Restart required** with the changed keys. Comparison uses resolved results. If a service overrides a workspace variable, changing the workspace value does not affect it. StackPilot never restarts a service on its own.

Comparison uses keyed fingerprints in memory. They are discarded with the backend. StackPilot reads referenced files again when it computes the state, not through a file watcher.

## Containers and external services

Variables apply to native processes only. A container keeps the environment it was created with. StackPilot does not recreate it or run commands inside it. An external service belongs to your IDE or terminal, so StackPilot cannot inject or verify its values. The interface says so in both cases.

## Problems before launch

Resolution finishes before a process is created. A blocking problem fails only that service and the branches that require it. Independent branches start normally. The response names the key, the source and an action, never a value.

## API

All paths are below `/api/v1` and need the local token.

| Method and path | Purpose |
| --- | --- |
| GET, PUT /workspaces/{id}/environment | Workspace variables, secret references and inheritance policy |
| GET /workspaces/{id}/environment/overview | Resolved values and problems of every service. `?profile=base` or a profile ID previews another configuration |
| POST /workspaces/{id}/environment/parse | Review an environment file without saving |
| POST /workspaces/{id}/environment/import | Save reviewed keys |
| GET, PUT /services/{id}/environment | Service variables |
| PUT /services/{id}/environment/runtime | Runtime overrides |
| GET /services/{id}/environment/effective | Masked result with sources |
| POST /services/{id}/environment/validate | Check a draft without saving |
| GET, POST /workspaces/{id}/secrets | Reference metadata, or create one with a write-only value |
| PATCH, DELETE /secrets/{id} | Replace a value or metadata, or delete |
| POST /secrets/{id}/verify | Report availability |
| GET /secret-storage | Whether persistent storage is available |

A PUT replaces one scope. Send the `revision` you read. A stale revision returns 409. Bodies are limited to 512 KiB.

## Client-exposed variables

Names with a prefix such as `VITE_`, `NEXT_PUBLIC_`, `REACT_APP_` or `NUXT_PUBLIC_` end up in browser code. The interface marks them. Saving a secret under such a name is refused. A value that contains a secret through another variable produces a warning. See [frontends](hybrid-development.md#frontends).
