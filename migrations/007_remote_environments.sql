-- Portable keys identify services and endpoints in references. They are
-- derived once from the name and survive every later rename.
ALTER TABLE services ADD COLUMN service_key TEXT NOT NULL DEFAULT '';
ALTER TABLE service_endpoints ADD COLUMN endpoint_key TEXT NOT NULL DEFAULT '';

WITH RECURSIVE walk(id,rest,out) AS (
    SELECT id,lower(name),'' FROM services
    UNION ALL
    SELECT id,substr(rest,2),CASE
        WHEN substr(rest,1,1) BETWEEN 'a' AND 'z' OR substr(rest,1,1) BETWEEN '0' AND '9' THEN out||substr(rest,1,1)
        WHEN out='' OR substr(out,-1)='-' THEN out ELSE out||'-' END
    FROM walk WHERE rest<>''
), slugs AS (
    SELECT s.id,s.workspace_id,s.name_key,coalesce(nullif(rtrim(substr(w.out,1,60),'-'),''),'service') AS slug
    FROM walk w JOIN services s ON s.id=w.id WHERE w.rest=''
), ranked AS (
    SELECT id,slug,row_number() OVER (PARTITION BY workspace_id,slug ORDER BY name_key) AS n FROM slugs
)
UPDATE services SET service_key=iif(r.n=1,r.slug,substr(r.slug,1,40)||'-'||lower(r.id)) FROM ranked r WHERE r.id=services.id;

WITH RECURSIVE walk(id,rest,out) AS (
    SELECT id,lower(name),'' FROM service_endpoints
    UNION ALL
    SELECT id,substr(rest,2),CASE
        WHEN substr(rest,1,1) BETWEEN 'a' AND 'z' OR substr(rest,1,1) BETWEEN '0' AND '9' THEN out||substr(rest,1,1)
        WHEN out='' OR substr(out,-1)='-' THEN out ELSE out||'-' END
    FROM walk WHERE rest<>''
), slugs AS (
    SELECT e.id,e.service_id,e.position,coalesce(nullif(rtrim(substr(w.out,1,60),'-'),''),'endpoint') AS slug
    FROM walk w JOIN service_endpoints e ON e.id=w.id WHERE w.rest=''
), ranked AS (
    SELECT id,slug,row_number() OVER (PARTITION BY service_id,slug ORDER BY position) AS n FROM slugs
)
UPDATE service_endpoints SET endpoint_key=iif(r.n=1,r.slug,substr(r.slug,1,40)||'-'||lower(r.id)) FROM ranked r WHERE r.id=service_endpoints.id;

CREATE UNIQUE INDEX service_reference_key ON services(workspace_id,service_key);
CREATE UNIQUE INDEX endpoint_reference_key ON service_endpoints(service_id,endpoint_key);

CREATE TABLE remote_environments (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
    name_key TEXT NOT NULL,
    description TEXT NOT NULL CHECK(length(description)<=500),
    color TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0 CHECK(is_default IN (0,1)),
    -- Public PEM certificates that are trusted in addition to the system roots.
    ca_certificates TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(workspace_id,name_key)
) STRICT;
CREATE UNIQUE INDEX remote_environment_workspace_key ON remote_environments(workspace_id,id);
CREATE UNIQUE INDEX one_default_remote_environment ON remote_environments(workspace_id) WHERE is_default=1;

-- approved is a decision of this computer's user. Observed availability is
-- never stored.
CREATE TABLE remote_endpoints (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    service_id TEXT NOT NULL,
    endpoint_key TEXT NOT NULL,
    name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
    protocol TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
    base_path TEXT NOT NULL,
    tls_enabled INTEGER NOT NULL CHECK(tls_enabled IN (0,1)),
    is_primary INTEGER NOT NULL CHECK(is_primary IN (0,1)),
    enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
    approved INTEGER NOT NULL DEFAULT 0 CHECK(approved IN (0,1)),
    network_access TEXT NOT NULL CHECK(network_access IN ('public','private','loopback')),
    -- NULL means that availability is deliberately not checked.
    readiness TEXT CHECK(readiness IS NULL OR json_type(readiness)='object'),
    auth_type TEXT NOT NULL DEFAULT '' CHECK(auth_type IN ('','bearer','header','basic','password')),
    auth_name TEXT NOT NULL DEFAULT '',
    secret_id TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK((auth_type='')=(secret_id IS NULL)),
    UNIQUE(environment_id,service_id,endpoint_key),
    FOREIGN KEY(workspace_id,environment_id) REFERENCES remote_environments(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,service_id) REFERENCES services(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,secret_id) REFERENCES secret_references(workspace_id,id) DEFERRABLE INITIALLY DEFERRED
) STRICT;
CREATE UNIQUE INDEX one_primary_remote_endpoint ON remote_endpoints(environment_id,service_id) WHERE is_primary=1;
CREATE INDEX remote_endpoint_service ON remote_endpoints(workspace_id,service_id);
CREATE INDEX remote_endpoint_secret ON remote_endpoints(secret_id);

ALTER TABLE profiles ADD COLUMN remote_environment_id TEXT REFERENCES remote_environments(id);

-- SQLite cannot extend a CHECK constraint in place.
CREATE TABLE profile_services_next (
    profile_id TEXT NOT NULL,
    service_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    participation TEXT NOT NULL CHECK(participation IN ('inherit','root','available','excluded')),
    execution_mode TEXT NOT NULL CHECK(execution_mode IN ('','local','external','docker','remote')),
    startup_condition TEXT NOT NULL CHECK(startup_condition IN ('','running','ready')),
    endpoints_json TEXT NOT NULL CHECK(json_type(endpoints_json)='array'),
    PRIMARY KEY(profile_id,service_id),
    FOREIGN KEY(workspace_id,profile_id) REFERENCES profiles(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,service_id) REFERENCES services(workspace_id,id) ON DELETE CASCADE
) STRICT;
INSERT INTO profile_services_next SELECT profile_id,service_id,workspace_id,participation,execution_mode,startup_condition,endpoints_json FROM profile_services;
DROP TABLE profile_services;
ALTER TABLE profile_services_next RENAME TO profile_services;
CREATE INDEX profile_service_reverse ON profile_services(workspace_id,service_id);
