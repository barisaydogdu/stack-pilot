CREATE TABLE services (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
    name_key TEXT NOT NULL,
    description TEXT NOT NULL CHECK(length(description)<=500),
    category TEXT NOT NULL,
    project_type TEXT NOT NULL,
    execution_mode TEXT NOT NULL CHECK(execution_mode IN ('local','external','docker','compose','debug','remote','mock')),
    working_directory TEXT NOT NULL,
    executable TEXT NOT NULL,
    arguments_json TEXT NOT NULL CHECK(json_type(arguments_json)='array'),
    browser_url TEXT NOT NULL,
    tags_json TEXT NOT NULL CHECK(json_type(tags_json)='array'),
    enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(workspace_id,name_key)
) STRICT;

CREATE TABLE service_endpoints (
    id TEXT PRIMARY KEY,
    service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    name TEXT NOT NULL,
    name_key TEXT NOT NULL,
    protocol TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
    path TEXT NOT NULL,
    is_primary INTEGER NOT NULL CHECK(is_primary IN (0,1)),
    UNIQUE(service_id,name_key),
    UNIQUE(service_id,position)
) STRICT;
CREATE UNIQUE INDEX one_primary_endpoint ON service_endpoints(service_id) WHERE is_primary=1;

CREATE TABLE service_environment_files (
    id TEXT PRIMARY KEY,
    service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    path TEXT NOT NULL,
    UNIQUE(service_id,path),
    UNIQUE(service_id,position)
) STRICT;
