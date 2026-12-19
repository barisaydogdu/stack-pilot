CREATE UNIQUE INDEX service_workspace_key ON services(workspace_id,id);
CREATE UNIQUE INDEX endpoint_owner_key ON service_endpoints(service_id,id);

CREATE TABLE service_dependencies (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    source_service_id TEXT NOT NULL,
    target_service_id TEXT NOT NULL,
    target_endpoint_id TEXT,
    relationship_type TEXT NOT NULL CHECK(relationship_type IN ('required','optional','informational')),
    startup_condition TEXT NOT NULL CHECK(startup_condition IN ('running','ready')),
    auto_start INTEGER NOT NULL CHECK(auto_start IN (0,1)),
    startup_timeout_ms INTEGER NOT NULL CHECK(startup_timeout_ms BETWEEN 100 AND 600000),
    enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK(source_service_id <> target_service_id),
    CHECK(relationship_type <> 'informational' OR auto_start=0),
    CHECK(startup_condition <> 'ready' OR target_endpoint_id IS NOT NULL),
    FOREIGN KEY(workspace_id,source_service_id) REFERENCES services(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,target_service_id) REFERENCES services(workspace_id,id) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY(target_service_id,target_endpoint_id) REFERENCES service_endpoints(service_id,id) DEFERRABLE INITIALLY DEFERRED
) STRICT;
CREATE UNIQUE INDEX dependency_source ON service_dependencies(source_service_id,target_service_id,ifnull(target_endpoint_id,''));
CREATE INDEX dependency_reverse ON service_dependencies(target_service_id,target_endpoint_id);
CREATE INDEX dependency_workspace ON service_dependencies(workspace_id);

-- Endpoint IDs survive atomic replacement of a service's ordered endpoint array.
CREATE TABLE health_checks (
    id TEXT PRIMARY KEY,
    service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    endpoint_id TEXT NOT NULL UNIQUE,
    configuration TEXT NOT NULL CHECK(json_type(configuration)='object'),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    FOREIGN KEY(service_id,endpoint_id) REFERENCES service_endpoints(service_id,id) DEFERRABLE INITIALLY DEFERRED
) STRICT;
CREATE INDEX health_owner ON health_checks(service_id);
