# Workspace configuration files

On **Overview**, choose **Export** above the services table. Review the YAML and choose **Download** to save `stackpilot.yaml` or **Copy** to use the clipboard. The file covers the whole workspace, including services hidden by filters. It contains configuration only. Move project files separately.

Choose **Import** in the same toolbar or on the Workspaces page to create a new workspace. Give the copy a different name if the original still exists. The Environment page and workspace settings also offer export.

If the workspace has no root directory, use **Edit Workspace** to set a common parent folder before exporting. Otherwise, map each local project folder during import.

## Example

```yaml
version: 1
workspace:
  name: Shop
  icon: layers
  color: '#818CF8'
environment:
  APP_ENV: development
  LOG_LEVEL: info
  DB_PASSWORD: ${secret.DB_PASSWORD}
secrets:
  DB_PASSWORD:
    description: Local database password
services:
  order-api:
    name: Order API
    category: backend
    project_type: go
    mode: local
    directory: ./order-api
    executable: go
    arguments: [run, ./cmd/api]
    environment_files:
      - .env.shared
    environment:
      LOG_LEVEL: debug
    dependencies:
      - service: database
        endpoint: PostgreSQL
        condition: ready
  database:
    name: Database
    category: database
    mode: external
    endpoints:
      - name: PostgreSQL
        protocol: postgresql
        host: 127.0.0.1
        port: 5432
        health:
          type: tcp
profiles:
  backend:
    name: Backend Development
    roots:
      - order-api
    services:
      order-api:
        environment:
          LOG_LEVEL: warn
```

Services and profiles use stable text keys, not database IDs. Directories inside the workspace root become relative. Others are left out and reported. A variable is a scalar or a mapping with `value`, `literal`, `description`, `required` and `enabled`. Use `literal: true` to keep `${…}` as text.

## Remote environments

`remote_environments` lists endpoints by environment and service key. A profile refers to one with `remote_environment`, and a service uses it with `mode: remote`. See the [complete example](hybrid-development.md#example).

```yaml
remote_environments:
  staging:
    name: Staging
    services:
      order-api:
        endpoints:
          - name: HTTP
            protocol: https
            host: orders.staging.example.com
            primary: true
            network: public
            health:
              type: http
              path: /health
            auth:
              type: bearer
              secret: ORDER_CHECK_TOKEN
```

Exports contain remote host names. Select **Replace remote host names with placeholders** or call the export with `?remote=placeholder` if they are confidential. Ports and paths stay. Approval and CA certificates are never exported. Every imported endpoint is inactive until you review and approve it.

## What is left out

Secret values, runtime overrides, process and container state, command approval, Docker permissions, engine and container IDs, health check credentials and the local token are never exported. A document contains only the names of secrets. Plain values are exported as they are, so review the text before sharing it. A value that looks like a credential is replaced by a secret placeholder with a warning.

## Import

1. Paste or open a document and choose the workspace name and root directory.
2. **Review** runs the complete import in a transaction and rolls it back. It lists services, commands, profiles, missing directories, files and secrets, warnings and errors.
3. **Import Workspace** saves everything or nothing.

An import always creates a new workspace. It never overwrites one. It starts nothing, runs nothing, approves nothing and creates no directory or container. Every command needs the normal review before its first start. Containers are matched only when you choose them, and they begin as Monitor Only. Otherwise the service becomes External. Set secret values afterwards.

The document is untrusted input. It is limited to 256 KiB, 16 levels, 20,000 nodes, 200 services and 50 profiles. Unknown fields, aliases, anchors, merge keys, multiple documents and versions other than 1 are rejected. Directories outside the permitted roots are rejected.

## Single profiles

Export a profile from its menu and import it into a workspace whose services have the same keys. Unknown services are errors. Import adds a profile and never replaces, selects or applies one.

## API

| Method and path below /api/v1 | Purpose |
| --- | --- |
| GET /workspaces/{id}/export | Document and warnings. `?remote=placeholder` hides remote host names |
| POST /workspaces/import/preview | Report without saving |
| POST /workspaces/import | Create a workspace. Invalid input returns 422 `import_invalid` with the same report |
| GET /profiles/{id}/export | One profile |
| POST /workspaces/{id}/profiles/import | Body `{"content":"…","preview":true}` |
